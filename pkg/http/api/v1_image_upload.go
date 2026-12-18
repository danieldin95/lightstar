package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/danieldin95/lightstar/pkg/task"
)

// Image upload and URL download. Uploads are streamed straight into the target
// directory so a multi-gigabyte cloud image never sits in memory; downloads run
// as a background task that reports progress through /api/v1/task/{id}.

const (
	imageUploadField    = "file"
	imageProbeTimeout   = 25 * time.Second
	imageDownloadWindow = 6 * time.Hour
)

var (
	errImageFileExists = errors.New("file already exists in the datastore")
	errImageBadURL     = errors.New("url must be an absolute http or https address")
	// A remote image is fetched by the server itself, so addresses that only
	// make sense from inside the host are refused: loopback, link-local (the
	// 169.254.169.254 metadata endpoint), unspecified and multicast. Private
	// ranges stay allowed because an internal mirror is a valid image source.
	errImageBlockedURL = errors.New("url must not point at a loopback, link-local or multicast address")
)

// imageURLAllowLoopback lets tests point the downloader at an httptest server.
var imageURLAllowLoopback = false

// imageURLAddressAllowed reports whether the server may connect to ip while
// fetching a remote image.
func imageURLAddressAllowed(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return imageURLAllowLoopback
	}
	return ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast()
}

// imageURLDialContext resolves the host itself, so every connection -- including
// each redirect hop -- is checked before it is made. Dialing the checked address
// (instead of letting the transport resolve again) also defeats DNS rebinding.
func imageURLDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, candidate := range ips {
		if !imageURLAddressAllowed(candidate.IP) {
			lastErr = fmt.Errorf("%w: %s", errImageBlockedURL, candidate.IP)
			continue
		}
		conn, err := imageURLDialer.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%w: %s", errImageBlockedURL, host)
	}
	return nil, lastErr
}

var imageURLDialer = &net.Dialer{Timeout: 15 * time.Second}

// imageURLTransport is shared by the probe and the download client. Proxies are
// not used: with one, the proxy would fetch the target and the address check
// above would never run.
var imageURLTransport = &http.Transport{
	Proxy:       nil,
	DialContext: imageURLDialContext,
}

// imageDatastoreRoot resolves a directory datastore to its absolute root. It is
// a variable so tests can point the handlers at a temporary directory without
// a libvirt host.
var imageDatastoreRoot = func(datastore string) (string, error) {
	pool, err := storage.LookupPoolByUUIDOrName(strings.TrimSpace(datastore))
	if err != nil {
		return "", fmt.Errorf("datastore %q: %w", datastore, err)
	}
	if !pool.IsDirectory() {
		return "", fmt.Errorf("datastore %q is not a directory datastore", datastore)
	}
	return pool.TargetPath()
}

// imageDatastorePath validates a datastore and its relative file name and
// returns the absolute path inside the datastore.
func imageDatastorePath(datastore, file string) (string, error) {
	datastore = strings.TrimSpace(datastore)
	if datastore == "" {
		return "", fmt.Errorf("datastore is required")
	}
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
	root, err := imageDatastoreRoot(datastore)
	if err != nil {
		return "", err
	}
	full := filepath.Join(root, relative)
	if within, err := filepath.Rel(root, full); err != nil || within == ".." ||
		strings.HasPrefix(within, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("file must stay inside the datastore")
	}
	return full, nil
}

// imageNewFilePath returns the path a new image file will occupy. The parent
// directory must already exist and the file must not.
func imageNewFilePath(datastore, file string) (string, error) {
	full, err := imageDatastorePath(datastore, file)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(filepath.Dir(full)); err != nil || !info.IsDir() {
		return "", fmt.Errorf("datastore directory for %q does not exist", file)
	}
	if _, err := os.Lstat(full); err == nil {
		return "", errImageFileExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return full, nil
}

// imageDatastoreFile returns an existing regular file inside the datastore.
func imageDatastoreFile(datastore, file string) (string, error) {
	full, err := imageDatastorePath(datastore, file)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular file", file)
	}
	return full, nil
}

// commitImageFile moves a fully written temporary file to its target without
// replacing a file that appeared while the transfer was running: os.Link fails
// with fs.ErrExist instead of overwriting, so two concurrent uploads or
// downloads of the same file cannot destroy each other's bytes. The caller keeps
// ownership of temp and removes it afterwards.
func commitImageFile(temp, target string) error {
	if err := os.Link(temp, target); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return errImageFileExists
		}
		return err
	}
	return nil
}

// removeUnusedImageFile deletes a datastore file this request created but could
// not register, unless an image record already points at the same path.
func removeUnusedImageFile(datastore, file, path string) {
	if imagePathReferenced(datastore, file) {
		return
	}
	_ = os.Remove(path)
}

