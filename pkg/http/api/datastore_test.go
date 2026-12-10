package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
)

func TestDatastoreRejectsISCSICreation(t *testing.T) {
	router := mux.NewRouter()
	DataStore{}.Router(router)
	for _, poolType := range []string{"iscsi", "iscsi-direct"} {
		t.Run(poolType, func(t *testing.T) {
			body := strings.NewReader(`{"name":"datastore@20","type":"` + poolType + `"}`)
			req := httptest.NewRequest(http.MethodPost, "/api/datastore", body)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "unsupported datastore type") {
				t.Fatalf("expected unsupported datastore type, got %d %s", w.Code, w.Body.String())
			}
		})
	}
}
