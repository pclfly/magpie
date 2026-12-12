package proc

import (
	"context"
	"os"
	"os/exec"
	"testing"
)

// A container with no ps in it (a magpie in a minimal image) has nothing
// to ask: what ends the processes a dead magpie left behind reads /proc.
func TestFamilyReadsProcWherePsIsNotThere(t *testing.T) {
	was := askRun
	askRun = func(*exec.Cmd) ([]byte, error) {
		return nil, &exec.Error{Name: "ps", Err: exec.ErrNotFound}
	}
	t.Cleanup(func() { askRun = was })

	ps, err := family(context.Background())
	if err != nil {
		t.Fatalf("no ps to ask, and /proc wasn't read: %v", err)
	}
	me, parent := os.Getpid(), os.Getppid()
	for _, p := range ps {
		if p.PID != me {
			continue
		}
		if p.PPID != parent {
			t.Fatalf("this process's parent is %d, want %d", p.PPID, parent)
		}
		if p.Args == "" {
			t.Fatal("this process was listed with no command line")
		}
		return
	}
	t.Fatalf("this process (pid %d) isn't in the listing of %d processes", me, len(ps))
}
