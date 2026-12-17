package gui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/kernel"
	"github.com/yetone/magpie/internal/nodebinds"
	"github.com/yetone/magpie/internal/provider"
)

// theNodes serves the page's API alone, which is what these tests ask.
func theNodes(t *testing.T) (*http.ServeMux, func(string, string) *httptest.ResponseRecorder) {
	t.Helper()
	mux := http.NewServeMux()
	nodesRoutes(mux)
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	return mux, post
}

// nodesStateOf is a drawing read back from the API.
func nodesStateOf(t *testing.T, w *httptest.ResponseRecorder) nodesState {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var st nodesState
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("not the drawing: %v %s", err, w.Body)
	}
	return st
}

// TestNodesOffSaysSo is what turning the plugin off means: the routes the
// page calls answer that the plugin is off, and no kernel is started.
func TestNodesOffSaysSo(t *testing.T) {
	// a test that applied the built-in plugins (builtins_test's) may have
	// left the plugin on: the gate is what this test is about, and a
	// manager taken out is off
	kernel.Serve(nil)
	if m := kernel.Current(); m != nil {
		t.Fatalf("a manager is in place with the gate cleared: %+v", m)
	}
	mux, post := theNodes(t)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/nodes", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/nodes: %d %s", w.Code, w.Body)
	}
	var st map[string]any
	if json.Unmarshal(w.Body.Bytes(), &st) != nil {
		t.Fatalf("not JSON: %s", w.Body)
	}
	if msg, _ := st["error"].(string); !strings.Contains(msg, "off") {
		t.Fatalf("the state doesn't say the plugin is off: %s", w.Body)
	}
	// a write is refused, not acted on
	if w := post("/api/nodes/kernel", `{"action":"start"}`); w.Code == http.StatusOK {
		t.Fatalf("a start with the plugin off: %d %s", w.Code, w.Body)
	}
}

// aNodesManager puts a manager in place with a state, and takes it out
// again when the test ends.
func aNodesManager(t *testing.T) *kernel.Manager {
	t.Helper()
	m := kernel.New(kernel.WithBindings(nodebinds.Store{}))
	// a test starts from a state of its own, whatever the one before wrote
	if _, err := m.SetState(kernel.State{}); err != nil {
		t.Fatal(err)
	}
	remove := kernel.Serve(m)
	t.Cleanup(func() {
		m.Stop()
		remove()
	})
	return m
}

func TestNodesCallsTheKernelStartAndStop(t *testing.T) {
	m := aNodesManager(t)
	_, post := theNodes(t)
	if w := post("/api/nodes/autostart", `{"on":true}`); w.Code != http.StatusOK {
		t.Fatalf("autostart: %d %s", w.Code, w.Body)
	}
	if !m.State().AutoStart {
		t.Fatal("autostart wasn't kept")
	}
	if w := post("/api/nodes/autostart", `{"on":false}`); w.Code != http.StatusOK {
		t.Fatalf("autostart off: %d %s", w.Code, w.Body)
	}
	if m.State().AutoStart {
		t.Fatal("autostart off wasn't kept")
	}
}

// a bind with the kernel down is refused: the account would be sent to a
// port nothing answers, and the gateway would fail every request of it.
func TestANodesBindNeedsARunningKernel(t *testing.T) {
	aNodesManager(t)
	_, post := theNodes(t)
	if w := post("/api/nodes/bind", `{"provider":"codex","user":"a@example.com","node":"JP Tokyo 01"}`); w.Code == http.StatusOK {
		t.Fatalf("a bind with no kernel: %d %s", w.Code, w.Body)
	}
}

// an unbind goes through with no kernel: it only takes the account's own
// proxy out, which is what the gateway reads.
func TestAnUnbindNeedsNoKernel(t *testing.T) {
	aNodesManager(t)
	saveProvider(t, provider.Provider{
		ID:             "relay",
		Chat:           "https://relay.example.com/v1",
		Key:            "sk-test",
		AccountProxies: map[string]string{provider.KeyID("sk-test"): "http://127.0.0.1:20001"},
	})
	_, post := theNodes(t)
	if w := post("/api/nodes/bind", `{"provider":"relay","key":"`+provider.KeyID("sk-test")+`"}`); w.Code != http.StatusOK {
		t.Fatalf("an unbind: %d %s", w.Code, w.Body)
	}
	p, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.AccountProxies) != 0 {
		t.Fatalf("still bound: %v", p.AccountProxies)
	}
}

