package kernel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/steady"
)

// Kernel is a running mihomo: its process tree, the plan it was started
// with, and the directory its configuration and data live in.
type Kernel struct {
	tree Tree
	plan *Plan
	dir  string
	// control is the base URL of the interface magpie wrote for itself at
	// this start, and secret what it answers with: a delay through a node
	// is asked there, and nothing else of it is used
	control string
	secret  string

	mu    sync.Mutex
	ready bool
	// done is whether the process has ended, and err why
	done bool
	err  error
	// ended is closed once the process has gone, however it went
	ended chan struct{}
}

// Tree is the process tree the kernel runs in, which the package that
// starts it hands in (proc.StartTree): the package is kept apart from
// proc so a test can start a stand-in binary.
type Tree interface {
	Wait() error
	Kill()
}

// Dir is the folder a kernel's configuration and data are written to: one
// per version, under cache, since mihomo writes a cache.db and geodata
// beside its file.
func Dir() string { return filepath.Join(appdir.Cache(), "kernel", Version, "run") }

// ConfigPath is the file the kernel is started with.
func ConfigPath() string { return filepath.Join(Dir(), "config.yaml") }

// Start writes the plan's configuration and starts a kernel on it, waiting
// until its listeners answer or wait has passed. A kernel already running
// is stopped first: one process serves one plan. A kernel no live magpie
// owns is ended first too, and the ports the plan binds are waited for to
// be free, so that what answers them is the kernel started here and not
// one left behind (clearPorts).
//
// The configuration it writes is the plan's plus a control interface on
// loopback, on a port free now and with a secret made for this start: it is
// how a node is tested without a listener of its own, and neither the
// address nor the secret leaves this process (WithControl).
//
// start is how this package starts a process (proc.StartTree, in magpie):
// it is a variable so a test can run a stand-in instead of mihomo.
func Start(ctx context.Context, binary string, plan *Plan, wait time.Duration) (*Kernel, error) {
	if plan == nil {
		return nil, errors.New("no plan to start the kernel with")
	}
	dir := Dir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	addr, secret, err := control()
	if err != nil {
		return nil, err
	}
	// the plan the kernel keeps is the one it was started for: the control
	// interface is in the file mihomo runs and in nothing magpie hands out
	started := plan.WithControl(addr, secret)
	if err := steady.WriteFile(ConfigPath(), started.Config, 0o600); err != nil {
		return nil, err
	}
	// the binary was checked when it was fetched; a file that can't run
	// yet (a download still finishing on another platform) says so itself
	if _, err := os.Stat(binary); err != nil {
		return nil, fmt.Errorf("the kernel's binary is missing: %w", err)
	}
	// a kernel left behind by a magpie that is gone holds the ports this
	// one binds and answers for it: end those, and wait for the ports, so
	// that what answers them is the kernel started here
	if err := clearPorts(ctx, plan.Ports()); err != nil {
		return nil, err
	}
	cmd := proc.Command(binary, "-f", ConfigPath(), "-d", dir)
	tree, err := startTree(cmd)
	if err != nil {
		return nil, err
	}
	k := &Kernel{tree: tree, plan: plan, dir: dir, control: "http://" + addr, secret: secret, ended: make(chan struct{})}
	go func() {
		err := tree.Wait()
		// recorded under the lock Start's ready path takes, so that a
		// process that ended as its ports answered is never taken for
		// one running
		k.mu.Lock()
		k.done = true
		if err == nil {
			err = errors.New("the kernel stopped on its own")
		}
		k.err = err
		k.mu.Unlock()
		close(k.ended)
	}()
	if err := k.waitReady(ctx, wait); err != nil {
		k.Stop()
		return nil, err
	}
	k.mu.Lock()
	if k.done {
		err := k.err
		k.mu.Unlock()
		k.Stop()
		return nil, err
	}
	k.ready = true
	k.mu.Unlock()
	return k, nil
}

