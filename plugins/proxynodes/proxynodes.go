// Package proxynodes is the Proxy nodes page: the Clash subscriptions the
// user added, their nodes, the kernel that carries them, and the port each
// account or key goes out through.
//
// While the user has a node picked, it stays on. It is the one owner of
// the kernel's process (internal/kernel): Apply starts it, when
// kernel.json says so (autoStart) or the page asks, and OnDispose stops
// it, so turning the plugin off ends the kernel with it. What the kernel
// carries reaches an account through Provider.AccountProxies, which is
// the gateway's own proxy choice and not this plugin's: off, an account
// bound to a port of a kernel that isn't running fails as any dead proxy
// does, and the page says so.
package proxynodes

import (
	"context"
	"log"
	"time"

	"github.com/yetone/magpie/internal/kernel"
	"github.com/yetone/magpie/internal/nodebinds"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/pluginrt"
)

func init() {
	pluginrt.Register(pluginrt.Manifest{
		ID: "proxynodes", API: "^1", Requires: []string{"window", "settings", "providers"},
		Name: "Proxy nodes", Sub: "Clash subscriptions' nodes, the kernel that carries them, and the port each account or key goes out through",
		Opens: "providers",
		One:   "1 node picked", Many: "{n} nodes picked",
		InUse:  InUse,
		Parts:  []pluginrt.Part{{Slot: "nav.page", Key: "proxynodes"}},
		Client: []string{"i18n.js", "proxynodes.css", "client.js"},
		Apply: func(c *pluginrt.Ctx) error {
			m := kernel.New(kernel.WithBindings(nodebinds.Store{}))
			c.OnDispose(m.Stop)
			// the gate answers the function that takes this manager out:
			// dropped, a disposed plugin still hands its manager to the
			// page, and a manager nothing serves can start a kernel that
			// nobody owns
			c.OnDispose(kernel.Serve(m))
			// the ports are kept answering while magpie runs: a node that
			// stops answering hands its port to one that does
			// (kernel.WatchHealth)
			ctx, stop := context.WithCancel(context.Background())
			c.OnDispose(stop)
			go m.WatchHealth(ctx)
			// a command that does its work and ends starts no kernel: it
			// would leave one holding the ports behind it, beside the
			// running magpie's, with nothing to stop it — the rule the
			// plugin host follows too (#7146)
			if !plugin.ServesPages() {
				return nil
			}
			// the kernel the user asked to start with magpie, and the timer
			// that keeps online subscriptions fresh while magpie runs: a
			// vendor that is slow, or down, mustn't hold up the window, and
			// the work outlives whatever asked for it
			go func() {
				if m.State().AutoStart {
					// of the plugin's own context, so that a start under way
					// when the plugin goes ends with it
					ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
					// a subscription last read more than a day ago is fetched
					// again before the kernel starts on it: a vendor's list
					// meant to be a day old at most, and a vendor that is down
					// keeps the copy kept of it, so the start goes ahead either
					// way
					if m.Stale() {
						if _, err := m.Refresh(ctx, ""); err != nil {
							log.Printf("proxynodes: a subscription wasn't read: %v", err)
						}
					}
					_, err := m.Start(ctx)
					cancel()
					if err != nil {
						log.Printf("proxynodes: the kernel didn't start: %v", err)
					} else {
						// the nodes that carry accounts are measured once they are
						// up: what a node's delay says is worth knowing without a
						// click
						m.Test(m.Picks())
					}
				}
				// online subscriptions are fetched again once a day while
				// magpie runs; a local file is never fetched
				// (kernel.WatchRefresh)
				m.WatchRefresh(ctx)
			}()
			return nil
		},
	})
}

// InUse counts the nodes the user picked, which are the ones the kernel
// listens for; a state that can't be read is not known, so it stays on.
func InUse() (int, error) {
	s, ok, err := kernel.LoadState()
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	return len(s.Picks), nil
}
