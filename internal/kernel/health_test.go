package kernel

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// aHealthManager is a manager on a subscription whose nodes are the two
// clashYAML lists, one node picked, and a kernel running: what WatchHealth
// has to work with. probes says what each proxy name answers.
func aHealthManager(t *testing.T, probes func(proxy string) (int64, error)) (*Manager, *[]string) {
	t.Helper()
	srv := aVendor(t, clashYAML, 0, "")
	t.Cleanup(srv.Close)
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	aStubKernel(t, plan)
	var asked []string
	was := probeFn
	probeFn = func(_ context.Context, _ *Kernel, proxy string) (int64, error) {
		asked = append(asked, proxy)
		return probes(proxy)
	}
	t.Cleanup(func() { probeFn = was })
	wasHealth, wasFails := healthEvery, healthFails
	healthEvery, healthFails = 10*time.Millisecond, 2
	t.Cleanup(func() { healthEvery, healthFails = wasHealth, wasFails })
	m := New()
	if _, err := m.SetState(State{
		Subscriptions: []Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         picksOf("JP Tokyo 01"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	return m, &asked
}

// TestAPortMovesOffANodeThatStoppedAnswering is WatchHealth's promise: the
// node with a port fails healthFails rounds in a row, and the port is
// served by a node that answers — the fastest measured one that carries no
// port of its own.
func TestAPortMovesOffANodeThatStoppedAnswering(t *testing.T) {
	m, asked := aHealthManager(t, func(proxy string) (int64, error) {
		switch proxy {
		case "JP Tokyo 01":
			return 0, errors.New("Timeout")
		case "US LA 02":
			return 120, nil
		}
		return 0, errors.New("Timeout")
	})
	if err := m.Health(); err != nil {
		t.Fatal(err)
	}
	// one failure is not enough
	if got := m.Standins(); len(got) != 0 {
		t.Fatalf("one failed round moved the port: %+v", got)
	}
	if err := m.Health(); err != nil {
		t.Fatal(err)
	}
	// the fastest answer was 120 ms — but it was measured only now, in the
	// round that needed a standin: US LA 02
	st := m.Standins()
	if len(st) != 1 || st[0].Pick.Node != "JP Tokyo 01" || st[0].By.Node != "US LA 02" {
		t.Fatalf("standins %+v", st)
	}
	// the plan the kernel runs answers on the port, pinned to the standin
	plan := m.Running()
	if plan == nil {
		t.Fatal("the kernel isn't running after the move")
	}
	b, ok := plan.BindingFor("", "JP Tokyo 01")
	if !ok || b.Served != "US LA 02" || b.Proxy != "US LA 02" {
		t.Fatalf("the binding: %+v %v", b, ok)
	}
	// the port is still the pick's: an account's address didn't change
	if b.Port != portOf("JP Tokyo 01") {
		t.Fatalf("the port moved to %d", b.Port)
	}
	// and what answered was asked
	if !askedAll(*asked, "JP Tokyo 01", "US LA 02") {
		t.Fatalf("probes %v", *asked)
	}
}

// askedAll says whether each name was probed.
func askedAll(asked []string, names ...string) bool {
	for _, n := range names {
		var seen bool
		for _, a := range asked {
			if a == n {
				seen = true
			}
		}
		if !seen {
			return false
		}
	}
	return true
}

// TestAPortComesBackWhenItsStandinGoes is the second failure: what served
// the port stopped answering, and the node whose port it is answers again —
// so the port goes home.
func TestAPortComesBackWhenItsStandinGoes(t *testing.T) {
	up := map[string]bool{"JP Tokyo 01": false, "US LA 02": true}
	m, _ := aHealthManager(t, func(proxy string) (int64, error) {
		if up[proxy] {
			return 90, nil
		}
		return 0, errors.New("Timeout")
	})
	for i := 0; i < 2; i++ {
		if err := m.Health(); err != nil {
			t.Fatal(err)
		}
	}
	if st := m.Standins(); len(st) != 1 || st[0].By.Node != "US LA 02" {
		t.Fatalf("standins %+v", st)
	}
	// the standin goes, its own node comes back
	up["US LA 02"], up["JP Tokyo 01"] = false, true
	for i := 0; i < 2; i++ {
		if err := m.Health(); err != nil {
			t.Fatal(err)
		}
	}
	if st := m.Standins(); len(st) != 0 {
		t.Fatalf("the port is still on a standin: %+v", st)
	}
	if b, ok := m.Running().BindingFor("", "JP Tokyo 01"); !ok || b.Served != "" || b.Proxy != "JP Tokyo 01" {
		t.Fatalf("the binding: %+v %v", b, ok)
	}
}

// TestAStandinStaysWhileItsOwnNodeAnswers: a node back from a short outage
// doesn't take the port back by itself — a node that flaps must not move an
// account twice a minute — and the page's Move back is the way.
func TestAStandinStaysWhileItsOwnNodeAnswers(t *testing.T) {
	up := map[string]bool{"JP Tokyo 01": false, "US LA 02": true}
	m, _ := aHealthManager(t, func(proxy string) (int64, error) {
		if up[proxy] {
			return 90, nil
		}
		return 0, errors.New("Timeout")
	})
	for i := 0; i < 2; i++ {
		if err := m.Health(); err != nil {
			t.Fatal(err)
		}
	}
	up["JP Tokyo 01"] = true
	for i := 0; i < 3; i++ {
		if err := m.Health(); err != nil {
			t.Fatal(err)
		}
	}
	if st := m.Standins(); len(st) != 1 || st[0].By.Node != "US LA 02" {
		t.Fatalf("the port moved on its own: %+v", st)
	}
	// the page's Move back
	if _, err := m.SetStandin(Pick{Node: "JP Tokyo 01"}, Pick{}); err != nil {
		t.Fatal(err)
	}
	if st := m.Standins(); len(st) != 0 {
		t.Fatalf("Move back left %+v", st)
	}
	if b, _ := m.Running().BindingFor("", "JP Tokyo 01"); b.Served != "" {
		t.Fatalf("the binding: %+v", b)
	}
}

// TestSetStandinMovesAPortByHand: the page moves a port onto a node that
// carries none, and is refused when that node has one, or the node has no
// port to move.
func TestSetStandinMovesAPortByHand(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "")
	t.Cleanup(srv.Close)
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	// the stand-in listens for the two ports a pick of each would have, so
	// a restart on either set finds its port answered
	both, err := s.Plan(picksOf("JP Tokyo 01", "US LA 02"), nil)
	if err != nil {
		t.Fatal(err)
	}
	aStubKernel(t, both)
	wasHealth, wasFails := healthEvery, healthFails
	healthEvery, healthFails = time.Hour, 1000 // the round is the test's own
	t.Cleanup(func() { healthEvery, healthFails = wasHealth, wasFails })
	m := New()
	t.Cleanup(m.Stop)
	state := func(picks ...Pick) {
		t.Helper()
		if _, err := m.SetState(State{
			Subscriptions: []Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
			Picks:         picks,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	state(picksOf("JP Tokyo 01", "US LA 02")...)
	// a node with a port of its own can't serve another's
	if _, err := m.SetStandin(Pick{Node: "JP Tokyo 01"}, Pick{Node: "US LA 02"}); err == nil {
		t.Fatal("a node with a port served another's")
	}
	// one with none can
	state(Pick{Node: "JP Tokyo 01"})
	if _, err := m.SetStandin(Pick{Node: "JP Tokyo 01"}, Pick{Node: "US LA 02"}); err != nil {
		t.Fatal(err)
	}
	if st := m.Standins(); len(st) != 1 || st[0].By.Node != "US LA 02" {
		t.Fatalf("standins %+v", st)
	}
	// a node that has no port to move
	if _, err := m.SetStandin(Pick{Node: "not a pick"}, Pick{Node: "US LA 02"}); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("a node with no port: %v", err)
	}
	// and the way back
	if _, err := m.SetStandin(Pick{Node: "JP Tokyo 01"}, Pick{}); err != nil {
		t.Fatal(err)
	}
	if st := m.Standins(); len(st) != 0 {
		t.Fatalf("moving back left %+v", st)
	}
}

// TestATurnedOffNodeCannotServeAPort: the switch that keeps a node out of
// the kernel would take the port with it.
func TestATurnedOffNodeCannotServeAPort(t *testing.T) {
	m, _ := aHealthManager(t, func(string) (int64, error) { return 80, nil })
	if _, err := m.SetStandin(Pick{Node: "JP Tokyo 01"}, Pick{Node: "US LA 02"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetOff(picksOf("US LA 02"), true); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("the standin was turned off: %v", err)
	}
}

// TestTheDrawingSaysWhoServesAPort: the page's rows carry the standin, one
// way or the other.
func TestTheDrawingSaysWhoServesAPort(t *testing.T) {
	m, _ := aHealthManager(t, func(string) (int64, error) { return 80, nil })
	if _, err := m.SetStandin(Pick{Node: "JP Tokyo 01"}, Pick{Node: "US LA 02"}); err != nil {
		t.Fatal(err)
	}
	var owner, server NodeInfo
	for _, n := range m.Nodes() {
		switch n.Name {
		case "JP Tokyo 01":
			owner = n
		case "US LA 02":
			server = n
		}
	}
	if owner.ServedBy != "US LA 02" || owner.Port == 0 {
		t.Fatalf("the node whose port it is: %+v", owner)
	}
	if server.Serves != "JP Tokyo 01" {
		t.Fatalf("the node that serves it: %+v", server)
	}
}

// TestAFreshTestDecidesWithoutMeasuring: a candidate measured a moment ago
// is taken as it is — no request is spent on the ones with numbers.
func TestAFreshTestDecidesWithoutMeasuring(t *testing.T) {
	up := map[string]bool{"JP Tokyo 01": false, "US LA 02": true}
	m, asked := aHealthManager(t, func(proxy string) (int64, error) {
		if up[proxy] {
			return 900, nil
		}
		return 0, errors.New("Timeout")
	})
	// US LA 02 was measured a minute ago, and fast
	m.record(Pick{Node: "US LA 02"}, Test{Ms: 60, At: time.Now().Add(-time.Minute)})
	for i := 0; i < 2; i++ {
		if err := m.Health(); err != nil {
			t.Fatal(err)
		}
	}
	if st := m.Standins(); len(st) != 1 || st[0].By.Node != "US LA 02" {
		t.Fatalf("standins %+v", st)
	}
	// its record was trusted: nothing measured the node again
	if askedAll(*asked, "US LA 02") {
		t.Fatalf("a node with a fresh test was measured again: %v", *asked)
	}
}

// TestAStaleTestIsMeasuredAgain: a number from an hour ago says nothing
// about now, so the node is measured before a port is moved onto it — and
// one that stopped since doesn't take the port.
func TestAStaleTestIsMeasuredAgain(t *testing.T) {
	// the candidates' names are the subscription's own: two links named
	// alike would do, but a list of three is what a vendor serves
	const list = `proxies:
  - { name: "JP Tokyo 01", type: ss, server: a.example.com, port: 443, cipher: aes-128-gcm, password: p }
  - { name: "US LA 02", type: ss, server: b.example.com, port: 443, cipher: aes-128-gcm, password: p }
  - { name: "HK 03", type: ss, server: c.example.com, port: 443, cipher: aes-128-gcm, password: p }
`
	srv := aVendor(t, list, 0, "")
	t.Cleanup(srv.Close)
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	s, err := Parse([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	aStubKernel(t, plan)
	var asked []string
	was := probeFn
	probeFn = func(_ context.Context, _ *Kernel, proxy string) (int64, error) {
		asked = append(asked, proxy)
		if proxy == "HK 03" {
			return 90, nil
		}
		return 0, errors.New("Timeout")
	}
	t.Cleanup(func() { probeFn = was })
	wasEvery, wasFails := healthEvery, healthFails
	healthEvery, healthFails = time.Hour, 2
	t.Cleanup(func() { healthEvery, healthFails = wasEvery, wasFails })
	m := New()
	t.Cleanup(m.Stop)
	if _, err := m.SetState(State{
		Subscriptions: []Source{{ID: "", URL: srv.URL, Enabled: true, FetchedAt: time.Now()}},
		Picks:         picksOf("JP Tokyo 01"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	// both candidates were measured an hour ago, US LA 02 the faster of
	// them — and it is gone now
	m.mu.Lock()
	m.tests[keyOf("", "US LA 02")] = Test{Ms: 50, At: time.Now().Add(-time.Hour)}
	m.mu.Unlock()
	for i := 0; i < 2; i++ {
		if err := m.Health(); err != nil {
			t.Fatal(err)
		}
	}
	// the stale number was checked, not trusted, and the node that answers
	// now took the port
	if !askedAll(asked, "US LA 02") {
		t.Fatalf("US LA 02 was taken on its old number: %v", asked)
	}
	if st := m.Standins(); len(st) != 1 || st[0].By.Node != "HK 03" {
		t.Fatalf("standins %+v", st)
	}
}
