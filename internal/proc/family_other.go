//go:build !windows && !linux

package proc

import "context"

// family is ps with each process's parent too.
func family(ctx context.Context) ([]Kin, error) {
	out, err := Ask(ctx, "ps", "-A", "-o", "pid=", "-o", "ppid=", "-o", "args=")
	if err != nil {
		return nil, err
	}
	return parseFamily(string(out)), nil
}
