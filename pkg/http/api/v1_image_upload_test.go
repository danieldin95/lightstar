package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

func withImageDatastore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := imageDatastoreRoot
	imageDatastoreRoot = func(string) (string, error) { return dir, nil }
	t.Cleanup(func() { imageDatastoreRoot = old })
	return dir
}

func multipartFile(t *testing.T, field, filename string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body, writer.FormDataContentType()
}

func uploadRequest(t *testing.T, password, query string, data []byte, filename string) *http.Request {
	t.Helper()
	body, contentType := multipartFile(t, imageUploadField, filename, data)
	req := httptest.NewRequest("POST", "http://lightstar/api/v1/image/upload?"+query, body)
	req.SetBasicAuth("admin", password)
	req.Header.Set("Content-Type", contentType)
	return req
}

func TestImageUpload(t *testing.T) {
	password := automationFixture(t)
	task.Reset()
	dir := withImageDatastore(t)
	router := v1Router()
	data := []byte("not really a qcow2, detected as raw")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, uploadRequest(t, password, "datastore=ds1&name=up&file=up.raw&arch=arm64", data, "up.raw"))
	if w.Code != http.StatusCreated {
		t.Fatalf("upload = %d: %s", w.Code, w.Body.String())
	}
	var image struct {
		Arch      string `json:"arch"`
		Name      string `json:"name"`
		Datastore string `json:"datastore"`
		File      string `json:"file"`
		Format    string `json:"format"`
		Size      int64  `json:"size"`
		Sha256    string `json:"sha256"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &image); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if image.Arch != "aarch64" || image.Name != "up" || image.Format != "raw" || image.Sha256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("image = %+v", image)
	}
	stored, err := os.ReadFile(filepath.Join(dir, "up.raw"))
	if err != nil || !bytes.Equal(stored, data) {
		t.Fatalf("stored file = %q, %v", stored, err)
	}

	// The same file or image name is rejected before the stream is consumed.
	body, contentType := multipartFile(t, imageUploadField, "up.raw", data)
	req := httptest.NewRequest("POST", "http://lightstar/api/v1/image/upload?datastore=ds1&name=up2&file=up.raw", body)
	req.SetBasicAuth("admin", password)
	req.Header.Set("Content-Type", contentType)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate file = %d: %s", w.Code, w.Body.String())
	}

	// purge removes the datastore file with the record.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/image/up?purge=true", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "up.raw")); !os.IsNotExist(err) {
		t.Fatalf("purged file still exists: %v", err)
	}
}

func TestImageUploadChecksum(t *testing.T) {
	password := automationFixture(t)
	task.Reset()
	dir := withImageDatastore(t)
	router := v1Router()
	data := []byte("checksum me")

	body, contentType := multipartFile(t, imageUploadField, "bad.raw", data)
	req := httptest.NewRequest("POST",
		"http://lightstar/api/v1/image/upload?datastore=ds1&name=bad&file=bad.raw&sha256="+strings.Repeat("0", 64), body)
	req.SetBasicAuth("admin", password)
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mismatched checksum = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "checksum_mismatch") {
		t.Fatalf("checksum error = %s", w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.raw")); !os.IsNotExist(err) {
		t.Fatalf("rejected upload left a file: %v", err)
	}

	sum := sha256.Sum256(data)
	body, contentType = multipartFile(t, imageUploadField, "ok.raw", data)
	req = httptest.NewRequest("POST",
		"http://lightstar/api/v1/image/upload?datastore=ds1&name=ok&file=ok.raw&sha256="+hex.EncodeToString(sum[:]), body)
	req.SetBasicAuth("admin", password)
	req.Header.Set("Content-Type", contentType)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("matching checksum = %d: %s", w.Code, w.Body.String())
	}
}

func TestImagePreflight(t *testing.T) {
	password := automationFixture(t)
	allowLoopbackImageURLs(t)
	router := v1Router()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1234")
		w.Header().Set("Content-Type", "application/x-qemu-disk")
	}))
	defer source.Close()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image/preflight", "admin", password,
		fmt.Sprintf(`{"url":%q}`, source.URL+"/base.raw")))
	if w.Code != http.StatusOK {
		t.Fatalf("preflight = %d: %s", w.Code, w.Body.String())
	}
	var probe struct {
		Reachable     bool   `json:"reachable"`
		Status        int    `json:"status"`
		ContentLength int64  `json:"contentLength"`
		Filename      string `json:"filename"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &probe); err != nil {
		t.Fatal(err)
	}
	if !probe.Reachable || probe.Status != http.StatusOK || probe.Filename != "base.raw" {
		t.Fatalf("probe = %+v", probe)
	}

	// A closed listener yields reachable=false rather than an error.
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image/preflight", "admin", password,
		fmt.Sprintf(`{"url":%q}`, deadURL+"/x.raw")))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reachable":false`) {
		t.Fatalf("unreachable preflight = %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image/preflight", "admin", password,
		`{"url":"file:///etc/passwd"}`))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "invalid_url") {
		t.Fatalf("invalid url = %d: %s", w.Code, w.Body.String())
	}
}