// TestANodesBindAKeyPersists is a key bound to a node kept: the proxy is
// written under the id the key list gives it, which is the only key
// provider.Save keeps (keyProxies), so the gateway reads it back.
func TestANodesBindAKeyPersists(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("")) })
	if _, err := kernel.Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{
		Subscriptions: []kernel.Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         []kernel.Pick{{Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	saveProvider(t, provider.Provider{ID: "relay", Chat: "https://relay.example.com/v1", Key: "sk-test"})
	_, post := theNodes(t)
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`)); !st.Running {
		t.Fatalf("the kernel didn't start: %s", st.Error)
	}
	id := provider.KeyID("sk-test")
	if w := post("/api/nodes/bind", `{"provider":"relay","key":"`+id+`","node":"JP Tokyo 01"}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.AccountProxies[id]; !strings.HasPrefix(got, "http://127.0.0.1:") {
		t.Fatalf("the key's proxy is %q, kept %v", got, p.AccountProxies)
	}
	if len(p.AccountProxies) != 1 {
		t.Fatalf("the bind wrote more than the key: %v", p.AccountProxies)
	}
}

// TestANodesBindAnswersTheDrawing: the page takes every write's answer as
// its state, so a bind answers the subscriptions and nodes again. Its own
// row alone left the page with no accounts and no nodes, which is what a
// user saw as "there is no account yet" beside a provider full of them.
func TestANodesBindAnswersTheDrawing(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("")) })
	if _, err := kernel.Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{
		Subscriptions: []kernel.Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         []kernel.Pick{{Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	saveProvider(t, provider.Provider{ID: "relay", Chat: "https://relay.example.com/v1", Key: "sk-test"})
	_, post := theNodes(t)
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`)); !st.Running {
		t.Fatalf("the kernel didn't start: %s", st.Error)
	}
	st := nodesStateOf(t, post("/api/nodes/bind", `{"provider":"relay","key":"`+provider.KeyID("sk-test")+`","node":"JP Tokyo 01"}`))
	if !st.Running || len(st.Nodes) != 2 || len(st.Subscriptions) != 1 {
		t.Fatalf("a bind answered %+v, not the drawing", st)
	}
	p, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.AccountProxies[provider.KeyID("sk-test")]; !strings.HasPrefix(got, "http://127.0.0.1:") {
		t.Fatalf("the bind wrote %q", got)
	}
}

// TestANodesProviderGetsANode: the provider's own row — the Proxy line its
// editor shows — set to a node's port, and back to the settings' proxy. The
// accounts and keys with no node of their own go through it, and the row is
// the provider's, never an account's.
func TestANodesProviderGetsANode(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("")) })
	if _, err := kernel.Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{
		Subscriptions: []kernel.Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         []kernel.Pick{{Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	saveProvider(t, provider.Provider{ID: "relay", Chat: "https://relay.example.com/v1", Key: "sk-test"})
	_, post := theNodes(t)
	// with the kernel down there is no port to write: the row would send
	// every request of the provider's accounts nowhere
	if w := post("/api/nodes/provider", `{"provider":"relay","node":"JP Tokyo 01"}`); w.Code == http.StatusOK {
		t.Fatalf("a provider given a node with no kernel: %d %s", w.Code, w.Body)
	}
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`)); !st.Running {
		t.Fatalf("the kernel: %s", st.Error)
	}
	// the answer is the drawing, not the row alone: the page takes every
	// write's answer as its state
	st := nodesStateOf(t, post("/api/nodes/provider", `{"provider":"relay","node":"JP Tokyo 01"}`))
	if !st.Running || len(st.Nodes) != 2 {
		t.Fatalf("a provider's row answered %+v, not the drawing", st)
	}
	p, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.Proxy, "http://127.0.0.1:") {
		t.Fatalf("the provider's Proxy is %q", p.Proxy)
	}
	if len(p.AccountProxies) != 0 {
		t.Fatalf("the row was written as an account's: %v", p.AccountProxies)
	}
	// the address is the port the plan gives the node, so the row goes out
	// through the node the page names
	var port string
	for _, n := range st.Nodes {
		if n.Name == "JP Tokyo 01" {
			port = n.Address
		}
	}
	if port == "" || p.Proxy != port {
		t.Fatalf("the row is %q, the node's port %q", p.Proxy, port)
	}
	// back to the settings' proxy: the row is the provider's own again
	st = nodesStateOf(t, post("/api/nodes/provider", `{"provider":"relay","node":""}`))
	if !st.Running {
		t.Fatal("the kernel isn't running after the row went back")
	}
	p, err = provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	if p.Proxy != "" {
		t.Fatalf("the row is %q after going back", p.Proxy)
	}
	// a provider that isn't there is refused and named
	if w := post("/api/nodes/provider", `{"provider":"nosuch","node":"JP Tokyo 01"}`); w.Code == http.StatusOK {
		t.Fatalf("a row for a provider that isn't there: %d %s", w.Code, w.Body)
	} else if !strings.Contains(w.Body.String(), "nosuch") {
		t.Fatalf("the refusal doesn't name it: %s", w.Body)
	}
	// a node the plan doesn't carry is refused: its address would be a port
	// nothing listens on
	if w := post("/api/nodes/provider", `{"provider":"relay","node":"US LA 02"}`); w.Code == http.StatusOK {
		t.Fatalf("a row set to an unpicked node: %d %s", w.Code, w.Body)
	}
}

