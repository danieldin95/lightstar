package api

import (
	"encoding/json"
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
	router.HandleFunc("/api/v1/image/{name}", Catalog{}.ImageGet).Methods("GET")
	router.HandleFunc("/api/v1/image/{name}", Catalog{}.ImageDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/template", Catalog{}.Templates).Methods("GET")
	router.HandleFunc("/api/v1/template", Catalog{}.TemplateCreate).Methods("POST")
	router.HandleFunc("/api/v1/template/{name}", Catalog{}.TemplateGet).Methods("GET")
	router.HandleFunc("/api/v1/template/{name}", Catalog{}.TemplateDelete).Methods("DELETE")
}

func requireAdmin(w http.ResponseWriter, r *http.Request) (schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return schema.User{}, false
	}
	if !IsAdmin(user) || !HasScope(user, service.ScopeAdmin) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role and admin scope required")
		return schema.User{}, false
	}
	return user, true
}

// requireCatalogScope authorises a catalogue write. Images and templates are
// global, so the identity keeps the administrator requirement; an API token
// must additionally carry the resource write scope (image:rw or template:rw),
// while the admin scope still covers every resource.
func requireCatalogScope(w http.ResponseWriter, r *http.Request, scope string) (schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return schema.User{}, false
	}
	if !IsAdmin(user) || !HasScope(user, scope) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role and "+scope+" scope required")
		return schema.User{}, false
	}
	return user, true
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
	return template
}

// storePath validates a datastore-relative file and returns its real path.
func storePath(datastore, file string) (string, error) {
	file = strings.TrimSpace(file)
	if file == "" {
		return "", fmt.Errorf("file is required")
	}
	if filepath.IsAbs(file) {
		return "", fmt.Errorf("file must be relative to the datastore")
	}
	relative := filepath.Clean(file)
	if relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("file must stay inside the datastore")
	}
	pool, err := storage.LookupPoolByUUIDOrName(strings.TrimSpace(datastore))
	if err != nil {
		return "", fmt.Errorf("datastore %q: %w", datastore, err)
	}
	if !pool.IsDirectory() {
		return "", fmt.Errorf("datastore %q is not a directory datastore", datastore)
	}
	root, err := pool.TargetPath()
	if err != nil {
		return "", err
	}
	full := filepath.Join(root, relative)
	within, err := filepath.Rel(root, full)
	if err != nil || within == ".." || strings.HasPrefix(within, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("file must stay inside the datastore")
	}
	if info, err := os.Stat(full); err != nil {
		return "", err
	} else if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular file", file)
	}
	return full, nil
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
	Datastore   string `json:"datastore"`
	File        string `json:"file"`
	OsFamily    string `json:"osFamily"`
	DefaultUser string `json:"defaultUser"`
	Sha256      string `json:"sha256"`
}

// ImageCreate registers an existing datastore file as an image.
func (Catalog) ImageCreate(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireCatalogScope(w, r, service.ScopeImageRW); !ok {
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
	format, err := storage.DetectImageFormat(path)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_image", err.Error())
		return
	}
	stat, err := os.Stat(path)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_image", err.Error())
		return
	}
	sum, err := storage.ImageSHA256(path)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_image", err.Error())
		return
	}
	if req.Sha256 != "" && !strings.EqualFold(req.Sha256, sum) {
		ErrorJson(w, http.StatusUnprocessableEntity, "checksum_mismatch", "sha256 does not match the file")
		return
	}
	if _, exists := service.SERVICE.Images.Get(req.Name); exists {
		ErrorJson(w, http.StatusConflict, "already_exists", "image "+req.Name+" already exists")
		return
	}
	image := schema.Image{
		Name:        req.Name,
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
		ErrorJson(w, http.StatusConflict, "already_exists", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, image)
}

// Images lists registered images.
func (Catalog) Images(w http.ResponseWriter, r *http.Request) {
	if _, ok := GetUser(r); !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if service.SERVICE.Images == nil {
		ResponseJson(w, schema.ListImage{})
		return
	}
	items := service.SERVICE.Images.List()
	ResponseJson(w, schema.ListImage{Items: items, Total: len(items)})
}

func (Catalog) ImageGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := GetUser(r); !ok {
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
	ResponseJson(w, image)
}

func (Catalog) ImageDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireCatalogScope(w, r, service.ScopeImageRW); !ok {
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Images == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	if _, exists := service.SERVICE.Images.Get(name); !exists {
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
	ResponseJson(w, map[string]string{"message": "deleted"})
}

type templateRequest struct {
	Name        string             `json:"name"`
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
	if _, ok := requireCatalogScope(w, r, service.ScopeTemplateRW); !ok {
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
	writeJSON(w, http.StatusCreated, template)
}

func (Catalog) Templates(w http.ResponseWriter, r *http.Request) {
	if _, ok := GetUser(r); !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if service.SERVICE.Templates == nil {
		ResponseJson(w, schema.ListTemplate{})
		return
	}
	items := service.SERVICE.Templates.List()
	for i := range items {
		items[i] = templateForResponse(items[i])
	}
	ResponseJson(w, schema.ListTemplate{Items: items, Total: len(items)})
}

func (Catalog) TemplateGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := GetUser(r); !ok {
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
	ResponseJson(w, templateForResponse(template))
}

func (Catalog) TemplateDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireCatalogScope(w, r, service.ScopeTemplateRW); !ok {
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
