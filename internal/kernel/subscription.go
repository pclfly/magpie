// Package kernel runs Clash subscriptions' nodes as one proxy kernel, and
// gives each node an account or a key is bound to a port of its own on
// loopback: the account goes out through that node
// (Provider.AccountProxies).
//
// The kernel is mihomo, fetched on first use (Fetch) and kept in
// cache/kernel, started in a process tree of its own (proc.StartTree) and
// spoken to through two interfaces it writes: one mixed listener per node
// picked, each pinned to that node, which is where a request arrives, and
// one control interface on loopback with a secret made for this start,
// which is how a node is tested without a listener of its own. A session
// of its own outlives the magpie that started it on Unix, so a start ends
// the kernels no live magpie owns and waits for the ports it binds
// (docs/subsystems/proxy-nodes.md).
package kernel

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Node is one proxy a subscription lists.
type Node struct {
	// Sub is the subscription the node came from: "" for the one magpie
	// had before there was a list of them.
	Sub string
	// Name is its name as the subscription has it, which is what the user
	// picks and what the page shows.
	Name string
	// Type is the proxy's kind as the subscription spells it: ss, vmess,
	// trojan, hysteria2…
	Type string
	// Proxy is the name the kernel carries it by: Name until another
	// subscription's node of the same name takes it (Merge), since one
	// kernel can't hold two proxies called alike.
	Proxy string
}

// Subscription is a parsed Clash subscription: its nodes, in the file's
// order, and the document they came in, which Plan writes back with the
// nodes and the listeners it adds. A subscription that names
// proxy-providers or a proxy group as its only nodes is refused: those
// reach a vendor's list and a group's own choice, and a node's port must
// be the one node the user picked.
//
// A merged subscription (Merge) is the same thing written from several
// vendors' documents: the nodes of each, under names no two share.
type Subscription struct {
	Nodes []Node
	// doc is the document, kept for Plan
	doc map[string]any
}

// SourceDoc is one subscription's document with what its nodes are carried
// under: the id the state knows the subscription by, and a label that tells
// its nodes apart from another subscription's of the same name.
type SourceDoc struct {
	ID    string
	Label string
	Sub   *Subscription
}

// ErrNoNodes is a subscription that lists no proxy: an empty file, one
// holding only rules, or a format this doesn't read.
var ErrNoNodes = errors.New("the subscription lists no proxies")

// Parse reads a Clash subscription: YAML with a proxies list, as mihomo
// itself reads it. A file that isn't YAML, or whose proxies isn't a list,
// is an error saying so; one that lists no proxy is ErrNoNodes.
func Parse(b []byte) (*Subscription, error) {
	var doc map[string]any
	err := yaml.Unmarshal(b, &doc)
	if err == nil && doc != nil {
		if proxies, _ := doc["proxies"].([]any); len(proxies) > 0 {
			return parseDocument(b, doc)
		}
		// a document of nodes it doesn't carry itself, a list of links,
		// or one that isn't a subscription
		if _, ok := doc["proxy-providers"]; !ok && len(doc) > 0 {
			if s, lerr := parseLinks(b); lerr == nil {
				return s, nil
			}
		}
	}
	// a vendor's list of node links: what a client that isn't Clash is
	// served, and the whole of a list whose Clash file carries a few nodes
	if s, lerr := parseLinks(b); lerr == nil {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the subscription isn't Clash YAML: %w", err)
	}
	return nil, parseRefusal(doc)
}

// parseRefusal is why a Clash document holds no node: the vendor's list is
// behind proxy-providers, which this doesn't read, or it has none at all.
func parseRefusal(doc map[string]any) error {
	if _, ok := doc["proxy-providers"]; ok {
		return errors.New("the subscription holds proxy-providers, which this reads not: export its nodes into proxies")
	}
	return ErrNoNodes
}

// parseDocument reads a Clash document's proxies list.
func parseDocument(b []byte, doc map[string]any) (*Subscription, error) {
	proxies, _ := doc["proxies"].([]any)
	s := &Subscription{doc: doc}
	for i, x := range proxies {
		m, ok := x.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("proxies[%d] isn't a mapping", i)
		}
		name, _ := m["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, fmt.Errorf("proxies[%d] has no name", i)
		}
		typ, _ := m["type"].(string)
		s.Nodes = append(s.Nodes, Node{Name: name, Type: strings.TrimSpace(typ), Proxy: name})
	}
	if len(s.Nodes) == 0 {
		return nil, parseRefusal(doc)
	}
	return s, nil
}

