package kernel

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/proc"
)

// A kernel left behind by a magpie that is gone keeps the ports the next
// start binds, and answers for it: the start is taken for one running
// while the kernel it started never got to listen. These tests hold what
// such a leftover holds — a port, and a process nobody owns.

// kernelLine is a kernel of magpie's own as ps prints it, in the cache
// folder this test runs in.
func kernelLine(version string) string {
	dir := filepath.Join(appdir.Cache(), "kernel", version, "run")
	return fmt.Sprintf("%s -f %s -d %s",
		filepath.Join(appdir.Cache(), "kernel", version, "mihomo"),
		filepath.Join(dir, "config.yaml"), dir)
}

func TestLeftoverKernelsAreTheOnesNoLiveMagpieOwns(t *testing.T) {
	line := kernelLine("v1.19.34")
	ps := []proc.Kin{
		// a magpie that is gone: its parent is init
		{PID: 100, PPID: 1, Args: line},
		// this process's own, started and lost (magpie is PID 1 here, and
		// adopts what it is left)
		{PID: 101, PPID: 200, Args: line},
		// another magpie's, which is still running it
		{PID: 102, PPID: 300, Args: line},
		{PID: 300, PPID: 1, Args: filepath.Join(appdir.Cache(), "..", "bin", "magpie") + " serve"},
		// a mihomo of the user's own, somewhere else
		{PID: 400, PPID: 1, Args: "/usr/bin/mihomo -f /etc/mihomo/config.yaml -d /etc/mihomo"},
		// a process that only names the folder
		{PID: 500, PPID: 1, Args: "grep -r " + filepath.Join(appdir.Cache(), "kernel")},
	}
	got := leftoverPids(ps, 200)
	if len(got) != 2 || got[0] != 100 || got[1] != 101 {
		t.Fatalf("leftovers %v: a magpie that is gone and this process's own lost kernel, and nothing else", got)
	}
}

// A start over a port another process holds is refused: what answers the
// port is not the kernel started here, and a kernel that can't listen on
// it is not one running.
func TestAStartRefusesAPortAnotherProcessHolds(t *testing.T) {
	p := planWithPorts(t)
	port := p.Ports()[0]
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoa(port)))
	if err != nil {
		t.Skipf("port %d is taken on this machine: %v", port, err)
	}
	t.Cleanup(func() { l.Close() })
	go answer(l)
	tree := newFakeTree()
	was := startTree
	startTree = func(*exec.Cmd) (Tree, error) { return tree, nil }
	t.Cleanup(func() { startTree = was })
	binary := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(binary, []byte("not a program"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = Start(context.Background(), binary, p, time.Second)
	if err == nil {
		t.Fatal("a start over a port another process holds was taken for one running")
	}
	if !strings.Contains(err.Error(), itoa(port)) {
		t.Fatalf("err %v doesn't name the port it couldn't bind", err)
	}
}

// A start on ports nothing holds runs, and the kernel it started is the
// one answering them.
func TestAStartOnFreePortsRuns(t *testing.T) {
	p := planWithPorts(t)
	was := startTree
	startTree = func(*exec.Cmd) (Tree, error) {
		// as a kernel does: it listens on the plan's ports once started
		for _, port := range p.Ports() {
			l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoa(port)))
			if err != nil {
				return nil, err
			}
			t.Cleanup(func() { l.Close() })
			go answer(l)
		}
		return newFakeTree(), nil
	}
	t.Cleanup(func() { startTree = was })
	binary := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(binary, []byte("not a program"), 0o755); err != nil {
		t.Fatal(err)
	}
	k, err := Start(context.Background(), binary, p, 3*time.Second)
	if err != nil {
		t.Fatalf("a start on free ports was refused: %v", err)
	}
	if !k.Running() {
		t.Fatal("started on free ports but not running")
	}
	k.Stop()
}

// answer takes and closes every connection on l, as a listener that
// answers does.
func answer(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		c.Close()
	}
}