// control is the interface magpie talks to a running kernel through: an
// address on loopback, and a secret made for this start. The port is looked
// for just past the range a node's listener is given, never inside it, and
// never on magpie's own gateway or page ports. It is not asked of the
// system as a free one: where the ephemeral range covers the nodes' (this
// machine's is 10000-64999), every ask lands inside it, and a kernel was
// refused for it after sixteen.
func control() (addr, secret string, err error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", err
	}
	for p := PortFirst + PortCount; p < PortFirst+PortCount+controlTries; p++ {
		if p == gatewayPort || p > gatewayPort && p <= gatewayPort+pageSpan {
			continue
		}
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			continue
		}
		l.Close()
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(p)), hex.EncodeToString(b[:]), nil
	}
	return "", "", fmt.Errorf("no loopback port was free for the kernel's control interface, from %d to %d", PortFirst+PortCount, PortFirst+PortCount+controlTries-1)
}

// controlTries is how many ports past the nodes' range are looked at, and
// the ports control keeps clear: magpie's gateway, and the window's (3426
// and up, the page's own among them).
const (
	controlTries = 256
	gatewayPort  = 3425
	pageSpan     = 32
)

// waitReady waits until every port the plan binds answers, or wait has
// passed, or the process ended first. A kernel whose plan binds nothing is
// ready as soon as it is up.
func (k *Kernel) waitReady(ctx context.Context, wait time.Duration) error {
	ports := k.plan.Ports()
	if len(ports) == 0 {
		return nil
	}
	deadline := time.Now().Add(wait)
	for {
		select {
		case <-k.ended:
			k.mu.Lock()
			err := k.err
			k.mu.Unlock()
			if err == nil {
				err = errors.New("the kernel stopped before its ports answered")
			}
			return err
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if portsAnswer(ports) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the kernel's ports didn't answer within %s", wait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		case <-k.ended:
		}
	}
}

// portsAnswer is allListening as Start waits on it: a variable so a
// stand-in kernel (StubForTest) answers at once, with no listener behind it.
var portsAnswer = allListening

// allListening says whether every port on loopback takes a connection.
func allListening(ports []int) bool {
	for _, p := range ports {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)), 200*time.Millisecond)
		if err != nil {
			return false
		}
		c.Close()
	}
	return true
}

// Stop ends the kernel and everything it started, and says whether it
// ended: a process still there after stopWait is left to the next start,
// which ends what no live magpie owns.
func (k *Kernel) Stop() bool {
	if k == nil || k.tree == nil {
		return true
	}
	k.tree.Kill()
	select {
	case <-k.ended:
		return true
	case <-time.After(stopWait):
		return false
	}
}

// stopWait is how long Stop waits for the process to end before it says
// it didn't.
const stopWait = 5 * time.Second

// Running says whether the kernel is up: started, ready, and not ended.
func (k *Kernel) Running() bool {
	if k == nil {
		return false
	}
	select {
	case <-k.ended:
		return false
	default:
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.ready
}

// Plan is the plan the kernel runs.
func (k *Kernel) Plan() *Plan {
	if k == nil {
		return nil
	}
	return k.plan
}

// startTree is how a kernel's process is started: proc.StartTree in
// magpie, a stand-in in a test. It is a variable so the test can run the
// test binary instead of mihomo, which needs no network and no binary.
var startTree = func(cmd *exec.Cmd) (Tree, error) { return proc.StartTree(cmd) }

// testConfigWait bounds a -t run asked for without a deadline of its own
// (a health round's Reload): one that hangs would stay for good, another
// each round.
const testConfigWait = 30 * time.Second

// TestConfig asks a kernel binary whether a configuration parses, without
// starting it: mihomo's -t. It answers nil for a configuration it takes,
// and the process's own words for one it doesn't.
func TestConfig(ctx context.Context, binary string, plan *Plan) error {
	if plan == nil {
		return errors.New("no plan to test")
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, testConfigWait)
		defer cancel()
	}
	dir := Dir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := ConfigPath()
	if err := steady.WriteFile(path, plan.Config, 0o600); err != nil {
		return err
	}
	cmd := proc.CommandContext(ctx, binary, "-f", path, "-d", dir, "-t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		said := strings.TrimSpace(string(out))
		if said == "" {
			said = err.Error()
		}
		return fmt.Errorf("the kernel refused its configuration: %s", said)
	}
	return nil
}
