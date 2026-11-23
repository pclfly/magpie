package kernel

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// A port is where an account goes out, so a port whose node stops
// answering takes that account offline until someone notices. WatchHealth
// is what notices: every healthEvery it measures the nodes that serve
// ports, and a node that has failed healthFails times in a row hands its
// port to a node that answers — the fastest measured one that carries no
// port of its own — and the kernel is started again on it. The account's
// address doesn't change: the port is still the pick's, pinned to the
// standin.
//
// A standin that fails is replaced the same way, with the pick's own node
// first if it answers again. A standin whose own node recovers stays until
// the user moves it back (the page's Move back): a node that flaps must not
// move an account twice a minute.

var (
	// healthEvery is how often the nodes that serve ports are measured, and
	// healthFails how many failures in a row move a port off one.
	healthEvery = 60 * time.Second
	healthFails = 3
	// healthProbe is how many nodes are measured when a port needs a
	// standin and none has a test young enough to trust (healthFresh): a
	// vendor's list is often a hundred, and measuring all of it to move one
	// port is a hundred requests through the vendor's own nodes.
	healthProbe = 8
	// healthFresh is how old a test may be and still choose a standin. A
	// node measured an hour ago may be gone now, and moving a port onto it
	// moves it from one dead node to another; a record older than this is
	// measured again, by standinFor.
	healthFresh = 10 * time.Minute
	// healthWorkers is how many of those are measured at once: one at a
	// time, eight nodes of a five-second timeout is forty seconds of a
	// round every minute.
	healthWorkers = 4
)

// WatchHealth keeps the ports answering: one round every healthEvery, as the
// comment above says. It returns when ctx is done.
func (m *Manager) WatchHealth(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(healthEvery):
		}
		if err := m.Health(); err != nil {
			m.log.Printf("kernel: %v", err)
		}
	}
}

