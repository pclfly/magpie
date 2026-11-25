package kernel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// aStubKernel has Start use a stand-in process, and the binary a file
// that exists: the plan's ports are listened by the stand-in.
func aStubKernel(t *testing.T, plan *Plan) {
	t.Helper()
	withFakeTree(t, plan.Ports())
	wasTest := testConfigFn
	testConfigFn = func(context.Context, string, *Plan) error { return nil }
	t.Cleanup(func() { testConfigFn = wasTest })
	wasEnsure := ensureFn
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	ensureFn = func(context.Context) (string, error) { return stub, nil }
	t.Cleanup(func() { ensureFn = wasEnsure })
}

// aState is one subscription at url with nothing picked, as SetState takes
// it: the first subscription's, which is the one a magpie had before there
// was a list of them.
func aState(t *testing.T, m *Manager, url string, picks ...Pick) {
	t.Helper()
	s := State{Subscription: url, Nodes: nil}
	for _, p := range picks {
		if p.Sub == "" {
			s.Nodes = append(s.Nodes, p.Node)
		}
	}
	if _, err := m.SetState(s); err != nil {
		t.Fatal(err)
	}
}

func TestStartPlansThePickedNodes(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "")
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	// the ports the stand-in will listen on, which Start waits for
	plan, err := s.Plan(picksOf("JP Tokyo 01", "US LA 02"), nil)
	if err != nil {
		t.Fatal(err)
	}
	aStubKernel(t, plan)
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := New()
	aState(t, m, srv.URL, Pick{Node: "JP Tokyo 01"}, Pick{Node: "US LA 02"})
	got, err := m.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Bindings) != 2 {
		t.Fatalf("bindings %+v", got.Bindings)
	}
	for _, b := range got.Bindings {
		if !strings.HasPrefix(b.ProxyAddress(), "http://127.0.0.1:") {
			t.Errorf("address %q", b.ProxyAddress())
		}
	}
	running := m.Running()
	if running == nil || len(running.Bindings) != 2 {
		t.Fatalf("running %+v", running)
	}
	// the plan the manager hands out is the one it was started for: the
	// control interface is in the file mihomo runs and nowhere else
	if strings.Contains(string(running.Config), "external-controller") {
		t.Fatalf("the running plan carries the control interface: %s", running.Config)
	}
	m.Stop()
	if m.Running() != nil {
		t.Fatal("still running after Stop")
	}
}

// TestStartReadsTheKeptCopy is what a start does now that a fetch is a
// refresh's: the vendor isn't asked, and the kernel comes up from the list
// kept last — which is what leaves a vendor that is down out of a start.
func TestStartReadsTheKeptCopy(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "")
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	srv.Close() // the vendor is gone now
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	aStubKernel(t, plan)
	m := New()
	aState(t, m, "https://sub.example.com/clash", Pick{Node: "JP Tokyo 01"})
	got, err := m.Start(context.Background())
	if err != nil {
		t.Fatalf("a vendor that is down took the kernel down with it: %v", err)
	}
	if len(got.Bindings) != 1 || got.Bindings[0].Node != "JP Tokyo 01" {
		t.Fatalf("bindings %+v", got.Bindings)
	}
	m.Stop()
}

func TestStartWithNoNodesStillRuns(t *testing.T) {
	// the kernel is magpie's own process: a fresh install with no
	// subscription and no node starts it, and it carries nothing until one
	// is picked. Not starting it is what left a user who came to set up
	// with a button that did nothing.
	withFakeTree(t, nil)
	wasEnsure := ensureFn
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	ensureFn = func(context.Context) (string, error) { return stub, nil }
	t.Cleanup(func() { ensureFn = wasEnsure })
	wasTest := testConfigFn
	testConfigFn = func(context.Context, string, *Plan) error { return nil }
	t.Cleanup(func() { testConfigFn = wasTest })

	m := New()
	if _, err := m.SetState(State{}); err != nil {
		t.Fatal(err)
	}
	plan, err := m.Start(context.Background())
	if err != nil {
		t.Fatalf("a kernel with nothing to carry was refused: %v", err)
	}
	if plan == nil || len(plan.Bindings) != 0 {
		t.Fatalf("bindings %+v", plan)
	}
	if m.Running() == nil {
		t.Fatal("a kernel that started is not running")
	}
	// and its configuration is one mihomo takes: no proxy, no listener
	if !strings.Contains(string(plan.Config), "MATCH,DIRECT") {
		t.Fatalf("the configuration: %s", plan.Config)
	}
	m.Stop()
}

