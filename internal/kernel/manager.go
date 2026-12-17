package kernel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ensureFn, testConfigFn and probeFn are Ensure, TestConfig and a node's
// delay as the manager calls them: variables so a test runs a stand-in
// kernel instead of fetching 60 MB of mihomo and starting it, and measures
// without a node to measure through.
var (
	ensureFn     = Ensure
	testConfigFn = TestConfig
	probeFn      = func(ctx context.Context, k *Kernel, proxy string) (int64, error) { return k.delay(ctx, proxy) }
)

// Manager runs the one kernel magpie has: the subscriptions it reads, the
// nodes the user picked, and the process that carries them. Its methods
// are safe to call from the API and from the page at once.
type Manager struct {
	mu       sync.Mutex
	kernel   *Kernel
	state    State
	bindings BindingStore
	log      *log.Logger
	// tests are the last connectivity test of each node, by keyOf, and run
	// the one going on now; fails is how many times in a row a node has
	// failed to answer since its last answer (WatchHealth)
	tests map[string]Test
	fails map[string]int
	run   *testRun
	// starting is set while a start is under way: the plan is made, the
	// configuration checked, the old kernel stopped and the new one
	// waited for, which takes as long as the slowest port needs to answer
	// (up to 20s). The page reads it to say so instead of showing the
	// kernel stopped for that long.
	starting atomic.Bool
	// retired is set when the gate took this manager out — a second Serve
	// replaced it, or the plugin was disposed: it starts no kernel after
	// that, whatever still asks it to.
	retired atomic.Bool
}

// testRun is a test in progress: how many nodes it has, how many are left,
// and the cancellation that ends it when the kernel it measures through
// goes away.
type testRun struct {
	total, left int
	cancel      context.CancelFunc
}

// TestRun is a test in progress as the page draws it.
type TestRun struct {
	Total int `json:"total"`
	Left  int `json:"left"`
}

// New is a Manager that starts from the state saved on disk.
func New(options ...Option) *Manager {
	m := &Manager{log: log.Default(), tests: map[string]Test{}, fails: map[string]int{}}
	for _, option := range options {
		option(m)
	}
	if s, ok, err := LoadState(); err == nil && ok {
		m.state = s
	} else if err != nil {
		m.log.Printf("kernel: %v", err)
	}
	return m
}

// retire marks the manager as taken out of the gate: it starts no kernel
// from now on (startLocked). Whoever took it out stops the one it has.
func (m *Manager) retire() { m.retired.Store(true) }

// State is what the user set up, as it is on disk now.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.copy()
}

// copy is the state with its lists of their own, so that a caller reading
// it while the manager writes its next one sees one state and not half of
// each.
func (s State) copy() State {
	out := s
	out.Subscriptions = append([]Source(nil), s.Subscriptions...)
	for i := range out.Subscriptions {
		out.Subscriptions[i].Header = maps.Clone(s.Subscriptions[i].Header)
		out.Subscriptions[i].Exclude = append([]string(nil), s.Subscriptions[i].Exclude...)
	}
	out.Binds = append([]Bind(nil), s.Binds...)
	out.Picks = append([]Pick(nil), s.Picks...)
	out.Off = append([]Pick(nil), s.Off...)
	out.Standins = append([]Standin(nil), s.Standins...)
	return out
}

