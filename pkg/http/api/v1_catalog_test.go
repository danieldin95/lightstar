package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func seedImage(t *testing.T, name string) {
	t.Helper()
	image := schema.Image{
		Name: name, Datastore: "datastore@01", File: name + ".qcow2",
		Format: "qcow2", Size: 1024, Sha256: "deadbeef", CreatedAt: "2026-12-06T00:00:00+08:00",
	}
	if err := service.SERVICE.Images.Add(image); err != nil {
		t.Fatal(err)
	}
}

func seedTemplate(t *testing.T, name, image string, protected bool) {
	t.Helper()
	template := schema.Template{
		Name: name, Version: "v1", Image: image, OsFamily: "ubuntu",
		DefaultUser: "ubuntu", DefaultCpu: 2, DefaultMem: 2048, Protected: protected,
	}
	if err := service.SERVICE.Templates.Add(template); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogTemplateLifecycle(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/template", "admin", password,
		`{"name":"ubuntu","image":"ubuntu-24.04","protected":true,"defaultMem":4096,"interfaces":[{"source":"virbr0"}]}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("create template = %d: %s", w.Code, w.Body.String())
	}
	var created schema.Template
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Version != "v1" || created.DefaultUser != "ubuntu" || created.DefaultMem != 4096 {
		t.Fatalf("template defaults = %+v", created)
	}
	if len(created.Interfaces) != 1 || created.Interfaces[0].Source != "virbr0" || created.Interfaces[0].Model != "virtio" {
		t.Fatalf("template interfaces = %+v", created.Interfaces)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/template", "admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ubuntu"`) {
		t.Fatalf("list templates = %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/template/ubuntu", "admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ubuntu-24.04"`) {
		t.Fatalf("get template = %d: %s", w.Code, w.Body.String())
	}

	// Duplicate names are rejected.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/template", "admin", password,
		`{"name":"ubuntu","image":"ubuntu-24.04"}`))
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate template = %d", w.Code)
	}

	// Protected templates require force.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/template/ubuntu", "admin", password, ""))
	if w.Code != http.StatusConflict {
		t.Fatalf("protected delete = %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/template/ubuntu?force=true", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("forced delete = %d: %s", w.Code, w.Body.String())
	}
}

func TestCatalogTemplateValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"malformed", `{"name":`, http.StatusBadRequest},
		{"missing image", `{"name":"t"}`, http.StatusUnprocessableEntity},
		{"unknown image", `{"name":"t","image":"missing"}`, http.StatusUnprocessableEntity},
		{"invalid name", `{"name":"-bad","image":"missing"}`, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/template", "admin", password, c.body))
			if w.Code != c.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, c.status, w.Body.String())
			}
		})
	}
}

func TestCatalogImageInUse(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/image/ubuntu-24.04", "admin", password, ""))
	if w.Code != http.StatusConflict {
		t.Fatalf("in-use image delete = %d: %s", w.Code, w.Body.String())
	}

	// A guest created from the template also blocks deletion until force.
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "ci-1", Labels: map[string]string{TemplateLabel: "ubuntu"},
	}); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/template/ubuntu", "admin", password, ""))
	if w.Code != http.StatusConflict {
		t.Fatalf("in-use template delete = %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/image/ubuntu-24.04?force=true", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("forced image delete = %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/image/ubuntu-24.04", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("deleted image get = %d", w.Code)
	}
}

func TestCatalogTemplateReferenceProtection(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-image")
	seedTemplate(t, "ubuntu", "ubuntu-image", false)
	seedTemplate(t, "manual", "ubuntu-image", true)
	seedTemplate(t, "unused", "ubuntu-image", false)
	request := func(method, target string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest(method, "/api/v1/template"+target, "admin", password, ""))
		return w
	}
	assertProtection := func(want bool) {
		t.Helper()
		w := request("GET", "/ubuntu")
		var detail schema.Template
		if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil || w.Code != http.StatusOK || detail.Protected != want {
			t.Fatalf("template detail protection want %v: %d %s (%v)", want, w.Code, w.Body.String(), err)
		}
		w = request("GET", "")
		var list schema.ListTemplate
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != http.StatusOK || len(list.Items) != 3 {
			t.Fatalf("template list = %d %s (%v)", w.Code, w.Body.String(), err)
		}
		for _, item := range list.Items {
			expected := item.Name == "manual" || (item.Name == "ubuntu" && want)
			if item.Protected != expected {
				t.Fatalf("template %s protection = %v, want %v", item.Name, item.Protected, expected)
			}
		}
		if stored, _ := service.SERVICE.Templates.Get("ubuntu"); stored.Protected {
			t.Fatal("automatic protection overwrote the manual setting")
		}
	}
	assertBlocked := func(reference string) {
		t.Helper()
		w := request("DELETE", "/ubuntu")
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"in_use"`) || !strings.Contains(w.Body.String(), reference) {
			t.Fatalf("referenced template delete = %d %s", w.Code, w.Body.String())
		}
		if _, exists := service.SERVICE.Templates.Get("ubuntu"); !exists {
			t.Fatal("blocked deletion removed the template")
		}
	}

	assertProtection(false)
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "ci-1", Labels: map[string]string{TemplateLabel: "ubuntu"},
	}); err != nil {
		t.Fatal(err)
	}
	assertProtection(true)
	assertBlocked("guest ci-1")
	if err := service.SERVICE.Environments.Add(schema.Environment{
		Name: "app", Template: "ubuntu", Owner: "bob",
	}); err != nil {
		t.Fatal(err)
	}
	// Existing references must protect templates after a restart as well.
	if err := service.SERVICE.Templates.Load(service.SERVICE.Templates.File); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.Environments.Load(service.SERVICE.Environments.File); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.Meta.Del("ci-1"); err != nil {
		t.Fatal(err)
	}
	assertProtection(true)
	assertBlocked("environment app")
	if _, err := service.SERVICE.Environments.Del("app"); err != nil {
		t.Fatal(err)
	}
	assertProtection(false)
	w := request("DELETE", "/ubuntu")
	if w.Code != http.StatusOK {
		t.Fatalf("unreferenced template delete = %d %s", w.Code, w.Body.String())
	}
	w = request("DELETE", "/manual")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"protected"`) {
		t.Fatalf("manual protection was lost: %d %s", w.Code, w.Body.String())
	}
}

func TestCatalogEnvironmentTemplateProtectionWithoutGuestMetadata(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-image")
	seedTemplate(t, "ubuntu", "ubuntu-image", false)
	if err := service.SERVICE.Environments.Add(schema.Environment{Name: "app", Template: "ubuntu"}); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Meta = nil
	for _, tc := range []struct {
		method, target, contains string
		status                   int
	}{
		{"GET", "/ubuntu", `"protected":true`, http.StatusOK},
		{"DELETE", "/ubuntu", `"code":"in_use"`, http.StatusConflict},
		{"DELETE", "/ubuntu?force=true", `"message":"deleted"`, http.StatusOK},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest(tc.method, "/api/v1/template"+tc.target, "admin", password, ""))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.target, w.Code, w.Body.String())
		}
	}
}

func TestCatalogAdminOnly(t *testing.T) {
	automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")
	for _, req := range []*http.Request{
		basicRequest("POST", "http://lightstar/api/v1/image", "bob", "bob-secret", `{"name":"x"}`),
		basicRequest("POST", "http://lightstar/api/v1/template", "bob", "bob-secret", `{"name":"x"}`),
		basicRequest("DELETE", "http://lightstar/api/v1/template/ubuntu", "bob", "bob-secret", ""),
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s = %d", req.Method, req.URL.Path, w.Code)
		}
	}
}

func TestCatalogScopeEnforcement(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")

	adminToken := createToken(t, router, password, `{"name":"all","scopes":["admin"]}`)
	tplToken := createToken(t, router, password, `{"name":"tpl","scopes":["template:rw"]}`)
	imgToken := createToken(t, router, password, `{"name":"img","scopes":["image:rw"]}`)
	readToken := createToken(t, router, password, `{"name":"read","scopes":["template:r","image:r"]}`)

	do := func(method, target string, token createdToken, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token.Token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// template:rw may manage templates and nothing else.
	if w := do("POST", "http://lightstar/api/v1/template", tplToken, `{"name":"tpl-ok","image":"ubuntu-24.04"}`); w.Code != http.StatusCreated {
		t.Fatalf("template:rw create template = %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", "http://lightstar/api/v1/image", tplToken, `{"name":"x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("template:rw create image = %d %s", w.Code, w.Body.String())
	} else if !strings.Contains(w.Body.String(), "image:rw scope required") {
		t.Fatalf("template:rw create image message = %s", w.Body.String())
	}
	if w := do("DELETE", "http://lightstar/api/v1/template/tpl-ok", tplToken, ""); w.Code != http.StatusOK {
		t.Fatalf("template:rw delete template = %d %s", w.Code, w.Body.String())
	}

	// image:rw may reach image endpoints but not template ones.
	if w := do("POST", "http://lightstar/api/v1/template", imgToken, `{"name":"tpl-ko","image":"ubuntu-24.04"}`); w.Code != http.StatusForbidden {
		t.Fatalf("image:rw create template = %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", "http://lightstar/api/v1/image", imgToken, `{"name":"bad"}`); w.Code == http.StatusForbidden {
		t.Fatalf("image:rw create image was denied: %s", w.Body.String())
	}

	// Read scopes do not grant writes, and reads stay open to any identity.
	if w := do("POST", "http://lightstar/api/v1/template", readToken, `{"name":"tpl-read","image":"ubuntu-24.04"}`); w.Code != http.StatusForbidden {
		t.Fatalf("template:r create template = %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "http://lightstar/api/v1/template", readToken, ""); w.Code != http.StatusOK {
		t.Fatalf("template:r list templates = %d %s", w.Code, w.Body.String())
	}

	// The admin scope still covers both resources.
	if w := do("POST", "http://lightstar/api/v1/template", adminToken, `{"name":"tpl-admin","image":"ubuntu-24.04"}`); w.Code != http.StatusCreated {
		t.Fatalf("admin token create template = %d %s", w.Code, w.Body.String())
	}
	if w := do("DELETE", "http://lightstar/api/v1/template/tpl-admin", adminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("admin token delete template = %d %s", w.Code, w.Body.String())
	}
}

func TestApplyTemplate(t *testing.T) {
	automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", true)

	conf := &schema.Instance{Name: "ci-1", Template: "ubuntu"}
	status, code, err := applyTemplate(conf)
	if err != nil || status != 0 || code != "" {
		t.Fatalf("applyTemplate = %d %s %v", status, code, err)
	}
	if conf.MaxCpu != 2 || conf.MaxMem != 2*1024*1024 {
		t.Fatalf("defaults = cpu %d mem %d", conf.MaxCpu, conf.MaxMem)
	}
	if conf.DataStore != "datastore@01" || conf.Family != "ubuntu" {
		t.Fatalf("datastore/family = %q %q", conf.DataStore, conf.Family)
	}
	if len(conf.Disks) != 1 || conf.Disks[0].Source != "datastore@01:/ubuntu-24.04.qcow2" ||
		conf.Disks[0].Format != "qcow2" || conf.Disks[0].Clone != "linked" {
		t.Fatalf("disk = %+v", conf.Disks)
	}
	if conf.Labels[TemplateLabel] != "ubuntu" {
		t.Fatalf("labels = %+v", conf.Labels)
	}
	if len(conf.Interfaces) != 1 || conf.Interfaces[0].Source != "virbr0" {
		t.Fatalf("default interfaces = %+v", conf.Interfaces)
	}

	// User values win, and full clone is passed through.
	overridden := &schema.Instance{Name: "ci-2", Template: "ubuntu", MaxCpu: 4, Clone: "full"}
	if _, _, err := applyTemplate(overridden); err != nil {
		t.Fatal(err)
	}
	if overridden.MaxCpu != 4 || overridden.Disks[0].Clone != "full" {
		t.Fatalf("override = %+v", overridden)
	}

	// Cloud-init picks the template default user when it does not set one.
	withInit := &schema.Instance{Name: "ci-3", Template: "ubuntu", CloudInit: &schema.CloudInit{SSHKeys: []string{"ssh-ed25519 AAAA u@h"}}}
	if _, _, err := applyTemplate(withInit); err != nil {
		t.Fatal(err)
	}
	if withInit.CloudInit.User != "ubuntu" {
		t.Fatalf("cloud-init user = %q", withInit.CloudInit.User)
	}

	// Templates cannot be combined with explicit disks.
	if status, code, err := applyTemplate(&schema.Instance{Template: "ubuntu", Disks: []schema.Disk{{}}}); err == nil || status != http.StatusUnprocessableEntity || code != "template_conflict" {
		t.Fatalf("disk conflict = %d %s %v", status, code, err)
	}
	if status, code, err := applyTemplate(&schema.Instance{Template: "ubuntu", Clone: "banana"}); err == nil || status != http.StatusUnprocessableEntity || code != "invalid_clone" {
		t.Fatalf("clone validation = %d %s %v", status, code, err)
	}
	if status, code, err := applyTemplate(&schema.Instance{Template: "missing"}); err == nil || status != http.StatusNotFound || code != "template_not_found" {
		t.Fatalf("missing template = %d %s %v", status, code, err)
	}
}

func TestApplyTemplateNormalizesImageSource(t *testing.T) {
	_ = automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "tpl", "ubuntu-24.04", false)
	conf := &schema.Instance{Name: "ci-1", Template: "tpl"}
	status, code, err := applyTemplate(conf)
	if err != nil || status != 0 || code != "" {
		t.Fatalf("applyTemplate = %d %q %v", status, code, err)
	}
	if len(conf.Disks) != 1 || conf.Disks[0].Source != "datastore@01:/ubuntu-24.04.qcow2" {
		t.Fatalf("disk source = %+v", conf.Disks)
	}
}

