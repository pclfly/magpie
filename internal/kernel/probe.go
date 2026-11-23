package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Test is one node's last connectivity test: the delay a request took
// through it, or why there was none, and when it was measured.
type Test struct {
	Ms  int64     `json:"ms,omitempty"`
	Err string    `json:"error,omitempty"`
	At  time.Time `json:"at"`
}

const (
	// TestURL is what a delay is measured to: the answer every Clash
	// client's own test asks for, which is nobody's page and no vendor's
	// traffic.
	TestURL = "http://www.gstatic.com/generate_204"
	// TestTimeout is how long one node has to answer: a node slower than
	// this is one an account's request would give up on anyway.
	TestTimeout = 5 * time.Second
	// testWorkers is how many nodes are measured at once: a vendor's list
	// is often a hundred nodes, and one request at a time would take
	// minutes.
	testWorkers = 8
)

// keyOf is a node's key: the subscription's id and its name there, which
// is what a port and a test are kept by. The name alone is the first
// subscription's, so that its ports are the ones it had before there was a
// list of them.
func keyOf(sub, name string) string {
	if sub == "" {
		return name
	}
	return sub + "\n" + name
}

// delay asks the running kernel how long a request through proxy takes,
// through the control interface magpie wrote for this start: mihomo makes
// the connection itself, which is the only way to test a node without
// giving it a listener. A node that can't reach TestURL is the kernel's
// own words, as an account's request through it would find.
func (k *Kernel) delay(ctx context.Context, proxy string) (int64, error) {
	if k == nil || k.control == "" {
		return 0, errors.New("the kernel's control interface isn't up")
	}
	ctx, cancel := context.WithTimeout(ctx, TestTimeout+2*time.Second)
	defer cancel()
	q := url.Values{
		"url":     {TestURL},
		"timeout": {strconv.Itoa(int(TestTimeout / time.Millisecond))},
	}
	get := k.control + "/proxies/" + url.PathEscape(proxy) + "/delay?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, get, nil)
	if err != nil {
		return 0, err
	}
	// a secret made for this start, which is why the interface is no
	// browser's to reach
	req.Header.Set("Authorization", "Bearer "+k.secret)
	resp, err := probeClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	var out struct {
		Delay   int64  `json:"delay"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &out)
	if resp.StatusCode != http.StatusOK {
		if said := strings.TrimSpace(out.Message); said != "" {
			return 0, errors.New(said)
		}
		return 0, fmt.Errorf("the kernel answered %s", resp.Status)
	}
	if out.Delay <= 0 {
		return 0, errors.New("the kernel measured no delay")
	}
	return out.Delay, nil
}

// probeClient makes the delay request; a test swaps its own.
var probeClient = http.DefaultClient
