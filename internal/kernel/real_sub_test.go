package kernel

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestFetchARealSubscription is Fetch against a vendor's real list, run by
// hand (KERNEL_REAL_SUB=URL): the tests stay off the network, and this is
// how a report of "EOF" from a vendor is reproduced with magpie's own
// request path rather than curl's.
func TestFetchARealSubscription(t *testing.T) {
	url := skipUnlessReal(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	s, err := Fetch(ctx, "", url, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	t.Logf("nodes: %d, first: %s (%s)", len(s.Nodes), s.Nodes[0].Name, s.Nodes[0].Type)
}

// skipUnlessReal is the URL this test runs against, or a skip: a test
// never reaches the network on its own.
func skipUnlessReal(t *testing.T) string {
	t.Helper()
	url := os.Getenv("KERNEL_REAL_SUB")
	if url == "" {
		t.Skip("KERNEL_REAL_SUB is unset: no real subscription to fetch")
	}
	return url
}

// TestARealKernelAnswersTheDelay is the control interface against a real
// mihomo and a real subscription, run by hand (KERNEL_REAL_SUB, and
// KERNEL_REAL_BIN for the mihomo that measures it): the tests stay off the
// network, and this is how "a test measures a node" is proven rather than
// assumed. A node whose port this computer already holds is passed over: a
// kernel magpie is running has it.
func TestARealKernelAnswersTheDelay(t *testing.T) {
	url := skipUnlessReal(t)
	bin := os.Getenv("KERNEL_REAL_BIN")
	if bin == "" {
		t.Skip("KERNEL_REAL_BIN is unset: no real kernel to measure through")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s, err := Fetch(ctx, "", url, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	var pick Pick
	for _, n := range s.Nodes {
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(portOf(keyOf("", n.Name)))))
		if err != nil {
			continue
		}
		l.Close()
		pick = Pick{Node: n.Name}
		break
	}
	if pick.Node == "" {
		t.Skip("every node's port is taken on this computer")
	}
	plan, err := s.Plan([]Pick{pick}, nil)
	if err != nil {
		t.Fatal(err)
	}
	k, err := Start(ctx, bin, plan, 20*time.Second)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer k.Stop()
	ms, err := k.delay(ctx, plan.Proxies[pick])
	if err != nil {
		t.Fatalf("the delay through %s: %v", pick.Node, err)
	}
	t.Logf("through %s: %d ms", pick.Node, ms)
}

// TestALinkListBecomesAKernelConfig is a vendor's link list — the file
// KERNEL_REAL_LINKS names — read and written as mihomo's configuration, and
// checked by mihomo itself when KERNEL_REAL_BIN names one: run by hand, as
// the tests stay off the network, and how a vendor's own links are proven
// to be proxies the kernel takes.
func TestALinkListBecomesAKernelConfig(t *testing.T) {
	file := os.Getenv("KERNEL_REAL_LINKS")
	if file == "" {
		t.Skip("KERNEL_REAL_LINKS is unset: no real link list to read")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse(b)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	t.Logf("nodes: %d, first: %s (%s)", len(s.Nodes), s.Nodes[0].Name, s.Nodes[0].Type)
	// one node is picked: the whole document is written, and mihomo is the
	// judge of every proxy in it
	plan, err := s.Plan([]Pick{{Node: s.Nodes[0].Name}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("KERNEL_OUT"); out != "" {
		if err := os.WriteFile(out, plan.Config, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := os.Getenv("KERNEL_REAL_BIN")
	if bin == "" {
		t.Skip("KERNEL_REAL_BIN is unset: no mihomo to check the configuration with")
	}
	if err := TestConfig(context.Background(), bin, plan); err != nil {
		t.Fatalf("mihomo refused the configuration: %v", err)
	}
}