func TestApplyTemplateCarriesNetwork(t *testing.T) {
	_ = automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	if err := service.SERVICE.Templates.Add(schema.Template{
		Name: "net-tpl", Version: "v1", Image: "ubuntu-24.04", OsFamily: "ubuntu",
		DefaultUser: "ubuntu", DefaultCpu: 1, DefaultMem: 1024,
		Interfaces: []schema.Interface{{Source: "br0", Model: "virtio"}},
	}); err != nil {
		t.Fatal(err)
	}
	conf := &schema.Instance{Name: "ci-net", Template: "net-tpl"}
	if status, code, err := applyTemplate(conf); err != nil || status != 0 || code != "" {
		t.Fatalf("applyTemplate = %d %q %v", status, code, err)
	}
	if len(conf.Interfaces) != 1 || conf.Interfaces[0].Source != "br0" {
		t.Fatalf("interfaces = %+v", conf.Interfaces)
	}
}

func TestCatalogTemplateMinDisk(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")

	// Invalid sizes are rejected while creating the template.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/template", "admin", password,
		`{"name":"bad","image":"ubuntu-24.04","minDisk":"banana"}`))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "invalid_min_disk") {
		t.Fatalf("invalid minimum disk = %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/template", "admin", password,
		`{"name":"disk","image":"ubuntu-24.04","minDisk":"20GiB"}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("create template = %d: %s", w.Code, w.Body.String())
	}
	var created schema.Template
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.MinDisk != "20GiB" {
		t.Fatalf("template minimum disk = %q", created.MinDisk)
	}
}

func TestApplyTemplateMinDisk(t *testing.T) {
	_ = automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	templates := []schema.Template{
		{Name: "big", Version: "v1", Image: "ubuntu-24.04", OsFamily: "ubuntu",
			DefaultUser: "ubuntu", DefaultCpu: 2, DefaultMem: 2048, MinDisk: "20GiB"},
		{Name: "broken", Version: "v1", Image: "ubuntu-24.04", OsFamily: "ubuntu",
			DefaultUser: "ubuntu", DefaultCpu: 2, DefaultMem: 2048, MinDisk: "banana"},
	}
	for _, template := range templates {
		if err := service.SERVICE.Templates.Add(template); err != nil {
			t.Fatal(err)
		}
	}

	conf := &schema.Instance{Name: "ci-1", Template: "big"}
	if status, code, err := applyTemplate(conf); err != nil {
		t.Fatalf("applyTemplate = %d %s %v", status, code, err)
	}
	if len(conf.Disks) != 1 || conf.Disks[0].Size != "21474836480" || conf.Disks[0].SizeUnit != "Bytes" {
		t.Fatalf("template disk size not applied: %+v", conf.Disks)
	}

	// A stored value that cannot be parsed must not be ignored silently.
	broken := &schema.Instance{Name: "ci-2", Template: "broken"}
	if status, code, err := applyTemplate(broken); err == nil || status != http.StatusUnprocessableEntity || code != "invalid_template_disk" {
		t.Fatalf("invalid stored minimum disk = %d %s %v", status, code, err)
	}
}
