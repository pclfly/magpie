package kernel

import (
	"errors"
	"sync"
)

// The gate: the manager is the one the Proxy nodes plugin put in place
// while it is on (Serve), and the API and the page reach the kernel
// through it alone. Off, there is nothing: an account bound to a port of
// a kernel nobody serves fails as any dead proxy does, which is what
// turning the plugin off means.
var (
	gateMu       sync.RWMutex
	served       *Manager
	errNotServed = errors.New("the Proxy nodes plugin is off")
)

// Serve puts m in place as the kernel's manager, and answers the function
// that takes it out: the plugin's OnDispose. A second Serve replaces the
// first, which stops as it is replaced (the plugin restarted). A manager
// taken out is retired: it starts no kernel after that, whatever still
// asks it to — a start that was under way when the plugin went, or a
// health round of a manager nothing serves any more.
func Serve(m *Manager) (remove func()) {
	gateMu.Lock()
	was := served
	served = m
	gateMu.Unlock()
	if was != nil && was != m {
		was.retire()
		was.Stop()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			m.retire()
			gateMu.Lock()
			if served == m {
				served = nil
			}
			gateMu.Unlock()
		})
	}
}

// Current is the manager in place, or nil when the plugin is off.
func Current() *Manager {
	gateMu.RLock()
	defer gateMu.RUnlock()
	return served
}

// Served is the manager in place, or errNotServed: what the API answers
// with when the plugin is off, rather than a kernel it can't stop.
func Served() (*Manager, error) {
	if m := Current(); m != nil {
		return m, nil
	}
	return nil, errNotServed
}
