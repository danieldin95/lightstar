package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

// allowLoopbackImageURLs lets the URL downloader reach an httptest server. The
// production policy refuses loopback, link-local and multicast targets.
func allowLoopbackImageURLs(t *testing.T) {
	t.Helper()
	old := imageURLAllowLoopback
	imageURLAllowLoopback = true
	t.Cleanup(func() { imageURLAllowLoopback = old })
}

func downloadTask(t *testing.T, router http.Handler, password, url, file string) string {
	t.Helper()
	body := fmt.Sprintf(`{"name":"dl","url":%q,"datastore":"ds1","file":%q}`, url, file)
	req := basicRequest("POST", "http://lightstar/api/v1/image/download", "admin", password, body)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("download = %d: %s", w.Code, w.Body.String())
	}
	var started struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	return started.TaskID
}

func TestCommitImageFileRefusesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	temp := filepath.Join(dir, ".upload-pending")
	if err := os.WriteFile(temp, []byte("new bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "image.raw")
	if err := os.WriteFile(target, []byte("old bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := commitImageFile(temp, target); !errors.Is(err, errImageFileExists) {
		t.Fatalf("commit over an existing file = %v, want errImageFileExists", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "old bytes" {
		t.Fatalf("existing file was modified: %q, %v", data, err)
	}
	if _, err := os.Stat(temp); err != nil {
		t.Fatalf("temporary file was consumed by a refused commit: %v", err)
	}

	free := filepath.Join(dir, "free.raw")
	if err := commitImageFile(temp, free); err != nil {
		t.Fatalf("commit to a free target = %v", err)
	}
	if data, err := os.ReadFile(free); err != nil || string(data) != "new bytes" {
		t.Fatalf("committed file = %q, %v", data, err)
	}
}

func TestRemoveUnusedImageFile(t *testing.T) {
	automationFixture(t)
	dir := withImageDatastore(t)
	path := filepath.Join(dir, "unused.raw")
	if err := os.WriteFile(path, []byte("bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	removeUnusedImageFile("ds1", "unused.raw", path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unreferenced file was kept: %v", err)
	}

	shared := filepath.Join(dir, "shared.raw")
	if err := os.WriteFile(shared, []byte("bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.Images.Add(schema.Image{Name: "keep-shared", Datastore: "ds1", File: "shared.raw"}); err != nil {
		t.Fatal(err)
	}
	removeUnusedImageFile("ds1", "shared.raw", shared)
	if _, err := os.Stat(shared); err != nil {
		t.Fatalf("file used by a registered image was deleted: %v", err)
	}
	// The comparison ignores path cleaning differences.
	removeUnusedImageFile("ds1", "./shared.raw", shared)
	if _, err := os.Stat(shared); err != nil {
		t.Fatalf("file used by a registered image was deleted after cleaning: %v", err)
	}
}

// A file that appears while a download is running must win: the download fails
// with already_exists and leaves the file untouched instead of overwriting and
// then deleting it.
func TestImageDownloadDoesNotOverwriteExistingFile(t *testing.T) {
	password := automationFixture(t)
	allowLoopbackImageURLs(t)
	dir := withImageDatastore(t)
	router := v1Router()

	release := make(chan struct{})
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			<-release
		}
		_, _ = w.Write([]byte("downloaded bytes"))
	}))
	defer source.Close()

	taskID := downloadTask(t, router, password, source.URL+"/race.raw", "race.raw")
	existing := []byte("somebody else's bytes")
	if err := os.WriteFile(filepath.Join(dir, "race.raw"), existing, 0o644); err != nil {
		t.Fatal(err)
	}
	close(release)

	done := waitTask(t, taskID)
	if done.State != task.StateFailed || done.ErrorCode != "already_exists" {
		t.Fatalf("task = %+v", done)
	}
	data, err := os.ReadFile(filepath.Join(dir, "race.raw"))
	if err != nil || !bytes.Equal(data, existing) {
		t.Fatalf("existing file = %q, %v", data, err)
	}
	if _, ok := service.SERVICE.Images.Get("dl"); ok {
		t.Fatal("a download that did not commit registered an image")
	}
	assertNoImageTempFiles(t, dir)
}

// Two concurrent downloads to the same datastore file: exactly one commits and
// the registered sha256 still matches the bytes on disk.
func TestImageDownloadConcurrentSameFile(t *testing.T) {
	password := automationFixture(t)
	allowLoopbackImageURLs(t)
	dir := withImageDatastore(t)
	router := v1Router()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Get("slow") != "" {
			time.Sleep(300 * time.Millisecond)
		}
		_, _ = w.Write([]byte("image payload " + r.URL.Query().Get("slow")))
	}))
	defer source.Close()

	slow := downloadTask(t, router, password, source.URL+"/dl.raw?slow=1", "dl.raw")
	fast := downloadTask(t, router, password, source.URL+"/dl.raw?fast", "dl.raw")
	done, failed := waitTask(t, slow), waitTask(t, fast)

	for _, item := range []task.Task{done, failed} {
		switch item.State {
		case task.StateDone:
		case task.StateFailed:
			if item.ErrorCode != "already_exists" {
				t.Fatalf("failed task = %+v", item)
			}
		default:
			t.Fatalf("task did not finish: %+v", item)
		}
	}
	if done.State == failed.State {
		t.Fatalf("both downloads finished as %s: %+v / %+v", done.State, done, failed)
	}

	image, ok := service.SERVICE.Images.Get("dl")
	if !ok {
		t.Fatal("the committed download did not register an image")
	}
	data, err := os.ReadFile(filepath.Join(dir, image.File))
	if err != nil {
		t.Fatalf("registered file: %v", err)
	}
	sum := sha256.Sum256(data)
	if image.Sha256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("registered sha256 does not match the file on disk")
	}
	assertNoImageTempFiles(t, dir)
}

// The downloader refuses addresses that only make sense from inside the host.
func TestImageDownloadRejectsBlockedAddresses(t *testing.T) {
	password := automationFixture(t)
	withImageDatastore(t)

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("image bytes"))
	}))
	defer source.Close()

	loopback := source.URL + "/blocked.raw"
	for _, target := range []string{loopback, "http://[::1]:1/blocked.raw", "http://169.254.169.254/latest/meta-data"} {
		body := fmt.Sprintf(`{"url":%q}`, target)
		w := httptest.NewRecorder()
		v1Router().ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image/preflight", "admin", password, body))
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "url_not_allowed") {
			t.Fatalf("preflight %s = %d: %s", target, w.Code, w.Body.String())
		}

		body = fmt.Sprintf(`{"name":"blocked","url":%q,"datastore":"ds1","file":"blocked.raw"}`, target)
		w = httptest.NewRecorder()
		v1Router().ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image/download", "admin", password, body))
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "url_not_allowed") {
			t.Fatalf("download %s = %d: %s", target, w.Code, w.Body.String())
		}
	}
	if _, ok := service.SERVICE.Images.Get("blocked"); ok {
		t.Fatal("a blocked URL registered an image")
	}
}

func assertNoImageTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".download-") || strings.HasPrefix(entry.Name(), ".upload-") {
			t.Fatalf("temporary file left behind: %s", entry.Name())
		}
	}
}
