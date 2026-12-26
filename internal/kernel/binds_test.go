package kernel

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// aWriter records what the kernel asks to be written to providers.json.
type testBindingStore struct {
	written map[string]string
	exists  func(string) bool
	account func(provider, user, key string) bool
	proxies []AccountProxy
}

func (s *testBindingStore) WriteAccountProxy(b Bind, addr string) error {
	s.written[b.Provider+"/"+b.User+b.Key] = addr
	return nil
}
func (s *testBindingStore) WriteProviderProxy(id, addr string) error {
	s.written[id] = addr
	return nil
}
func (s *testBindingStore) ProviderExists(id string) bool {
	return s.exists == nil || s.exists(id)
}
func (s *testBindingStore) AccountExists(provider, user, key string) bool {
	return s.account == nil || s.account(provider, user, key)
}
func (s *testBindingStore) AccountProxies() []AccountProxy { return s.proxies }

func aWriter(t *testing.T) *testBindingStore {
	t.Helper()
	return &testBindingStore{written: map[string]string{}}
}

// aPlanFor is the plan of one subscription's list, as a start makes it:
// its id is half of the port each of its nodes is given.
func aPlanFor(t *testing.T, id string, picks []Pick) *Plan {
	t.Helper()
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	merged := Merge([]SourceDoc{{ID: id, Label: id, Sub: s}})
	p, err := merged.Plan(picks, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The address is the plan's, never a copy of what was written before: a
// providers.json left with another port (a magpie whose port range moved,
// a bind made by hand) is set right at the next start, and the account
// follows its node rather than whatever took the old port.
func TestABindTakesThePlansAddress(t *testing.T) {
	ownState(t)
	written := aWriter(t)
	m := New(WithBindings(written))
	bind := Bind{Provider: "codex", User: "a@example.com", Sub: "one", Node: "JP Tokyo 01"}
	if _, err := m.SetBind(bind); err != nil {
		t.Fatal(err)
	}
	plan := aPlanFor(t, "one", []Pick{{Sub: "one", Node: "JP Tokyo 01"}})
	// what a stale file held, and what the plan gives the node
	written.written["codex/a@example.com"] = "http://127.0.0.1:20001"
	want := plan.Bindings[0].ProxyAddress()
	if want == "http://127.0.0.1:20001" {
		t.Fatal("the fixture's port is the stale one")
	}
	if _, err := m.ApplyBinds(plan); err != nil {
		t.Fatal(err)
	}
	if got := written.written["codex/a@example.com"]; got != want {
		t.Fatalf("address %q, want the plan's %q", got, want)
	}
}

// A node the plan can't carry is reported, and its account's address is
// left as it was: a request through it fails, which is better than going
// out through whatever node took the port.
func TestAStaleBindIsReportedAndLeftAlone(t *testing.T) {
	ownState(t)
	written := aWriter(t)
	m := New(WithBindings(written))
	bind := Bind{Provider: "codex", User: "a@example.com", Sub: "one", Node: "JP Tokyo 01"}
	if _, err := m.SetBind(bind); err != nil {
		t.Fatal(err)
	}
	plan := aPlanFor(t, "one", []Pick{{Sub: "one", Node: "JP Tokyo 01"}})
	if _, err := m.ApplyBinds(plan); err != nil {
		t.Fatal(err)
	}
	before := written.written["codex/a@example.com"]
	// the vendor dropped it: the plan carries the other node only
	other := aPlanFor(t, "one", []Pick{{Sub: "one", Node: "US LA 02"}})
	stale, err := m.ApplyBinds(other)
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 1 || stale[0].Node != "JP Tokyo 01" {
		t.Fatalf("stale %+v", stale)
	}
	if after := written.written["codex/a@example.com"]; after != before {
		t.Fatalf("a stale bind was rewritten: %q then %q", before, after)
	}
}

// A bind is one per account: binding it again replaces the node it was on,
// and unbinding leaves it following its provider's proxy again.
func TestABindIsOnePerAccount(t *testing.T) {
	ownState(t)
	written := aWriter(t)
	m := New(WithBindings(written))
	if _, err := m.SetBind(Bind{Provider: "codex", User: "a@example.com", Sub: "one", Node: "JP Tokyo 01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetBind(Bind{Provider: "codex", User: "A@Example.com", Sub: "one", Node: "US LA 02"}); err != nil {
		t.Fatal(err)
	}
	binds := m.Binds()
	if len(binds) != 1 || binds[0].Node != "US LA 02" {
		t.Fatalf("binds %+v", binds)
	}
	if _, err := m.ClearBind("codex", "a@example.com", ""); err != nil {
		t.Fatal(err)
	}
	if binds := m.Binds(); len(binds) != 0 {
		t.Fatalf("after the clear: %+v", binds)
	}
}

// The state keeps the binds, so a restart of magpie doesn't lose them.
func TestBindsAreKeptAcrossARestart(t *testing.T) {
	ownState(t)
	written := aWriter(t)
	m := New(WithBindings(written))
	if _, err := m.SetBind(Bind{Provider: "codex", Key: "sk-1", Sub: "one", Node: "JP Tokyo 01"}); err != nil {
		t.Fatal(err)
	}
	// a manager made afresh reads kernel.json, as one after a restart does
	again := New()
	binds := again.Binds()
	if len(binds) != 1 || binds[0].Key != "sk-1" || binds[0].Node != "JP Tokyo 01" {
		t.Fatalf("binds after a restart: %+v", binds)
	}
}

// ApplyBinds without a writer is said, not silently done: a test of this
// package alone has no providers' file.
func TestApplyBindsWithoutAWriterSaysSo(t *testing.T) {
	ownState(t)
	m := New()
	if _, err := m.SetBind(Bind{Provider: "codex", User: "a@example.com", Sub: "one", Node: "JP Tokyo 01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ApplyBinds(aPlanFor(t, "one", []Pick{{Sub: "one", Node: "JP Tokyo 01"}})); err == nil {
		t.Fatal("no writer, no error")
	}
}

// A start applies the binds: an account keeps the address its node has in
// the plan it runs on.
func TestStartAppliesTheBinds(t *testing.T) {
	withFakeTree(t, []int{portOf(keyOf("one", "JP Tokyo 01"))})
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
	ownState(t)
	written := aWriter(t)

	srv := aVendor(t, clashYAML, 0, "")
	defer srv.Close()
	t.Cleanup(func() {
		os.Remove(SubscriptionPath())
		os.Remove(filepath.Join(filepath.Dir(SubscriptionPath()), "one.yaml"))
	})
	m := New(WithBindings(written))
	if _, err := m.SetState(State{
		Subscriptions: []Source{{ID: "one", URL: srv.URL, Enabled: true}},
		Picks:         []Pick{{Sub: "one", Node: "JP Tokyo 01"}},
	}); err != nil {
		t.Fatal(err)
	}
	// a fetch keeps the copy Start plans from
	if _, err := m.Refresh(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetBind(Bind{Provider: "codex", User: "a@example.com", Sub: "one", Node: "JP Tokyo 01"}); err != nil {
		t.Fatal(err)
	}
	plan, err := m.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	addr := written.written["codex/a@example.com"]
	if addr == "" || !strings.HasSuffix(addr, ":"+itoa(plan.Bindings[0].Port)) {
		t.Fatalf("address %q, plan's %q", addr, plan.Bindings[0].ProxyAddress())
	}
	m.Stop()
}
