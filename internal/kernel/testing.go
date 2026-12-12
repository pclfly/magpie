package kernel

import (
	"context"
	"os/exec"
	"sync"
)

// StubForTest makes a manager run without a real kernel: a process that
// stays up until it is killed, a binary that is there, a configuration
// check that takes anything, and a delay that is the same every time. A
// package outside this one that drives the API needs a kernel without a
// 61 MB download. It answers the function that puts the real ones back.
// Tests only: magpie never calls it.
func StubForTest(binary string) (restore func()) {
	wasStart, wasEnsure, wasTest, wasProbe, wasAnswer := startTree, ensureFn, testConfigFn, probeFn, portsAnswer
	wasClear := clearPorts
	startTree = func(*exec.Cmd) (Tree, error) { return &stubTree{kill: make(chan struct{})}, nil }
	ensureFn = func(context.Context) (string, error) { return binary, nil }
	testConfigFn = func(context.Context, string, *Plan) error { return nil }
	probeFn = func(context.Context, *Kernel, string) (int64, error) { return 0, errStubNoDelay{} }
	// a stand-in process listens on nothing: the ports it was given are
	// taken as answered, and nothing is ended on the machine running the
	// test to make room for them
	portsAnswer = func([]int) bool { return true }
	clearPorts = func(context.Context, []int) error { return nil }
	return func() {
		startTree, ensureFn, testConfigFn, probeFn, portsAnswer = wasStart, wasEnsure, wasTest, wasProbe, wasAnswer
		clearPorts = wasClear
	}
}

// StubProbeForTest makes every delay answer ms, for the API tests that
// check what the page is told rather than a node's speed. Tests only.
func StubProbeForTest(ms int64) (restore func()) {
	was := probeFn
	probeFn = func(context.Context, *Kernel, string) (int64, error) { return ms, nil }
	return func() { probeFn = was }
}

// errStubNoDelay is what a stub kernel answers for a delay: there is no
// node behind a stand-in process to measure.
type errStubNoDelay struct{}

func (errStubNoDelay) Error() string { return "a stand-in kernel measures no delay" }

// stubTree is a kernel process that does nothing: Wait returns when Kill
// ends it, as a process does.
type stubTree struct {
	once sync.Once
	kill chan struct{}
}

func (s *stubTree) Wait() error {
	<-s.kill
	return nil
}

func (s *stubTree) Kill() {
	s.once.Do(func() { close(s.kill) })
}

// StartingForTest makes m answer Starting as v, for a test of what a
// reader is answered while a start is under way (a real start holds the
// manager's lock for as long as its slowest port needs). Tests only:
// magpie never calls it.
func StartingForTest(m *Manager, v bool) (restore func()) {
	was := m.starting.Load()
	m.starting.Store(v)
	return func() { m.starting.Store(was) }
}
