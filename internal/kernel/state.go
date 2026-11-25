package kernel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/steady"
)

// maxSubscription bounds what a subscription may be: a Clash list of a few
// thousand nodes is some hundreds of KB, and anything past this is a page
// or a mistake, not a list.
const maxSubscription = 8 << 20

// fetchedEvery is how long a subscription's kept copy is taken as current:
// past it, magpie's start fetches the list again rather than starting the
// kernel on a vendor's nodes from a day ago. One that can't be reached
// keeps the copy it has (Loaded), which is why this is a refresh and not a
// deadline.
const fetchedEvery = 24 * time.Hour

// SubscriptionPath is where the first subscription's document is kept, so
// the kernel starts from what was last fetched when the vendor can't be
// reached: a proxy kernel that can't start is a network outage for every
// account bound to it. It is the one magpie had before there was a list of
// them, and keeps its file where it was.
func SubscriptionPath() string { return filepath.Join(appdir.Cache(), "kernel", "subscription.yaml") }

// KeptPath is where the subscription id's document is kept: the first
// one's where it always was, and every one added after under its own name.
func KeptPath(id string) string {
	if id == "" {
		return SubscriptionPath()
	}
	return filepath.Join(appdir.Cache(), "kernel", "subscriptions", id+".yaml")
}

// StatePath is where the subscriptions and the picks are kept: the nodes
// the user picked, and which subscription each came from, so that the
// ports are made again from the same names after a restart.
func StatePath() string { return filepath.Join(appdir.Config(), "kernel.json") }

// Fetch gets the subscription id's document at url and keeps it: through
// magpie's proxy choice (the global one; a subscription is fetched before
// any node of it exists), with the user's headers, and past a self-signed
// certificate only where the user said so.
//
// It answers the parsed subscription, and keeps the document whether or
// not it parses — a vendor that answers a maintenance page must not wipe
// the nodes the accounts are bound to.
func Fetch(ctx context.Context, id, url string, header map[string]string) (*Subscription, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil, errors.New("no subscription address is set")
	}
	// as the user's headers say first: a vendor that serves a list of node
	// links (朵朵机场: 29 nodes) serves the whole list that way, and its
	// Clash file may carry a few of them (three)
	b, err := getSubscription(ctx, url, header)
	var s *Subscription
	if err == nil {
		var perr error
		if s, perr = Parse(b); perr == nil {
			return keepSubscription(id, b, s)
		}
		err = perr
	}
	// asked again as the kernel it runs: a vendor gates its list on a Clash
	// client's agent, and one answers that agent with a Clash file
	if other, cerr := getSubscription(ctx, url, clashHeaders(header)); cerr == nil {
		if s, perr := Parse(other); perr == nil {
			return keepSubscription(id, other, s)
		}
	}
	// the vendor's answer is kept aside, never over the last good list
	if len(b) > 0 {
		keepBroken(id, b)
	}
	return nil, err
}

// clashHeaders is headers with the kernel's own agent, which a vendor gates
// its Clash file on: the user's, unless they named one of their own.
func clashHeaders(header map[string]string) map[string]string {
	out := make(map[string]string, len(header)+1)
	for k, v := range header {
		out[k] = v
	}
	if strings.TrimSpace(out["User-Agent"]) == "" {
		out["User-Agent"] = "clash.meta/" + Version
	}
	return out
}

// getSubscription is one request for the subscription's document, through
// magpie's proxy choice (the global one; a subscription is fetched before
// any node of it exists), with the headers given, bounded at 8 MiB.
func getSubscription(ctx context.Context, url string, header map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	client := &http.Client{
		Transport: netproxy.Dispatch(http.DefaultTransport.(*http.Transport).Clone()),
		Timeout:   2 * time.Minute,
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", hostOf(url), resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscription+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSubscription {
		return nil, fmt.Errorf("the subscription is more than %d MB", maxSubscription>>20)
	}
	return b, nil
}

// keepSubscription keeps the document that parsed, and answers it.
func keepSubscription(id string, b []byte, s *Subscription) (*Subscription, error) {
	path := KeptPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := steady.WriteFile(path, b, 0o600); err != nil {
		return nil, err
	}
	return s, nil
}

// keepBroken writes an answer that didn't parse beside the kept list, so
// the user can see what the vendor sent without it replacing the nodes
// being used.
func keepBroken(id string, b []byte) {
	sum := sha256.Sum256(b)
	dir := filepath.Dir(KeptPath(id))
	name := filepath.Join(dir, "subscription-"+hex.EncodeToString(sum[:4])+".broken")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = steady.WriteFile(name, b, 0o600)
}

