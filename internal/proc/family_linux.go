package proc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// family asks ps, as the other Unixes do, and reads /proc where ps isn't
// there to ask: a minimal container image — a magpie in one — has no ps,
// and what ends the processes a dead magpie left behind (the kernel's
// leftovers) has nothing else to list them with. An error still says the
// system couldn't be asked, not that nothing runs.
func family(ctx context.Context) ([]Kin, error) {
	out, err := Ask(ctx, "ps", "-A", "-o", "pid=", "-o", "ppid=", "-o", "args=")
	if err == nil {
		return parseFamily(string(out)), nil
	}
	if !errors.Is(err, exec.ErrNotFound) {
		return nil, err
	}
	return procFamily(ctx)
}

// procFamily is every process this user can see, with its parent's id and
// its command line, read from /proc.
func procFamily(ctx context.Context) ([]Kin, error) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var ps []Kin
	for _, e := range ents {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue // ended as it was read
		}
		_, ppid, _, ok := zombieStat(b)
		if !ok {
			continue
		}
		ps = append(ps, Kin{PID: pid, PPID: ppid, Args: cmdlineOf(pid)})
	}
	return ps, nil
}

// cmdlineOf is a process's command line as /proc keeps it (its arguments
// are NUL-separated), "" for one that has none: a kernel thread, or a
// process this user may not read.
func cmdlineOf(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
}
