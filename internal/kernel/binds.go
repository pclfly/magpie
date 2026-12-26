package kernel

import (
	"errors"
	"sort"
	"strings"
)

// BindingStore connects a manager to the application's proxy persistence.
// The owner supplies it when creating the manager. The kernel package never
// reads provider configuration or installs process-wide persistence callbacks.
type BindingStore interface {
	WriteAccountProxy(Bind, string) error
	WriteProviderProxy(id, addr string) error
	ProviderExists(id string) bool
	// AccountExists says whether the provider still holds the account or
	// key the bind names: a key its KeyList has, or an account its logins
	// have. A bind left behind by a removed or replaced key is no account
	// any page can show, and no request can use it.
	AccountExists(provider, user, key string) bool
	AccountProxies() []AccountProxy
}

// Option configures one manager before it starts serving requests.
type Option func(*Manager)

// WithBindings gives this manager its proxy persistence adapter.
func WithBindings(store BindingStore) Option {
	return func(m *Manager) { m.bindings = store }
}

// ErrNoWriter means the manager has no proxy persistence adapter.
var ErrNoWriter = errors.New("no providers' file to write a bind to")

// WriteAccountProxy persists an account's proxy through this manager's adapter.
// An empty address restores the provider's proxy choice.
func (m *Manager) WriteAccountProxy(b Bind, addr string) error {
	if m.bindings == nil {
		return ErrNoWriter
	}
	return m.bindings.WriteAccountProxy(b, addr)
}

// WriteProviderProxy persists a provider's own proxy through the adapter.
func (m *Manager) WriteProviderProxy(id, addr string) error {
	if m.bindings == nil {
		return ErrNoWriter
	}
	return m.bindings.WriteProviderProxy(id, addr)
}

// NodeForAddress is the pick whose port addr is, and whether the running
// kernel listens there: what a sign-in through a node is kept as, so the
// account follows that node when the port it is given moves.
func NodeForAddress(addr string) (Pick, bool) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return Pick{}, false
	}
	m := Current()
	if m == nil {
		return Pick{}, false
	}
	plan := m.Running()
	if plan == nil {
		return Pick{}, false
	}
	for _, b := range plan.Bindings {
		if strings.EqualFold(b.ProxyAddress(), addr) {
			return Pick{Sub: b.Sub, Node: b.Node}, true
		}
	}
	return Pick{}, false
}

// AccountProxy is one account's or key's proxy as the providers' file holds
// it: what a sign-in through a node leaves there, and what the kernel takes
// up as a bind by the node's name (adoptBinds).
type AccountProxy struct {
	Provider string
	// User is the account's name in lower case, as AccountProxies keeps a
	// subscription's accounts; Key the key's id, as it keeps a key. One of
	// the two is set.
	User string
	Key  string
	Addr string
}

// adoptBinds takes up as binds the accounts whose proxy is one of the plan's
// nodes and that have no bind yet: a sign-in through a node writes its port
// to providers.json, and from then on the account follows that node by name
// (ApplyBinds), not by a port that a subscription re-added would move.
func (m *Manager) adoptBindsLocked(plan *Plan) {
	if m.bindings == nil || plan == nil || len(plan.Bindings) == 0 {
		return
	}
	have := make(map[bindKey]bool, len(m.state.Binds))
	for _, b := range m.state.Binds {
		have[b.key()] = true
	}
	byAddr := make(map[string]Binding, len(plan.Bindings))
	for _, b := range plan.Bindings {
		byAddr[strings.ToLower(b.ProxyAddress())] = b
	}
	added := false
	for _, a := range m.bindings.AccountProxies() {
		at, ok := byAddr[strings.ToLower(strings.TrimSpace(a.Addr))]
		if !ok {
			continue
		}
		b := Bind{Provider: a.Provider, User: a.User, Key: a.Key, Sub: at.Sub, Node: at.Node}
		if have[b.key()] {
			continue
		}
		have[b.key()] = true
		m.state.Binds = append(m.state.Binds, b)
		added = true
	}
	if !added {
		return
	}
	sort.SliceStable(m.state.Binds, func(i, j int) bool { return lessBind(m.state.Binds[i], m.state.Binds[j]) })
	if err := SaveState(m.state); err != nil {
		m.log.Printf("kernel: keeping the accounts' nodes: %v", err)
	}
}