func TestImageDownload(t *testing.T) {
	password := automationFixture(t)
	allowLoopbackImageURLs(t)
	task.Reset()
	dir := withImageDatastore(t)
	router := v1Router()
	data := []byte("downloaded image bytes")

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	}))
	defer source.Close()

	body := fmt.Sprintf(`{"name":"dl","arch":"arm64","url":%q,"datastore":"ds1","file":"dl.raw"}`, source.URL+"/dl.raw")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image/download", "admin", password, body))
	if w.Code != http.StatusAccepted {
		t.Fatalf("download = %d: %s", w.Code, w.Body.String())
	}
	var started struct {
		TaskID string `json:"taskId"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	if started.TaskID == "" || started.Name != "dl" {
		t.Fatalf("download answer = %+v", started)
	}
	done := waitTask(t, started.TaskID)
	if done.State != task.StateDone {
		t.Fatalf("task = %+v", done)
	}
	if _, err := os.Stat(filepath.Join(dir, "dl.raw")); err != nil {
		t.Fatalf("downloaded file: %v", err)
	}
	if image, ok := service.SERVICE.Images.Get("dl"); !ok || image.Arch != "aarch64" {
		t.Fatal("image dl was not registered")
	}

	// A checksum mismatch fails the task and leaves no file behind.
	task.Reset()
	sourceBad := []byte("something else")
	source2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(sourceBad)
	}))
	defer source2.Close()
	body = fmt.Sprintf(`{"name":"bad","url":%q,"datastore":"ds1","file":"bad.raw","sha256":%q}`,
		source2.URL+"/bad.raw", strings.Repeat("0", 64))
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image/download", "admin", password, body))
	if w.Code != http.StatusAccepted {
		t.Fatalf("bad download = %d: %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &started)
	done = waitTask(t, started.TaskID)
	if done.State != task.StateFailed || done.ErrorCode != "checksum_mismatch" {
		t.Fatalf("bad task = %+v", done)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.raw")); !os.IsNotExist(err) {
		t.Fatalf("failed download left a file: %v", err)
	}

	// An unreachable URL is rejected before a task is created.
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	body = fmt.Sprintf(`{"name":"nope","url":%q,"datastore":"ds1","file":"nope.raw"}`, deadURL+"/nope.raw")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image/download", "admin", password, body))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "url_unreachable") {
		t.Fatalf("unreachable download = %d: %s", w.Code, w.Body.String())
	}
}

func waitTask(t *testing.T, id string) task.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if item, ok := task.Get(id); ok && (item.State == task.StateDone || item.State == task.StateFailed) {
			return item
		}
		time.Sleep(10 * time.Millisecond)
	}
	item, _ := task.Get(id)
	t.Fatalf("task %s did not finish: %+v", id, item)
	return task.Task{}
}