func TestAPickedNodeTheListLostStillStarts(t *testing.T) {
	// a subscription rewritten without a picked node leaves the kernel
	// running on the nodes it still has, rather than leaving it down
	srv := aVendor(t, clashYAML, 0, "")
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	aStubKernel(t, plan)
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := New()
	// "gone" is not in the list, "JP Tokyo 01" is
	aState(t, m, srv.URL, Pick{Node: "JP Tokyo 01"}, Pick{Node: "gone"})
	got, err := m.Start(context.Background())
	if err != nil {
		t.Fatalf("a stale pick left the kernel down: %v", err)
	}
	if got == nil || len(got.Bindings) != 1 || got.Bindings[0].Node != "JP Tokyo 01" {
		t.Fatalf("bindings %+v", got)
	}
	m.Stop()
}

func TestABrokenConfigNeverStartsTheKernel(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "")
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	withFakeTree(t, plan.Ports())
	wasEnsure := ensureFn
	stub := t.TempDir() + "/mihomo"
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	ensureFn = func(context.Context) (string, error) { return stub, nil }
	t.Cleanup(func() { ensureFn = wasEnsure })
	wasTest := testConfigFn
	testConfigFn = func(context.Context, string, *Plan) error {
		return &refusedError{}
	}
	t.Cleanup(func() { testConfigFn = wasTest })
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := New()
	aState(t, m, srv.URL, Pick{Node: "JP Tokyo 01"})
	if _, err := m.Start(context.Background()); err == nil {
		t.Fatal("a configuration the kernel refused was started")
	}
	if m.Running() != nil {
		t.Fatal("a kernel is running on a refused configuration")
	}
}

type refusedError struct{}

func (*refusedError) Error() string { return "the kernel refused its configuration" }

func TestRefreshDropsANodeTheListLost(t *testing.T) {
	first := aVendor(t, clashYAML, 0, "")
	defer first.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	// the vendor now lists one node only
	one := strings.Replace(clashYAML, `  - name: "US LA 02"
    type: vmess
    server: la.example.com
    port: 8443
    uuid: 11111111-2222-3333-4444-555555555555
    alterId: 0
    cipher: auto
    tls: true
`, "", 1)
	second := aVendor(t, one, 0, "")
	defer second.Close()
	// the plan the stub listens for: the node both lists have, so the
	// refresh keeps it and its port
	plan, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	aStubKernel(t, plan)
	m := New()
	// a fetch on a kernel that isn't running starts nothing: a new setup's
	// Save and fetch picks no node yet, and a picked node is not a
	// subscription's own failure
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: first.URL, Enabled: true}}, Picks: picksOf("JP Tokyo 01", "US LA 02")}); err != nil {
		t.Fatal(err)
	}
	if p, err := m.Refresh(context.Background(), ""); err != nil || p != nil {
		t.Fatalf("a fetch with no kernel: %+v %v", p, err)
	}
	if m.Running() != nil {
		t.Fatal("a fetch started a kernel nothing asked for")
	}
	// a kernel started on the one node both lists have, and a fetch that
	// restarts it on the new list
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: second.URL, Enabled: true}}, Picks: picksOf("JP Tokyo 01")}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: second.URL, Enabled: true, FetchedAt: time.Now()}}, Picks: picksOf("JP Tokyo 01", "US LA 02")}); err != nil {
		t.Fatal(err)
	}
	got, err := m.Refresh(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got.Bindings) != 1 || got.Bindings[0].Node != "JP Tokyo 01" {
		t.Fatalf("bindings %+v", got)
	}
	if picks := m.State().Picks; len(picks) != 1 || picks[0].Node != "JP Tokyo 01" {
		t.Fatalf("state keeps %v", picks)
	}
	m.Stop()
	time.Sleep(10 * time.Millisecond)
}

// TestARefreshThatFailsKeepsTheKeptList is the vendor's outage: the fetch
// fails, its error is answered, and the kernel is still started on the
// nodes the accounts are bound to.
func TestARefreshThatFailsKeepsTheKeptList(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "")
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	aStubKernel(t, plan)
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	m := New()
	url := srv.URL
	srv.Close()
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: url, Enabled: true, FetchedAt: time.Now()}}, Picks: picksOf("JP Tokyo 01")}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := m.Refresh(context.Background(), "")
	if err == nil {
		t.Fatal("a refused fetch answered no error")
	}
	if got == nil || len(got.Bindings) != 1 {
		t.Fatalf("the kernel was left without its node: %+v", got)
	}
	m.Stop()
}

