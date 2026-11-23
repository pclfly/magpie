package kernel

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }

// clashYAML is a subscription as a vendor serves one: the fields a real
// list has, the ones magpie must drop, and two nodes of different kinds.
const clashYAML = `port: 7890
socks-port: 7891
allow-lan: true
mode: rule
log-level: info
external-controller: 0.0.0.0:9090
secret: hunter2
dns:
  enable: true
  nameserver: [8.8.8.8]
proxies:
  - name: "JP Tokyo 01"
    type: ss
    server: jp1.example.com
    port: 443
    cipher: chacha20-ietf-poly1305
    password: pw1
  - name: "US LA 02"
    type: vmess
    server: la.example.com
    port: 8443
    uuid: 11111111-2222-3333-4444-555555555555
    alterId: 0
    cipher: auto
    tls: true
proxy-groups:
  - name: Auto
    type: url-test
    proxies: ["JP Tokyo 01", "US LA 02"]
    url: http://www.gstatic.com/generate_204
    interval: 300
proxy-providers:
  remote:
    type: http
    url: https://example.com/sub
rules:
  - DOMAIN-SUFFIX,google.com,Auto
  - MATCH,DIRECT
`

// picksOf is nodes of the first subscription as picks, which is how a test
// writes them.
func picksOf(names ...string) []Pick {
	out := make([]Pick, len(names))
	for i, n := range names {
		out[i] = Pick{Node: n}
	}
	return out
}

// nodeNames is a plan's bindings' node names, in order.
func nodeNames(p *Plan) []string {
	out := make([]string, len(p.Bindings))
	for i, b := range p.Bindings {
		out[i] = b.Node
	}
	return out
}

func TestParseReadsTheNodesInOrder(t *testing.T) {
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"JP Tokyo 01", "US LA 02"}
	if got := s.Names(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("names %v, want %v", got, want)
	}
	if n, ok := s.NodeNamed("US LA 02"); !ok || n.Type != "vmess" {
		t.Fatalf("US LA 02: %+v %v", n, ok)
	}
	// a parsed subscription carries its nodes under their own names, which
	// is what one subscription's kernel does
	if n, _ := s.NodeNamed("US LA 02"); n.Proxy != "US LA 02" || n.Sub != "" {
		t.Fatalf("a node out of one document: %+v", n)
	}
}

func TestParseRefusesWhatIsNotAList(t *testing.T) {
	for _, c := range []struct {
		name string
		b    string
		want string
	}{
		{"not yaml", "proxies: [", "isn't Clash YAML"},
		{"empty", "", "lists no proxies"},
		{"only rules", "rules:\n  - MATCH,DIRECT\n", "lists no proxies"},
		{"providers only", "proxy-providers:\n  a:\n    type: http\n    url: https://x/\n", "proxy-providers"},
		{"node with no name", "proxies:\n  - type: ss\n    server: a\n", "has no name"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.b))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
		})
	}
}

