package api

import (
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
	"net/http"
	"sort"
	"time"
)

type DataStore struct {
}

func DataStore2XML(conf schema.DataStore) storage.Pool {
	name := storage.PATH.GetStoreID(conf.Name)
	path := storage.PATH.Unix(conf.Name)

	xmlObj := &storage.PoolXML{
		Type: conf.Type,
		Name: name,
		Target: storage.TargetXML{
			Path: path,
		},
	}
	if conf.Type == "netfs" && conf.NFS != nil {
		xmlObj.Source = storage.SourceXML{
			Host: storage.HostXML{
				Name: conf.NFS.Host,
			},
			Dir: storage.DirXML{
				Path: conf.NFS.Path,
			},
			Format: storage.FormatXML{
				Type: "nfs",
			},
		}
	}
	return storage.Pool{
		Type: conf.Type,
		Name: name,
		Path: path,
		XML:  libstar.XML.Encode(xmlObj),
	}
}

func (store DataStore) Router(router *mux.Router) {
	router.HandleFunc("/api/datastore", store.Get).Methods("GET")
	router.HandleFunc("/api/datastore", store.Post).Methods("POST")
	router.HandleFunc("/api/datastore/{id}", store.Get).Methods("GET")
	router.HandleFunc("/api/datastore/{id}/start", store.Start).Methods("PUT")
	router.HandleFunc("/api/datastore/{id}/destroy", store.Destroy).Methods("PUT")
	router.HandleFunc("/api/datastore/{id}/stats", store.Stats).Methods("GET")
	router.HandleFunc("/api/datastore/{id}/refresh", store.Refresh).Methods("PUT")
	router.HandleFunc("/api/datastore/{id}/autostart", store.Autostart).Methods("PUT")
	router.HandleFunc("/api/datastore/{id}/clean", store.Clean).Methods("PUT")
	router.HandleFunc("/api/datastore/{id}/remove", store.Remove).Methods("PUT")
	router.HandleFunc("/api/datastore/{id}", store.Delete).Methods("DELETE")
}

type dataStoreStats struct {
	Name      string                   `json:"name"`
	Capacity  uint64                   `json:"capacity"`
	Used      uint64                   `json:"used"`
	Available uint64                   `json:"available"`
	Pct       float64                  `json:"pct"`
	At        int64                    `json:"at"`
	Start     int64                    `json:"start"`
	End       int64                    `json:"end"`
	Step      int                      `json:"step"`
	Points    []metrics.DatastorePoint `json:"points"`
}

// Stats returns the current usage and the last hour of one datastore.
func (store DataStore) Stats(w http.ResponseWriter, r *http.Request) {
	uuid, ok := GetArg(r, "id")
	if !ok {
		http.Error(w, "invalid datastore", http.StatusBadRequest)
		return
	}
	pool, err := storage.LookupPoolByUUIDOrName(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer pool.Free()
	now := time.Now().Unix()
	usage, found := metrics.DATASTORES.Lookup(pool.Name)
	if !found {
		info, err := pool.GetInfo()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		used := info.Allocation
		if used == 0 && info.Capacity > 0 && info.Available <= info.Capacity {
			used = info.Capacity - info.Available
		}
		usage = metrics.DatastoreUsage{
			Name: pool.Name, Capacity: info.Capacity,
			Allocation: used, Available: info.Available, At: now,
		}
	}
	pct := 0.0
	if usage.Capacity > 0 {
		pct = float64(usage.Allocation) / float64(usage.Capacity) * 100
	}
	start := now - 3600
	ResponseJson(w, dataStoreStats{
		Name: pool.Name, Capacity: usage.Capacity, Used: usage.Allocation,
		Available: usage.Available, Pct: pct, At: now, Start: start, End: now,
		Step: 30, Points: metrics.DATASTORES.History(pool.Name, start),
	})
}

func (store DataStore) Get(w http.ResponseWriter, r *http.Request) {
	uuid, ok := GetArg(r, "id")
	if !ok {
		// list all instances.
		list := schema.ListDataStore{
			Items: make([]schema.DataStore, 0, 32),
		}
		pools, err := storage.ListPools()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for _, pool := range pools {
			list.Items = append(list.Items, storage.NewDataStore(pool))
		}
		sort.SliceStable(list.Items, func(i, j int) bool {
			return list.Items[i].Name < list.Items[j].Name
		})
		list.Metadata.Size = len(list.Items)
		list.Metadata.Total = len(list.Items)
		ResponseJson(w, list)
		return
	}

	pool, err := storage.LookupPoolByUUIDOrName(uuid)

	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer pool.Free()
	format := GetQueryOne(r, "format")
	if format == "xml" {
		xmlDesc, err := pool.GetXMLDesc(1)
		if err == nil {
			ResponseXML(w, xmlDesc)
		} else {
			ResponseXML(w, "<error>"+err.Error()+"</error>")
		}
	} else {
		ResponseJson(w, storage.NewDataStore(*pool))
	}
}

func (store DataStore) Post(w http.ResponseWriter, r *http.Request) {
	storageChanges.Lock()
	defer storageChanges.Unlock()
	data := schema.DataStore{}
	if err := GetData(r, &data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if storage.IsISCSIPoolType(data.Type) {
		http.Error(w, "unsupported datastore type", http.StatusBadRequest)
		return
	}

	if storage.IsISCSIPoolType(data.Type) {
		http.Error(w, "unsupported datastore type", http.StatusBadRequest)
		return
	}

	name := storage.PATH.GetStoreID(data.Name)
	if !storage.IsStoreID(name) {
		http.Error(w, "expected a datastore alias such as datastore@01", http.StatusBadRequest)
		return
	}
	if data.Type == "dir" {
		if err := storage.CreateDirectory(name); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		ResponseMsg(w, 0, "success")
		return
	}
	if pool, err := storage.LookupPoolByUUIDOrName(name); err == nil && pool.IsDirectory() {
		http.Error(w, "datastore alias already exists", http.StatusConflict)
		return
	}
	pol := DataStore2XML(data)
	libstar.Debug("DataStore.Post %s", pol.XML)
	if err := pol.Create(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (store DataStore) Put(w http.ResponseWriter, r *http.Request) {
	ResponseJson(w, nil)
}

func (store DataStore) execute(w http.ResponseWriter, uuid, action string) {
	storageChanges.Lock()
	defer storageChanges.Unlock()
	pol, err := storage.LookupPoolByUUIDOrName(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer pol.Free()
	switch action {
	case "start":
		if err := pol.Start(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "destroy":
		if err := pol.Destroy(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "refresh":
		if err := pol.Refresh(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "clean":
		if err := pol.Clean(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "remove":
		if err := pol.Remove(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	default:
		http.Error(w, "unsupported action", http.StatusBadRequest)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (store DataStore) Start(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	store.execute(w, uuid, "start")
}

func (store DataStore) Destroy(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	store.execute(w, uuid, "destroy")
}

func (store DataStore) Refresh(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	store.execute(w, uuid, "refresh")
}

func (store DataStore) Autostart(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	enable := GetQueryOne(r, "enable")
	on := !(enable == "false" || enable == "0" || enable == "no" || enable == "off")
	pol, err := storage.LookupPoolByUUIDOrName(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer pol.Free()
	if err := pol.SetAutostart(on); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (store DataStore) Clean(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	store.execute(w, uuid, "clean")
}

func (store DataStore) Remove(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	store.execute(w, uuid, "remove")
}

func (store DataStore) Delete(w http.ResponseWriter, r *http.Request) {
	store.Remove(w, r)
}