func TestTurnOffRefusesWhileNodesHavePorts(t *testing.T) {
	m := New()
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "abc12345", URL: "https://sub.example.com/clash", Enabled: true}}, Picks: []Pick{{Sub: "abc12345", Node: "JP Tokyo 01"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetSourceEnabled("abc12345", false); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("turning off a subscription whose node has a port: %v", err)
	}
	// with the port given back it is the page's to turn off
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "abc12345", URL: "https://sub.example.com/clash", Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetSourceEnabled("abc12345", false); err != nil {
		t.Fatal(err)
	}
	if s := m.State(); len(s.Subscriptions) != 1 || s.Subscriptions[0].Enabled {
		t.Fatalf("state %+v", s)
	}
}

func TestDeleteRefusesWhileNodesHavePorts(t *testing.T) {
	m := New()
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "abc12345", URL: "https://sub.example.com/clash", Enabled: true}}, Picks: []Pick{{Sub: "abc12345", Node: "JP Tokyo 01"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeleteSource("abc12345"); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("deleting a subscription whose node has a port: %v", err)
	}
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "abc12345", URL: "https://sub.example.com/clash", Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeleteSource("abc12345"); err != nil {
		t.Fatal(err)
	}
	if s := m.State(); len(s.Subscriptions) != 0 {
		t.Fatalf("state %+v", s)
	}
}

// TestADisabledSubscriptionCarriesNoNode: off means its nodes are neither
// fetched nor listed, and the ones that are turned on still are.
func TestADisabledSubscriptionCarriesNoNode(t *testing.T) {
	mine := aVendor(t, clashYAML, 0, "")
	defer mine.Close()
	theirs := aVendor(t, strings.Replace(clashYAML, "JP Tokyo 01", "HK 03", -1), 0, "")
	defer theirs.Close()
	t.Cleanup(func() {
		os.RemoveAll(SubscriptionPath())
		os.RemoveAll(KeptPath("abc12345"))
	})
	if _, err := Fetch(context.Background(), "abc12345", theirs.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := New()
	if _, err := m.SetState(State{Subscriptions: []Source{
		{ID: "", URL: mine.URL, Enabled: true},
		{ID: "abc12345", URL: theirs.URL, Enabled: false},
	}}); err != nil {
		t.Fatal(err)
	}
	rows := m.Nodes()
	if len(rows) != 0 {
		t.Fatalf("a subscription with no kept copy listed %d nodes", len(rows))
	}
	if _, err := Fetch(context.Background(), "", mine.URL, nil); err != nil {
		t.Fatal(err)
	}
	rows = m.Nodes()
	if len(rows) != 2 {
		t.Fatalf("nodes %d, want the turned-on subscription's two", len(rows))
	}
	for _, r := range rows {
		if r.Sub != "" || r.Name == "HK 03" {
			t.Fatalf("a node of the turned-off subscription: %+v", r)
		}
	}
}

func TestTheVendorHeaderIsKept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "mine" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write([]byte(clashYAML))
	}))
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	if _, err := Fetch(context.Background(), "", srv.URL, map[string]string{"User-Agent": "mine"}); err != nil {
		t.Fatal(err)
	}
}

// TestADelayComesFromTheKernel is the probe: mihomo's own control
// interface, with the secret of this start, asked for one node.
func TestADelayComesFromTheKernel(t *testing.T) {
	var path, query, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, query, auth = r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization")
		w.Write([]byte(`{"delay":137}`))
	}))
	defer srv.Close()
	k := &Kernel{control: srv.URL, secret: "s3cret"}
	ms, err := k.delay(context.Background(), "JP Tokyo 01")
	if err != nil {
		t.Fatal(err)
	}
	if ms != 137 {
		t.Fatalf("delay %d", ms)
	}
	if path != "/proxies/JP%20Tokyo%2001/delay" {
		t.Fatalf("path %q", path)
	}
	q, err := url.ParseQuery(query)
	if err != nil || q.Get("url") != TestURL || q.Get("timeout") != "5000" {
		t.Fatalf("query %q", query)
	}
	if auth != "Bearer s3cret" {
		t.Fatalf("auth %q", auth)
	}
}

// TestADeadNodeIsTheKernelsOwnWords: mihomo answers a node that can't
// reach the test address with a message, which is what the page shows.
func TestADeadNodeIsTheKernelsOwnWords(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGatewayTimeout)
		w.Write([]byte(`{"message":"Timeout"}`))
	}))
	defer srv.Close()
	k := &Kernel{control: srv.URL, secret: "s3cret"}
	if _, err := k.delay(context.Background(), "dead"); err == nil || err.Error() != "Timeout" {
		t.Fatalf("err %v", err)
	}
}

