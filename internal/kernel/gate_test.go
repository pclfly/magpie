package kernel

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A manager the gate took out — the plugin was disposed, or another
// manager was put in its place — starts no kernel: nothing would own the
// process it left, and nothing would stop it.
func TestAManagerTheGateTookOutStartsNoKernel(t *testing.T) {
	ownState(t)
	m := New()
	remove := Serve(m)
	t.Cleanup(func() { m.Stop(); remove() })
	started := false
	defer stubKernel(t, &started)()
	remove()
	if _, err := m.Start(context.Background()); err == nil {
		t.Fatal("a manager the gate took out started a kernel")
	}
	if started {
		t.Fatal("a process was started for a manager the gate took out")
	}
}

// The manager in place still starts one; the one it replaced doesn't.
func TestAManagerAnotherOneReplacedStartsNoKernel(t *testing.T) {
	ownState(t)
	first := New()
	removeFirst := Serve(first)
	t.Cleanup(func() { first.Stop(); removeFirst() })
	second := New()
	removeSecond := Serve(second)
	t.Cleanup(func() { second.Stop(); removeSecond() })
	started := false
	defer stubKernel(t, &started)()
	if _, err := first.Start(context.Background()); err == nil {
		t.Fatal("a manager another one replaced started a kernel")
	}
	if started {
		t.Fatal("a process was started for a manager another one replaced")
	}
	if _, err := second.Start(context.Background()); err != nil {
		t.Fatalf("the manager in place didn't start: %v", err)
	}
	if !started {
		t.Fatal("the manager in place started no process")
	}
}

// stubKernel makes a start succeed without a kernel binary, and says
// whether a process was started for it.
func stubKernel(t *testing.T, started *bool) (restore func()) {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(binary, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	wasStart, wasEnsure, wasTest := startTree, ensureFn, testConfigFn
	startTree = func(*exec.Cmd) (Tree, error) { *started = true; return newFakeTree(), nil }
	ensureFn = func(context.Context) (string, error) { return binary, nil }
	testConfigFn = func(context.Context, string, *Plan) error { return nil }
	return func() { startTree, ensureFn, testConfigFn = wasStart, wasEnsure, wasTest }
}
