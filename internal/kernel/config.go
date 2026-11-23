package kernel

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Binding is one node given a port of its own: the account or key that goes
// through it picks that port as its proxy (http://127.0.0.1:<Port>).
type Binding struct {
	// Port is the loopback port the node listens on.
	Port int
	// Sub and Node name the pick the binding is for: the subscription the
	// node came from ("" for the first one) and its name there.
	Sub  string
	Node string
	// Proxy is the name the kernel knows the node by, which is the node's
	// own until another subscription's node of the same name takes it, and
	// which is By's when a standin serves the port.
	Proxy string
	// Served is the node that answers on this port when it isn't the pick's
	// own (a down node's port moved onto another): "" when the pick's node
	// serves it.
	Served string
}

// Plan is the kernel's configuration: the nodes bound to ports, the
// nodes the kernel carries by name (which is where a test reaches one
// without a listener), and the document to start mihomo with. The zero
// Plan carries nothing.
type Plan struct {
	Bindings []Binding
	// Proxies is every node the kernel carries, by the name it knows it
	// by: a test goes through the control interface, so a node with no
	// port is still reachable.
	Proxies map[Pick]string
	// Config is the YAML mihomo is started with: the vendor's nodes and
	// magpie's listeners, and no control interface (WithControl adds the
	// one magpie writes for itself at a start).
	Config []byte
	// doc is Config before it is written, kept for WithControl
	doc map[string]any
}

// PortRange is where a node's port is looked for: the first free port at
// or after First, at most Count of them. It stays away from magpie's own
// gateway (3425) and window (3426 and up), which a node's listener must
// never take, and from the ports a service of a plugin's may hold.
const (
	PortFirst = 20001
	PortCount = 512
)

// portOf is the port a node's key stands for: a hash of it, so that the
// same node keeps its port across a subscription's rewrites, which reorder
// and rename the nodes around it. It is stable for the life of the install
// and independent of the subscription's order.
func portOf(key string) int {
	sum := sha256.Sum256([]byte(key))
	n := binary.BigEndian.Uint32(sum[:4])
	return PortFirst + int(n%PortCount)
}

// Plan builds the kernel's configuration for the nodes picked: a mixed
// listener on loopback per node, pinned to that node, and the nodes
// written as the subscriptions gave them. A node a subscription doesn't
// have is an error naming it; so is one whose port another node of the
// plan already took (two keys hashing to one port), which the user
// resolves by picking another node for that account.
//
// taken are the ports other callers hold, which a node's port steps over;
// it is how two kernels of one magpie (another subscription's) keep apart.
func (s *Subscription) Plan(picks []Pick, taken map[int]bool) (*Plan, error) {
	return s.PlanServed(picks, taken, nil)
}

// PlanServed is Plan with ports served by another node: serve maps a pick's
// key (keyOf) to the node that answers on its port, which is how a port
// whose own node went down keeps an account going out. The port is still the
// pick's — an account holds its address — and a standin the subscription
// doesn't have, or a node with a port of its own, is passed over.
func (s *Subscription) PlanServed(picks []Pick, taken map[int]bool, serve map[string]Pick) (*Plan, error) {
	if s == nil {
		return nil, ErrNoNodes
	}
	plan := &Plan{}
	if len(s.Nodes) > 0 {
		plan.Proxies = make(map[Pick]string, len(s.Nodes))
		for _, n := range s.Nodes {
			plan.Proxies[Pick{Sub: n.Sub, Node: n.Name}] = n.Proxy
		}
	}
	var listeners []any
	if len(picks) > 0 {
		// by key, not by the order the page happened to send: a node's port
		// is where its hash lands among the ones already taken, so the same
		// set of picks gives the same ports however it was built up
		picks = slices.SortedFunc(slices.Values(picks), func(a, b Pick) int {
			return strings.Compare(keyOf(a.Sub, a.Node), keyOf(b.Sub, b.Node))
		})
		held := map[int]bool{}
		mine := make(map[string]bool, len(picks))
		for _, p := range picks {
			mine[keyOf(p.Sub, p.Node)] = true
		}
		for _, p := range picks {
			n, ok := s.node(p)
			if !ok {
				return nil, fmt.Errorf("no subscription has the node %q", p.Node)
			}
			port, err := s.portFor(keyOf(p.Sub, p.Node), taken, held)
			if err != nil {
				return nil, err
			}
			held[port] = true
			b := Binding{Port: port, Sub: p.Sub, Node: p.Node, Proxy: n.Proxy}
			if by, ok := serve[keyOf(p.Sub, p.Node)]; ok {
				// a node with a port of its own serves only that one, and a
				// node the subscription lost can't serve anything
				if standin, ok := s.node(by); ok && !mine[keyOf(by.Sub, by.Node)] {
					b.Proxy, b.Served = standin.Proxy, standin.Name
				}
			}
			plan.Bindings = append(plan.Bindings, b)
			listeners = append(listeners, map[string]any{
				"name":   listenerName(port),
				"type":   "mixed",
				"port":   port,
				"listen": "127.0.0.1",
				// the node itself, never a group: a group picks its own
				// node, and the account's port must be the one the user
				// bound
				"proxy": b.Proxy,
			})
		}
	}
	plan.doc = s.document(listeners)
	plan.Config = marshalDoc(plan.doc)
	return plan, nil
}