// Health is one round of WatchHealth: the nodes that serve ports measured,
// the ports of the ones that stopped answering moved onto nodes that answer,
// and the kernel started again when something moved. It answers what went
// wrong, and what it did is in the state (Standins).
func (m *Manager) Health() error {
	m.mu.Lock()
	k := m.kernel
	s := m.state.copy()
	plan := m.runningLocked()
	m.mu.Unlock()
	if k == nil || plan == nil {
		return nil
	}
	merged := Merge(m.docs(s))
	serve := standinsOf(s)
	// the nodes that answer on a port: the picks' own, and their standins
	var serving []Pick
	seen := map[string]bool{}
	for _, p := range s.Picks {
		for _, who := range []Pick{p, serve[keyOf(p.Sub, p.Node)]} {
			if who.Node == "" || !s.has(who) {
				continue
			}
			if key := keyOf(who.Sub, who.Node); !seen[key] {
				seen[key] = true
				serving = append(serving, who)
			}
		}
	}
	fails := m.probeServing(context.Background(), k, plan, serving)
	// what each pick's port should be served by, as it stands now: its own
	// node when that answers, the standin it has while that answers, and a
	// node that answers when neither does
	desired := map[string]Pick{}
	for _, p := range s.Picks {
		key := keyOf(p.Sub, p.Node)
		by := serve[key]
		own := fails[key] >= healthFails
		byHealthy := by.Node != "" && fails[keyOf(by.Sub, by.Node)] < healthFails
		switch {
		case !own:
			// its own node answers: a standin already on the port stays,
			// since moving it back is the user's (a node that flaps must
			// not move an account twice a minute)
			if byHealthy {
				desired[key] = by
			}
		case byHealthy:
			// its own node is down and what serves the port answers: leave
			// it where it is
			desired[key] = by
		default:
			// neither answers: a node that does, fastest first
			if chosen, ok := m.standinFor(merged, s, p); ok {
				desired[key] = chosen
			} else {
				m.log.Printf("kernel: %q has a port and no node is left to serve it", p.Node)
			}
		}
	}
	var changed bool
	for _, p := range s.Picks {
		key := keyOf(p.Sub, p.Node)
		if desired[key] != serve[key] {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	m.setStandins(s.Picks, desired, serve, "the node stopped answering")
	if _, err := m.Reload(context.Background()); err != nil {
		return fmt.Errorf("a port moved, and the kernel didn't start on it: %w", err)
	}
	return nil
}

// probeServing measures the nodes given, answers how many failures in a row
// each has had (0 for one that answered), and records each as its test.
func (m *Manager) probeServing(ctx context.Context, k *Kernel, plan *Plan, picks []Pick) map[string]int {
	out := make(map[string]int, len(picks))
	for _, p := range picks {
		proxy, ok := plan.Proxies[p]
		if !ok {
			continue
		}
		ms, err := probeFn(ctx, k, proxy)
		key := keyOf(p.Sub, p.Node)
		m.mu.Lock()
		if err != nil || ms <= 0 {
			m.fails[key]++
		} else {
			m.fails[key] = 0
		}
		n := m.fails[key]
		m.tests[key] = Test{Ms: ms, Err: errText(err), At: time.Now()}
		m.mu.Unlock()
		out[key] = n
	}
	return out
}

// standinFor is the node that should serve p's port: a node that answered
// its last test, carries no port of its own, and isn't already serving
// another — the fastest of them. When none has been measured, a few are
// measured now (healthProbe of them), which is what a fresh setup needs.
func (m *Manager) standinFor(merged *Subscription, s State, p Pick) (Pick, bool) {
	taken := map[string]bool{}
	for _, q := range s.Picks {
		taken[keyOf(q.Sub, q.Node)] = true
	}
	for _, st := range s.Standins {
		taken[keyOf(st.By.Sub, st.By.Node)] = true
	}
	var candidates []Pick
	for _, n := range merged.Nodes {
		key := keyOf(n.Sub, n.Name)
		if taken[key] {
			continue
		}
		candidates = append(candidates, Pick{Sub: n.Sub, Node: n.Name})
	}
	// a test young enough to trust decides it; nothing is measured for that
	if chosen, ok := m.fastest(candidates); ok {
		return chosen, true
	}
	// none is: the most promising are measured now — those measured before,
	// best first, then the rest in the order the subscriptions list them
	// (a vendor's own order is usually a good guess)
	candidates = m.promising(candidates)
	if len(candidates) > healthProbe {
		candidates = candidates[:healthProbe]
	}
	m.mu.Lock()
	k := m.kernel
	plan := m.runningLocked()
	m.mu.Unlock()
	if k == nil || plan == nil {
		return Pick{}, false
	}
	m.probeFew(k, plan, candidates)
	return m.fastest(candidates)
}

// promising is candidates with the ones measured before first, fastest of
// those first: their old numbers say which are worth spending a request on.
func (m *Manager) promising(candidates []Pick) []Pick {
	tests := m.testsSnapshot()
	type row struct {
		p    Pick
		ms   int64
		seen bool
	}
	rows := make([]row, 0, len(candidates))
	for _, c := range candidates {
		t, ok := tests[keyOf(c.Sub, c.Node)]
		rows = append(rows, row{c, t.Ms, ok && t.Err == "" && t.Ms > 0})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].seen != rows[j].seen {
			return rows[i].seen
		}
		if rows[i].seen && rows[i].ms != rows[j].ms {
			return rows[i].ms < rows[j].ms
		}
		return false
	})
	out := make([]Pick, len(rows))
	for i, r := range rows {
		out[i] = r.p
	}
	return out
}

// probeFew measures the nodes given, healthWorkers at a time, and records
// each as its test.
func (m *Manager) probeFew(k *Kernel, plan *Plan, picks []Pick) {
	sem := make(chan struct{}, healthWorkers)
	var wg sync.WaitGroup
	for _, c := range picks {
		proxy, ok := plan.Proxies[c]
		if !ok {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(c Pick, proxy string) {
			defer wg.Done()
			defer func() { <-sem }()
			ms, err := probeFn(context.Background(), k, proxy)
			m.mu.Lock()
			m.tests[keyOf(c.Sub, c.Node)] = Test{Ms: ms, Err: errText(err), At: time.Now()}
			m.mu.Unlock()
		}(c, proxy)
	}
	wg.Wait()
}

// fastest is the candidate with the shortest successful test that is young
// enough to trust (healthFresh), if any has one. An old number is no answer:
// the node may be gone since.
func (m *Manager) fastest(candidates []Pick) (Pick, bool) {
	tests := m.testsSnapshot()
	type row struct {
		p  Pick
		ms int64
	}
	var rows []row
	for _, c := range candidates {
		t, ok := tests[keyOf(c.Sub, c.Node)]
		// a record older than healthFresh says nothing about now
		if !ok || t.Err != "" || t.Ms <= 0 || time.Since(t.At) > healthFresh {
			continue
		}
		rows = append(rows, row{c, t.Ms})
	}
	if len(rows) == 0 {
		return Pick{}, false
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ms != rows[j].ms {
			return rows[i].ms < rows[j].ms
		}
		return keyOf(rows[i].p.Sub, rows[i].p.Node) < keyOf(rows[j].p.Sub, rows[j].p.Node)
	})
	return rows[0].p, true
}

