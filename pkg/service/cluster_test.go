package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// drainClusterLogs returns every message currently recorded by the logger.
// Log.List holds the logger lock until the channel is fully consumed, so the
// helper always drains it even when only one message is needed.
func drainClusterLogs() []string {
	messages := make([]string, 0, 16)
	for m := range libstar.Log.List() {
		if m == nil {
			break
		}
		messages = append(messages, m.Message)
	}
	return messages
}

// clusterFixture loads an empty registry from a temporary directory. The
// registry never touches the shared SERVICE state, so tests stay isolated.
func clusterFixture(t *testing.T) *Cluster {
	t.Helper()
	c := &Cluster{}
	if err := c.Load(t.TempDir()); err != nil {
		t.Fatalf("cluster load: %v", err)
	}
	return c
}

func addRemoteNode(t *testing.T, c *Cluster, name, rawURL, token string) schema.ClusterNode {
	t.Helper()
	if err := c.Add(schema.ClusterNode{Name: name, URL: rawURL, Token: token}); err != nil {
		t.Fatalf("add %s: %v", name, err)
	}
	node, ok := c.Get(name)
	if !ok {
		t.Fatalf("added node %s is missing", name)
	}
	return node
}

func TestClusterLoadCreatesPrivateState(t *testing.T) {
	dir := t.TempDir()
	c := &Cluster{}
	if err := c.Load(dir); err != nil {
		t.Fatalf("load: %v", err)
	}
	if !strings.HasPrefix(c.NodeIDValue, "nid-") || len(c.NodeIDValue) != len("nid-")+16 {
		t.Fatalf("node id = %q", c.NodeIDValue)
	}
	if len(c.key) != 32 {
		t.Fatalf("encryption key length = %d", len(c.key))
	}
	for _, name := range []string{"cluster.key", "node-id"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("%s mode = %o", name, info.Mode().Perm())
		}
	}

	// The identity and the key survive a reload; the id is not regenerated.
	reloaded := &Cluster{}
	if err := reloaded.Load(dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.NodeIDValue != c.NodeIDValue {
		t.Fatalf("node id changed across reload: %q != %q", reloaded.NodeIDValue, c.NodeIDValue)
	}
	if !bytes.Equal(reloaded.key, c.key) {
		t.Fatal("encryption key changed across reload")
	}

	// A missing nodes.json only means that no remote node is registered yet.
	empty := &Cluster{}
	if err := empty.Load(filepath.Join(t.TempDir(), "cluster")); err != nil {
		t.Fatalf("load missing registry: %v", err)
	}
	if len(empty.List()) != 0 {
		t.Fatalf("missing registry has nodes: %+v", empty.List())
	}
}

func TestClusterLoadLogsNodeIDAtStartup(t *testing.T) {
	c := &Cluster{}
	if err := c.Load(t.TempDir()); err != nil {
		t.Fatalf("load: %v", err)
	}
	want := "Cluster.Load local node id " + c.NodeIDValue
	for _, message := range drainClusterLogs() {
		if message == want {
			return
		}
	}
	t.Fatalf("startup log is missing %q", want)
}