// a subscription that isn't http(s) is refused before it is saved.
func TestANodesSubscriptionMustBeHTTP(t *testing.T) {
	m := aNodesManager(t)
	_, post := theNodes(t)
	if w := post("/api/nodes/subscription", `{"op":"add","url":"file:///etc/passwd","fetch":false}`); w.Code == http.StatusOK {
		t.Fatalf("a file: address: %d %s", w.Code, w.Body)
	}
	w := post("/api/nodes/subscription", `{"op":"add","name":"mine","url":"https://sub.example.com/x","fetch":false}`)
	st := nodesStateOf(t, w)
	if len(st.Subscriptions) != 1 || st.Subscriptions[0].Name != "mine" || !st.Subscriptions[0].Enabled {
		t.Fatalf("the saved subscription: %+v", st.Subscriptions)
	}
	if len(m.State().Subscriptions) != 1 {
		t.Fatalf("state %+v", m.State())
	}
	// and each subscription is its own: adding a second keeps the first
	if w := post("/api/nodes/subscription", `{"op":"add","name":"theirs","url":"https://other.example.com/x","fetch":false}`); w.Code != http.StatusOK {
		t.Fatalf("a second subscription: %d %s", w.Code, w.Body)
	}
	st = nodesStateOf(t, post("/api/nodes/subscription", `{"op":"refresh","id":"nope"}`))
	if st.Subscriptions[0].Name != "mine" || st.Subscriptions[1].Name != "theirs" {
		t.Fatalf("the subscriptions: %+v", st.Subscriptions)
	}
}

// TestANodesSubscriptionIsEditedAndDeleted: the page's edit changes the
// name and the address under the same id, and delete takes it out.
func TestANodesSubscriptionIsEditedAndDeleted(t *testing.T) {
	aNodesManager(t)
	_, post := theNodes(t)
	st := nodesStateOf(t, post("/api/nodes/subscription", `{"op":"add","name":"mine","url":"https://sub.example.com/x","fetch":false}`))
	id := st.Subscriptions[0].ID
	if id == "" {
		t.Fatal("a subscription added with no id")
	}
	st = nodesStateOf(t, post("/api/nodes/subscription", `{"id":"`+id+`","name":"renamed","url":"https://sub2.example.com/x","fetch":false}`))
	if len(st.Subscriptions) != 1 || st.Subscriptions[0].ID != id || st.Subscriptions[0].Name != "renamed" || st.Subscriptions[0].URL != "https://sub2.example.com/x" {
		t.Fatalf("the edited subscription: %+v", st.Subscriptions)
	}
	st = nodesStateOf(t, post("/api/nodes/subscription", `{"op":"delete","id":"`+id+`"}`))
	if len(st.Subscriptions) != 0 {
		t.Fatalf("the deleted subscription is still there: %+v", st.Subscriptions)
	}
}

