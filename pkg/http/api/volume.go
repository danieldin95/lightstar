package api

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
	"net/http"
	"sort"
)

type Volume struct {
}

func (v Volume) Router(router *mux.Router) {
	router.HandleFunc("/api/datastore/{id}/volume", v.Get).Methods("GET")
	router.HandleFunc("/api/datastore/{id}/volume/{name}", v.Delete).Methods("DELETE")
}

func (v Volume) Get(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	data := schema.Volumes{
		Items: make([]schema.Volume, 0, 32),
	}
	var infos map[string]storage.VolumeInfo
	var err error
	if strings.HasPrefix(uuid, ".") {
		// Older Dashboard versions use .<directory> instead of a datastore ID.
		var pools []storage.Pool
		pools, err = storage.ListPools()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		matches := 0
		for _, pool := range pools {
			if !pool.IsDirectory() {
				continue
			}
			if found, listErr := pool.ListDirectory(strings.TrimPrefix(uuid, ".")); listErr == nil {
				infos = found
				matches++
			}
		}
		if matches != 1 {
			http.Error(w, "directory not found or ambiguous", http.StatusNotFound)
			return
		}
	} else if directory := r.URL.Query().Get("directory"); directory != "" {
		var pool *storage.Pool
		pool, err = storage.LookupPoolByUUIDOrName(uuid)
		if err == nil {
			infos, err = pool.ListDirectory(directory)
		}
	} else {
		pool := &storage.Pool{Name: uuid}
		infos, err = pool.List()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, info := range infos {
		i := &schema.Volume{
			Pool:       info.Pool,
			Name:       info.Name,
			Type:       info.Type,
			Allocation: info.Allocation,
			Capacity:   info.Capacity,
		}
		data.Items = append(data.Items, *i)
	}
	sort.Slice(data.Items, func(i, j int) bool {
		return data.Items[i].Name < data.Items[j].Name
	})
	data.Metadata.Size = len(data.Items)
	data.Metadata.Total = len(data.Items)
	ResponseJson(w, data)
}

func (v Volume) Post(w http.ResponseWriter, r *http.Request) {
	ResponseMsg(w, 0, "")
}

func (v Volume) Put(w http.ResponseWriter, r *http.Request) {
	ResponseMsg(w, 0, "")
}

func (v Volume) Delete(w http.ResponseWriter, r *http.Request) {
	storageChanges.Lock()
	defer storageChanges.Unlock()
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
		if err != nil {
			http.Error(w, "volume not found", http.StatusNotFound)
			return
		}
		if info.IsDir() {
			if err := removeDirectoryVolume(path); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			ResponseMsg(w, 0, "")
			return
		}
		if !info.Mode().IsRegular() {
			http.Error(w, "volume not found", http.StatusNotFound)
			return
		}
		if err := ensureUnusedImage(path, "", ""); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if err := os.Remove(path); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		ResponseMsg(w, 0, "")
		return
	}
	vol, err := pool.LookupStorageVolByName(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer vol.Free()
	if pool.IsDirectory() {
		path, err := vol.GetPath()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if vol.IsDirectory() {
			if err := removeDirectoryVolume(path); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			ResponseMsg(w, 0, "")
			return
		}
		if err := ensureUnusedImage(path, "", ""); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
	}
	if err := vol.Delete(0); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, "")
}
