package api

import (
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

type Upload struct {
}

func (up Upload) Router(router *mux.Router) {
	router.HandleFunc("/api/upload/{id}", up.Post).Methods("POST")
	router.HandleFunc("/api/upload/{id}/volume/{name}", up.Get).Methods("GET")
}

func (up Upload) Get(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	pool, err := storage.LookupPoolByUUIDOrName(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer pool.Free()
	name, _ := GetArg(r, "name")
	if directory := r.URL.Query().Get("directory"); directory != "" {
		if !storage.ValidFileName(name) {
			http.Error(w, "invalid volume name", http.StatusBadRequest)
			return
		}
		dir, err := pool.DirectoryPath(directory)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			http.Error(w, "volume not found", http.StatusNotFound)
			return
		}
		http.ServeFile(w, r, path)
		return
	}
	vol, err := pool.LookupStorageVolByName(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer vol.Free()
	path, err := vol.GetPath()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer file.Close()
	_, _ = io.Copy(w, file)
}

func (up Upload) Post(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	pol, err := storage.LookupPoolByUUIDOrName(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer pol.Free()
	// no more than 50MiB of memory
	_ = r.ParseMultipartForm(50 << 20)
	file, handler, err := r.FormFile("file")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		libstar.Error("Upload.Post %v", err)
		return
	}
	defer file.Close()
	if !storage.ValidFileName(handler.Filename) {
		http.Error(w, "invalid volume name", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	storageChanges.Lock()
	defer storageChanges.Unlock()
	path, err := pol.TargetPath()
	if directory := r.URL.Query().Get("directory"); directory != "" {
		path, err = pol.DirectoryPath(directory)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	temp, err := os.CreateTemp(path, ".upload-*")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer os.Remove(temp.Name())
	_, err = io.Copy(temp, file)
	if err == nil {
		err = temp.Chmod(0660)
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Link(temp.Name(), filepath.Join(path, handler.Filename))
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	libstar.Info("Upload.Post saved to %s", path)
	ResponseMsg(w, 0, handler.Filename+" success")
}