// SetBind records that an account or key goes out through a node, replacing
// the node it was bound to before, and answers the binds now kept. What is
// written to the providers' file is the address the plan gives that node,
// at every start: the record is the name, never the port.
func (m *Manager) SetBind(b Bind) ([]Bind, error) {
	if b.Provider == "" || (b.User == "" && b.Key == "") || b.Node == "" {
		return nil, errors.New("a bind needs a provider, an account or key, and a node")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	k := b.key()
	out := make([]Bind, 0, len(s.Binds)+1)
	replaced := false
	for _, cur := range s.Binds {
		if cur.key() == k {
			if !replaced {
				out = append(out, b)
				replaced = true
			}
			continue
		}
		out = append(out, cur)
	}
	if !replaced {
		out = append(out, b)
	}
	sort.SliceStable(out, func(i, j int) bool { return lessBind(out[i], out[j]) })
	s.Binds = out
	if err := SaveState(s); err != nil {
		return nil, err
	}
	m.state = s
	return out, nil
}

// ClearBind takes an account's or key's node away, so that it follows its
// provider's proxy again, and answers the binds now kept.
func (m *Manager) ClearBind(provider, user, key string) ([]Bind, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := (Bind{Provider: provider, User: user, Key: key}).key()
	s := m.state
	out := make([]Bind, 0, len(s.Binds))
	for _, cur := range s.Binds {
		if cur.key() != k {
			out = append(out, cur)
		}
	}
	if len(out) == len(s.Binds) {
		return s.Binds, nil
	}
	s.Binds = out
	if err := SaveState(s); err != nil {
		return nil, err
	}
	m.state = s
	return out, nil
}

// Binds are which node each account or key goes out through, as kept.
func (m *Manager) Binds() []Bind {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Bind(nil), m.state.Binds...)
}

// ApplyBinds writes every bind's address into the providers' file from the
// plan, and answers the binds the plan can't carry: a node the user
// unpicked, or one its vendor dropped. Their address is left as it is,
// which fails the account's requests rather than sending them out through
// another node.
func (m *Manager) ApplyBinds(plan *Plan) (stale []Bind, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.applyBindsLocked(plan)
}

func (m *Manager) applyBindsLocked(plan *Plan) (stale []Bind, err error) {
	if m.bindings == nil {
		if len(m.state.Binds) == 0 {
			return nil, nil
		}
		return nil, ErrNoWriter
	}
	m.adoptBindsLocked(plan)
	m.dropGoneBindsLocked()
	for _, b := range m.state.Binds {
		binding, ok := plan.BindingFor(b.Sub, b.Node)
		if !ok {
			stale = append(stale, b)
			continue
		}
		if err := m.WriteAccountProxy(b, binding.ProxyAddress()); err != nil {
			// one account that can't be written is said and the rest go
			// on: a file magpie can't write must not leave every other
			// account unbound
			m.log.Printf("kernel: %s's proxy: %v", b.Provider, err)
			continue
		}
	}
	return stale, nil
}

// dropGoneBindsLocked takes out of the state the binds of providers,
// accounts or keys that are gone: nothing could write their address since
// the provider no longer holds them, and the page has no account row to
// show them on — so they would only count as accounts using a node that
// nobody can find. A provider that is switched off is still there, and its
// binds wait for it.
func (m *Manager) dropGoneBindsLocked() {
	if m.bindings == nil || len(m.state.Binds) == 0 {
		return
	}
	kept := make([]Bind, 0, len(m.state.Binds))
	gone := map[string]bool{}
	dropped := 0
	for _, b := range m.state.Binds {
		if !m.bindings.ProviderExists(b.Provider) {
			gone[b.Provider] = true
			continue
		}
		if !m.bindings.AccountExists(b.Provider, b.User, b.Key) {
			dropped++
			continue
		}
		kept = append(kept, b)
	}
	if len(gone) == 0 && dropped == 0 {
		return
	}
	m.state.Binds = kept
	if err := SaveState(m.state); err != nil {
		m.log.Printf("kernel: taking out the binds of providers, accounts or keys that are gone: %v", err)
		return
	}
	if len(gone) > 0 {
		names := make([]string, 0, len(gone))
		for id := range gone {
			names = append(names, id)
		}
		sort.Strings(names)
		m.log.Printf("kernel: took out the binds of %s: the provider is gone", strings.Join(names, ", "))
	}
	if dropped > 0 {
		m.log.Printf("kernel: took out %d binds of accounts or keys their provider no longer holds", dropped)
	}
}

// lessBind orders binds as the page lists them: by provider, then the
// account's name or the key's.
func lessBind(a, b Bind) bool {
	if a.Provider != b.Provider {
		return a.Provider < b.Provider
	}
	if (a.User == "") != (b.User == "") {
		return a.User != ""
	}
	if a.User != b.User {
		return a.User < b.User
	}
	return a.Key < b.Key
}