// hostOf is a URL's host, for a message that says which server refused,
// and for the name a subscription is listed under until the user gives it
// one.
func hostOf(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	return raw
}

// removeKept takes a subscription's kept copy out: it is that
// subscription's, and one added again has an id of its own.
func removeKept(id string) error {
	err := os.Remove(KeptPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Loaded is the kept copy of the subscription id, parsed: what the kernel
// starts from when the vendor can't be reached now, and what the page
// lists its nodes from.
func Loaded(id string) (*Subscription, error) {
	b, err := steady.ReadFile(KeptPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("no subscription has been fetched yet")
	}
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Source is one subscription the user set up: what it is called, the
// address its nodes come from, the headers the fetch sends (a vendor's
// user agent, a token), whether its nodes are carried, and when it was
// last read.
type Source struct {
	// ID is the subscription's own, made when it is added: the kept copy's
	// file, and half of every port its nodes are given, are named by it.
	// The first subscription magpie had is "".
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// URL is the address the subscription is fetched from. Empty is a
	// subscription the user imported from a file of their own: it is what
	// that file held, never fetched (Refresh says so), and importing it
	// again is how it is updated.
	URL string `json:"url,omitempty"`
	// File is the name of the file a local subscription was imported from,
	// kept so the page can say which one it is; empty for one fetched from
	// its address.
	File   string            `json:"file,omitempty"`
	Header map[string]string `json:"header,omitempty"`
	// Enabled says whether the kernel carries this subscription's nodes. A
	// subscription that is off is not fetched, and its nodes are not
	// listed.
	Enabled bool `json:"enabled"`
	// Exclude are the words a node's name is skipped for: one whose name
	// contains any of them is carried by neither the kernel nor a list of
	// nodes to pick from. Empty keeps every node. A port a node has is not
	// taken by this: a node already picked can't be excluded (SaveSource).
	Exclude []string `json:"exclude,omitempty"`
	// FetchedAt is when the subscription was last read whole.
	FetchedAt time.Time `json:"fetchedAt,omitempty"`
	// Err is why the last fetch failed, kept only in memory, for the page
	// to say: a vendor's outage must not look like a subscription with no
	// nodes.
	Err string `json:"-"`
}

// Pick is a node the user gave a port: the subscription it came from ("" is
// the first one) and its name there.
type Pick struct {
	Sub  string `json:"sub,omitempty"`
	Node string `json:"node"`
}

// Standin is a port served by a node that isn't the one whose it is: the
// pick's own node stopped answering, so the listener on the pick's port
// pins By instead, and an account bound to the address keeps going out. The
// port is still the pick's — the address an account holds doesn't change —
// and moving it back is the user's, or WatchHealth's when By goes down.
type Standin struct {
	// Pick is the node whose port it is, and By the node that serves it.
	Pick Pick `json:"pick"`
	By   Pick `json:"by"`
	// At is when the port was moved, and Why the test that said so.
	At  time.Time `json:"at,omitempty"`
	Why string    `json:"why,omitempty"`
}

// Bind is which node an account or key goes out through, by name: the
// address providers.json holds for it is made from this on every start of
// the kernel, so a port that moves (a subscription re-added under another
// id, a node renamed by its vendor) never leaves an account pointing at a
// port another node took.
type Bind struct {
	// Provider is the provider's id; the account is its User (lower case,
	// as AccountProxies keeps it) or its Key.
	Provider string `json:"provider"`
	User     string `json:"user,omitempty"`
	// Key is the key's value, which KeyID names it by in AccountProxies.
	Key  string `json:"key,omitempty"`
	Sub  string `json:"sub,omitempty"`
	Node string `json:"node"`
}

// key is what the bind is of: the provider and the account or key, as the
// page and the API tell one bind from another.
func (b Bind) key() bindKey {
	return bindKey{provider: b.Provider, key: b.Key, user: strings.ToLower(strings.TrimSpace(b.User))}
}

// bindKey is what a bind is of: comparable, so the page's and the API's
// binds are told apart without a separator a name could hold.
type bindKey struct {
	provider string
	user     string
	key      string
}

// Pick is the node it is bound to.
func (b Bind) Pick() Pick { return Pick{Sub: b.Sub, Node: b.Node} }

// State is what the user set up, kept in kernel.json.
type State struct {
	// Subscriptions are the vendors' lists, in the order the page lists
	// them, and Picks the nodes they carry for accounts: each pick gets a
	// port and is what an account or key is bound to.
	Subscriptions []Source `json:"subscriptions,omitempty"`
	Picks         []Pick   `json:"picks,omitempty"`
	// Binds are which node each account or key goes out through, by name:
	// the address it holds is made from this at every start (ApplyBinds).
	Binds []Bind `json:"binds,omitempty"`
	// Off are nodes the user turned off: out of the kernel and out of a
	// test, kept out as a word of a subscription's Exclude keeps one. A
	// node with a port can't be turned off (SetOff).
	Off []Pick `json:"off,omitempty"`
	// Standins are the ports a down node's own node doesn't serve: WatchHealth
	// moves one onto a node that answers, preferring the fastest, and this is
	// what is left of that (State.Standins).
	Standins []Standin `json:"standins,omitempty"`
	// AutoStart starts the kernel when magpie starts, without the page
	// being opened.
	AutoStart bool `json:"autoStart,omitempty"`
	// The one subscription magpie had before this was a list, and the
	// nodes picked from it: read once, turned into Subscriptions and
	// Picks, and never written again.
	Subscription string            `json:"subscription,omitempty"`
	Header       map[string]string `json:"header,omitempty"`
	Nodes        []string          `json:"nodes,omitempty"`
	// FetchedAt is a pointer so that one migrated away is not written back
	// as a zero time: a time.Time is a struct, which omitempty keeps.
	FetchedAt *time.Time `json:"fetchedAt,omitempty"`
}

// migrated turns the single subscription magpie had into the first of the
// list, keeping its id "" so its nodes keep the ports they were bound to.
func (s *State) migrated() {
	if len(s.Subscriptions) == 0 && strings.TrimSpace(s.Subscription) != "" {
		name := hostOf(s.Subscription)
		src := Source{ID: "", Name: name, URL: s.Subscription, Header: s.Header, Enabled: true}
		if s.FetchedAt != nil {
			src.FetchedAt = *s.FetchedAt
		}
		s.Subscriptions = []Source{src}
	}
	if len(s.Picks) == 0 && len(s.Nodes) > 0 {
		for _, n := range s.Nodes {
			if n = strings.TrimSpace(n); n != "" {
				s.Picks = append(s.Picks, Pick{Node: n})
			}
		}
	}
	s.Subscription, s.Header, s.Nodes, s.FetchedAt = "", nil, nil, nil
}

// pruneStandins drops the standins of ports no pick has any more: a port
// nothing listens on has nobody to serve.
func (s *State) pruneStandins() {
	if len(s.Standins) == 0 {
		return
	}
	held := make(map[string]bool, len(s.Picks))
	for _, p := range s.Picks {
		held[keyOf(p.Sub, p.Node)] = true
	}
	keep := make([]Standin, 0, len(s.Standins))
	for _, st := range s.Standins {
		if held[keyOf(st.Pick.Sub, st.Pick.Node)] {
			keep = append(keep, st)
		}
	}
	s.Standins = keep
}

// LoadState is the state on disk, and whether there is one; a file that
// doesn't parse is an error, never an empty state (an empty one would
// unbind every account).
func LoadState() (State, bool, error) {
	b, err := steady.ReadFile(StatePath())
	if errors.Is(err, os.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, false, fmt.Errorf("%s can't be read: %w", StatePath(), err)
	}
	s.migrated()
	return s, true, nil
}

// SaveState writes the state, keeping the last good one beside it.
func SaveState(s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(StatePath()), 0o755); err != nil {
		return err
	}
	return steady.WriteFile(StatePath(), append(b, '\n'), 0o600)
}

// CheckURL refuses a subscription address magpie can't fetch: one that
// isn't http(s), which the fetch would take as a local path or a stranger
// scheme.
func CheckURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return errors.New("a subscription's address starts with http:// or https://")
	}
	return nil
}

// sourceID is a subscription's id, made from the address it comes from:
// eight hex digits, which name its kept copy and, with a node's name, the
// port that node is given. From the address, not at random, so a
// subscription removed and added back keeps the id -- and with it every
// port its nodes had, and every account bound to them. taken says which ids
// are in use: the same address added twice gets a suffix of its own.
func sourceID(url string, taken map[string]bool) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(url)))
	base := hex.EncodeToString(sum[:4])
	if !taken[base] {
		return base
	}
	for n := 2; ; n++ {
		id := base + "-" + strconv.Itoa(n)
		if !taken[id] {
			return id
		}
	}
}