// portFor is the port key goes on: portOf's, stepped over any a caller
// holds or this plan already gave, and refused when none of PortCount is
// free. Two nodes whose names hash alike are not an error: the one whose
// key sorts first keeps the port, the other takes the next free one, so the
// same set of picks gives the same ports every time.
func (s *Subscription) portFor(key string, taken map[int]bool, held map[int]bool) (int, error) {
	start := portOf(key) - PortFirst
	for i := 0; i < PortCount; i++ {
		port := PortFirst + (start+i)%PortCount
		if taken[port] || held[port] {
			continue
		}
		return port, nil
	}
	return 0, fmt.Errorf("no port is free in %d-%d for node %q", PortFirst, PortFirst+PortCount-1, nodeNameOf(key))
}

// nodeNameOf is the node's own name out of a port key, for a message.
func nodeNameOf(key string) string {
	if i := strings.LastIndex(key, "\n"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// listenerName is a listener's name in the kernel's configuration: the
// port, which is what the plan's binding and the config must agree on.
func listenerName(port int) string { return "magpie-" + strconv.Itoa(port) }

// document is the subscription's document with magpie's settings: it
// keeps the nodes and drops what would decide a request behind the user's
// back, or reach the kernel.
func (s *Subscription) document(listeners []any) map[string]any {
	doc := make(map[string]any, len(s.doc)+8)
	for k, v := range s.doc {
		doc[k] = v
	}
	// the kernel answers nothing itself: no mixed-port, no socks-port, no
	// redir, no tun, and no external controller a browser could reach (the
	// one magpie writes is WithControl's, on loopback, with its own secret)
	for _, k := range []string{
		"mixed-port", "port", "socks-port", "redir-port", "tproxy-port",
		"allow-lan", "bind-address", "external-controller", "external-ui",
		"secret", "tun", "dns", "hosts", "profile", "tunnels", "rule-providers",
		"sub-rules", "proxy-providers", "proxy-groups", "listeners",
	} {
		delete(doc, k)
	}
	// nothing is proxied by a rule: every request comes in through a
	// listener pinned to its node
	doc["rules"] = []any{"MATCH,DIRECT"}
	doc["mode"] = "rule"
	doc["log-level"] = "warning"
	doc["ipv6"] = false
	doc["allow-lan"] = false
	if len(listeners) > 0 {
		doc["listeners"] = listeners
	}
	return doc
}

// marshalDoc is the configuration's bytes: the plan's own, and the one a
// kernel is started with.
func marshalDoc(doc map[string]any) []byte {
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil
	}
	return out
}

// WithControl is the configuration a kernel is started with: the plan's,
// plus the control interface magpie writes for itself, on loopback with a
// secret made for this start. It is how a node is tested without a
// listener of its own, and it never reaches the page or the disk: only the
// running kernel and the code that probes through it hold the address.
func (p *Plan) WithControl(addr, secret string) *Plan {
	if p == nil || p.doc == nil {
		return p
	}
	doc := make(map[string]any, len(p.doc)+2)
	for k, v := range p.doc {
		doc[k] = v
	}
	doc["external-controller"] = addr
	doc["secret"] = secret
	out := *p
	out.doc, out.Config = doc, marshalDoc(doc)
	return &out
}

// ProxyAddress is where an account or key bound to b sends its requests:
// the mixed listener's address, http:// by default, which an http://
// proxy choice takes.
func (b Binding) ProxyAddress() string {
	return "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(b.Port))
}

// Ports are the ports the plan's bindings hold, in order.
func (p *Plan) Ports() []int {
	if p == nil {
		return nil
	}
	out := make([]int, len(p.Bindings))
	for i, b := range p.Bindings {
		out[i] = b.Port
	}
	return out
}

// BindingFor is the binding of the pick, zero when the plan doesn't carry
// it.
func (p *Plan) BindingFor(sub, node string) (Binding, bool) {
	if p == nil {
		return Binding{}, false
	}
	for _, b := range p.Bindings {
		if b.Sub == sub && strings.EqualFold(strings.TrimSpace(b.Node), strings.TrimSpace(node)) {
			return b, true
		}
	}
	return Binding{}, false
}
