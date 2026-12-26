// Package nodebinds adapts the node manager's binding store to magpie's
// provider configuration. The plugin supplies this adapter at construction.
package nodebinds

import (
	"errors"
	"maps"
	"strings"

	"github.com/yetone/magpie/internal/kernel"
	"github.com/yetone/magpie/internal/provider"
)

// Store persists node addresses through the provider package's public API.
// It has no initialization side effects or manager of its own.
type Store struct{}

var _ kernel.BindingStore = Store{}

func (Store) ProviderExists(id string) bool {
	_, err := provider.Find(id)
	return err == nil
}

// AccountExists says whether the provider still holds the bind's key or
// signed-in account. A provider of keys has the key by KeyID; its accounts
// are the logins the provider lists. A provider with neither an account nor
// a key is unknown, not gone, and its binds are kept.
func (Store) AccountExists(id, user, key string) bool {
	p, err := provider.Find(id)
	if err != nil {
		return false
	}
	if key != "" {
		for _, k := range p.KeyList() {
			if k.ID == key {
				return true
			}
		}
		return false
	}
	if user == "" {
		return false
	}
	if p.Account == nil {
		// a provider of keys has no user-keyed account to match; one with
		// no keys at all can't be told from an account provider whose
		// sign-in couldn't be read, so keep the bind
		return len(p.KeyList()) == 0
	}
	for _, u := range p.AccountRefs() {
		if strings.EqualFold(u, user) {
			return true
		}
	}
	return false
}

func (Store) WriteProviderProxy(id, addr string) error {
	p, err := provider.Find(id)
	if err != nil {
		return err
	}
	p.Proxy = strings.TrimSpace(addr)
	if err := provider.Save(*p); err != nil {
		return err
	}
	if p.Account != nil && p.Account.Agent == "claude" {
		provider.ProxyEdited()
	}
	return nil
}

func (Store) WriteAccountProxy(b kernel.Bind, addr string) error {
	p, err := provider.Find(b.Provider)
	if err != nil {
		return err
	}
	key := strings.ToLower(strings.TrimSpace(b.User))
	if b.Key != "" {
		// Keys already use their fingerprint as the id in AccountProxies.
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
	if err := provider.Save(*p); err != nil {
		return err
	}
	if p.Account != nil && p.Account.Agent == "claude" {
		provider.ProxyEdited()
	}
	return nil
}

func (Store) AccountProxies() []kernel.AccountProxy {
	out := []kernel.AccountProxy{}
	for _, p := range provider.All() {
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