// imagePathReferenced reports whether any registered image uses datastore/file.
func imagePathReferenced(datastore, file string) bool {
	if service.SERVICE.Images == nil {
		return false
	}
	wanted := filepath.ToSlash(filepath.Clean(file))
	for _, other := range service.SERVICE.Images.List() {
		if other.Datastore == datastore && filepath.ToSlash(filepath.Clean(other.File)) == wanted {
			return true
		}
	}
	return false
}

// imageProbe is the answer of the URL reachability check.
type imageProbe struct {
	Reachable     bool   `json:"reachable"`
	Status        int    `json:"status,omitempty"`
	ContentType   string `json:"contentType,omitempty"`
	ContentLength int64  `json:"contentLength,omitempty"`
	ETag          string `json:"etag,omitempty"`
	LastModified  string `json:"lastModified,omitempty"`
	Filename      string `json:"filename,omitempty"`
	Error         string `json:"error,omitempty"`
}

var imageProbeClient = &http.Client{Timeout: imageProbeTimeout, Transport: imageURLTransport}

// probeImageURL checks a remote image without downloading it. HEAD is tried
// first; servers that do not implement HEAD fall back to a streaming GET whose
// body is not read.
func probeImageURL(ctx context.Context, target string) (imageProbe, error) {
	parsed, err := url.Parse(strings.TrimSpace(target))
	if err != nil || parsed.Host == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return imageProbe{}, errImageBadURL
	}
	probe := imageProbe{Filename: filepath.Base(parsed.Path)}
	if probe.Filename == "." || probe.Filename == "/" {
		probe.Filename = ""
	}
	call := func(method string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, parsed.String(), nil)
		if err != nil {
			return nil, err
		}
		return imageProbeClient.Do(req)
	}
	resp, err := call(http.MethodHead)
	if err == nil && (resp.StatusCode == http.StatusMethodNotAllowed ||
		resp.StatusCode == http.StatusNotImplemented) {
		resp.Body.Close()
		resp, err = call(http.MethodGet)
	}
	if err != nil {
		if errors.Is(err, errImageBlockedURL) {
			return probe, err
		}
		probe.Error = err.Error()
		return probe, nil
	}
	defer resp.Body.Close()
	probe.Status = resp.StatusCode
	probe.ContentType = resp.Header.Get("Content-Type")
	probe.ContentLength = resp.ContentLength
	probe.ETag = resp.Header.Get("ETag")
	probe.LastModified = resp.Header.Get("Last-Modified")
	probe.Reachable = resp.StatusCode >= 200 && resp.StatusCode < 400
	if !probe.Reachable {
		probe.Error = "HTTP " + resp.Status
	}
	return probe, nil
}

// ImagePreflight reports whether a remote image URL is reachable without
// downloading it, so a caller can validate a URL before submitting the upload.
func (Catalog) ImagePreflight(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, service.ScopeImageRW); !ok {
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := GetData(r, &req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), imageProbeTimeout)
	defer cancel()
	probe, err := probeImageURL(ctx, req.URL)
	if errors.Is(err, errImageBadURL) {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_url", err.Error())
		return
	}
	if errors.Is(err, errImageBlockedURL) {
		ErrorJson(w, http.StatusUnprocessableEntity, "url_not_allowed", err.Error())
		return
	}
	ResponseJson(w, probe)
}