// SetState saves what the user set up, and answers the new state. The
// kernel isn't restarted: the caller says when (Start, Reload).
func (m *Manager) SetState(s State) (State, error) {
	s.migrated()
	for _, src := range s.Subscriptions {
		if err := CheckURL(src.URL); err != nil {
			return State{}, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := SaveState(s); err != nil {
		return State{}, err
	}
	m.state = s
	return s.copy(), nil
}

// labelOf is what a subscription is called in a message: its name, or the
// host its nodes come from until the user gives it one.
func labelOf(src Source) string {
	if name := strings.TrimSpace(src.Name); name != "" {
		return name
	}
	if host := hostOf(src.URL); host != "" {
		return host
	}
	return "the subscription"
}

// Sources is the subscriptions as the page lists them: each with how many
// nodes its kept copy has, how many of them are picked, and why it carries
// none.
func (m *Manager) Sources() []SubInfo {
	s := m.State()
	picked := map[string]int{}
	for _, p := range s.Picks {
		picked[p.Sub]++
	}
	out := make([]SubInfo, 0, len(s.Subscriptions))
	for _, src := range s.Subscriptions {
		info := SubInfo{Source: src, Picked: picked[src.ID], Error: src.Err}
		if sub, err := Loaded(src.ID); err != nil {
			if info.Error == "" {
				info.Error = err.Error()
			}
		} else {
			info.Nodes = len(sub.Nodes)
			info.Excluded = len(sub.Nodes) - len(sub.Excluding(src.Exclude).Nodes)
		}
		out = append(out, info)
	}
	return out
}

// SubInfo is one subscription as the page lists it.
type SubInfo struct {
	Source
	// Nodes is how many nodes its kept copy lists, Picked how many of them
	// the user gave a port, and Excluded how many its words keep out.
	Nodes    int `json:"nodes"`
	Picked   int `json:"picked"`
	Excluded int `json:"excluded,omitempty"`
	// Error is why its nodes aren't carried: a vendor that refused the
	// last fetch, or a kept copy that can't be read.
	Error string `json:"error,omitempty"`
}

// NodeInfo is one node as the page lists it.
type NodeInfo struct {
	// Sub is the subscription it came from, "" the first one, and Name its
	// name there.
	Sub  string `json:"sub"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
	// Picked says the user gave it a port, which Port and Address are when
	// the kernel is running on it. Off says the user turned it off, and
	// Filtered that a word of its subscription's names it: neither is
	// carried by the kernel.
	Picked   bool   `json:"picked"`
	Port     int    `json:"port,omitempty"`
	Address  string `json:"address,omitempty"`
	Off      bool   `json:"off,omitempty"`
	Filtered bool   `json:"filtered,omitempty"`
	// ServedBy is the node that answers on this node's port when it stopped
	// answering (Standin), and Serves the node whose port this one answers —
	// both by name, one of the two always empty.
	ServedBy string `json:"servedBy,omitempty"`
	Serves   string `json:"serves,omitempty"`
	// Test is the last delay measured through it, nil when it was never
	// measured.
	Test *Test `json:"test,omitempty"`
}

// Nodes is every node the enabled subscriptions list, in their order —
// the ones a word keeps out and the ones the user turned off too, marked
// as such, so the page can turn one back on — with the port each picked one
// has and the last test of each.
func (m *Manager) Nodes() []NodeInfo {
	s := m.State()
	plan := m.Running()
	tests := m.testsSnapshot()
	picked := make(map[string]bool, len(s.Picks))
	for _, p := range s.Picks {
		picked[keyOf(p.Sub, p.Node)] = true
	}
	serve := standinsOf(s)
	serves := map[string]string{}
	for key, by := range serve {
		serves[keyOf(by.Sub, by.Node)] = key[strings.LastIndex(key, "\n")+1:]
	}
	off := offSet(s.Off)
	var out []NodeInfo
	for _, src := range s.Subscriptions {
		if !src.Enabled {
			continue
		}
		sub, err := Loaded(src.ID)
		if err != nil {
			continue
		}
		for _, n := range sub.Nodes {
			key := keyOf(src.ID, n.Name)
			row := NodeInfo{Sub: src.ID, Name: n.Name, Type: n.Type, Picked: picked[key], Off: off[key], Filtered: Named(n.Name, src.Exclude)}
			if row.Picked {
				if b, ok := plan.BindingFor(src.ID, n.Name); ok {
					row.Port, row.Address, row.ServedBy = b.Port, b.ProxyAddress(), b.Served
				}
			}
			row.Serves = serves[key]
			if t, ok := tests[key]; ok {
				row.Test = &t
			}
			out = append(out, row)
		}
	}
	return out
}

// SetOff turns nodes off (off true) or back on, and saves it: a node turned
// off is carried by neither the kernel nor a test. One with a port is
// refused: that port is where an account goes out today.
func (m *Manager) SetOff(picks []Pick, off bool) (State, error) {
	picks = normalizePicks(picks)
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	if off {
		held := make(map[string]bool, len(s.Picks))
		for _, p := range s.Picks {
			held[keyOf(p.Sub, p.Node)] = true
		}
		var ports, serving []string
		for _, by := range standinsOf(s) {
			serving = append(serving, by.Node)
		}
		for _, p := range picks {
			if held[keyOf(p.Sub, p.Node)] {
				ports = append(ports, p.Node)
			} else if slices.Contains(serving, p.Node) {
				// a node that answers on another's port is where an account
				// goes out now: turning it off takes that port down
				ports = append(ports, p.Node)
			}
		}
		if len(ports) > 0 {
			return State{}, fmt.Errorf("%s has a port: give it back before turning it off", quoteNames(ports))
		}
	}
	gone := make(map[string]bool, len(picks))
	for _, p := range picks {
		gone[keyOf(p.Sub, p.Node)] = true
	}
	keep := make([]Pick, 0, len(s.Off)+len(picks))
	for _, p := range s.Off {
		if !gone[keyOf(p.Sub, p.Node)] {
			keep = append(keep, p)
		}
	}
	if off {
		keep = append(keep, picks...)
	}
	s.Off = keep
	if err := SaveState(s); err != nil {
		return State{}, err
	}
	m.state = s
	return s.copy(), nil
}

// quoteNames is up to three node names as a sentence, the rest counted.
func quoteNames(names []string) string {
	shown, rest := names, 0
	if len(shown) > 3 {
		shown, rest = shown[:3], len(shown)-3
	}
	quoted := make([]string, len(shown))
	for i, n := range shown {
		quoted[i] = "\"" + n + "\""
	}
	out := strings.Join(quoted, ", ")
	if rest > 0 {
		out += fmt.Sprintf(" and %d more", rest)
	}
	return out
}

// docs is the enabled subscriptions' kept copies, in the state's order, as
// the kernel carries them: without the nodes a subscription's words name,
// and without the ones the user turned off. A subscription that was never
// fetched, or whose copy can't be read, lists nothing (the page says why,
// from Sources).
func (m *Manager) docs(s State) []SourceDoc {
	off := offSet(s.Off)
	var out []SourceDoc
	for _, src := range s.Subscriptions {
		if !src.Enabled {
			continue
		}
		sub, err := Loaded(src.ID)
		if err != nil {
			continue
		}
		out = append(out, SourceDoc{ID: src.ID, Label: labelOf(src), Sub: sub.Excluding(src.Exclude).Without(off)})
	}
	return out
}

// offSet is the nodes turned off, by keyOf.
func offSet(off []Pick) map[string]bool {
	if len(off) == 0 {
		return nil
	}
	out := make(map[string]bool, len(off))
	for _, p := range off {
		out[keyOf(p.Sub, p.Node)] = true
	}
	return out
}

// words is a subscription's words without blanks or repeats, trimmed.
func words(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, w := range in {
		if w = strings.TrimSpace(w); w == "" || seen[strings.ToLower(w)] {
			continue
		}
		seen[strings.ToLower(w)] = true
		out = append(out, w)
	}
	return out
}

// SaveSource saves a subscription: one added (add), which is given an id of
// its own and turned on, or one already there, by its id. Adding is said
// rather than inferred from an empty id, because the first subscription
// magpie had — the one whose nodes keep the ports they were bound to — has
// no id: its ports are the ones keyOf makes of a name alone.
func (m *Manager) SaveSource(src Source, add bool) (Source, error) {
	src.Name, src.URL = strings.TrimSpace(src.Name), strings.TrimSpace(src.URL)
	if err := CheckURL(src.URL); err != nil {
		return Source{}, err
	}
	src.Exclude = words(src.Exclude)
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	// a word that names a node with a port would take that port out from
	// under the accounts bound to it
	if err := m.excludeHolds(s, src); err != nil {
		return Source{}, err
	}
	subs := append([]Source(nil), s.Subscriptions...)
	if add {
		// an address is what a subscription is added with: a file of the
		// user's own is ImportSource's, which has no address to give
		if src.URL == "" {
			return Source{}, errors.New("a subscription needs the address its vendor gave you")
		}
		taken := make(map[string]bool, len(s.Subscriptions))
		for _, cur := range s.Subscriptions {
			taken[cur.ID] = true
		}
		src.ID, src.Enabled, src.FetchedAt = sourceID(src.URL, taken), true, time.Time{}
		subs = append(subs, src)
	} else {
		found := false
		for i := range subs {
			if subs[i].ID != src.ID {
				continue
			}
			// a subscription read from an address keeps one, and a file has
			// none to give: clearing the address leaves it as it was, the
			// page's edit renaming it and changing its words
			if src.URL == "" {
				if subs[i].URL != "" {
					return Source{}, errors.New("a subscription read from its address keeps one; a file of your own is imported instead")
				}
				src.File = subs[i].File
			}
			// the page says whether it is on; when it was last read is not
			// the page's to say
			src.Enabled, src.FetchedAt = subs[i].Enabled, subs[i].FetchedAt
			subs[i], found = src, true
		}
		if !found {
			return Source{}, errors.New("that subscription isn't there")
		}
	}
	s.Subscriptions = subs
	if err := SaveState(s); err != nil {
		return Source{}, err
	}
	m.state = s
	return src, nil
}

// ImportSource makes a subscription of a document from a file of the user's
// own — a Clash YAML, or a vendor's list of node links: it is kept as that
// subscription's copy, parsed, and from then on it is a local one, with no
// address to fetch (Refresh says why) and imported again to update it.
//
// src.ID empty adds one, named by the file and the moment so that two
// imports of one file are two subscriptions, as two subscriptions of one
// address are; an id imports over that local subscription, which keeps its
// being on. A subscription fetched from an address is refused: its list is
// its vendor's, not a file's.
func (m *Manager) ImportSource(src Source, doc []byte) (Source, error) {
	src.Name, src.URL, src.File = strings.TrimSpace(src.Name), "", strings.TrimSpace(src.File)
	// a file written by a Windows editor may start with a byte order mark,
	// which YAML reads as part of the first key
	doc = bytes.TrimPrefix(doc, []byte("\xef\xbb\xbf"))
	if len(doc) > maxSubscription {
		return Source{}, fmt.Errorf("the file is more than %d MB", maxSubscription>>20)
	}
	sub, err := Parse(doc)
	if err != nil {
		// the page sends the file's name: a refusal should say which one
		if src.File != "" {
			return Source{}, fmt.Errorf("%s: %w", src.File, err)
		}
		return Source{}, fmt.Errorf("the file: %w", err)
	}
	src.Exclude = words(src.Exclude)
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	if err := m.excludeHolds(s, src); err != nil {
		return Source{}, err
	}
	subs := append([]Source(nil), s.Subscriptions...)
	src.FetchedAt = time.Now()
	if src.ID == "" {
		taken := make(map[string]bool, len(s.Subscriptions))
		for _, cur := range s.Subscriptions {
			taken[cur.ID] = true
		}
		src.ID, src.Enabled = sourceID(src.File+"\x00"+src.Name+"\x00"+src.FetchedAt.Format(time.RFC3339Nano), taken), true
		subs = append(subs, src)
	} else {
		found := false
		for i := range subs {
			if subs[i].ID != src.ID {
				continue
			}
			if subs[i].URL != "" {
				return Source{}, errors.New("that subscription is read from its address; a local file is a subscription of its own")
			}
			src.Enabled = subs[i].Enabled
			subs[i], found = src, true
		}
		if !found {
			return Source{}, errors.New("that subscription isn't there")
		}
	}
	// the copy is written before the state that names it: a state pointing
	// at a file that isn't there lists no node at all
	if _, err := keepSubscription(src.ID, doc, sub); err != nil {
		return Source{}, err
	}
	s.Subscriptions = subs
	if err := SaveState(s); err != nil {
		return Source{}, err
	}
	m.state = s
	return src, nil
}

// excludeHolds refuses words that name a node the subscription has a port
// for: the port would go, and an account bound to it would fail every
// request without saying why.
func (m *Manager) excludeHolds(s State, src Source) error {
	if len(src.Exclude) == 0 {
		return nil
	}
	var named []string
	for _, p := range s.Picks {
		if p.Sub != src.ID || !Named(p.Node, src.Exclude) {
			continue
		}
		named = append(named, p.Node)
	}
	if len(named) == 0 {
		return nil
	}
	return fmt.Errorf("%s has a port: give it back before a word keeps it out", quoteNames(named))
}

// SetSourceEnabled turns a subscription on or off. Off means its nodes are
// neither fetched nor carried, and one whose nodes have ports is refused:
// those ports are where accounts go out today.
func (m *Manager) SetSourceEnabled(id string, on bool) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	if !on {
		if n := m.pickedOf(s, id); n > 0 {
			return State{}, fmt.Errorf("%d of its nodes have a port: give them back before turning the subscription off", n)
		}
	}
	subs := append([]Source(nil), s.Subscriptions...)
	found := false
	for i := range subs {
		if subs[i].ID == id {
			subs[i].Enabled, found = on, true
		}
	}
	if !found {
		return State{}, errors.New("that subscription isn't there")
	}
	s.Subscriptions = subs
	if err := SaveState(s); err != nil {
		return State{}, err
	}
	m.state = s
	if !on {
		m.forget(id)
	}
	return s.copy(), nil
}

// DeleteSource takes a subscription out, with the copy kept of it. One
// whose nodes have ports is refused, for the reason SetSourceEnabled is.
func (m *Manager) DeleteSource(id string) (State, error) {
	m.mu.Lock()
	s := m.state
	if n := m.pickedOf(s, id); n > 0 {
		m.mu.Unlock()
		return State{}, fmt.Errorf("%d of its nodes have a port: give them back before deleting the subscription", n)
	}
	subs := make([]Source, 0, len(s.Subscriptions))
	found := false
	for _, src := range s.Subscriptions {
		if src.ID == id {
			found = true
			continue
		}
		subs = append(subs, src)
	}
	if !found {
		m.mu.Unlock()
		return State{}, errors.New("that subscription isn't there")
	}
	s.Subscriptions = subs
	// a pick with no subscription would keep a port nothing plans
	picks := make([]Pick, 0, len(s.Picks))
	for _, p := range s.Picks {
		if p.Sub != id {
			picks = append(picks, p)
		}
	}
	s.Picks = picks
	s.pruneStandins()
	if err := SaveState(s); err != nil {
		m.mu.Unlock()
		return State{}, err
	}
	m.state = s
	m.forget(id)
	m.mu.Unlock()
	// the copy goes with it: it is the subscription's, and a re-added one
	// has an id of its own
	_ = removeKept(id)
	return s.copy(), nil
}

// pickedOf is how many of the subscription's nodes have a port.
func (m *Manager) pickedOf(s State, id string) int {
	n := 0
	for _, p := range s.Picks {
		if p.Sub == id {
			n++
		}
	}
	return n
}

// Picks is the nodes that have ports, in the state's order.
func (m *Manager) Picks() []Pick {
	return append([]Pick(nil), m.State().Picks...)
}

// standinsFor is the state's standins by the pick's key, for the plan: a
// standin whose pick has no port any more is left out, and so is one whose
// node the state doesn't carry.
func standinsFor(s State) map[string]Pick {
	out := standinsOf(s)
	if len(out) == 0 {
		return nil
	}
	keep := make(map[string]Pick, len(out))
	for _, p := range s.Picks {
		if by, ok := out[keyOf(p.Sub, p.Node)]; ok {
			keep[keyOf(p.Sub, p.Node)] = by
		}
	}
	if len(keep) == 0 {
		return nil
	}
	return keep
}

// SetPicks gives the picks' nodes their ports, saves them, and starts the
// kernel on them. A node picked for the first time is measured once: that
// is the one the user is deciding about.
func (m *Manager) SetPicks(ctx context.Context, picks []Pick) (*Plan, error) {
	picks = normalizePicks(picks)
	m.mu.Lock()
	s := m.state
	was := make(map[string]bool, len(s.Picks))
	for _, p := range s.Picks {
		was[keyOf(p.Sub, p.Node)] = true
	}
	s.Picks = picks
	s.pruneStandins()
	if err := SaveState(s); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.state = s
	plan, err := m.startLocked(ctx)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var added []Pick
	for _, p := range picks {
		if !was[keyOf(p.Sub, p.Node)] {
			added = append(added, p)
		}
	}
	if len(added) > 0 {
		m.Test(added)
	}
	return plan, nil
}

// normalizePicks is picks without blanks or repeats, trimmed.
func normalizePicks(picks []Pick) []Pick {
	out := make([]Pick, 0, len(picks))
	seen := make(map[string]bool, len(picks))
	for _, p := range picks {
		p.Sub, p.Node = strings.TrimSpace(p.Sub), strings.TrimSpace(p.Node)
		if p.Node == "" {
			continue
		}
		key := keyOf(p.Sub, p.Node)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return out
}

// Starting is whether a start is under way: the kernel is being restarted
// on a new plan, and its ports answer again when it ends (Restarting is
// what the page reads).
func (m *Manager) Starting() bool { return m.starting.Load() }

// Running is the plan the kernel runs, nil when it isn't up.
func (m *Manager) Running() *Plan {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runningLocked()
}

// runningLocked is Running under the lock its caller holds.
func (m *Manager) runningLocked() *Plan {
	if m.kernel == nil || !m.kernel.Running() {
		return nil
	}
	return m.kernel.Plan()
}

// Start plans a port for every node the user picked, and starts a kernel on
// it from the copies kept of the subscriptions: a start is not a fetch, so
// ticking a node doesn't ask every vendor for its list. A kernel already
// running is stopped: one process serves one plan.
//
// No node picked starts the kernel with no listener: it runs, carries
// nothing, and the page says what it still needs.
func (m *Manager) Start(ctx context.Context) (*Plan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.startLocked(ctx)
}

func (m *Manager) startLocked(ctx context.Context) (*Plan, error) {
	if m.retired.Load() {
		// a start asked for after the plugin went, or after another
		// manager took its place: its kernel would be one nobody owns
		return nil, errNotServed
	}
	m.starting.Store(true)
	defer m.starting.Store(false)
	s := m.state
	merged := Merge(m.docs(s))
	// a port whose node stopped answering is pinned to the node that serves
	// it now (Standin), and one whose pick is gone is the page's to fix
	serve := standinsFor(s)
	plan, err := merged.PlanServed(s.Picks, nil, serve)
	if err != nil {
		// a picked node the list no longer has is the page's to fix, and
		// not a reason to leave the kernel down: it runs on what is left
		m.log.Printf("kernel: %v; starting on the nodes it still has", err)
		if plan, err = merged.PlanServed(keptPicks(merged, s.Picks), nil, serve); err != nil {
			return nil, err
		}
	}
	// refused before it runs: mihomo's own -t, so that a vendor's broken
	// node is a message here, not a kernel that starts and fails every
	// request through one of its ports
	binary, err := ensureFn(ctx)
	if err != nil {
		return nil, err
	}
	if err := testConfigFn(ctx, binary, plan); err != nil {
		return nil, err
	}
	m.stopLocked()
	k, err := Start(ctx, binary, plan, 20*time.Second)
	if err != nil {
		return nil, err
	}
	m.kernel = k
	// the address each account holds is made from the plan, at every
	// start: a port that moved is followed here, never left pointing
	// at a node the account wasn't bound to
	if _, err := m.applyBindsLocked(plan); err != nil {
		m.log.Printf("kernel: %v", err)
	}
	return plan, nil
}

// Reload starts the kernel on the state as it is now, if it is running: a
// change to the subscriptions is what the running kernel must be told.
func (m *Manager) Reload(ctx context.Context) (*Plan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.kernel == nil {
		return nil, nil
	}
	return m.startLocked(ctx)
}

// keptPicks is picks limited to those sub has: a picked node a rewritten
// subscription dropped is left out, so the kernel still starts on the rest.
func keptPicks(sub *Subscription, picks []Pick) []Pick {
	out := make([]Pick, 0, len(picks))
	for _, p := range picks {
		if _, ok := sub.node(p); ok {
			out = append(out, p)
		}
	}
	return out
}

// Stop ends the kernel, and the test it was measuring through.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked()
}

func (m *Manager) stopLocked() {
	if m.run != nil {
		m.run.cancel()
		m.run = nil
	}
	if m.kernel != nil {
		if !m.kernel.Stop() {
			// what didn't end is ended by the next start, which ends
			// what no live magpie owns (clearPorts)
			m.log.Printf("kernel: a kernel didn't end within %s; the next start ends what it left", stopWait)
		}
		m.kernel = nil
	}
}

// Refresh fetches the subscription id again — every enabled one with id ""
// — and starts the kernel on what it reads, keeping the ports the names
// give: a node picked before keeps its port. A vendor that refuses keeps
// the copy kept of it, which is what the kernel then starts from, and its
// error is answered beside whatever the rest did.
func (m *Manager) Refresh(ctx context.Context, id string) (*Plan, error) {
	s := m.State()
	var targets []Source
	for _, src := range s.Subscriptions {
		// a local file has nothing to fetch: it is the user's own, changed
		// by importing it again (ImportSource)
		if !src.Enabled || src.URL == "" || (id != "" && src.ID != id) {
			continue
		}
		targets = append(targets, src)
	}
	if len(targets) == 0 {
		if id != "" {
			for _, src := range s.Subscriptions {
				if src.ID != id {
					continue
				}
				if src.URL == "" {
					return nil, errors.New("a local file is imported again, not fetched")
				}
				return nil, errors.New("that subscription is turned off")
			}
			return nil, errors.New("that subscription isn't there")
		}
		for _, src := range s.Subscriptions {
			if src.Enabled && src.URL == "" {
				return nil, errors.New("a local file is imported again, not fetched")
			}
		}
		return nil, errors.New("no subscription is turned on")
	}
	// the fetch runs without the lock: a vendor that is slow must not hold
	// the page's reads, which is how it is drawn
	var firstErr error
	read := map[string]time.Time{}
	failed := map[string]string{}
	for _, src := range targets {
		if _, err := Fetch(ctx, src.ID, src.URL, src.Header); err != nil {
			failed[src.ID] = err.Error()
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", labelOf(src), err)
			}
			continue
		}
		read[src.ID] = time.Now()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	subs := append([]Source(nil), m.state.Subscriptions...)
	for i := range subs {
		if at, ok := read[subs[i].ID]; ok {
			subs[i].FetchedAt, subs[i].Err = at, ""
			// what was measured is of the list before this one
			m.forget(subs[i].ID)
		} else if why, ok := failed[subs[i].ID]; ok {
			subs[i].Err = why
		}
	}
	s = m.state
	s.Subscriptions = subs
	// a node the new list dropped is no longer bound: the accounts bound
	// to it are the page's to say so
	s.Picks = keptPicks(Merge(m.docs(s)), s.Picks)
	s.pruneStandins()
	if err := SaveState(s); err != nil {
		return nil, err
	}
	m.state = s
	// a fetch is a fetch: a kernel that isn't running isn't started by one
	// (a fetch happens before anything is picked on a new setup), and one
	// that is running restarts on the nodes the new list kept
	if m.kernel == nil {
		return nil, firstErr
	}
	plan, err := m.startLocked(ctx)
	if err != nil {
		return nil, err
	}
	return plan, firstErr
}

// Stale says whether a subscription is due a fetch: one turned on whose
// list was last read a day ago, or never. It is what magpie's start
// refreshes in the background, so that a vendor's list is not a week old
// by the time a node is picked from it.
func (m *Manager) Stale() bool {
	s := m.State()
	for _, src := range s.Subscriptions {
		// a local file is never fetched, so it is never due one
		if !src.Enabled || src.URL == "" {
			continue
		}
		if src.FetchedAt.IsZero() || time.Since(src.FetchedAt) > fetchedEvery {
			return true
		}
	}
	return false
}

// refreshEvery is how long WatchRefresh waits for the next online
// subscription to come due before looking again.
var refreshEvery = 24 * time.Hour

// WatchRefresh keeps online subscriptions fresh while magpie runs: it
// waits until one is due (fetchedEvery since its last read, at most
// refreshEvery), checks Stale and fetches them again. A subscription
// turned off or imported from a local file is never due and is never
// fetched. It returns when ctx is done.
func (m *Manager) WatchRefresh(ctx context.Context) {
	var retry time.Time
	for {
		wait := m.nextRefresh()
		if wait <= 0 {
			if left := time.Until(retry); left > 0 {
				wait = left
			}
		}
		if !waitCtx(ctx, wait) {
			return
		}
		if !m.Stale() {
			retry = time.Time{}
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		_, err := m.Refresh(rctx, "")
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			m.log.Printf("kernel: a subscription wasn't read: %v", err)
		}
		if m.Stale() {
			// a vendor that refused or hung leaves the list due: try it
			// again after a day instead of in a tight loop
			retry = time.Now().Add(refreshEvery)
		} else {
			retry = time.Time{}
		}
	}
}

// nextRefresh is how long WatchRefresh waits before looking again: until
// the next turned-on online subscription is due, or refreshEvery when none
// is. A local file and a turned-off subscription are skipped.
func (m *Manager) nextRefresh() time.Duration {
	wait := refreshEvery
	for _, src := range m.State().Subscriptions {
		if !src.Enabled || src.URL == "" {
			continue
		}
		if src.FetchedAt.IsZero() {
			return 0
		}
		d := time.Until(src.FetchedAt.Add(fetchedEvery))
		if d <= 0 {
			return 0
		}
		if d < wait {
			wait = d
		}
	}
	return wait
}

// waitCtx waits d, or until ctx is done: false when ctx ended first.
func waitCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// forget drops what was measured through one subscription's nodes: its
// list may be a different one now.
func (m *Manager) forget(id string) {
	for key := range m.tests {
		if strings.HasPrefix(key, id+"\n") || (id == "" && !strings.Contains(key, "\n"+"")) {
			// keep the entries of other subscriptions: their keys start
			// with their own ids
			if id != "" || !strings.Contains(key, "\n") {
				delete(m.tests, key)
			}
		}
	}
}

// Test measures the delay through each pick, in the background: a page
// testing a vendor's eighty nodes can't wait on one request, and the
// results land one by one. It answers whether a run started; one already
// going is left to finish.
func (m *Manager) Test(picks []Pick) bool {
	picks = normalizePicks(picks)
	m.mu.Lock()
	k := m.kernel
	if m.run != nil || k == nil || len(picks) == 0 {
		m.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &testRun{total: len(picks), left: len(picks), cancel: cancel}
	m.run = run
	m.mu.Unlock()
	go m.runTests(ctx, k, picks, run)
	return true
}

// runTests measures the picks a few at a time, recording each as it lands.
func (m *Manager) runTests(ctx context.Context, k *Kernel, picks []Pick, run *testRun) {
	defer run.cancel()
	plan := k.Plan()
	sem := make(chan struct{}, testWorkers)
	var wg sync.WaitGroup
	for _, p := range picks {
		select {
		case <-ctx.Done():
		case sem <- struct{}{}:
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(p Pick) {
			defer wg.Done()
			defer func() { <-sem }()
			m.record(p, m.measure(ctx, k, plan, p))
		}(p)
	}
	wg.Wait()
	m.mu.Lock()
	if m.run == run {
		m.run = nil
	}
	m.mu.Unlock()
}

// measure is one node's delay, or why there is none: a node the running
// kernel doesn't carry can't be measured until it is started again.
func (m *Manager) measure(ctx context.Context, k *Kernel, plan *Plan, p Pick) Test {
	t := Test{At: time.Now()}
	proxy, ok := plan.Proxies[p]
	if !ok {
		t.Err = "the kernel isn't carrying that node: start it again"
		return t
	}
	ms, err := probeFn(ctx, k, proxy)
	if err != nil {
		t.Err = err.Error()
		return t
	}
	t.Ms = ms
	return t
}

func (m *Manager) record(p Pick, t Test) {
	m.mu.Lock()
	m.tests[keyOf(p.Sub, p.Node)] = t
	if m.run != nil && m.run.left > 0 {
		m.run.left--
	}
	m.mu.Unlock()
}

// Testing is the test in progress, nil when none is.
func (m *Manager) Testing() *TestRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run == nil {
		return nil
	}
	return &TestRun{Total: m.run.total, Left: m.run.left}
}

func (m *Manager) testsSnapshot() map[string]Test {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]Test, len(m.tests))
	for k, v := range m.tests {
		out[k] = v
	}
	return out
}