// TestANodesImportsALocalFile: a subscription added from a file of the
// user's own, with no address — listed from what it held, never fetched, and
// edited as a local one.
func TestANodesImportsALocalFile(t *testing.T) {
	aNodesManager(t)
	_, post := theNodes(t)
	const doc = "proxies:\n  - name: JP Tokyo 01\n    type: ss\n    server: jp.example.com\n    port: 443\n    cipher: aes-128-gcm\n    password: pw\n"
	body, err := json.Marshal(map[string]string{"op": "import", "name": "mine", "file": "sub.yaml", "content": doc})
	if err != nil {
		t.Fatal(err)
	}
	st := nodesStateOf(t, post("/api/nodes/subscription", string(body)))
	if len(st.Subscriptions) != 1 {
		t.Fatalf("the imported subscription: %+v", st.Subscriptions)
	}
	src := st.Subscriptions[0]
	if src.ID == "" || src.URL != "" || src.File != "sub.yaml" || src.Name != "mine" || !src.Enabled || src.Nodes != 1 {
		t.Fatalf("the imported subscription: %+v", src)
	}
	// a local file is never fetched, and the page is told why rather than
	// shown a vendor's refusal
	st = nodesStateOf(t, post("/api/nodes/subscription", `{"op":"refresh","id":"`+src.ID+`"}`))
	if !strings.Contains(st.Error, "imported again") {
		t.Fatalf("a fetch of a local subscription: %q", st.Error)
	}
	// editing it changes its name and words, not that it is a file
	st = nodesStateOf(t, post("/api/nodes/subscription", `{"op":"save","id":"`+src.ID+`","name":"renamed","exclude":["JP"]}`))
	src = st.Subscriptions[0]
	if src.Name != "renamed" || src.URL != "" || src.File != "sub.yaml" || src.Excluded != 1 {
		t.Fatalf("the edited local subscription: %+v", src)
	}
	// a file that isn't a subscription is refused, naming the file
	bad, err := json.Marshal(map[string]string{"op": "import", "file": "not-a-sub.yaml", "content": "just a page of text"})
	if err != nil {
		t.Fatal(err)
	}
	w := post("/api/nodes/subscription", string(bad))
	if w.Code == http.StatusOK {
		t.Fatalf("a file that isn't a subscription: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "not-a-sub.yaml") {
		t.Fatalf("the refusal doesn't say the file: %s", w.Body)
	}
}

// TestANodesStartNeedsNoSubscription is what a fresh setup does: the
// kernel starts before anything is set up, and the page says what it still
// needs rather than refusing the button.
func TestANodesStartNeedsNoSubscription(t *testing.T) {
	// a stand-in kernel: this is about the API's answer, not a 61 MB
	// download and a real process
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{}); err != nil {
		t.Fatal(err)
	}
	_, post := theNodes(t)
	st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`))
	if st.Error != "" {
		t.Fatalf("a start with nothing set up says: %q", st.Error)
	}
	if st.Note != "no-subscription" {
		t.Fatalf("the page isn't told that no subscription is set up: %q", st.Note)
	}
	if !st.Running {
		t.Fatal("the kernel isn't running after a start")
	}
}

// aClashList is a subscription as a vendor serves one, for the tests that
// need nodes in the page.
const aClashList = `proxies:
  - name: "JP Tokyo 01"
    type: ss
    server: jp1.example.com
    port: 443
    cipher: aes-128-gcm
    password: pw1
  - name: "US LA 02"
    type: trojan
    server: la.example.com
    port: 443
    password: pw2
`

// aNodesVendor serves a Clash list, and keeps it as the subscription's copy.
func aNodesVendor(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestANodesTestMeasuresThePickedOnes is the page's Test button: the
// nodes it sends are measured, each answer lands in the drawing, and the
// run's progress is what the page polls for.
func TestANodesTestMeasuresThePickedOnes(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	t.Cleanup(kernel.StubProbeForTest(37))
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("")) })
	if _, err := kernel.Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{
		Subscriptions: []kernel.Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         []kernel.Pick{{Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	mux, post := theNodes(t)
	get := func() nodesState {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/nodes", nil))
		return nodesStateOf(t, w)
	}
	st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`))
	if !st.Running || len(st.Nodes) != 2 {
		t.Fatalf("the drawing after a start: %+v", st)
	}
	// the node that carries an account was measured by the start itself
	waitTest(t, func() bool {
		nodes := get().Nodes
		return len(nodes) > 0 && nodes[0].Test != nil
	})
	// and testing both nodes is the page's button: the answers land one by
	// one, and the run ends when the last does
	post("/api/nodes/test", `{"picks":[{"node":"JP Tokyo 01"},{"node":"US LA 02"}]}`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		st = get()
		measured := 0
		for _, n := range st.Nodes {
			if n.Test != nil {
				measured++
			}
		}
		if st.Testing == nil && measured == len(st.Nodes) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the test never ended: %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, n := range st.Nodes {
		if n.Test == nil || n.Test.Ms != 37 || n.Test.Err != "" {
			t.Fatalf("%s was not measured: %+v", n.Name, n.Test)
		}
	}
}