// TestTestMeasuresEachPickOnce is the manager's run: every pick measured,
// a node the kernel doesn't carry said so rather than measured, and the run
// ends when the last one lands.
func TestTestMeasuresEachPickOnce(t *testing.T) {
	was := probeFn
	probeFn = func(context.Context, *Kernel, string) (int64, error) { return 42, nil }
	t.Cleanup(func() { probeFn = was })
	m := New()
	m.kernel = &Kernel{plan: &Plan{Proxies: map[Pick]string{
		{Node: "JP Tokyo 01"}:            "JP Tokyo 01",
		{Sub: "abc12345", Node: "HK 03"}: "HK 03 (theirs)",
	}}}
	m.Test([]Pick{{Node: "JP Tokyo 01"}, {Sub: "abc12345", Node: "HK 03"}, {Node: "not carried"}})
	deadline := time.Now().Add(5 * time.Second)
	for m.Testing() != nil {
		if time.Now().After(deadline) {
			t.Fatal("the test never ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
	tests := m.testsSnapshot()
	if len(tests) != 3 {
		t.Fatalf("tests %v", tests)
	}
	if got := tests[keyOf("", "JP Tokyo 01")]; got.Ms != 42 || got.Err != "" {
		t.Fatalf("JP Tokyo 01: %+v", got)
	}
	if got := tests[keyOf("abc12345", "HK 03")]; got.Ms != 42 {
		t.Fatalf("HK 03: %+v", got)
	}
	if got := tests[keyOf("", "not carried")]; got.Ms != 0 || !strings.Contains(got.Err, "carrying") {
		t.Fatalf("a node the kernel doesn't carry: %+v", got)
	}
}

// TestSavingTheFirstSubscriptionEditsIt: its id is "", which is why adding
// is said rather than inferred — an edit of it must not become a second
// subscription, and one added must not take its id and its ports.
func TestSavingTheFirstSubscriptionEditsIt(t *testing.T) {
	m := New()
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: "https://sub.example.com/x", Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveSource(Source{ID: "", Name: "renamed", URL: "https://sub.example.com/y"}, false); err != nil {
		t.Fatal(err)
	}
	s := m.State()
	if len(s.Subscriptions) != 1 || s.Subscriptions[0].Name != "renamed" || s.Subscriptions[0].URL != "https://sub.example.com/y" {
		t.Fatalf("the edit became %+v", s.Subscriptions)
	}
	if _, err := m.SaveSource(Source{Name: "another", URL: "https://other.example.com/x"}, true); err != nil {
		t.Fatal(err)
	}
	s = m.State()
	if len(s.Subscriptions) != 2 || s.Subscriptions[1].ID == "" || s.Subscriptions[1].ID == s.Subscriptions[0].ID {
		t.Fatalf("the add became %+v", s.Subscriptions)
	}
	// an address is what a subscription is: one with none is refused rather
	// than listed with nothing to fetch
	if _, err := m.SaveSource(Source{Name: "empty"}, true); err == nil {
		t.Fatal("a subscription with no address was saved")
	}
}

// TestALocalSubscriptionIsImported: a document from the user's own file is a
// subscription with no address — kept as it was imported, listed from that
// copy, never fetched, and imported again to change it.
func TestALocalSubscriptionIsImported(t *testing.T) {
	m := New()
	// a test starts from a state of its own, whatever the one before wrote
	if _, err := m.SetState(State{}); err != nil {
		t.Fatal(err)
	}
	src, err := m.ImportSource(Source{Name: "mine", File: "sub.yaml"}, []byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	if src.ID == "" || src.URL != "" || !src.Enabled || src.File != "sub.yaml" || src.FetchedAt.IsZero() {
		t.Fatalf("the imported subscription: %+v", src)
	}
	sub, err := Loaded(src.ID)
	if err != nil || len(sub.Nodes) != 2 {
		t.Fatalf("its kept copy: %v %+v", err, sub)
	}
	// it is never fetched: its update is another import
	if _, err := m.Refresh(context.Background(), src.ID); err == nil || !strings.Contains(err.Error(), "imported again") {
		t.Fatalf("a fetch of a local subscription: %v", err)
	}
	if m.Stale() {
		t.Fatal("a local subscription is due a fetch")
	}
	// a file is the user's, not a vendor's: a subscription read from an
	// address is not written over by one, and its own address can't be
	// dropped to make it local
	remote, err := m.SaveSource(Source{Name: "theirs", URL: "https://sub.example.com/x"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveSource(Source{ID: remote.ID, Name: "theirs"}, false); err == nil {
		t.Fatal("a subscription read from an address was made local")
	}
	if _, err := m.ImportSource(Source{ID: remote.ID}, []byte(clashYAML)); err == nil || !strings.Contains(err.Error(), "a local file") {
		t.Fatalf("a file written over a fetched subscription: %v", err)
	}
	// importing it again under its id renames it and changes its nodes
	again, err := m.ImportSource(Source{ID: src.ID, Name: "renamed", File: "sub2.yaml"}, []byte(strings.Replace(clashYAML, "JP Tokyo 01", "JP Tokyo 09", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != src.ID || again.URL != "" || again.Name != "renamed" || again.File != "sub2.yaml" {
		t.Fatalf("the import again: %+v", again)
	}
	if sub, err = Loaded(src.ID); err != nil || len(sub.Nodes) != 2 || sub.Nodes[0].Name != "JP Tokyo 09" {
		t.Fatalf("the copy imported again: %v %+v", err, sub)
	}
	// a file that isn't a subscription is refused, naming the file
	if _, err := m.ImportSource(Source{Name: "junk", File: "not-a-sub.yaml"}, []byte("just a page of text")); err == nil || !strings.Contains(err.Error(), "not-a-sub.yaml") {
		t.Fatalf("a file that isn't a subscription: %v", err)
	}
}

// TestWordsKeepNodesOut is a subscription's words: a node whose name
// contains one is carried by neither the kernel nor the list, and the rest
// still are.
func TestWordsKeepNodesOut(t *testing.T) {
	m := New()
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: "https://sub.example.com/x", Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	sub, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		words []string
		want  []string
	}{
		{nil, []string{"JP Tokyo 01", "US LA 02"}},
		{[]string{"tokyo"}, []string{"US LA 02"}},
		{[]string{"US", "jp"}, nil},
		{[]string{"nothing"}, []string{"JP Tokyo 01", "US LA 02"}},
	} {
		if got := sub.Excluding(c.words).Names(); strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("words %v: %v, want %v", c.words, got, c.want)
		}
	}
	// the words a page sends are split, trimmed, and no repeats
	if got := words([]string{" jp ", "JP", "", "us,la"}); strings.Join(got, "|") != "jp|us,la" {
		t.Fatalf("words %v", got)
	}
}

// TestAWordCannotTakeAPort: a word naming a node with a port is refused —
// the port is where an account goes out today.
func TestAWordCannotTakeAPort(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "")
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := New()
	if _, err := m.SetState(State{
		Subscriptions: []Source{{ID: "", URL: srv.URL, Enabled: true}},
		Picks:         picksOf("JP Tokyo 01"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveSource(Source{ID: "", URL: srv.URL, Exclude: []string{"Tokyo"}}, false); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("a word over a port: %v", err)
	}
	// the same words with nothing picked go through
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: srv.URL, Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveSource(Source{ID: "", URL: srv.URL, Exclude: []string{"Tokyo"}}, false); err != nil {
		t.Fatal(err)
	}
	if s := m.State(); len(s.Subscriptions[0].Exclude) != 1 {
		t.Fatalf("the words: %+v", s.Subscriptions[0])
	}
}

// TestANodeTurnedOffIsNotCarried: off means neither the kernel nor a test
// has it, it stays in the list to be turned back on, and one with a port is
// refused.
func TestANodeTurnedOffIsNotCarried(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "")
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	m := New()
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: srv.URL, Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetOff(picksOf("JP Tokyo 01"), true); err != nil {
		t.Fatal(err)
	}
	if s := m.State(); len(s.Off) != 1 || s.Off[0].Node != "JP Tokyo 01" {
		t.Fatalf("off %+v", s.Off)
	}
	// the kernel's document has the other node, and not this one
	merged := Merge(m.docs(m.State()))
	if _, ok := merged.NodeNamed("JP Tokyo 01"); ok {
		t.Fatal("a node turned off is carried by the kernel")
	}
	if _, ok := merged.NodeNamed("US LA 02"); !ok {
		t.Fatal("the other node went with it")
	}
	// it is still in the list, marked off, to be turned back on
	var off bool
	for _, n := range m.Nodes() {
		if n.Name == "JP Tokyo 01" {
			off = n.Off
		}
	}
	if !off {
		t.Fatalf("the node isn't listed as off: %+v", m.Nodes())
	}
	// a node with a port can't be turned off
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "", URL: srv.URL, Enabled: true}}, Picks: picksOf("JP Tokyo 01")}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetOff(picksOf("JP Tokyo 01"), true); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("a node with a port turned off: %v", err)
	}
	// and back on
	if _, err := m.SetOff(picksOf("US LA 02"), false); err != nil {
		t.Fatal(err)
	}
}