// aNameIsStable is the guarantee the ports rest on: a node keeps its port
// when the subscription is rewritten around it, which a vendor does on
// every fetch.
func TestANodeKeepsItsPortAcrossRewrites(t *testing.T) {
	rewritten := strings.Replace(clashYAML, "proxies:\n", "proxies:\n  - name: \"HK 03\"\n    type: trojan\n    server: hk.example.com\n    port: 443\n    password: x\n", 1)
	first, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Parse([]byte(rewritten))
	if err != nil {
		t.Fatal(err)
	}
	a, err := first.Plan(picksOf("JP Tokyo 01", "US LA 02"), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := second.Plan(picksOf("JP Tokyo 01", "US LA 02"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Bindings[0].Port != b.Bindings[0].Port || a.Bindings[1].Port != b.Bindings[1].Port {
		t.Fatalf("ports moved: %v then %v", a.Ports(), b.Ports())
	}
	// and the port is the one the name alone gives, when nothing takes it
	if a.Bindings[0].Port != portOf("JP Tokyo 01") {
		t.Fatalf("port %d, want portOf %d", a.Bindings[0].Port, portOf("JP Tokyo 01"))
	}
}

func TestTheConfigCarriesOnlyWhatMagpieWrites(t *testing.T) {
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(p.Config)
	// what would let something else decide a request, or reach the kernel:
	// the vendor's controller and secret, its listeners and ports, its
	// rules, and its groups (a group picks its own node, and a listener
	// pins the one the user picked)
	for _, gone := range []string{"external-controller", "hunter2", "allow-lan: true", "socks-port", "proxy-providers", "nameserver", "DOMAIN-SUFFIX", "proxy-groups", "url-test"} {
		if strings.Contains(cfg, gone) {
			t.Errorf("the config kept %q:\n%s", gone, cfg)
		}
	}
	// the node, its fields, and the listener pinned to it
	for _, want := range []string{"JP Tokyo 01", "chacha20-ietf-poly1305", "type: mixed", "127.0.0.1", "MATCH,DIRECT", "proxy: JP Tokyo 01"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("the config lacks %q:\n%s", want, cfg)
		}
	}
	// and no listener for a node the user didn't pick: the node stays in the
	// list (picking it later needs no refetch), but nothing goes through it
	if strings.Contains(cfg, "proxy: US LA 02") {
		t.Errorf("an unpicked node has a listener:\n%s", cfg)
	}
	if strings.Count(cfg, "type: mixed") != 1 {
		t.Errorf("want one listener for one picked node:\n%s", cfg)
	}
}

// TestTheControlInterfaceIsNotTheTestedConfig holds the line between what
// magpie tests (a kernel's configuration as it is written) and what it
// starts: the control interface is the start's alone.
func TestTheControlInterfaceIsNotTheTestedConfig(t *testing.T) {
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	started := p.WithControl("127.0.0.1:43210", "s3cret")
	if strings.Contains(string(p.Config), "s3cret") {
		t.Fatalf("the plan's own config carries the control interface:\n%s", p.Config)
	}
	if !strings.Contains(string(started.Config), "external-controller: 127.0.0.1:43210") || !strings.Contains(string(started.Config), "s3cret") {
		t.Fatalf("the started config has no control interface:\n%s", started.Config)
	}
	// and the start doesn't cost the plan its bindings
	if len(started.Bindings) != 1 || started.Bindings[0].Port != p.Bindings[0].Port {
		t.Fatalf("bindings %+v then %+v", p.Bindings, started.Bindings)
	}
}

// TestTwoSubscriptionsKeepTheirNodesApart is the merge: two vendors' nodes
// of one name, each carried under a name of its own, each with a port of
// its own, and neither moved by the other being added.
func TestTwoSubscriptionsKeepTheirNodesApart(t *testing.T) {
	one, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	two, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	merged := Merge([]SourceDoc{{ID: "", Label: "mine", Sub: one}, {ID: "abc12345", Label: "theirs", Sub: two}})
	if got := len(merged.Nodes); got != 4 {
		t.Fatalf("nodes %d, want the two vendors' four", got)
	}
	// the first subscription's names stay the kernel's names for them, so
	// its listeners and its accounts are the ones they were
	if merged.Nodes[0].Proxy != "JP Tokyo 01" || merged.Nodes[0].Sub != "" {
		t.Fatalf("the first subscription's first node: %+v", merged.Nodes[0])
	}
	if merged.Nodes[2].Proxy != "JP Tokyo 01 (theirs)" || merged.Nodes[2].Sub != "abc12345" {
		t.Fatalf("the second subscription's first node: %+v", merged.Nodes[2])
	}
	// the first subscription's ports are the ones it had alone: adding a
	// subscription is not a rewrite of the accounts bound to it
	alone, err := one.Plan(picksOf("JP Tokyo 01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	both, err := merged.Plan([]Pick{{Node: "JP Tokyo 01"}, {Sub: "abc12345", Node: "JP Tokyo 01"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if both.Bindings[0].Port != alone.Bindings[0].Port {
		t.Fatalf("the first subscription's port moved: %d then %d", alone.Bindings[0].Port, both.Bindings[0].Port)
	}
	if both.Bindings[1].Port == both.Bindings[0].Port {
		t.Fatalf("two subscriptions' nodes share a port: %+v", both.Bindings)
	}
	// and each listener is pinned to its own node, by the kernel's name
	if !strings.Contains(string(both.Config), "proxy: JP Tokyo 01 (theirs)") {
		t.Fatalf("the second subscription's listener:\n%s", both.Config)
	}
	// every node is carried by name, which is where a test reaches one
	if both.Proxies[Pick{Sub: "abc12345", Node: "US LA 02"}] != "US LA 02 (theirs)" {
		t.Fatalf("proxies %v", both.Proxies)
	}
}

func TestAPlanRefusesANodeItDoesNotHave(t *testing.T) {
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Plan(picksOf("no such node"), nil); err == nil || !strings.Contains(err.Error(), "no such node") {
		t.Fatalf("err %v", err)
	}
}

func TestAPlanStepsOverAPortAnotherHolds(t *testing.T) {
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	mine := portOf("JP Tokyo 01")
	p, err := s.Plan(picksOf("JP Tokyo 01"), map[int]bool{mine: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Bindings[0].Port; got == mine {
		t.Fatalf("took the port another holds: %d", got)
	}
	if got := p.Bindings[0].Port; got < PortFirst || got >= PortFirst+PortCount {
		t.Fatalf("port %d is outside %d-%d", got, PortFirst, PortFirst+PortCount-1)
	}
}

func TestTwoNodesOnOnePortAreGivenTwo(t *testing.T) {
	// two names that hash alike: found rather than made up, so the test
	// says what a collision is
	names := collide(t, 2)
	var b strings.Builder
	b.WriteString("proxies:\n")
	for _, n := range names {
		b.WriteString("  - name: \"" + n + "\"\n    type: ss\n    server: a.example.com\n    port: 443\n    cipher: aes-128-gcm\n    password: p\n")
	}
	s, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	// a second node whose name hashes to a taken port takes the next free
	// one: refusing the whole kernel for it left a user with ten nodes
	// unable to start about one time in twelve
	plan, err := s.Plan(picksOf(names...), nil)
	if err != nil {
		t.Fatalf("two nodes hashing alike: %v", err)
	}
	if len(plan.Bindings) != 2 {
		t.Fatalf("bindings %+v", plan.Bindings)
	}
	if plan.Bindings[0].Port == plan.Bindings[1].Port {
		t.Fatalf("both took %d", plan.Bindings[0].Port)
	}
	// and the same picks, sent the other way round, give the same ports:
	// which one steps over depends on the keys, not on the order
	again, err := s.Plan(picksOf(names[1], names[0]), nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Bindings[0].Port != plan.Bindings[0].Port || again.Bindings[1].Port != plan.Bindings[1].Port {
		t.Fatalf("ports moved with the order: %v then %v", plan.Ports(), again.Ports())
	}
}

// collide finds n node names whose ports collide: the first name is the
// seed, the rest are found by trying, which is how a vendor's list can
// hold two.
func collide(t *testing.T, n int) []string {
	t.Helper()
	seen := map[int]string{}
	var out []string
	for i := 0; i < 200000 && len(out) < n; i++ {
		name := "node-" + strconv.Itoa(i)
		p := portOf(name)
		if _, ok := seen[p]; ok {
			if len(out) == 0 {
				out = append(out, seen[p])
			}
			out = append(out, name)
			continue
		}
		seen[p] = name
	}
	if len(out) < n {
		t.Skip("no collision found in the range")
	}
	return out[:n]
}

func TestTheConfigIsWrittenWhereTheKernelReadsIt(t *testing.T) {
	if got := ConfigPath(); !strings.HasSuffix(got, filepath.Join("kernel", Version, "run", "config.yaml")) {
		t.Fatalf("ConfigPath %q", got)
	}
	if got := BinaryPath(); !strings.Contains(got, filepath.Join("kernel", Version)) {
		t.Fatalf("BinaryPath %q", got)
	}
}

func TestEveryBuildMagpieKnowsIsChecksummed(t *testing.T) {
	for key, b := range builds {
		if len(b.sha256) != 64 {
			t.Errorf("%s: sha256 %q is not 64 hex digits", key, b.sha256)
		}
		if strings.Trim(b.sha256, "0") == "" {
			t.Errorf("%s: no checksum", key)
		}
		if !strings.Contains(b.file, Version) {
			t.Errorf("%s: %q doesn't name %s", key, b.file, Version)
		}
	}
	if _, ok := BuildFor("windows", "amd64"); !ok {
		t.Error("no windows/amd64 build")
	}
	if _, ok := BuildFor("linux", "amd64"); !ok {
		t.Error("no linux/amd64 build")
	}
	if _, ok := BuildFor("plan9", "mips"); ok {
		t.Error("a computer magpie knows no build for has one")
	}
}

func TestTheStateRoundTrips(t *testing.T) {
	want := State{
		Subscriptions: []Source{
			{ID: "", Name: "mine", URL: "https://sub.example.com/clash", Header: map[string]string{"User-Agent": "clash-verge/v2"}, Enabled: true},
			{ID: "abc12345", Name: "theirs", URL: "https://other.example.com/clash", Enabled: true},
		},
		Picks:     []Pick{{Node: "JP Tokyo 01"}, {Sub: "abc12345", Node: "US LA 02"}},
		AutoStart: true,
	}
	if err := SaveState(want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadState()
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if len(got.Subscriptions) != 2 || got.Subscriptions[0].URL != want.Subscriptions[0].URL {
		t.Fatalf("subscriptions %+v", got.Subscriptions)
	}
	if got.Subscriptions[0].Header["User-Agent"] != "clash-verge/v2" {
		t.Fatalf("header %v", got.Subscriptions[0].Header)
	}
	if len(got.Picks) != 2 || got.Picks[1].Sub != "abc12345" || got.Picks[1].Node != "US LA 02" {
		t.Fatalf("picks %+v", got.Picks)
	}
	if !got.AutoStart {
		t.Fatal("autostart wasn't kept")
	}
}

// TestTheSingleSubscriptionMagpieHadBecomesTheFirst is the state before
// there was a list: one subscription and the nodes picked from it, read as
// the first of the list, under the id "" its ports were made with.
func TestTheSingleSubscriptionMagpieHadBecomesTheFirst(t *testing.T) {
	path := StatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `{"subscription":"https://sub.example.com/clash","nodes":["JP Tokyo 01"],"autoStart":true,"fetchedAt":"2026-11-14T23:23:16+08:00"}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })
	got, ok, err := LoadState()
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if len(got.Subscriptions) != 1 || got.Subscriptions[0].ID != "" || got.Subscriptions[0].URL != "https://sub.example.com/clash" || !got.Subscriptions[0].Enabled {
		t.Fatalf("subscriptions %+v", got.Subscriptions)
	}
	if len(got.Picks) != 1 || got.Picks[0].Sub != "" || got.Picks[0].Node != "JP Tokyo 01" {
		t.Fatalf("picks %+v", got.Picks)
	}
	if !got.AutoStart || got.Subscription != "" || len(got.Nodes) != 0 {
		t.Fatalf("the old fields are still read as the state: %+v", got)
	}
	// and the port it keeps is the one the pick was bound to before
	if portOf(keyOf(got.Picks[0].Sub, got.Picks[0].Node)) != portOf("JP Tokyo 01") {
		t.Fatal("the migrated pick's port moved")
	}
}

func TestABrokenStateIsNotAnEmptyOne(t *testing.T) {
	path := StatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })
	if _, ok, err := LoadState(); err == nil || ok {
		t.Fatalf("a state that can't be read was taken: ok=%v err=%v", ok, err)
	}
}

// The id is the address's, not a random one: a subscription removed and
// added back keeps its nodes' ports, and the accounts bound to them.
func TestASubscriptionKeepsItsPortsWhenAddedBack(t *testing.T) {
	first := sourceID("https://vendor.example.com/sub/abc", nil)
	again := sourceID("https://vendor.example.com/sub/abc", map[string]bool{"other": true})
	if first != again {
		t.Fatalf("%s then %s", first, again)
	}
	if first == sourceID("https://vendor.example.com/sub/xyz", nil) {
		t.Fatal("two addresses got one id")
	}
	// the same address twice is two subscriptions, each its own id
	if dup := sourceID("https://vendor.example.com/sub/abc", map[string]bool{first: true}); dup == first {
		t.Fatalf("a second copy took %s", dup)
	}
}
