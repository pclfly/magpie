package kernel

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A sign-in through one of the kernel's ports is kept by the node's name:
// the address the plan gives it is what the page offers, and the pick it
// stands for is what the account is bound to.
func TestANodeIsFoundByItsPort(t *testing.T) {
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	merged := Merge([]SourceDoc{{ID: "one", Label: "one", Sub: s}})
	plan, err := merged.Plan([]Pick{{Sub: "one", Node: "JP Tokyo 01"}}, nil)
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
	testConfigFn = func(context.Context, string, *Plan) error { return nil }
	t.Cleanup(func() { testConfigFn = wasTest })
	aWriter(t)

	m := New()
	remove := Serve(m)
	t.Cleanup(func() {
		m.Stop()
		remove()
	})
	if _, err := m.SetState(State{Subscriptions: []Source{{ID: "one", URL: "https://v/", Enabled: true}}, Picks: []Pick{{Sub: "one", Node: "JP Tokyo 01"}}}); err != nil {
		t.Fatal(err)
	}
	// the copy Start plans from, as a fetch leaves one
	path := KeptPath("one")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(clashYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })
	running, err := m.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	addr := running.Bindings[0].ProxyAddress()
	pick, ok := NodeForAddress(addr)
	if !ok || pick.Sub != "one" || pick.Node != "JP Tokyo 01" {
		t.Fatalf("addr %q gave %+v %v", addr, pick, ok)
	}
	// the address of a node the kernel isn't listening on is no node
	if _, ok := NodeForAddress("http://127.0.0.1:9"); ok {
		t.Fatal("a port nothing listens on was taken for a node")
	}
}
