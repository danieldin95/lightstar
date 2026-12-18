package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
)

// TemplateLabel records which template created a guest.
const TemplateLabel = "lightstar.io/template"

// Catalog manages registered images and templates.
type Catalog struct{}

func (Catalog) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/image", Catalog{}.Images).Methods("GET")
	router.HandleFunc("/api/v1/image", Catalog{}.ImageCreate).Methods("POST")
	router.HandleFunc("/api/v1/image/preflight", Catalog{}.ImagePreflight).Methods("POST")
	router.HandleFunc("/api/v1/image/upload", Catalog{}.ImageUpload).Methods("POST")
	router.HandleFunc("/api/v1/image/download", Catalog{}.ImageDownload).Methods("POST")
	router.HandleFunc("/api/v1/image/{name}", Catalog{}.ImageGet).Methods("GET")
	router.HandleFunc("/api/v1/image/{name}", Catalog{}.ImageDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/template", Catalog{}.Templates).Methods("GET")
	router.HandleFunc("/api/v1/template", Catalog{}.TemplateCreate).Methods("POST")
	router.HandleFunc("/api/v1/template/{name}", Catalog{}.TemplateGet).Methods("GET")
	router.HandleFunc("/api/v1/template/{name}", Catalog{}.TemplateDelete).Methods("DELETE")
	CatalogAuth{}.Router(router)
}

// requireScope authorises access to a global automation resource. Anonymous
// callers get 401. API tokens are authorised by their scopes, so an admin
// issued token with an admin read/write scope may manage templates, images and
// secrets even when its owner is a guest. Password, session and Basic
// identities keep the existing administrator-role rule.
func requireScope(w http.ResponseWriter, r *http.Request, scopes ...string) (schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return schema.User{}, false
	}
	allowed := HasAnyScope(user, scopes...)
	if user.Token == "" {
		allowed = allowed && IsAdmin(user)
	}
	if !allowed {
		ErrorJson(w, http.StatusForbidden, "forbidden",
			"administrator role and "+strings.Join(scopes, " or ")+" scope required")
		return schema.User{}, false
	}
	return user, true
}

func catalogOwnerVisible(user schema.User, owner string, public ...bool) bool {
	if isManagerAdmin(user) || (len(public) > 0 && public[0]) {
		return true
	}
	// Catalog records written before owner metadata was introduced remain
	// usable by password sessions. New records always carry an owner, while
	// scoped API tokens stay isolated from legacy ownerless records.
	if user.Token == "" && strings.TrimSpace(owner) == "" {
		return true
	}
	return strings.TrimSpace(owner) != "" && strings.TrimSpace(owner) == user.Name
}

func catalogOwnerWritable(user schema.User, owner string) bool {
	return isManagerAdmin(user) || (user.Name != "" && strings.TrimSpace(owner) == user.Name)
}

// Resolve the current image so older templates also report its architecture.
func templateWithArch(template schema.Template) schema.Template {
	if service.SERVICE.Images != nil {
		if image, ok := service.SERVICE.Images.Get(template.Image); ok {
			template.Arch = image.Arch
		}
	}
	return template
}

// templateForResponse includes legacy defaults and protection from current
// references without persisting automatic protection as a manual setting.
func templateForResponse(template schema.Template) schema.Template {
	if len(template.Interfaces) == 0 {
		template.Interfaces = []schema.Interface{{Source: "virbr0", Model: "virtio"}}
	}
	if _, used := templateInUse(template.Name); used {
		template.Protected = true
	}
	return templateWithArch(template)
}

// storePath validates a datastore-relative file and returns its real path.
func storePath(datastore, file string) (string, error) {
	return imageDatastoreFile(datastore, file)
}

func templateInUse(name string) (string, bool) {
	if service.SERVICE.Meta != nil {
		for _, meta := range service.SERVICE.Meta.List() {
			if meta.Labels[TemplateLabel] == name {
				return "guest " + meta.Name, true
			}
		}
	}
	if service.SERVICE.Environments != nil {
		for _, environment := range service.SERVICE.Environments.List("") {
			if environment.Template == name {
				return "environment " + environment.Name, true
			}
		}
	}
	return "", false
}

func imageInUse(name string) (string, bool) {
	if service.SERVICE.Templates == nil {
		return "", false
	}
	for _, template := range service.SERVICE.Templates.List() {
		if template.Image == name {
			return template.Name, true
		}
	}
	return "", false
}

type imageRequest struct {
	Name        string `json:"name"`
	Arch        string `json:"arch"`
	Datastore   string `json:"datastore"`
	File        string `json:"file"`
	OsFamily    string `json:"osFamily"`
	DefaultUser string `json:"defaultUser"`
	Sha256      string `json:"sha256"`
}