func TestClusterAddValidation(t *testing.T) {
	c := clusterFixture(t)

	node := addRemoteNode(t, c, "node-a", "https://10.0.0.5:10010/", "lst_token_a")
	if node.URL != "https://10.0.0.5:10010" {
		t.Fatalf("url was not normalized: %q", node.URL)
	}
	if node.Token != "lst_token_a" {
		t.Fatalf("token = %q", node.Token)
	}
	if node.Status.State != schema.NodeStateUnknown {
		t.Fatalf("new node state = %q", node.Status.State)
	}
	if node.CreatedAt == "" || node.UpdatedAt == "" {
		t.Fatalf("timestamps missing: %+v", node)
	}
	if _, err := time.Parse(time.RFC3339, node.CreatedAt); err != nil {
		t.Fatalf("createdAt %q: %v", node.CreatedAt, err)
	}

	// Names are immutable and unique.
	if err := c.Add(schema.ClusterNode{Name: "node-a", URL: "https://10.0.0.6:10010", Token: "x"}); err == nil {
		t.Fatal("duplicate node accepted")
	}

	invalid := []schema.ClusterNode{
		{Name: schema.LocalNodeName, URL: "https://10.0.0.5:10010", Token: "x"},
		{Name: "bad name", URL: "https://10.0.0.5:10010", Token: "x"},
		{Name: "-bad", URL: "https://10.0.0.5:10010", Token: "x"},
		{Name: "node-d", URL: "", Token: "x"},
		{Name: "node-d", URL: "   ", Token: "x"},
		{Name: "node-d", URL: "10.0.0.5:10010", Token: "x"},
		{Name: "node-d", URL: "ftp://10.0.0.5:10010", Token: "x"},
		{Name: "node-d", URL: "http://localhost:10010", Token: "x"},
		{Name: "node-d", URL: "http://LOCALHOST:10010", Token: "x"},
		{Name: "node-d", URL: "http://127.0.0.1:10010", Token: "x"},
		{Name: "node-d", URL: "http://[::1]:10010", Token: "x"},
		{Name: "node-d", URL: "https://10.0.0.5:10010", Token: "   "},
	}
	for _, candidate := range invalid {
		if err := c.Add(candidate); err == nil {
			t.Fatalf("invalid node accepted: %+v", candidate)
		}
	}
	if got := len(c.List()); got != 1 {
		t.Fatalf("registry = %d nodes after rejected adds, want 1", got)
	}

	// List is sorted by name and returns copies.
	addRemoteNode(t, c, "node-0", "http://10.0.0.7:10010", "lst_token_0")
	list := c.List()
	if len(list) != 2 || list[0].Name != "node-0" || list[1].Name != "node-a" {
		t.Fatalf("list order = %+v", list)
	}
	list[0].Name = "mutated"
	if c.List()[0].Name != "node-0" {
		t.Fatal("List leaked the stored node")
	}
	if _, ok := c.Get("missing"); ok {
		t.Fatal("Get returned a missing node")
	}
}