// TestANodesTestNeedsARunningKernel: there is nothing to measure through
// with the kernel down, and the page says so rather than starting one.
func TestANodesTestNeedsARunningKernel(t *testing.T) {
	aNodesManager(t)
	_, post := theNodes(t)
	if w := post("/api/nodes/test", `{"picks":[{"node":"JP Tokyo 01"}]}`); w.Code == http.StatusOK {
		t.Fatalf("a test with no kernel: %d %s", w.Code, w.Body)
	}
}

// waitTest waits for a condition the page would poll for, and fails after
// a few seconds rather than hanging.
func waitTest(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("the page never said what it should")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestANodesKernelRestarts is the page's restart: the plan is made again,
// and the kernel is running after it.
func TestANodesKernelRestarts(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{}); err != nil {
		t.Fatal(err)
	}
	_, post := theNodes(t)
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`)); !st.Running {
		t.Fatalf("a start: %s", st.Error)
	}
	st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"restart"}`))
	if !st.Running || st.Error != "" {
		t.Fatalf("a restart: %+v", st)
	}
	// stopping still works, and restarting a stopped one starts it
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"stop"}`)); st.Running {
		t.Fatal("a stop left it running")
	}
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"restart"}`)); !st.Running {
		t.Fatalf("a restart with no kernel: %s", st.Error)
	}
}

// TestANodesExcludedWordsAreSaved: a subscription's words are kept as the
// page sends them, and its nodes outside them are not carried.
func TestANodesExcludedWordsAreSaved(t *testing.T) {
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("abc12345")) })
	m := aNodesManager(t)
	_, post := theNodes(t)
	st := nodesStateOf(t, post("/api/nodes/subscription", `{"op":"add","id":"abc12345","name":"theirs","url":"`+srv.URL+`","fetch":true,"exclude":["Tokyo"]}`))
	if len(st.Subscriptions) != 1 {
		t.Fatalf("the subscription: %+v", st.Subscriptions)
	}
	if got := m.State().Subscriptions[0].Exclude; len(got) != 1 || got[0] != "Tokyo" {
		t.Fatalf("the words kept are %v", got)
	}
	// one of its two nodes is kept out, and the count says so
	if st.Nodes[0].Name == "US LA 02" {
		t.Fatalf("the nodes: %+v", st.Nodes)
	}
	if !st.Nodes[0].Filtered || st.Nodes[1].Filtered {
		t.Fatalf("filtered rows: %+v", st.Nodes)
	}
	if st.Subscriptions[0].Excluded != 1 {
		t.Fatalf("excluded %d", st.Subscriptions[0].Excluded)
	}
}

