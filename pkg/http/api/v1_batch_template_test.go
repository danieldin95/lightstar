package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/task"
)

func TestPrepareBatchTemplate(t *testing.T) {
	automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	labels := map[string]string{"team": "dev"}
	req := batchRequest{Labels: labels, Template: schema.Instance{
		Template: "ubuntu", Clone: "full", CloudInit: &schema.CloudInit{SSHKeys: []string{"ssh-ed25519 AAAA dev@host"}},
	}}
	if status, code, err := prepareBatchTemplate(&req); err != nil {
		t.Fatalf("prepare = %d %s %v", status, code, err)
	}
	conf := req.Template
	if conf.DataStore != "datastore@01" || conf.MaxCpu != 2 || conf.MaxMem != 2*1024*1024 || conf.CloudInit.User != "ubuntu" {
		t.Fatalf("template defaults not applied: %+v", conf)
	}
	if len(conf.Disks) != 1 || conf.Disks[0].Source != "datastore@01:/ubuntu-24.04.qcow2" || conf.Disks[0].Clone != "full" {
		t.Fatalf("template disk not applied: %+v", conf.Disks)
	}
	if len(conf.Interfaces) != 1 || conf.Interfaces[0].Source != "virbr0" {
		t.Fatalf("template networking not applied: %+v", conf.Interfaces)
	}
	if req.Labels[TemplateLabel] != "ubuntu" || req.Labels["team"] != "dev" {
		t.Fatalf("batch metadata lost template or user labels: %+v", req.Labels)
	}
	if _, found := labels[TemplateLabel]; found {
		t.Fatal("template expansion mutated the caller's labels")
	}
}

func TestV1BatchTemplateValidation(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	router := v1Router()
	for _, tc := range []struct {
		name, template, code string
		status               int
	}{
		{"unknown template", `{"template":"missing"}`, "template_not_found", 404},
		{"invalid clone", `{"template":"ubuntu","clone":"invalid"}`, "invalid_clone", 422},
		{"disk conflict", `{"template":"ubuntu","disks":[{}]}`, "template_conflict", 422},
		{"invalid SSH key", `{"template":"ubuntu","cloudInit":{"sshKeys":["invalid"]}}`, "invalid_ssh_key", 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"count":2,"namePrefix":"batch-","template":` + tc.template + `}`
			w := httptest.NewRecorder()
			router.ServeHTTP(w, basicRequest("POST", "/api/v1/instance/batch", "admin", password, body))
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			var response struct{ Error struct{ Code string } }
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Error.Code != tc.code {
				t.Fatalf("error code = %q, want %q", response.Error.Code, tc.code)
			}
			if len(task.List("")) != 0 {
				t.Fatal("invalid batch created a background task")
			}
		})
	}
}
