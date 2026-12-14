package api

import (
	"fmt"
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
	uuid, _ := GetArg(r, "id")
	name, _ := GetArg(r, "name")
	var status int
	var err error
	if directory := r.URL.Query().Get("directory"); directory != "" {
		status, err = localDirectoryVolumeDelete(uuid, directory, name)
	} else {
		status, err = localVolumeDelete(uuid, name)
	}
	if err != nil {
		if status == 0 {
			status = http.StatusInternalServerError
		}
		http.Error(w, err.Error(), status)
		return
	}
	ResponseMsg(w, 0, "")
}

// localVolumeDelete removes one volume of a datastore on this node. The store is
// resolved by alias or UUID; directory pools delete regular files and directory
// volumes, and an image that a guest still references is rejected. The same
// change lock serialises it with the local datastore API.
func localVolumeDelete(store, name string) (int, error) {
	storageChanges.Lock()
	defer storageChanges.Unlock()
	pool, err := storage.LookupPoolByUUIDOrName(store)
	if err != nil {
		return http.StatusNotFound, err
	}
	defer pool.Free()
	vol, err := pool.LookupStorageVolByName(name)
	if err != nil {
		return http.StatusNotFound, err
	}
	defer vol.Free()
	if pool.IsDirectory() {
		path, err := vol.GetPath()
		if err != nil {
			return http.StatusInternalServerError, err
		}
		if vol.IsDirectory() {
			if err := removeDirectoryVolume(path); err != nil {
				return imageGuardStatus(err), err
			}
			return 0, nil
		}
		if err := ensureUnusedImage(path, "", ""); err != nil {
			return imageGuardStatus(err), err
		}
	}
	if err := vol.Delete(0); err != nil {
		return http.StatusInternalServerError, err
	}
	return 0, nil
}

// localDirectoryVolumeDelete removes one entry inside a directory pool. The
// relative directory comes from the file browser, so the name is validated
// before it is joined to the pool path.
func localDirectoryVolumeDelete(store, directory, name string) (int, error) {
	storageChanges.Lock()
	defer storageChanges.Unlock()
	pool, err := storage.LookupPoolByUUIDOrName(store)
	if err != nil {
		return http.StatusNotFound, err
	}
	defer pool.Free()
	if !storage.ValidFileName(name) {
		return http.StatusBadRequest, fmt.Errorf("invalid volume name")
	}
	dir, err := pool.DirectoryPath(directory)
	if err != nil {
		return http.StatusBadRequest, err
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return http.StatusNotFound, fmt.Errorf("volume not found")
	}
	if info.IsDir() {
		if err := removeDirectoryVolume(path); err != nil {
			return imageGuardStatus(err), err
		}
		return 0, nil
	}
	if !info.Mode().IsRegular() {
		return http.StatusNotFound, fmt.Errorf("volume not found")
	}
	if err := ensureUnusedImage(path, "", ""); err != nil {
		return imageGuardStatus(err), err
	}
	if err := os.Remove(path); err != nil {
		return http.StatusInternalServerError, err
	}
	return 0, nil
}