// TestANodesOffAndOn: a node turned off is marked off, stays in the list to
// be turned back on, and one with a port is refused.
func TestANodesOffAndOn(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("")) })
	if _, err := kernel.Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{
		Subscriptions: []kernel.Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         []kernel.Pick{{Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	_, post := theNodes(t)
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`)); !st.Running {
		t.Fatalf("the kernel: %s", st.Error)
	}
	// a node with a port can't be turned off
	if w := post("/api/nodes/off", `{"picks":[{"node":"JP Tokyo 01"}],"off":true}`); w.Code == http.StatusOK {
		t.Fatalf("a node with a port was turned off: %s", w.Body)
	}
	// the other one can, and is marked off in the drawing
	st := nodesStateOf(t, post("/api/nodes/off", `{"picks":[{"node":"US LA 02"}],"off":true}`))
	var off bool
	for _, n := range st.Nodes {
		if n.Name == "US LA 02" {
			off = n.Off
		}
	}
	if !off || !st.Running {
		t.Fatalf("the drawing after off: %+v", st.Nodes)
	}
	if got := m.State().Off; len(got) != 1 || got[0].Node != "US LA 02" {
		t.Fatalf("off kept %v", got)
	}
	// back on
	st = nodesStateOf(t, post("/api/nodes/off", `{"picks":[{"node":"US LA 02"}],"off":false}`))
	for _, n := range st.Nodes {
		if n.Name == "US LA 02" && n.Off {
			t.Fatal("the node is still off")
		}
	}
}

// TestANodesBatchBind: the accounts the page ticked take one node in one
// write, and one that can't be written stops the rest.
func TestANodesBatchBind(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("")) })
	if _, err := kernel.Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{
		Subscriptions: []kernel.Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         []kernel.Pick{{Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	saveProvider(t, provider.Provider{ID: "relay", Chat: "https://relay.example.com/v1", Key: "sk-test"})
	saveProvider(t, provider.Provider{ID: "other", Chat: "https://other.example.com/v1", Key: "sk-other"})
	_, post := theNodes(t)
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`)); !st.Running {
		t.Fatalf("the kernel: %s", st.Error)
	}
	one, two := provider.KeyID("sk-test"), provider.KeyID("sk-other")
	body := `{"targets":[{"provider":"relay","key":"` + one + `"},{"provider":"other","key":"` + two + `"}],"node":"JP Tokyo 01"}`
	st := nodesStateOf(t, post("/api/nodes/bind", body))
	if len(st.Nodes) != 2 {
		t.Fatalf("the drawing after a batch bind: %+v", st)
	}
	for id, key := range map[string]string{"relay": one, "other": two} {
		p, err := provider.Find(id)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.AccountProxies[key]; !strings.HasPrefix(got, "http://127.0.0.1:") {
			t.Fatalf("%s's key is %q", id, got)
		}
	}
	// a target that isn't there writes nothing and says which provider
	if w := post("/api/nodes/bind", `{"targets":[{"provider":"nosuch","key":"k"}],"node":"JP Tokyo 01"}`); w.Code == http.StatusOK {
		t.Fatalf("a batch over a provider that isn't there: %d %s", w.Code, w.Body)
	} else if !strings.Contains(w.Body.String(), "nosuch") {
		t.Fatalf("the refusal doesn't name it: %s", w.Body)
	}
}