// ImageUpload streams a multipart "file" part into the datastore and registers
// it as an image. Metadata travels in the query string (name, datastore, file,
// arch, osFamily, defaultUser, sha256) so the body stays a single streamed file.
func (Catalog) ImageUpload(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeImageRW)
	if !ok {
		return
	}
	query := r.URL.Query()
	req := imageRequest{
		Name:        strings.TrimSpace(query.Get("name")),
		Arch:        query.Get("arch"),
		Datastore:   strings.TrimSpace(query.Get("datastore")),
		File:        strings.TrimSpace(query.Get("file")),
		OsFamily:    strings.TrimSpace(query.Get("osFamily")),
		DefaultUser: strings.TrimSpace(query.Get("defaultUser")),
		Sha256:      strings.TrimSpace(query.Get("sha256")),
	}
	if _, err := schema.NormalizeArch(req.Arch); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_arch", err.Error())
		return
	}
	if req.Datastore == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_file", "datastore is required")
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", "multipart/form-data with a file part is required")
		return
	}
	var (
		target  string
		temp    *os.File
		tempErr error
		sum     string
	)
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
			removeUploadTemp(temp)
			return
		}
		if part.FormName() != imageUploadField {
			part.Close()
			continue
		}
		if req.File == "" {
			req.File = filepath.Base(part.FileName())
		}
		if req.Name == "" {
			req.Name = strings.TrimSuffix(filepath.Base(req.File), filepath.Ext(req.File))
		}
		if !service.ValidCatalogName(req.Name) {
			part.Close()
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_name", "a valid image name is required")
			return
		}
		target, err = imageNewFilePath(req.Datastore, req.File)
		if errors.Is(err, errImageFileExists) {
			part.Close()
			ErrorJson(w, http.StatusConflict, "already_exists", "file "+req.File+" already exists in the datastore")
			return
		}
		if err != nil {
			part.Close()
			ErrorJson(w, http.StatusBadRequest, "invalid_file", err.Error())
			return
		}
		if _, exists := service.SERVICE.Images.Get(req.Name); exists {
			part.Close()
			ErrorJson(w, http.StatusConflict, "already_exists", "image "+req.Name+" already exists")
			return
		}
		temp, tempErr = os.CreateTemp(filepath.Dir(target), ".upload-*")
		if tempErr != nil {
			part.Close()
			ErrorJson(w, http.StatusInternalServerError, "upload", tempErr.Error())
			return
		}
		hasher := sha256.New()
		_, tempErr = io.Copy(io.MultiWriter(temp, hasher), part)
		part.Close()
		if tempErr == nil {
			tempErr = temp.Sync()
		}
		if closeErr := temp.Close(); tempErr == nil {
			tempErr = closeErr
		}
		if tempErr != nil {
			removeUploadTemp(temp)
			ErrorJson(w, http.StatusInternalServerError, "upload", tempErr.Error())
			return
		}
		sum = hex.EncodeToString(hasher.Sum(nil))
		if req.Sha256 != "" && !strings.EqualFold(req.Sha256, sum) {
			removeUploadTemp(temp)
			ErrorJson(w, http.StatusUnprocessableEntity, "checksum_mismatch", "sha256 does not match the uploaded file")
			return
		}
		break
	}
	if target == "" || temp == nil {
		removeUploadTemp(temp)
		ErrorJson(w, http.StatusBadRequest, "invalid_file", "a file part is required")
		return
	}
	if err := commitImageFile(temp.Name(), target); err != nil {
		removeUploadTemp(temp)
		if errors.Is(err, errImageFileExists) {
			ErrorJson(w, http.StatusConflict, "already_exists", "file "+req.File+" already exists in the datastore")
			return
		}
		ErrorJson(w, http.StatusInternalServerError, "upload", err.Error())
		return
	}
	removeUploadTemp(temp)
	image, status, code, err := registerImage(req, target, sum)
	if err != nil {
		removeUnusedImageFile(req.Datastore, req.File, target)
		ErrorJson(w, status, code, err.Error())
		return
	}
	_ = service.SERVICE.Images.SetOwner(image.Name, user.Name)
	image.Owner = user.Name
	writeJSON(w, http.StatusCreated, image)
}

func removeUploadTemp(file *os.File) {
	if file != nil {
		_ = os.Remove(file.Name())
	}
}

// imageDownloadRequest is the JSON body of POST /api/v1/image/download.
type imageDownloadRequest struct {
	Name        string `json:"name"`
	Arch        string `json:"arch"`
	URL         string `json:"url"`
	Datastore   string `json:"datastore"`
	File        string `json:"file"`
	OsFamily    string `json:"osFamily"`
	DefaultUser string `json:"defaultUser"`
	Sha256      string `json:"sha256"`
}

// ImageDownload validates the URL, then downloads and registers the image in a
// background task. The 202 answer carries the task id to poll.
func (Catalog) ImageDownload(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeImageRW)
	if !ok {
		return
	}
	req := imageDownloadRequest{}
	if err := GetData(r, &req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if _, err := schema.NormalizeArch(req.Arch); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_arch", err.Error())
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	req.Datastore = strings.TrimSpace(req.Datastore)
	req.File = strings.TrimSpace(req.File)
	parsed, err := url.Parse(req.URL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_url", errImageBadURL.Error())
		return
	}
	if req.File == "" {
		req.File = filepath.Base(parsed.Path)
	}
	if req.Name == "" {
		req.Name = strings.TrimSuffix(filepath.Base(req.File), filepath.Ext(req.File))
	}
	if !service.ValidCatalogName(req.Name) {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_name", "a valid image name is required")
		return
	}
	target, err := imageNewFilePath(req.Datastore, req.File)
	if errors.Is(err, errImageFileExists) {
		ErrorJson(w, http.StatusConflict, "already_exists", "file "+req.File+" already exists in the datastore")
		return
	}
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_file", err.Error())
		return
	}
	if _, exists := service.SERVICE.Images.Get(req.Name); exists {
		ErrorJson(w, http.StatusConflict, "already_exists", "image "+req.Name+" already exists")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), imageProbeTimeout)
	probe, err := probeImageURL(ctx, req.URL)
	cancel()
	if errors.Is(err, errImageBadURL) {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_url", err.Error())
		return
	}
	if errors.Is(err, errImageBlockedURL) {
		ErrorJson(w, http.StatusUnprocessableEntity, "url_not_allowed", err.Error())
		return
	}
	if !probe.Reachable {
		detail := probe.Error
		if detail == "" {
			detail = "url is not reachable"
		}
		ErrorJson(w, http.StatusUnprocessableEntity, "url_unreachable", detail)
		return
	}
	created := task.Create("image.download", user.Name)
	task.Update(created.Id, func(item *task.Task) {
		item.Target = req.Name
		item.Stage = "download"
		item.State = task.StateRunning
		item.StartedAt = time.Now().Format(time.RFC3339)
	})
	go downloadImage(created.Id, req, target)
	writeJSON(w, http.StatusAccepted, map[string]string{
		"taskId": created.Id,
		"name":   req.Name,
		"state":  task.StateRunning,
	})
}

