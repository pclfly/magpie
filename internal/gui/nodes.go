package gui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/kernel"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// The Proxy nodes page's API: the subscriptions' nodes, the kernel that
// carries them, binding an account or a key to one node's port, and
// testing a node's delay.
//
// Everything here goes through kernel.Served: off, the plugin's manager is
// gone and the routes say so, since a kernel nobody serves must not be
// started or stopped by a page open on a stale list.

// maxBindBody is the largest body a bind takes: the page sends every account
// it ticked in one write, and a subscription's hundred accounts are an
// ordinary list. 8 KiB held about ninety of them and refused the rest with
// "http: request body too large" (2026-11-18); a target is some 200 bytes at
// its longest, so this holds several thousand in one write.
const maxBindBody = 1 << 20

// maxImportBody is the largest body a subscription's write takes: an import
// sends a document the user picked, which the kernel keeps at 8 MiB, and
// JSON writes a newline — half a YAML file — as two bytes.
const maxImportBody = 24 << 20

// nodesState is what the page draws: the subscriptions, their nodes and
// the kernel.
type nodesState struct {
	// Version is the kernel release magpie fetches, and Supported whether
	// this computer has a build of it.
	Version   string `json:"version"`
	Supported bool   `json:"supported"`
	// Downloaded says whether the kernel is on disk already.
	Downloaded bool `json:"downloaded"`
	// Subscriptions are the vendors' lists, each with its node count, how
	// many of its nodes have a port, and what is wrong with it.
	Subscriptions []kernel.SubInfo `json:"subscriptions"`
	// Nodes are every node the subscriptions turned on list, with the port
	// each picked one has and the last test of it.
	Nodes []kernel.NodeInfo `json:"nodes"`
	// Running says whether the kernel is up, and Testing the test going on
	// now (the page reads it again while there is one). Starting says a
	// start is under way: a pick, a node turned off or the kernel's own
	// button restarts it, which takes as long as the slowest port needs to
	// answer, and the page says so rather than showing it stopped.
	Running   bool            `json:"running"`
	Starting  bool            `json:"starting,omitempty"`
	AutoStart bool            `json:"autoStart"`
	Testing   *kernel.TestRun `json:"testing,omitempty"`
	// FetchedAt is when any subscription was last read, and Error why the
	// kernel isn't up.
	FetchedAt string `json:"fetchedAt,omitempty"`
	Error     string `json:"error,omitempty"`
	// Binds are which node each account or key goes out through, by name,
	// with Stale for those the running plan can't carry (a node unpicked, or
	// dropped by its vendor): their address is left as it was, so the page
	// can say which account is stranded and on which node it used to go. A
	// port served by a standin is carried: Standin isn't stale.
	Binds []bindInfo `json:"binds,omitempty"`
	// Note is why the list is empty, as a reason the page says in its own
	// words: "no-subscription" (nothing is set up) or "nothing-fetched" (a
	// subscription is there, its list isn't).
	Note string `json:"note,omitempty"`
}

