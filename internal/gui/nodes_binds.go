package gui

import "github.com/yetone/magpie/internal/kernel"

// bindInfo is one bind as the page draws it: which account or key, and the
// node it goes out through.
type bindInfo struct {
	Provider string `json:"provider"`
	User     string `json:"user,omitempty"`
	Key      string `json:"key,omitempty"`
	Sub      string `json:"sub,omitempty"`
	Node     string `json:"node"`
	// Stale says the running plan can't carry its node: the account's
	// address is still the one its node had, so its requests fail rather
	// than going out through another node.
	Stale bool `json:"stale,omitempty"`
	// Address is the proxy the account holds now, when it isn't the
	// plan's: what a stale bind left behind.
	Address string `json:"address,omitempty"`
}

// nodeBinds is the binds kept, each marked with whether the running plan
// carries its node.
func nodeBinds(m *kernel.Manager, plan *kernel.Plan) []bindInfo {
	binds := m.Binds()
	if len(binds) == 0 {
		return nil
	}
	out := make([]bindInfo, 0, len(binds))
	for _, b := range binds {
		row := bindInfo{Provider: b.Provider, User: b.User, Key: b.Key, Sub: b.Sub, Node: b.Node}
		if _, ok := plan.BindingFor(b.Sub, b.Node); !ok {
			row.Stale = true
		}
		out = append(out, row)
	}
	return out
}