// ImageCreate registers an existing datastore file as an image.
func (Catalog) ImageCreate(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeImageRW)
	if !ok {
		return
	}
	req := imageRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Datastore = strings.TrimSpace(req.Datastore)
	if req.Name == "" {
		req.Name = strings.TrimSuffix(filepath.Base(req.File), filepath.Ext(req.File))
	}
	if !service.ValidCatalogName(req.Name) {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_name", "a valid image name is required")
		return
	}
	path, err := storePath(req.Datastore, req.File)
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_file", err.Error())
		return
	}
	image, status, code, err := registerImage(req, path, "")
	if err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	_ = service.SERVICE.Images.SetOwner(image.Name, user.Name)
	image.Owner = user.Name
	writeJSON(w, http.StatusCreated, image)
}

// registerImage validates an existing datastore file and records it as an
// image. sum may be precomputed by the upload/download path; an empty sum makes
// the helper hash the file itself.
func registerImage(req imageRequest, path, sum string) (schema.Image, int, string, error) {
	arch, err := schema.NormalizeArch(req.Arch)
	if err != nil {
		return schema.Image{}, http.StatusUnprocessableEntity, "invalid_arch", err
	}
	if arch == "" {
		arch, err = schema.NormalizeArch(currentHostArch())
		if err != nil || arch == "" {
			return schema.Image{}, http.StatusUnprocessableEntity, "invalid_arch", fmt.Errorf("specify the image architecture")
		}
	}
	format, err := storage.DetectImageFormat(path)
	if err != nil {
		return schema.Image{}, http.StatusUnprocessableEntity, "invalid_image", err
	}
	stat, err := os.Stat(path)
	if err != nil {
		return schema.Image{}, http.StatusUnprocessableEntity, "invalid_image", err
	}
	if sum == "" {
		sum, err = storage.ImageSHA256(path)
		if err != nil {
			return schema.Image{}, http.StatusUnprocessableEntity, "invalid_image", err
		}
	}
	if req.Sha256 != "" && !strings.EqualFold(req.Sha256, sum) {
		return schema.Image{}, http.StatusUnprocessableEntity, "checksum_mismatch",
			fmt.Errorf("sha256 does not match the file")
	}
	if _, exists := service.SERVICE.Images.Get(req.Name); exists {
		return schema.Image{}, http.StatusConflict, "already_exists",
			fmt.Errorf("image %s already exists", req.Name)
	}
	image := schema.Image{
		Name:        req.Name,
		Arch:        arch,
		Datastore:   req.Datastore,
		File:        filepath.ToSlash(filepath.Clean(req.File)),
		Format:      format,
		Size:        uint64(stat.Size()),
		Sha256:      sum,
		OsFamily:    req.OsFamily,
		DefaultUser: req.DefaultUser,
		CreatedAt:   time.Now().Format(time.RFC3339),
	}
	if err := service.SERVICE.Images.Add(image); err != nil {
		return schema.Image{}, http.StatusConflict, "already_exists", err
	}
	return image, 0, "", nil
}

// Images lists registered images.
func (Catalog) Images(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if service.SERVICE.Images == nil {
		ResponseJson(w, schema.ListImage{})
		return
	}
	items := service.SERVICE.Images.List()
	filtered := items[:0]
	for _, item := range items {
		if catalogOwnerVisible(user, item.Owner, item.Public) {
			filtered = append(filtered, item)
		}
	}
	items = filtered
	ResponseJson(w, schema.ListImage{Items: items, Total: len(items)})
}

func (Catalog) ImageGet(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Images == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	image, ok := service.SERVICE.Images.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	if !catalogOwnerWritable(user, image.Owner) {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	ResponseJson(w, image)
}

func (Catalog) ImageDelete(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeImageRW)
	if !ok {
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Images == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	image, exists := service.SERVICE.Images.Get(name)
	if !exists {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	if !catalogOwnerVisible(user, image.Owner, image.Public) {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	if template, used := imageInUse(name); used && !queryBool(r, "force") {
		ErrorJson(w, http.StatusConflict, "in_use", "image is used by template "+template)
		return
	}
	if _, err := service.SERVICE.Images.Del(name); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog", err.Error())
		return
	}
	// purge also removes the datastore file, unless another image record still
	// points at it. Uploads and downloads use it to clean up after themselves.
	if queryBool(r, "purge") && !imageFileShared(image) {
		if path, err := storePath(image.Datastore, image.File); err == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				libstar.Error("image purge %s: %v", path, err)
			}
		}
	}
	ResponseJson(w, map[string]string{"message": "deleted"})
}

type templateRequest struct {
	Name        string             `json:"name"`
	Arch        string             `json:"arch"`
	Version     string             `json:"version"`
	Image       string             `json:"image"`
	OsFamily    string             `json:"osFamily"`
	DefaultUser string             `json:"defaultUser"`
	DefaultCpu  uint               `json:"defaultCpu"`
	DefaultMem  uint               `json:"defaultMem"`
	MinDisk     string             `json:"minDisk"`
	Interfaces  []schema.Interface `json:"interfaces"`
	Protected   bool               `json:"protected"`
}