var imageDownloadClient = &http.Client{Timeout: imageDownloadWindow, Transport: imageURLTransport}

// downloadImage streams a URL into the datastore and registers the image. It
// reports progress and the final state through the task registry.
func downloadImage(taskID string, req imageDownloadRequest, target string) {
	fail := func(code, message string) {
		task.Update(taskID, func(item *task.Task) {
			item.State = task.StateFailed
			item.Stage = "download"
			item.Error = message
			item.ErrorCode = code
			item.FinishedAt = time.Now().Format(time.RFC3339)
		})
	}
	temp, err := os.CreateTemp(filepath.Dir(target), ".download-*")
	if err != nil {
		fail("upload", err.Error())
		return
	}
	defer os.Remove(temp.Name())
	resp, err := imageDownloadClient.Get(req.URL)
	if err != nil {
		temp.Close()
		if errors.Is(err, errImageBlockedURL) {
			fail("url_not_allowed", err.Error())
			return
		}
		fail("url_unreachable", err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		temp.Close()
		fail("url_unreachable", "HTTP "+resp.Status)
		return
	}
	hasher := sha256.New()
	progress := &imageProgressWriter{taskID: taskID, total: resp.ContentLength}
	_, err = io.Copy(io.MultiWriter(temp, hasher, progress), resp.Body)
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		fail("upload", err.Error())
		return
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	if req.Sha256 != "" && !strings.EqualFold(req.Sha256, sum) {
		fail("checksum_mismatch", "sha256 does not match the downloaded file")
		return
	}
	if err := commitImageFile(temp.Name(), target); err != nil {
		if errors.Is(err, errImageFileExists) {
			fail("already_exists", "file "+req.File+" already exists in the datastore")
			return
		}
		fail("upload", err.Error())
		return
	}
	image, status, code, err := registerImage(imageRequest{
		Name:        req.Name,
		Arch:        req.Arch,
		Datastore:   req.Datastore,
		File:        req.File,
		OsFamily:    req.OsFamily,
		DefaultUser: req.DefaultUser,
		Sha256:      req.Sha256,
	}, target, sum)
	if err != nil {
		removeUnusedImageFile(req.Datastore, req.File, target)
		fail(code, fmt.Sprintf("%d %s", status, err))
		return
	}
	owner := ""
	if created, ok := task.Get(taskID); ok {
		owner = created.User
	}
	_ = service.SERVICE.Images.SetOwner(image.Name, owner)
	image.Owner = owner
	task.Update(taskID, func(item *task.Task) {
		item.State = task.StateDone
		item.Stage = "done"
		item.Progress = 100
		item.Error = ""
		item.ErrorCode = ""
		item.FinishedAt = time.Now().Format(time.RFC3339)
	})
	libstar.Info("image.download %s -> %s/%s (%d bytes)", req.URL, req.Datastore, image.File, image.Size)
}

// imageProgressWriter turns byte counts into task progress, at most once per
// second so a fast download does not rewrite the task registry continuously.
type imageProgressWriter struct {
	taskID string
	total  int64
	seen   int64
	last   time.Time
}

func (p *imageProgressWriter) Write(data []byte) (int, error) {
	p.seen += int64(len(data))
	if time.Since(p.last) < time.Second && (p.total <= 0 || p.seen < p.total) {
		return len(data), nil
	}
	p.last = time.Now()
	progress := 0
	if p.total > 0 {
		progress = int(p.seen * 100 / p.total)
		if progress > 99 {
			progress = 99
		}
	}
	task.Update(p.taskID, func(item *task.Task) {
		item.Progress = progress
		item.Stage = "download"
	})
	return len(data), nil
}

// imageFileShared reports whether another registered image still points at the
// same datastore file, so a purge never deletes a shared file.
func imageFileShared(image schema.Image) bool {
	if service.SERVICE.Images == nil {
		return false
	}
	for _, other := range service.SERVICE.Images.List() {
		if other.Name != image.Name && other.Datastore == image.Datastore && other.File == image.File {
			return true
		}
	}
	return false
}
