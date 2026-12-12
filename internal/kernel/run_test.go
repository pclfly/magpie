package kernel

import (
	"context"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTree is a Tree a test hands Start instead of a process: ready says
// its ports answer, and kill ends it.
type fakeTree struct {
	mu    sync.Mutex
	killC chan struct{}
	ended chan struct{}
	err   error
}

func newFakeTree() *fakeTree {
	return &fakeTree{killC: make(chan struct{}), ended: make(chan struct{})}
}

func (f *fakeTree) Kill() {
	f.mu.Lock()
	select {
	case <-f.killC:
	default:
		close(f.killC)
	}
	f.mu.Unlock()
}

func (f *fakeTree) Wait() error {
	<-f.killC
	f.mu.Lock()
	select {
	case <-f.ended:
	default:
		close(f.ended)
	}
	f.mu.Unlock()
	return f.err
}

// withFakeTree has Start use a live stand-in each time, and listens on the
// plan's ports as a kernel would: what Start waits for. A kernel restarted
// on the same plan is a second process, so it gets a tree of its own (the
// first one's Kill closed its channels), and the ports it binds are the
// ones still listening.
func withFakeTree(t *testing.T, listenPorts []int) {
	t.Helper()
	was := startTree
	wasClear := clearPorts
	held := map[int]net.Listener{}
	startTree = func(cmd *exec.Cmd) (Tree, error) {
		for _, p := range listenPorts {
			if _, ok := held[p]; ok {
				continue
			}
			l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoa(p)))
			if err != nil {
				return nil, err
			}
			held[p] = l
			t.Cleanup(func() { l.Close() })
			go func(l net.Listener) {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					c.Close()
				}
			}(l)
		}
		return newFakeTree(), nil
	}
	// the stand-in holds its ports from the first start on, as a kernel
	// left running does: a start here neither ends a process on the
	// machine running the test nor waits for ports the stand-in holds
	clearPorts = func(context.Context, []int) error { return nil }
	t.Cleanup(func() { startTree = was; clearPorts = wasClear })
}

func itoa(p int) string {
	if p == 0 {
		return "0"
	}
	var b []byte
	for ; p > 0; p /= 10 {
		b = append([]byte{byte('0' + p%10)}, b...)
	}
	return string(b)
}

func planWithPorts(t *testing.T) *Plan {
	t.Helper()
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStartWaitsForItsPorts(t *testing.T) {
	p := planWithPorts(t)
	withFakeTree(t, p.Ports())
	binary := t.TempDir() + "/mihomo"
	if err := os.WriteFile(binary, []byte("not a program"), 0o755); err != nil {
		t.Fatal(err)
	}
	k, err := Start(context.Background(), binary, p, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !k.Running() {
		t.Fatal("started but not running")
	}
	if _, err := os.Stat(ConfigPath()); err != nil {
		t.Fatalf("the configuration wasn't written: %v", err)
	}
	k.Stop()
	if k.Running() {
		t.Fatal("still running after Stop")
	}
}

// a kernel whose process ends before its ports answer is an error with
// the process's own ending, not a wait run out.
func TestAKernelThatDiesBeforeItIsReadySaysWhy(t *testing.T) {
	p := planWithPorts(t)
	tree := newFakeTree()
	tree.err = os.ErrNotExist
	was := startTree
	startTree = func(cmd *exec.Cmd) (Tree, error) {
		go tree.Kill() // dies at once
		return tree, nil
	}
	t.Cleanup(func() { startTree = was })
	binary := t.TempDir() + "/mihomo"
	if err := os.WriteFile(binary, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Start(context.Background(), binary, p, 3*time.Second)
	if err == nil {
		t.Fatal("a kernel that died was taken for one ready")
	}
	// the process's own ending, not a wait run out: what the user sees
	// must be why it stopped
	if !strings.Contains(err.Error(), "file does not exist") {
		t.Fatalf("err %v", err)
	}
}

func TestStartRefusesAMissingBinary(t *testing.T) {
	p := planWithPorts(t)
	was := startTree
	startTree = func(*exec.Cmd) (Tree, error) { t.Fatal("started a missing binary"); return nil, nil }
	t.Cleanup(func() { startTree = was })
	if _, err := Start(context.Background(), t.TempDir()+"/absent", p, time.Second); err == nil {
		t.Fatal("started a binary that isn't there")
	}
}

func TestAPlanWithNoNodesIsReadyAtOnce(t *testing.T) {
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Plan(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	tree := newFakeTree()
	was := startTree
	startTree = func(*exec.Cmd) (Tree, error) { return tree, nil }
	t.Cleanup(func() { startTree = was })
	binary := t.TempDir() + "/mihomo"
	if err := os.WriteFile(binary, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	k, err := Start(context.Background(), binary, p, time.Second)
	if err != nil || !k.Running() {
		t.Fatalf("%v", err)
	}
	k.Stop()
}
