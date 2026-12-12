package proxynodes

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/kernel"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }

// A command that does its work and ends starts no kernel: it would leave
// one holding the ports behind it, beside the running magpie's, with
// nothing to stop it. The app, the gateway and the pages do start it.
func TestACommandThatEndsStartsNoKernel(t *testing.T) {
	if err := kernel.SaveState(kernel.State{AutoStart: true}); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(binary, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kernel.StubForTest(binary))
	was := plugin.ServesPages()
	t.Cleanup(func() {
		plugin.ServePages(was)
		if m := kernel.Current(); m != nil {
			m.Stop()
		}
	})

	// a magpie that serves starts the kernel the user asked for
	plugin.ServePages(true)
	apply(t)
	waitFor(t, func() bool {
		m := kernel.Current()
		return m != nil && m.Running() != nil
	}, "the kernel didn't start in a magpie that serves")

	// one that does its work and ends doesn't: nothing here may start for
	// as long as a start takes to get going
	plugin.ServePages(false)
	apply(t)
	for deadline := time.Now().Add(300 * time.Millisecond); time.Now().Before(deadline); {
		if m := kernel.Current(); m != nil && m.Running() != nil {
			t.Fatal("a command that does its work and ends started a kernel")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// apply is the plugin as pluginrt applies it.
func apply(t *testing.T) {
	t.Helper()
	for _, m := range pluginrt.Registered() {
		if m.ID != "proxynodes" {
			continue
		}
		if err := m.Apply(&pluginrt.Ctx{ID: m.ID}); err != nil {
			t.Fatalf("applying the plugin: %v", err)
		}
		return
	}
	t.Fatal("the proxynodes plugin isn't registered")
}

// waitFor waits for the state a start leaves, not for a step on its way.
func waitFor(t *testing.T, ok func() bool, why string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(why)
}