// TestANodesBindTakesHundredsOfAccounts: the page's batch is one write for
// every account it ticked, and a subscription's hundred accounts are an
// ordinary list. The body is bounded at a megabyte: at 8 KiB the page took
// about ninety and refused the rest with "http: request body too large"
// (2026-11-18).
func TestANodesBindTakesHundredsOfAccounts(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("")) })
	if _, err := kernel.Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{
		Subscriptions: []kernel.Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         []kernel.Pick{{Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	_, post := theNodes(t)
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`)); !st.Running {
		t.Fatalf("the kernel: %s", st.Error)
	}
	// every account of a long list, as the page sends them: the providers are
	// not there, so the write stops on the first and says which — what matters
	// is that the body was read whole
	var body strings.Builder
	body.WriteString(`{"targets":[`)
	for i := 1; i <= 1500; i++ {
		if i > 1 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"provider":"nosuch-%d","user":"user-%d@example.com"}`, i, i)
	}
	body.WriteString(`],"node":"JP Tokyo 01"}`)
	if n := body.Len(); n <= 8<<10 {
		t.Fatalf("the body is %d bytes, inside the cap that was too small", n)
	}
	w := post("/api/nodes/bind", body.String())
	if strings.Contains(w.Body.String(), "request body too large") {
		t.Fatalf("a batch of 1500 accounts was refused for its size: %s", w.Body)
	}
	if !strings.Contains(w.Body.String(), "nosuch-1") {
		t.Fatalf("the refusal doesn't name the first target: %s", w.Body)
	}
}

// saveProvider writes a provider the tests' own, and takes it out again.
func saveProvider(t *testing.T, p provider.Provider) {
	t.Helper()
	before, err := os.ReadFile(provider.Path())
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if before == nil {
			os.Remove(provider.Path())
			return
		}
		os.WriteFile(provider.Path(), before, 0o600)
	})
}

// TestANodesStandinMovesAPort is the page's way of moving a port by hand:
// onto another node, and back.
func TestANodesStandinMovesAPort(t *testing.T) {
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(stub))
	srv := aNodesVendor(t, aClashList)
	t.Cleanup(func() { os.Remove(kernel.KeptPath("")) })
	if _, err := kernel.Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := aNodesManager(t)
	if _, err := m.SetState(kernel.State{
		Subscriptions: []kernel.Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         []kernel.Pick{{Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	_, post := theNodes(t)
	if st := nodesStateOf(t, post("/api/nodes/kernel", `{"action":"start"}`)); !st.Running {
		t.Fatalf("the kernel: %s", st.Error)
	}
	st := nodesStateOf(t, post("/api/nodes/standin", `{"pick":{"node":"JP Tokyo 01"},"by":{"node":"US LA 02"}}`))
	var owner, server kernel.NodeInfo
	for _, n := range st.Nodes {
		switch n.Name {
		case "JP Tokyo 01":
			owner = n
		case "US LA 02":
			server = n
		}
	}
	if owner.ServedBy != "US LA 02" || server.Serves != "JP Tokyo 01" {
		t.Fatalf("the drawing: %+v %+v", owner, server)
	}
	if !st.Running {
		t.Fatal("the kernel isn't running after the move")
	}
	// and back
	st = nodesStateOf(t, post("/api/nodes/standin", `{"pick":{"node":"JP Tokyo 01"},"by":null}`))
	for _, n := range st.Nodes {
		if n.Name == "JP Tokyo 01" && n.ServedBy != "" {
			t.Fatalf("still served by %q", n.ServedBy)
		}
	}
}

// A read that comes while a start is under way is answered at once with
// what the API drew last, marked as starting: the manager holds its lock
// from the plan to the last port answering (up to 20s), and a read that
// waited on it left the page with nothing for that long. The page keeps
// reading while it is starting, so the new plan shows without a reload.
func TestANodesReadWhileStartingAnswersAtOnce(t *testing.T) {
	m := aNodesManager(t)
	mux, _ := theNodes(t)
	get := func() nodesState {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/nodes", nil))
		return nodesStateOf(t, w)
	}
	first := get()
	if first.Starting {
		t.Fatalf("nothing is starting: %+v", first)
	}
	restore := kernel.StartingForTest(m, true)
	defer restore()
	got := get()
	if !got.Starting {
		t.Fatalf("a read while starting isn't marked: %+v", got)
	}
	if got.Version != first.Version || len(got.Subscriptions) != len(first.Subscriptions) {
		t.Fatalf("the read while starting isn't the last drawing: %+v", got)
	}
}
