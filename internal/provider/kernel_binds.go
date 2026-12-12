package provider

import (
	"errors"
	"maps"
	"strings"

	"github.com/yetone/magpie/internal/kernel"
)

// The kernel knows which node an account or key goes out through, by name;
// what providers.json keeps for it is the address the kernel's plan gives
// that node, written again at every start (kernel.ApplyBinds). So a port
// that moves -- a subscription re-added under another id, a node renamed by
// its vendor -- never leaves an account pointing at a port another node
// took. It is set here because this file is the providers' own.
func init() {
	kernel.AccountProxyWrite = writeAccountProxy
	kernel.AccountProxies = accountProxies
	kernel.ProviderProxyWrite = writeProviderProxy
	kernel.ProviderExists = providerExists
}

// providerExists is kernel.ProviderExists: whether providers.json has a
// provider of that id, on or off. A bind of a provider that is gone can
// never be written, so the kernel takes it out of its state at the next
// start rather than asking for it again every time.
func providerExists(id string) bool {
	_, err := Find(id)
	return err == nil
}

// writeProviderProxy is kernel.ProviderProxyWrite: a provider's own row set
// to addr — the Proxy line its editor shows, which its accounts and keys go
// through when they have none of their own — or back to the settings' proxy
// with "". A node's address is written here as the editor's Custom would be,
// so the row and the page say the same thing.
func writeProviderProxy(id, addr string) error {
	p, err := Find(id)
	if err != nil {
		return err
	}
	p.Proxy = strings.TrimSpace(addr)
	if err := Save(*p); err != nil {
		return err
	}
	// Claude Code's settings.json holds the address, never the choice: a
	// provider's row set here is written there as the editor's save does
	if p.Account != nil && p.Account.Agent == "claude" {
		ProxyEdited()
	}
	return nil
}

// writeAccountProxy is kernel.AccountProxyWrite: the account's or key's
// proxy in providers.json set to addr, or taken out with "" (it follows the
// provider's own again).
func writeAccountProxy(b kernel.Bind, addr string) error {
	p, err := Find(b.Provider)
	if err != nil {
		return err
	}
	// the account by its name as the accounts list has it, in lower case; a
	// key by the id its list gives it, which is a fingerprint already:
	// hashing it again wrote under an id no key has, and Save dropped the
	// entry, so a key bound to a node looked bound and went out through
	// nothing
	key := strings.ToLower(strings.TrimSpace(b.User))
	if b.Key != "" {
		key = b.Key
	}
	if key == "" {
		return errors.New("a bind needs an account or a key")
	}
	own := maps.Clone(p.AccountProxies)
	if own == nil {
		own = map[string]string{}
	}
	if addr = strings.TrimSpace(addr); addr == "" {
		delete(own, key)
	} else {
		own[key] = addr
	}
	if len(own) == 0 {
		own = nil
	}
	p.AccountProxies = own
	if err := Save(*p); err != nil {
		return err
	}
	// Claude Code's own env holds an address, never the choice: an account
	// bound here has it written again, as the editor's save does
	if p.Account != nil && p.Account.Agent == "claude" {
		ProxyEdited()
	}
	return nil
}

// accountProxies is kernel.AccountProxies: every account's and key's proxy
// as providers.json keeps it, so the kernel takes up the ones that are one
// of its nodes as a bind by the node's name. A subscription's are its
// accounts, by name in lower case; a provider of the user's are its keys, by
// the id their list gives them.
func accountProxies() []kernel.AccountProxy {
	out := []kernel.AccountProxy{}
	for _, p := range All() {
		for k, v := range p.AccountProxies {
			if strings.TrimSpace(v) == "" {
				continue
			}
			a := kernel.AccountProxy{Provider: p.ID, Addr: v}
			if p.Account != nil {
				a.User = k
			} else {
				a.Key = k
			}
			out = append(out, a)
		}
	}
	return out
}