// Merge is the document one kernel runs: every source's proxies, in the
// state's order, under names no two of them share, and nothing else of the
// vendors'. A group is the vendor's own choice of a node and a rule would
// decide a request behind the user's back, so neither is carried: a
// listener pins the one node the user picked, and every request arrives
// through it.
//
// A node whose name another subscription's already takes is carried as
// "name (label)", which is why a port is a hash of the subscription and the
// name together (portKey) and never of the kernel's name for it: a second
// subscription added later must not move the first one's ports.
func Merge(srcs []SourceDoc) *Subscription {
	out := &Subscription{doc: map[string]any{}}
	var proxies []any
	taken := map[string]bool{}
	for _, src := range srcs {
		if src.Sub == nil {
			continue
		}
		for _, n := range src.Sub.Nodes {
			proxy := uniqueName(n.Name, src.Label, taken)
			taken[proxy] = true
			m, ok := src.Sub.mapping(n.Name)
			if !ok {
				continue
			}
			if carried, _ := m["name"].(string); carried != proxy {
				// a copy: the document is the vendor's, and the kernel's
				// name for the node is this merge's
				copied := make(map[string]any, len(m))
				for k, v := range m {
					copied[k] = v
				}
				copied["name"] = proxy
				m = copied
			}
			proxies = append(proxies, m)
			out.Nodes = append(out.Nodes, Node{Sub: src.ID, Name: n.Name, Type: n.Type, Proxy: proxy})
		}
	}
	if len(proxies) > 0 {
		out.doc["proxies"] = proxies
	}
	return out
}

// uniqueName is the name the kernel carries name by: itself while no one
// else has it, else "name (label)", and a number after that when two
// subscriptions are labelled alike.
func uniqueName(name, label string, taken map[string]bool) string {
	if !taken[name] {
		return name
	}
	base := name
	if label = strings.TrimSpace(label); label != "" {
		base = name + " (" + label + ")"
	}
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		if alt := base + " " + strconv.Itoa(i); !taken[alt] {
			return alt
		}
	}
}

// Names are the nodes' names, in the subscription's order.
func (s *Subscription) Names() []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s.Nodes))
	for i, n := range s.Nodes {
		out[i] = n.Name
	}
	return out
}

// NodeNamed is the node called name, and whether the subscription has it.
func (s *Subscription) NodeNamed(name string) (Node, bool) {
	if s == nil {
		return Node{}, false
	}
	for _, n := range s.Nodes {
		if n.Name == name {
			return n, true
		}
	}
	return Node{}, false
}

// node is the one a pick names, and whether this subscription has it.
func (s *Subscription) node(p Pick) (Node, bool) {
	if s == nil {
		return Node{}, false
	}
	for _, n := range s.Nodes {
		if n.Sub == p.Sub && n.Name == p.Node {
			return n, true
		}
	}
	return Node{}, false
}

// Excluding is the subscription without the nodes a word of words names:
// one whose name contains any of them, in either case, is left out. The
// document stays as it came — a node's own fields are read by name — so a
// word matching nothing leaves the subscription itself as it is.
func (s *Subscription) Excluding(words []string) *Subscription {
	if s == nil || len(words) == 0 {
		return s
	}
	kept := make([]Node, 0, len(s.Nodes))
	for _, n := range s.Nodes {
		if Named(n.Name, words) {
			continue
		}
		kept = append(kept, n)
	}
	if len(kept) == len(s.Nodes) {
		return s
	}
	out := *s
	out.Nodes = kept
	return &out
}

// Without is the subscription without the nodes whose key is in keys: the
// ones the user turned off.
func (s *Subscription) Without(keys map[string]bool) *Subscription {
	if s == nil || len(keys) == 0 {
		return s
	}
	kept := make([]Node, 0, len(s.Nodes))
	for _, n := range s.Nodes {
		if keys[keyOf(n.Sub, n.Name)] {
			continue
		}
		kept = append(kept, n)
	}
	if len(kept) == len(s.Nodes) {
		return s
	}
	out := *s
	out.Nodes = kept
	return &out
}

// Named says whether name contains any of words, in either case: a word
// is what a user types to keep a vendor's ad slots, expired nodes and the
// like out of the kernel.
func Named(name string, words []string) bool {
	low := strings.ToLower(name)
	for _, w := range words {
		if w = strings.ToLower(strings.TrimSpace(w)); w != "" && strings.Contains(low, w) {
			return true
		}
	}
	return false
}

// mapping is the subscription's proxy as the vendor wrote it, under the
// name the kernel carries it by.
func (s *Subscription) mapping(proxy string) (map[string]any, bool) {
	proxies, _ := s.doc["proxies"].([]any)
	for _, x := range proxies {
		m, ok := x.(map[string]any)
		if !ok {
			continue
		}
		if n, _ := m["name"].(string); n == proxy {
			return m, true
		}
	}
	return nil, false
}
