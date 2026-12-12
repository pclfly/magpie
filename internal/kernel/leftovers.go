package kernel

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/proc"
)

// A kernel outlives the magpie that started it: it runs in a session of
// its own (proc.StartTree), so a magpie that ends without stopping it — a
// command that did its work, one that was killed — leaves it holding its
// listeners. Nothing takes them back: a port is a hash of the node's name,
// never a pool, so it stays taken for as long as the process holding it
// lives. And a start is fooled by it: the ports answer, so a kernel that
// never got to bind is taken for one running. So a start first ends the
// kernels no live magpie owns, and waits for the ports it is about to
// bind to be free: what answers them then is the kernel just started.

// clearPorts is what a start does before it binds. A var so a test that
// stands a kernel in (StubForTest, withFakeTree) neither ends a process on
// the machine it runs on nor depends on what listens on its ports.
var clearPorts = clearPortsNow

// portsFreeWait is how long a start waits for the ports it binds to be
// free once the kernels nobody owns are ended.
const portsFreeWait = 5 * time.Second

// clearPortsNow ends the kernels no live magpie owns and waits until every
// port of the plan is free. A port something else holds is named, with the
// process holding it when the system says.
func clearPortsNow(ctx context.Context, ports []int) error {
	// a kernel that was ended just now needs a moment to let its listeners
	// go; a port nothing of ours holds is not going to be free
	wait := time.Duration(0)
	ended, err := sweepLeftovers(ctx)
	switch {
	case err != nil:
		// unknown, not none: what holds the ports is still found out below
		log.Printf("kernel: looking for the kernels left behind: %v", err)
		wait = portsFreeWait
	case ended > 0:
		log.Printf("kernel: ended %d kernel(s) left behind by a magpie that is gone", ended)
		wait = portsFreeWait
	}
	deadline := time.Now().Add(wait)
	for {
		taken := takenPorts(ports)
		if len(taken) == 0 {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("port %d is held by %s, so the kernel can't listen on it", taken[0], holder(ctx, taken[0]))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// takenPorts are the ports of the plan something is listening on: each is
// opened and closed, as the kernel's own listener would be.
func takenPorts(ports []int) []int {
	var taken []int
	for _, p := range ports {
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			taken = append(taken, p)
			continue
		}
		l.Close()
	}
	return taken
}

// holder is what listens on a port, as the system says: the process and
// the program it runs, or "another process" when it can't tell.
func holder(ctx context.Context, port int) string {
	pids, err := proc.ListeningOn(ctx, port)
	if err != nil || len(pids) == 0 {
		return "another process"
	}
	out := make([]string, 0, len(pids))
	for _, pid := range pids {
		if path, err := proc.Executable(pid); err == nil && path != "" {
			out = append(out, fmt.Sprintf("%s (pid %d)", path, pid))
			continue
		}
		out = append(out, fmt.Sprintf("pid %d", pid))
	}
	return strings.Join(out, ", ")
}

// sweepLeftovers ends the kernels no live magpie owns; a var so a test
// ends nothing on the machine it runs on.
var sweepLeftovers = endLeftovers

// endLeftovers ends every process running a kernel of magpie's own that no
// live magpie owns, and answers how many it ended.
func endLeftovers(ctx context.Context) (int, error) {
	ps, err := proc.Family(ctx)
	if err != nil {
		return 0, err
	}
	pids := leftoverPids(ps, os.Getpid())
	for _, pid := range pids {
		_ = proc.Kill(pid)
	}
	return len(pids), nil
}

// leftoverPids are the processes of ps that run a kernel of magpie's own
// and that no other magpie owns: one this process started and lost, one
// whose magpie is gone (its parent is init, or this process where magpie
// is PID 1 and adopts what it is left). A kernel another magpie is
// running is left to it: one kernel serves one plan, and taking it would
// leave that magpie's accounts going out through a port nothing answers.
func leftoverPids(ps []proc.Kin, self int) []int {
	byPID := make(map[int]proc.Kin, len(ps))
	for _, p := range ps {
		byPID[p.PID] = p
	}
	var out []int
	for _, p := range ps {
		if !isKernelArgs(p.Args) {
			continue
		}
		if owner, ok := byPID[p.PPID]; ok && owner.PID != self && isMagpieArgs(owner.Args) {
			continue
		}
		out = append(out, p.PID)
	}
	return out
}

// isKernelArgs says whether a command line runs a kernel of magpie's own:
// the binary under magpie's cache folder, started on a run folder of its
// own (-d). A process that only names that folder (a grep over it) is not
// one, so the program itself is what is looked at.
func isKernelArgs(args string) bool {
	prog, rest, ok := firstWord(args)
	if !ok {
		return false
	}
	needle := strings.ToLower(filepath.ToSlash(filepath.Join(appdir.Cache(), "kernel")))
	return strings.Contains(strings.ToLower(filepath.ToSlash(prog)), needle) &&
		strings.Contains(strings.ToLower(rest), " -d ")
}

// isMagpieArgs says whether a command line is a magpie's: by its program
// (proc.IsMagpie, which knows the names a magpie runs under) or by what it
// runs, for a wrapper that starts one.
func isMagpieArgs(args string) bool {
	prog, rest, ok := firstWord(args)
	if !ok {
		return false
	}
	if proc.IsMagpie(prog) {
		return true
	}
	return strings.Contains(strings.ToLower(rest), "magpie")
}

// firstWord is a command line's program and the rest of it, its quotes
// dropped: a Windows path is printed in quotes.
func firstWord(args string) (prog, rest string, ok bool) {
	args = strings.TrimSpace(args)
	if args == "" {
		return "", "", false
	}
	if strings.HasPrefix(args, `"`) {
		if end := strings.Index(args[1:], `"`); end >= 0 {
			return args[1 : end+1], args[end+2:], true
		}
	}
	prog, rest, _ = strings.Cut(args, " ")
	return prog, rest, true
}