func nodesRoutes(mux *http.ServeMux) {
	// the page's state: the subscriptions, the nodes, the kernel, the test
	mux.HandleFunc("GET /api/nodes", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			writeJSON(rw, nodesState{Version: kernel.Version, Error: err.Error()})
			return
		}
		// a start holds the manager's lock from the plan to the last port
		// answering, up to 20s: a read that waited on it would show the
		// page nothing for that long, so it is answered with what was
		// drawn last, marked as starting, and the page reads again
		if m.Starting() {
			if st, ok := startingDrawing(); ok {
				writeJSON(rw, st)
				return
			}
		}
		writeJSON(rw, nodesDrawing(m, nil, ""))
	})
	// a subscription saved, deleted, turned on or off, or fetched again
	mux.HandleFunc("POST /api/nodes/subscription", handleNodesSubscription)
	// which nodes are picked: the ports they get, and the kernel restarted
	// on the new plan
	mux.HandleFunc("POST /api/nodes/picked", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct {
			Picks []kernel.Pick `json:"picks"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 64<<10)).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		plan, err := m.SetPicks(r.Context(), in.Picks)
		if err != nil {
			writeJSON(rw, nodesDrawing(m, nil, err.Error()))
			return
		}
		writeJSON(rw, nodesDrawing(m, plan, ""))
	})
	// the kernel up or down, as the page's button says
	mux.HandleFunc("POST /api/nodes/kernel", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct {
			Action string `json:"action"` // start, stop, restart
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 4<<10)).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		switch in.Action {
		case "stop":
			m.Stop()
			writeJSON(rw, nodesDrawing(m, nil, ""))
		case "start", "restart":
			// a restart is a start: the one kernel is stopped as the new
			// plan is made, so the listeners and the control interface are
			// made again — what a subscription's words or a node turned off
			// needs, and what a kernel spoken to the wrong vendor does
			plan, err := m.Start(r.Context())
			if err != nil {
				writeJSON(rw, nodesDrawing(m, nil, err.Error()))
				return
			}
			// the nodes that carry accounts are measured once they are up:
			// what a node's delay says is worth knowing without a click
			m.Test(m.Picks())
			writeJSON(rw, nodesDrawing(m, plan, ""))
		default:
			fail(rw, errors.New("the kernel's action is start, stop or restart"))
		}
	})
	// the kernel started with magpie, kept in kernel.json
	mux.HandleFunc("POST /api/nodes/autostart", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct {
			On bool `json:"on"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 4<<10)).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := m.State()
		s.AutoStart = in.On
		if _, err := m.SetState(s); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, nodesDrawing(m, nil, ""))
	})
	// a port moved onto another node (or back onto its own): what
	// WatchHealth does by itself when a node stops answering, and what the
	// page does by hand — before it, and back again after
	mux.HandleFunc("POST /api/nodes/standin", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct {
			Pick kernel.Pick `json:"pick"`
			// By is the node that serves the port; null or empty moves it
			// back onto the pick's own
			By *kernel.Pick `json:"by"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 8<<10)).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		by := kernel.Pick{}
		if in.By != nil {
			by = *in.By
		}
		if _, err := m.SetStandin(in.Pick, by); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, nodesDrawing(m, nil, ""))
	})
	// a node turned off, or back on: carried by neither the kernel nor a
	// test while it is off, and the kernel restarted on the change
	mux.HandleFunc("POST /api/nodes/off", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct {
			Picks []kernel.Pick `json:"picks"`
			Off   bool          `json:"off"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 256<<10)).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if _, err := m.SetOff(in.Picks, in.Off); err != nil {
			fail(rw, err)
			return
		}
		plan, err := m.Reload(r.Context())
		writeJSON(rw, nodesDrawing(m, plan, said(err)))
	})
	// binding an account or a key to a node: the account's proxy is the
	// one the gateway already holds (AccountProxies), so nothing here is
	// the gateway's to learn
	mux.HandleFunc("POST /api/nodes/bind", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct {
			Provider string `json:"provider"`
			// User binds a subscription's account, Key a key of a provider
			// of the user's; empty for both leaves the subscription's own
			User string `json:"user"`
			Key  string `json:"key"`
			// Key is the id the key list gives a key (provider.KeyID of
			// its key), which is what a key's proxy is kept under — never
			// hashed again here.
			// Targets binds several at once — the accounts and keys the page
			// ticked — each to the same node; Provider, User and Key are
			// then left empty
			Targets []struct {
				Provider string `json:"provider"`
				User     string `json:"user"`
				Key      string `json:"key"`
			} `json:"targets"`
			// Sub is the subscription the node came from ("" the first one)
			// and Node its name there, empty to unbind it (back to the
			// provider's proxy)
			Sub  string `json:"sub"`
			Node string `json:"node"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, maxBindBody)).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		// the drawing answers it, not the one address written: the page
		// takes every answer as its state, and a bind's own answer is not
		// one (it left the page with no accounts and no nodes)
		if len(in.Targets) > 0 {
			// one that can't be written stops the rest, and says which
			for _, t := range in.Targets {
				if err := bindNode(m, t.Provider, t.User, t.Key, in.Sub, in.Node); err != nil {
					fail(rw, fmt.Errorf("%s: %w", t.Provider, err))
					return
				}
			}
			writeJSON(rw, nodesDrawing(m, nil, ""))
			return
		}
		if err := bindNode(m, in.Provider, in.User, in.Key, in.Sub, in.Node); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, nodesDrawing(m, nil, ""))
	})
	// the provider's own row: the Proxy line its editor shows, set to a node
	// the kernel carries, or back to the settings' proxy. The accounts and
	// keys with no node of their own go through it
	mux.HandleFunc("POST /api/nodes/provider", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct {
			Provider string `json:"provider"`
			// Sub and Node name the node the provider goes out through; no
			// node is the provider's own row again (the settings' proxy)
			Sub  string `json:"sub"`
			Node string `json:"node"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 4<<10)).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := bindProvider(m, in.Provider, in.Sub, in.Node); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, nodesDrawing(m, nil, ""))
	})
	// the delay through the nodes the page picked, measured in the
	// background: the page reads /api/nodes again while it runs, and each
	// node's answer lands as it comes
	mux.HandleFunc("POST /api/nodes/test", func(rw http.ResponseWriter, r *http.Request) {
		m, err := kernel.Served()
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct {
			Picks []kernel.Pick `json:"picks"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 256<<10)).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if len(in.Picks) == 0 {
			fail(rw, errors.New("no node is picked to test"))
			return
		}
		if m.Running() == nil {
			fail(rw, errors.New("start the kernel to test a node"))
			return
		}
		m.Test(in.Picks)
		writeJSON(rw, nodesDrawing(m, nil, ""))
	})
}

// handleNodesSubscription is a subscription added (op "add") or saved under
// its id (op "" or "save"), turned on or off, deleted, or fetched again (op
// "refresh", every turned-on one when no id is given).
func handleNodesSubscription(rw http.ResponseWriter, r *http.Request) {
	m, err := kernel.Served()
	if err != nil {
		fail(rw, err)
		return
	}
	var in struct {
		Op     string            `json:"op"`
		ID     string            `json:"id"`
		Name   string            `json:"name"`
		URL    string            `json:"url"`
		Header map[string]string `json:"header"`
		// Exclude are words a node's name is skipped for: space or comma
		// separated on the page, a list here, empty for every node
		Exclude []string `json:"exclude"`
		On      bool     `json:"on"`
		// Fetch reads it now, after it is saved: what the page's Save and
		// fetch does, and an edit does too
		Fetch bool `json:"fetch"`
		// File and Content are an import's: the name of the user's file and
		// what it held, a Clash document or a list of node links. Content is
		// the document itself, sent as text since it is one.
		File    string `json:"file"`
		Content string `json:"content"`
	}
	// a document is a request of its own size, and JSON spells a newline as
	// two bytes: the kernel keeps 8 MiB at most, and this leaves room for the
	// rest of the request
	if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, maxImportBody)).Decode(&in); err != nil {
		fail(rw, err)
		return
	}
	switch in.Op {
	case "", "save", "add":
		src, err := m.SaveSource(kernel.Source{ID: in.ID, Name: in.Name, URL: in.URL, Header: in.Header, Exclude: in.Exclude}, in.Op == "add")
		if err != nil {
			fail(rw, err)
			return
		}
		if !in.Fetch {
			writeJSON(rw, nodesDrawing(m, nil, ""))
			return
		}
		plan, err := m.Refresh(r.Context(), src.ID)
		writeJSON(rw, nodesDrawing(m, plan, said(err)))
	case "import":
		if _, err := m.ImportSource(kernel.Source{ID: in.ID, Name: in.Name, File: in.File, Exclude: in.Exclude}, []byte(in.Content)); err != nil {
			fail(rw, err)
			return
		}
		// the nodes it lists are carried now: a kernel that is running starts
		// again on them, as it does for a subscription turned on
		plan, err := m.Reload(r.Context())
		writeJSON(rw, nodesDrawing(m, plan, said(err)))
	case "refresh":
		plan, err := m.Refresh(r.Context(), in.ID)
		writeJSON(rw, nodesDrawing(m, plan, said(err)))
	case "enable":
		if _, err := m.SetSourceEnabled(in.ID, in.On); err != nil {
			fail(rw, err)
			return
		}
		plan, err := m.Reload(r.Context())
		writeJSON(rw, nodesDrawing(m, plan, said(err)))
	case "delete":
		if _, err := m.DeleteSource(in.ID); err != nil {
			fail(rw, err)
			return
		}
		plan, err := m.Reload(r.Context())
		writeJSON(rw, nodesDrawing(m, plan, said(err)))
	default:
		fail(rw, errors.New("a subscription's op is save, import, delete, enable or refresh"))
	}
}

// said is an error's words, "" for none: the drawing carries it as what the
// page shows under the list, so a vendor's refusal doesn't cost the page
// its state.
func said(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// bindNode binds a subscription account, or a key, to a node (or unbinds it
// with node ""). What is kept is the node's name, and the address written
// to providers.json is made from the running plan: a bind that outlives its
// port -- a subscription re-added, a node renamed -- is followed at the next
// start rather than left pointing at whatever took the port.
func bindNode(m *kernel.Manager, id, user, key, sub, node string) error {
	if _, err := provider.Find(id); err != nil {
		return err
	}
	if node == "" {
		if _, err := m.ClearBind(id, user, key); err != nil {
			return err
		}
		if err := kernel.AccountProxyWrite(kernel.Bind{Provider: id, User: user, Key: key}, ""); err != nil && !errors.Is(err, kernel.ErrNoWriter) {
			return err
		}
		return nil
	}
	plan := m.Running()
	if plan == nil {
		return errors.New("start the kernel before binding an account to a node")
	}
	b, ok := plan.BindingFor(sub, node)
	if !ok {
		return errors.New("the node " + node + " isn't picked, or the kernel isn't running on it")
	}
	if err := settings.CheckProxy(b.ProxyAddress()); err != nil {
		return err
	}
	bind := kernel.Bind{Provider: id, User: user, Key: key, Sub: sub, Node: node}
	if _, err := m.SetBind(bind); err != nil {
		return err
	}
	// written now, so the page and the gateway see it without waiting for
	// the next start
	if err := kernel.AccountProxyWrite(bind, b.ProxyAddress()); err != nil && !errors.Is(err, kernel.ErrNoWriter) {
		return err
	}
	return nil
}

// bindProvider sets a provider's own row — the Proxy line its editor shows —
// to a node's port, or back to the settings' proxy with no node. The accounts
// and keys with no node of their own go through it. What is written is the
// address the running plan gives that node, as the editor's Custom would be:
// the row is the provider's, so a port its vendor moved is set again from the
// page rather than followed by a bind.
func bindProvider(m *kernel.Manager, id, sub, node string) error {
	if _, err := provider.Find(id); err != nil {
		return err
	}
	addr := ""
	if node != "" {
		plan := m.Running()
		if plan == nil {
			return errors.New("start the kernel before giving a provider a node")
		}
		b, ok := plan.BindingFor(sub, node)
		if !ok {
			return errors.New("the node " + node + " isn't picked, or the kernel isn't running on it")
		}
		if err := settings.CheckProxy(b.ProxyAddress()); err != nil {
			return err
		}
		addr = b.ProxyAddress()
	}
	if kernel.ProviderProxyWrite == nil {
		return kernel.ErrNoWriter
	}
	return kernel.ProviderProxyWrite(id, addr)
}

// withAccountProxy is m with user's proxy set to addr, or taken out when
// addr is "" (the account follows the provider's).
func withAccountProxy(m map[string]string, user, addr string) map[string]string {
	key := strings.ToLower(strings.TrimSpace(user))
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	if addr == "" {
		delete(out, key)
	} else {
		out[key] = addr
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// withKeyProxy is withAccountProxy for a key, known by the id its list
// gives it (provider.KeyID of the key), which is how the gateway reads a
// key's proxy (keyProxies): hashing it again wrote under an id no key has,
// and provider.Save then dropped the entry, so a key bound to a node looked
// bound and went out through nothing.
func withKeyProxy(m map[string]string, key, addr string) map[string]string {
	if key == "" {
		return m
	}
	return withAccountProxy(m, key, addr)
}

// nodeAddress is the proxy address of the node, "" for none (which
// unbinds).
func nodeAddress(plan *kernel.Plan, sub, node string) string {
	if node == "" || plan == nil {
		return ""
	}
	b, ok := plan.BindingFor(sub, node)
	if !ok {
		return ""
	}
	return b.ProxyAddress()
}

// nodesDrawing is what the page draws: the subscriptions, their nodes (with
// the port each picked one has), and the kernel. plan nil asks the running
// kernel for its own.
func nodesDrawing(m *kernel.Manager, plan *kernel.Plan, why string) nodesState {
	out := drawNodes(m, plan, why)
	lastDrawing.mu.Lock()
	lastDrawing.state, lastDrawing.known = out, true
	lastDrawing.mu.Unlock()
	return out
}

// lastDrawing is the drawing the API made last, for a read that comes
// while a start is under way (the GET handler).
var lastDrawing struct {
	mu    sync.Mutex
	state nodesState
	known bool
}

// startingDrawing is the last drawing marked as starting; ok is false
// when none was made yet, and the read waits for the start to end.
func startingDrawing() (nodesState, bool) {
	lastDrawing.mu.Lock()
	defer lastDrawing.mu.Unlock()
	if !lastDrawing.known {
		return nodesState{}, false
	}
	st := lastDrawing.state
	st.Starting = true
	return st, true
}

// drawNodes is what nodesDrawing draws.
func drawNodes(m *kernel.Manager, plan *kernel.Plan, why string) nodesState {
	out := nodesState{Version: kernel.Version, Error: why}
	if _, ok := kernel.BuildFor(runtime.GOOS, runtime.GOARCH); ok {
		out.Supported = true
	}
	out.Downloaded = kernel.Available()
	if plan == nil {
		plan = m.Running()
	}
	out.Running = plan != nil
	out.Starting = m.Starting()
	state := m.State()
	out.AutoStart = state.AutoStart
	out.Subscriptions = m.Sources()
	out.Nodes = m.Nodes()
	out.Testing = m.Testing()
	out.Binds = nodeBinds(m, plan)
	if len(out.Subscriptions) == 0 {
		// no subscription yet is where a new user starts, not a fault: the
		// page says what to do in its own words rather than showing an
		// error under an empty list
		out.Note = "no-subscription"
		return out
	}
	var newest time.Time
	nodes := 0
	for _, s := range out.Subscriptions {
		if s.Enabled {
			nodes += s.Nodes
		}
		if s.FetchedAt.After(newest) {
			newest = s.FetchedAt
		}
	}
	if nodes == 0 {
		out.Note = "nothing-fetched"
	}
	if !newest.IsZero() {
		out.FetchedAt = newest.Format(time.RFC3339)
	}
	return out
}