// setStandins is desired as the state's standins, keeping the ones already
// there as they are: a port that stays where it is keeps its time. It
// answers whether anything was written.
func (m *Manager) setStandins(picks []Pick, desired map[string]Pick, was map[string]Pick, why string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	out := make([]Standin, 0, len(desired))
	for _, p := range picks {
		by, ok := desired[keyOf(p.Sub, p.Node)]
		if !ok {
			continue
		}
		st := Standin{Pick: p, By: by, At: time.Now(), Why: why}
		if old := was[keyOf(p.Sub, p.Node)]; old == by {
			// the same standin, unchanged: its time is when it was moved
			for _, e := range s.Standins {
				if keyOf(e.Pick.Sub, e.Pick.Node) == keyOf(p.Sub, p.Node) {
					st.At, st.Why = e.At, e.Why
				}
			}
			out = append(out, st)
			continue
		}
		m.log.Printf("kernel: %q's port is served by %q: %s", p.Node, by.Node, why)
		out = append(out, st)
	}
	s.Standins = out
	if err := SaveState(s); err != nil {
		m.log.Printf("kernel: %v", err)
		return false
	}
	m.state = s
	return true
}

// SetStandin moves a port onto the node given (by), or back onto its own
// node (by empty), as the page's rows say. The kernel is started again on
// it, and the change is refused when the port isn't one of the picks' or the
// node can't carry it.
func (m *Manager) SetStandin(p, by Pick) (State, error) {
	if len(normalizePicks([]Pick{p})) == 0 {
		return State{}, fmt.Errorf("a port needs the node whose it is")
	}
	p = normalizePicks([]Pick{p})[0]
	m.mu.Lock()
	s := m.state.copy()
	plan := m.runningLocked()
	m.mu.Unlock()
	if !s.picked(p) {
		return State{}, fmt.Errorf("%q has no port to move", p.Node)
	}
	serve := standinsOf(s)
	desired := map[string]Pick{}
	for _, q := range s.Picks {
		if by := serve[keyOf(q.Sub, q.Node)]; by.Node != "" {
			desired[keyOf(q.Sub, q.Node)] = by
		}
	}
	key := keyOf(p.Sub, p.Node)
	if by.Node == "" {
		delete(desired, key)
	} else {
		by = normalizePicks([]Pick{by})[0]
		if s.picked(by) {
			return State{}, fmt.Errorf("%q has a port of its own: a node serves one port", by.Node)
		}
		if plan != nil {
			if _, ok := plan.Proxies[by]; !ok {
				return State{}, fmt.Errorf("the kernel doesn't carry %q: a node a word keeps out can't serve a port", by.Node)
			}
		}
		desired[key] = by
	}
	if !m.setStandins(s.Picks, desired, serve, "moved by the page") {
		return s.copy(), nil
	}
	if _, err := m.Reload(context.Background()); err != nil {
		return State{}, err
	}
	return m.State(), nil
}

// Standins is the ports served by another node, as the page lists them.
func (m *Manager) Standins() []Standin {
	return append([]Standin(nil), m.State().Standins...)
}

// standinsOf is the state's standins by the pick's key.
func standinsOf(s State) map[string]Pick {
	if len(s.Standins) == 0 {
		return nil
	}
	out := make(map[string]Pick, len(s.Standins))
	for _, st := range s.Standins {
		out[keyOf(st.Pick.Sub, st.Pick.Node)] = st.By
	}
	return out
}

// has says whether the state's subscriptions carry the node.
func (s State) has(p Pick) bool {
	for _, src := range s.Subscriptions {
		if src.ID != p.Sub || !src.Enabled {
			continue
		}
		if sub, err := Loaded(src.ID); err == nil {
			if _, ok := sub.NodeNamed(p.Node); ok {
				return true
			}
		}
	}
	return false
}

// picked says whether the node has a port.
func (s State) picked(p Pick) bool {
	for _, q := range s.Picks {
		if q.Sub == p.Sub && q.Node == p.Node {
			return true
		}
	}
	return false
}

// errText is an error's words, "" for none.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