func TestClusterUpdateAndDelete(t *testing.T) {
	c := clusterFixture(t)
	addRemoteNode(t, c, "node-a", "https://10.0.0.5:10010", "lst_token_a")
	addRemoteNode(t, c, "node-b", "https://10.0.0.6:10010", "lst_token_b")

	// Empty token keeps the stored credential; url is normalized; labels are
	// replaced and the name stays immutable.
	patch := schema.ClusterNode{
		Name:      "node-renamed",
		URL:       "https://10.0.0.55:10010/",
		TokenID:   "tok-1",
		Labels:    map[string]string{"env": "test", " room ": "a"},
		UpdatedAt: "not-today",
	}
	if err := c.Update("node-a", patch); err != nil {
		t.Fatalf("update: %v", err)
	}
	updated, _ := c.Get("node-a")
	if updated.Name != "node-a" || updated.URL != "https://10.0.0.55:10010" {
		t.Fatalf("updated node = %+v", updated)
	}
	if updated.Token != "lst_token_a" || updated.TokenID != "tok-1" {
		t.Fatalf("update lost the token: %+v", updated)
	}
	if updated.Labels["env"] != "test" || updated.Labels["room"] != "a" {
		t.Fatalf("labels = %+v", updated.Labels)
	}
	if updated.CreatedAt == "" || updated.UpdatedAt == "not-today" {
		t.Fatalf("timestamps = %q / %q", updated.CreatedAt, updated.UpdatedAt)
	}

	if err := c.Update(schema.LocalNodeName, schema.ClusterNode{Labels: map[string]string{"x": "y"}}); err == nil {
		t.Fatal("local node was updated")
	}
	if err := c.Update("missing", schema.ClusterNode{URL: "https://10.0.0.7:10010"}); err == nil {
		t.Fatal("missing node was updated")
	}
	before, _ := c.Get("node-b")
	if err := c.Update("node-b", schema.ClusterNode{URL: "http://localhost:10010"}); err == nil {
		t.Fatal("loopback url accepted by update")
	}
	if after, _ := c.Get("node-b"); after.URL != before.URL || after.Token != before.Token {
		t.Fatal("failed update changed the node")
	}

	// Deleting the local node is refused, deleting a missing node is
	// idempotent and deleting a remote node persists.
	if err := c.Del(schema.LocalNodeName); err == nil {
		t.Fatal("local node was deleted")
	}
	if err := c.Del("missing"); err != nil {
		t.Fatalf("deleting a missing node: %v", err)
	}
	if err := c.Del("node-b"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := c.Get("node-b"); ok {
		t.Fatal("node-b was not deleted")
	}

	reloaded := &Cluster{}
	if err := reloaded.Load(c.Dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := reloaded.Get("node-b"); ok {
		t.Fatal("deleted node survived a reload")
	}
	node, ok := reloaded.Get("node-a")
	if !ok || node.Token != "lst_token_a" || node.URL != "https://10.0.0.55:10010" {
		t.Fatalf("reloaded node-a = %+v, ok=%v", node, ok)
	}
}

func TestClusterTokenSealedAtRest(t *testing.T) {
	dir := t.TempDir()
	c := &Cluster{}
	if err := c.Load(dir); err != nil {
		t.Fatalf("load: %v", err)
	}
	const plaintext = "lst_super_secret_service_token"
	addRemoteNode(t, c, "node-a", "https://10.0.0.5:10010", plaintext)

	raw, err := os.ReadFile(filepath.Join(dir, "nodes.json"))
	if err != nil {
		t.Fatalf("read registry: %v", err)
	}
	if strings.Contains(string(raw), plaintext) {
		t.Fatalf("nodes.json contains the plaintext token: %s", raw)
	}
	if strings.Contains(string(raw), base64.StdEncoding.EncodeToString([]byte(plaintext))) {
		t.Fatalf("nodes.json contains the base64 token: %s", raw)
	}
	records := map[string]clusterRecord{}
	if err := json.Unmarshal(raw, &records); err != nil {
		t.Fatalf("parse registry: %v", err)
	}
	record, ok := records["node-a"]
	if !ok {
		t.Fatalf("node-a not persisted: %s", raw)
	}
	if record.Token == "" || record.Token == plaintext {
		t.Fatalf("stored token = %q", record.Token)
	}
	if sealed, err := base64.StdEncoding.DecodeString(record.Token); err != nil || len(sealed) <= 12 {
		t.Fatalf("stored token is not sealed: %q (len %d, err %v)", record.Token, len(sealed), err)
	}

	// The private key never embeds the token and is exactly one AES-256 key.
	key, err := os.ReadFile(filepath.Join(dir, "cluster.key"))
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("key length = %d", len(key))
	}
	if bytes.Contains(key, []byte(plaintext)) {
		t.Fatal("cluster.key contains the plaintext token")
	}

	// A registry reload decrypts the token with the persisted key.
	reloaded := &Cluster{}
	if err := reloaded.Load(dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	node, ok := reloaded.Get("node-a")
	if !ok || node.Token != plaintext {
		t.Fatalf("reloaded token = %q, ok=%v", node.Token, ok)
	}

	// Copied registry data is unreadable with another key: the entry is
	// dropped instead of failing the whole load.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "nodes.json"), raw, 0600); err != nil {
		t.Fatalf("copy registry: %v", err)
	}
	stranger := &Cluster{}
	if err := stranger.Load(other); err != nil {
		t.Fatalf("load foreign registry: %v", err)
	}
	if _, ok := stranger.Get("node-a"); ok {
		t.Fatal("token was decrypted with a foreign key")
	}
}

func TestClusterLoadSkipsUnusableRecords(t *testing.T) {
	dir := t.TempDir()
	records := map[string]clusterRecord{
		schema.LocalNodeName: {URL: "http://10.0.0.9:10010", Token: "%%%"},
		"bad name":           {URL: "http://10.0.0.9:10010", Token: "%%%"},
		"node-x":             {URL: "http://10.0.0.5:10010", Token: "%%%"},
		"node-y":             {URL: "http://10.0.0.6:10010", Token: ""},
	}
	data, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nodes.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	c := &Cluster{}
	if err := c.Load(dir); err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := c.List(); len(got) != 0 {
		t.Fatalf("unusable records loaded: %+v", got)
	}

	corrupt := &Cluster{Dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(corrupt.Dir, "nodes.json"), []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := corrupt.Load(corrupt.Dir); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("corrupt registry error = %v", err)
	}
}

func TestClusterObserveStateMachine(t *testing.T) {
	c := clusterFixture(t)
	addRemoteNode(t, c, "node-a", "https://10.0.0.5:10010", "lst_token_a")

	// Success publishes the probe result and caches facts in memory only.
	facts := &schema.NodeFacts{
		Node:      "node-a",
		NodeID:    "nid-remote",
		Instances: schema.NodeInstanceStats{Total: 2, Running: 1, Shutoff: 1},
	}
	seen := time.Now().Format(time.RFC3339)
	c.Observe("node-a", schema.NodeStatus{State: schema.NodeStateReady, LastSeenAt: seen},
		schema.Version{Version: "1.2.3"}, []string{"identity", "facts"}, facts)
	node, _ := c.Get("node-a")
	if node.Status.State != schema.NodeStateReady || node.Status.LastSeenAt != seen {
		t.Fatalf("observed status = %+v", node.Status)
	}
	if node.Version.Version != "1.2.3" || len(node.Capabilities) != 2 {
		t.Fatalf("observed version/capabilities = %+v / %v", node.Version, node.Capabilities)
	}
	if node.Instances == nil || node.Instances.Total != 2 || node.Instances.Running != 1 {
		t.Fatalf("observed instances = %+v", node.Instances)
	}
	if cached, ok := c.Facts("node-a"); !ok || cached.Instances.Total != 2 {
		t.Fatalf("cached facts = %+v, ok=%v", cached, ok)
	}
	if _, ok := c.Facts("missing"); ok {
		t.Fatal("facts for a missing node reported")
	}
	c.Observe("missing", schema.NodeStatus{State: schema.NodeStateReady}, schema.Version{}, nil, nil)

	// A failed probe only degrades a node that has gone stale; two quick
	// failures keep a freshly successful node ready and the third consecutive
	// failure makes it unreachable.
	for attempt := 1; attempt <= 3; attempt++ {
		status := c.ObserveFailure("node-a", "connection refused")
		want := schema.NodeStateReady
		if attempt >= 3 {
			want = schema.NodeStateUnreachable
		}
		if status.State != want {
			t.Fatalf("failure %d state = %q, want %q", attempt, status.State, want)
		}
		if status.ConsecutiveFailures != attempt || status.Message != "connection refused" {
			t.Fatalf("failure %d status = %+v", attempt, status)
		}
	}
	if current, _ := c.Get("node-a"); current.Status.State != schema.NodeStateUnreachable {
		t.Fatalf("stored state = %q", current.Status.State)
	}

	// A single success resets the counter and restores ready.
	recoveredAt := time.Now().Format(time.RFC3339)
	c.Observe("node-a", schema.NodeStatus{State: schema.NodeStateReady, LastSeenAt: recoveredAt}, schema.Version{}, nil, nil)
	current, _ := c.Get("node-a")
	if current.Status.State != schema.NodeStateReady || current.Status.ConsecutiveFailures != 0 || current.Status.LastSeenAt != recoveredAt {
		t.Fatalf("recovered status = %+v", current.Status)
	}
	if status := c.ObserveFailure("missing", "timeout"); status.State != schema.NodeStateUnknown {
		t.Fatalf("missing node failure state = %q", status.State)
	}

	// SetStatus only rewrites the status (legacy nodes).
	c.SetStatus("node-a", schema.NodeStatus{State: schema.NodeStateLegacy, Message: "no facts"})
	current, _ = c.Get("node-a")
	if current.Status.State != schema.NodeStateLegacy || current.Version.Version != "" {
		t.Fatalf("SetStatus status = %+v", current)
	}

	// Probe state and facts must never be persisted with the registry.
	raw, err := os.ReadFile(filepath.Join(c.Dir, "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"legacy", "unreachable", "consecutiveFailures", "nid-remote"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("nodes.json persisted probe state %q: %s", leaked, raw)
		}
	}
}

func TestClusterObserveFailureDegradedWindow(t *testing.T) {
	c := clusterFixture(t)
	addRemoteNode(t, c, "node-fresh", "https://10.0.0.5:10010", "lst_token_a")
	addRemoteNode(t, c, "node-stale", "https://10.0.0.6:10010", "lst_token_b")
	addRemoteNode(t, c, "node-never", "https://10.0.0.7:10010", "lst_token_c")

	// A node whose last successful probe is older than the 90s window reports
	// degraded on its first failed probe.
	stale := time.Now().Add(-120 * time.Second).Format(time.RFC3339)
	c.Observe("node-stale", schema.NodeStatus{State: schema.NodeStateReady, LastSeenAt: stale}, schema.Version{}, nil, nil)
	if status := c.ObserveFailure("node-stale", "connection refused"); status.State != schema.NodeStateDegraded ||
		status.ConsecutiveFailures != 1 || status.Message != "connection refused" || status.LastSeenAt != stale {
		t.Fatalf("stale first failure = %+v", status)
	}

	// A node that never answered a probe is degraded from its first failure and
	// becomes unreachable only on the third consecutive failure, independent of
	// the time window.
	for attempt := 1; attempt <= 3; attempt++ {
		status := c.ObserveFailure("node-never", "dial timeout")
		want := schema.NodeStateDegraded
		if attempt >= 3 {
			want = schema.NodeStateUnreachable
		}
		if status.State != want {
			t.Fatalf("never-seen failure %d state = %q, want %q", attempt, status.State, want)
		}
		if status.ConsecutiveFailures != attempt || status.Message != "dial timeout" {
			t.Fatalf("never-seen failure %d status = %+v", attempt, status)
		}
	}

	// A fresh success keeps the node ready through two transient failures...
	fresh := time.Now().Format(time.RFC3339)
	c.Observe("node-fresh", schema.NodeStatus{State: schema.NodeStateReady, LastSeenAt: fresh}, schema.Version{}, nil, nil)
	for attempt := 1; attempt <= 2; attempt++ {
		status := c.ObserveFailure("node-fresh", "i/o timeout")
		if status.State != schema.NodeStateReady || status.ConsecutiveFailures != attempt {
			t.Fatalf("fresh failure %d = %+v", attempt, status)
		}
	}
	// ...and the third consecutive failure makes it unreachable.
	if status := c.ObserveFailure("node-fresh", "i/o timeout"); status.State != schema.NodeStateUnreachable || status.ConsecutiveFailures != 3 {
		t.Fatalf("fresh third failure = %+v", status)
	}

	// One success after unreachable restores ready and clears the counter.
	recovered := time.Now().Format(time.RFC3339)
	c.Observe("node-fresh", schema.NodeStatus{State: schema.NodeStateReady, LastSeenAt: recovered}, schema.Version{}, nil, nil)
	current, _ := c.Get("node-fresh")
	if current.Status.State != schema.NodeStateReady || current.Status.ConsecutiveFailures != 0 ||
		current.Status.LastSeenAt != recovered || current.Status.Message != "" {
		t.Fatalf("recovered node status = %+v", current.Status)
	}
}

func TestClusterWriteFailureRollsBack(t *testing.T) {
	c := clusterFixture(t)
	addRemoteNode(t, c, "node-a", "https://10.0.0.5:10010", "lst_token_a")
	c.File = filepath.Join(t.TempDir(), "missing", "nodes.json")

	if err := c.Add(schema.ClusterNode{Name: "node-b", URL: "https://10.0.0.6:10010", Token: "x"}); err == nil {
		t.Fatal("add write failure not reported")
	}
	if _, ok := c.Get("node-b"); ok {
		t.Fatal("failed add retained the node")
	}

	before, _ := c.Get("node-a")
	if err := c.Update("node-a", schema.ClusterNode{URL: "https://10.0.0.99:10010"}); err == nil {
		t.Fatal("update write failure not reported")
	}
	if after, _ := c.Get("node-a"); after.URL != before.URL {
		t.Fatal("failed update changed the node")
	}

	if err := c.Del("node-a"); err == nil {
		t.Fatal("delete write failure not reported")
	}
	if _, ok := c.Get("node-a"); !ok {
		t.Fatal("failed delete removed the node")
	}
}

func TestClusterDisableEnable(t *testing.T) {
	c := clusterFixture(t)
	addRemoteNode(t, c, "node-a", "https://10.0.0.5:10010", "lst_token_a")

	// A successful probe first, so enabling can clear the cached state.
	c.Observe("node-a", schema.NodeStatus{State: schema.NodeStateReady}, schema.Version{Version: "2.0.2"}, nil, nil)
	if err := c.SetDisabled("node-a", true); err != nil {
		t.Fatalf("disable: %v", err)
	}
	node, _ := c.Get("node-a")
	if !node.Disabled || node.Status.State != schema.NodeStateDisabled {
		t.Fatalf("disabled node = %+v", node)
	}
	if node.Name != "node-a" || node.URL != "https://10.0.0.5:10010" || node.Token != "lst_token_a" {
		t.Fatalf("disable lost registry fields: %+v", node)
	}
	// A late probe callback must not flip the parked node back to ready.
	c.Observe("node-a", schema.NodeStatus{State: schema.NodeStateReady}, schema.Version{}, nil, nil)
	c.ObserveFailure("node-a", "late failure")
	if after, _ := c.Get("node-a"); after.Status.State != schema.NodeStateDisabled || !after.Disabled {
		t.Fatalf("late probe changed disabled node: %+v", after)
	}

	reloaded := &Cluster{}
	if err := reloaded.Load(c.Dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if after, ok := reloaded.Get("node-a"); !ok || !after.Disabled || after.Status.State != schema.NodeStateDisabled {
		t.Fatalf("disabled state did not persist: %+v ok=%v", after, ok)
	}

	if err := reloaded.SetDisabled("node-a", false); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if after, _ := reloaded.Get("node-a"); after.Disabled || after.Status.State != schema.NodeStateUnknown {
		t.Fatalf("enabled node = %+v", after)
	}
	if err := reloaded.SetDisabled(schema.LocalNodeName, true); err == nil {
		t.Fatal("local node was disabled")
	}
	if err := reloaded.SetDisabled("missing", true); err == nil {
		t.Fatal("missing node was disabled")
	}
}

func TestClusterDuplicateURLAndNodeID(t *testing.T) {
	c := clusterFixture(t)
	addRemoteNode(t, c, "node-a", "https://10.0.0.5:10010", "lst_token_a")
	if err := c.Add(schema.ClusterNode{Name: "node-b", URL: "https://10.0.0.5:10010/", Token: "lst_token_b"}); err == nil {
		t.Fatal("same URL was registered twice")
	}
	if err := c.Update("node-a", schema.ClusterNode{URL: "https://10.0.0.5:10010"}); err != nil {
		t.Fatalf("update same url: %v", err)
	}

	c.SetNodeID("node-a", "nid-same")
	if after, _ := c.Get("node-a"); after.NodeID != "nid-same" {
		t.Fatalf("node id = %q", after.NodeID)
	}
	// The id survives a reload and an unrelated update.
	reloaded := &Cluster{}
	if err := reloaded.Load(c.Dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if after, _ := reloaded.Get("node-a"); after.NodeID != "nid-same" {
		t.Fatalf("reloaded node id = %q", after.NodeID)
	}
	if err := reloaded.Update("node-a", schema.ClusterNode{Labels: map[string]string{"env": "test"}}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if after, _ := reloaded.Get("node-a"); after.NodeID != "nid-same" {
		t.Fatalf("update lost node id: %q", after.NodeID)
	}
	if err := reloaded.Add(schema.ClusterNode{Name: "node-c", URL: "https://10.0.0.6:10010", Token: "lst_token_c"}); err != nil {
		t.Fatalf("add node-c: %v", err)
	}
	if err := reloaded.Update("node-c", schema.ClusterNode{URL: "https://10.0.0.5:10010"}); err == nil {
		t.Fatal("update accepted an existing URL")
	}
}

func TestClusterLegacyBasicAndInsecurePersistence(t *testing.T) {
	c := clusterFixture(t)
	legacy := schema.ClusterNode{
		Name: "node-legacy", URL: "https://10.0.0.9:10010",
		AuthType: schema.NodeAuthLegacyBasic, Username: "admin", Password: "pw",
		Insecure: true,
	}
	if err := c.Add(legacy); err != nil {
		t.Fatalf("add legacy: %v", err)
	}
	node, ok := c.Get("node-legacy")
	if !ok {
		t.Fatal("legacy node missing")
	}
	if node.AuthType != schema.NodeAuthLegacyBasic || !node.Legacy || node.Token != "" ||
		node.Username != "admin" || node.Password != "pw" || !node.Insecure {
		t.Fatalf("legacy node = %+v", node)
	}
	reloaded := &Cluster{}
	if err := reloaded.Load(c.Dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	node, ok = reloaded.Get("node-legacy")
	if !ok {
		t.Fatal("legacy node missing after reload")
	}
	if node.Username != "admin" || node.Password != "pw" || !node.Insecure ||
		node.AuthType != schema.NodeAuthLegacyBasic {
		t.Fatalf("reloaded legacy node = %+v", node)
	}

	if err := c.SetInsecure("node-legacy", false); err != nil {
		t.Fatalf("set insecure: %v", err)
	}
	node, _ = c.Get("node-legacy")
	if node.Insecure {
		t.Fatal("insecure flag was not cleared")
	}

	// A malformed auth combination is rejected.
	if err := c.Add(schema.ClusterNode{Name: "bad-legacy", URL: "https://10.0.0.10:10010",
		AuthType: schema.NodeAuthLegacyBasic, Username: "admin"}); err == nil {
		t.Fatal("legacy node without password accepted")
	}
}

func TestClusterLifecycleStateMachine(t *testing.T) {
	c := clusterFixture(t)
	addRemoteNode(t, c, "node-a", "https://10.0.0.5:10010", "lst_token_a")
	c.Observe("node-a", schema.NodeStatus{State: schema.NodeStateReady,
		LastSeenAt: time.Now().Format(time.RFC3339)}, schema.Version{}, nil, nil)

	check := func(want string) {
		t.Helper()
		node, _ := c.Get("node-a")
		if node.Status.State != want {
			t.Fatalf("state = %q, want %q", node.Status.State, want)
		}
	}
	if err := c.SetLifecycle("node-a", "drain", true); err != nil {
		t.Fatalf("drain: %v", err)
	}
	check(schema.NodeStateDraining)
	if err := c.SetLifecycle("node-a", "maintenance", true); err != nil {
		t.Fatalf("maintenance: %v", err)
	}
	check(schema.NodeStateMaintenance)
	if err := c.SetLifecycle("node-a", "quarantine", true); err != nil {
		t.Fatalf("quarantine: %v", err)
	}
	check(schema.NodeStateQuarantined)
	if err := c.SetLifecycle("node-a", "quarantine", false); err != nil {
		t.Fatalf("release: %v", err)
	}
	check(schema.NodeStateMaintenance)
	if err := c.SetLifecycle("node-a", "maintenance", false); err != nil {
		t.Fatalf("maintenance exit: %v", err)
	}
	check(schema.NodeStateDraining)
	if err := c.SetLifecycle("node-a", "drain", false); err != nil {
		t.Fatalf("undrain: %v", err)
	}
	check(schema.NodeStateReady)

	// Lifecycle flags survive a registry reload; the base state re-probes.
	if err := c.SetLifecycle("node-a", "drain", true); err != nil {
		t.Fatalf("drain: %v", err)
	}
	reloaded := &Cluster{}
	if err := reloaded.Load(c.Dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	node, _ := reloaded.Get("node-a")
	if !node.Status.Drain || node.Status.State != schema.NodeStateDraining {
		t.Fatalf("reloaded lifecycle = %+v", node.Status)
	}
}
