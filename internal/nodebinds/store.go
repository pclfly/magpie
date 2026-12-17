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