// TemplateCreate registers a template on top of an image.
func (Catalog) TemplateCreate(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeTemplateRW)
	if !ok {
		return
	}
	req := templateRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Image = strings.TrimSpace(req.Image)
	req.MinDisk = strings.TrimSpace(req.MinDisk)
	if !service.ValidCatalogName(req.Name) {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_name", "a valid template name is required")
		return
	}
	// Validate the human readable minimum disk here so instantiation never
	// fails on a stored value it cannot parse.
	if req.MinDisk != "" {
		if _, err := libstar.ParseSizeBytes(req.MinDisk); err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_min_disk", "minimum disk must be a size such as 10GiB")
			return
		}
	}
	if service.SERVICE.Images == nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_image", "image "+req.Image+" does not exist")
		return
	}
	image, ok := service.SERVICE.Images.Get(req.Image)
	if !ok {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_image", "image "+req.Image+" does not exist")
		return
	}
	if !catalogOwnerVisible(user, image.Owner, image.Public) {
		ErrorJson(w, http.StatusNotFound, "invalid_image", "image "+req.Image+" does not exist")
		return
	}
	if _, code, err := checkImageArch(req.Arch, image); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, code, err.Error())
		return
	}
	if len(req.Interfaces) > 8 {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_network", "at most 8 network interfaces are supported")
		return
	}
	for i := range req.Interfaces {
		req.Interfaces[i].Source = strings.TrimSpace(req.Interfaces[i].Source)
		if req.Interfaces[i].Source == "" {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_network", "network source is required")
			return
		}
		if req.Interfaces[i].Model == "" {
			req.Interfaces[i].Model = "virtio"
		}
	}
	if len(req.Interfaces) == 0 {
		// Templates created by older clients still get a usable NIC.
		req.Interfaces = []schema.Interface{{Source: "virbr0", Model: "virtio"}}
	}
	if _, exists := service.SERVICE.Templates.Get(req.Name); exists {
		ErrorJson(w, http.StatusConflict, "already_exists", "template "+req.Name+" already exists")
		return
	}
	if req.Version == "" {
		req.Version = "v1"
	}
	if req.DefaultCpu == 0 {
		req.DefaultCpu = 2
	}
	if req.DefaultMem == 0 {
		req.DefaultMem = 2048
	}
	if req.OsFamily == "" {
		req.OsFamily = image.OsFamily
	}
	if req.DefaultUser == "" {
		req.DefaultUser = image.DefaultUser
	}
	if req.DefaultUser == "" {
		req.DefaultUser = "ubuntu"
	}
	template := schema.Template{
		Name:        req.Name,
		Owner:       user.Name,
		Version:     req.Version,
		Image:       req.Image,
		OsFamily:    req.OsFamily,
		DefaultUser: req.DefaultUser,
		DefaultCpu:  req.DefaultCpu,
		DefaultMem:  req.DefaultMem,
		MinDisk:     req.MinDisk,
		Interfaces:  req.Interfaces,
		Protected:   req.Protected,
		CreatedAt:   time.Now().Format(time.RFC3339),
	}
	if err := service.SERVICE.Templates.Add(template); err != nil {
		ErrorJson(w, http.StatusConflict, "already_exists", err.Error())
		return
	}
	template.Arch = image.Arch
	writeJSON(w, http.StatusCreated, template)
}

func (Catalog) Templates(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if service.SERVICE.Templates == nil {
		ResponseJson(w, schema.ListTemplate{})
		return
	}
	items := service.SERVICE.Templates.List()
	filtered := items[:0]
	for _, item := range items {
		if catalogOwnerVisible(user, item.Owner, item.Public) {
			filtered = append(filtered, item)
		}
	}
	items = filtered
	for i := range items {
		items[i] = templateForResponse(items[i])
	}
	ResponseJson(w, schema.ListTemplate{Items: items, Total: len(items)})
}

func (Catalog) TemplateGet(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Templates == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "template not found")
		return
	}
	template, ok := service.SERVICE.Templates.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "template not found")
		return
	}
	if !catalogOwnerWritable(user, template.Owner) {
		ErrorJson(w, http.StatusNotFound, "not_found", "template not found")
		return
	}
	ResponseJson(w, templateForResponse(template))
}

func (Catalog) TemplateDelete(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeTemplateRW)
	if !ok {
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Templates == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "template not found")
		return
	}
	template, ok := service.SERVICE.Templates.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "template not found")
		return
	}
	if !catalogOwnerVisible(user, template.Owner, template.Public) {
		ErrorJson(w, http.StatusNotFound, "not_found", "template not found")
		return
	}
	force := queryBool(r, "force")
	if template.Protected && !force {
		ErrorJson(w, http.StatusConflict, "protected", "template is protected; pass force=true")
		return
	}
	if reference, used := templateInUse(name); used && !force {
		ErrorJson(w, http.StatusConflict, "in_use", "template is used by "+reference)
		return
	}
	if _, err := service.SERVICE.Templates.Del(name); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog", err.Error())
		return
	}
	ResponseJson(w, map[string]string{"message": "deleted"})
}

// queryBool accepts the common truthy spellings used by curl callers.
func queryBool(r *http.Request, name string) bool {
	value := strings.ToLower(strings.TrimSpace(GetQueryOne(r, name)))
	return value == "1" || value == "true" || value == "yes"
}
