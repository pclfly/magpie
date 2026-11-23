package kernel

import (
	"encoding/base64"
	"strings"
	"testing"
)

// aLinkList is a vendor's list as a client that isn't Clash is served it:
// one URI a line, base64 of that.
const aLinkList = `anytls://1daf560f-3476-4b44-94dd-cc3830e124c3@ddy.jc777.cc:61299/?type=tcp&insecure=1&fp=chrome&sni=mgzz2.ntjs.example#%7C%F0%9F%87%BA%F0%9F%87%B8%7C%20US%2001%20%7C%20X2
ss://Y2hhY2hhMjAtaWV0Zi1wb2x5MTMwNTpwdzE@43.159.2.115:443#%7C%F0%9F%87%AD%F0%9F%87%B0%7C%20HK%201
vless://7e6f0dd5-edd9-4897-b345-c76c75959d6e@92.118.235.159:443?encryption=none&security=reality&sni=www.tesla.com&fp=chrome&pbk=1oFF68yaRW178GtUQCnEGguB7vaw9rxCyHD7bv-H3DM&sid=af23c85497b1d7eb&type=tcp&flow=xtls-rprx-vision#JP%20reality
trojan://pw2@la.example.com:443?sni=la.example.com&type=ws&path=%2Fws&host=la.example.com#US%20trojan
hysteria2://pw3@lax.example.com:443?sni=lax.example.com&insecure=1&obfs=salamander&obfs-password=x#LAX%20HY2
vmess://eyJwcyI6IlVTIHZtZXNzIiwiYWRkIjoibGEuZXhhbXBsZS5jb20iLCJwb3J0IjoiODQ0MyIsImlkIjoiMTExMTExMTEtMjIyMi0zMzMzLTQ0NDQtNTU1NTU1NTU1NTU1IiwiYWlkIjoiMCIsInNjeSI6ImF1dG8iLCJuZXQiOiJ3cyIsImhvc3QiOiJsYS5leGFtcGxlLmNvbSIsInBhdGgiOiIvdm0iLCJ0bHMiOiJ0bHMifQ==
ssr://bm90LWEtbGlzdC1pdC1yZWFkcw
`

// TestALinkListIsTheNodes is a vendor's list of links as a subscription:
// each link the proxy its own client would send, named by its fragment.
func TestALinkListIsTheNodes(t *testing.T) {
	s, err := Parse([]byte(aLinkList))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"|🇺🇸| US 01 | X2", "|🇭🇰| HK 1", "JP reality", "US trojan", "LAX HY2", "US vmess"}
	if got := s.Names(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("names %q, want %q", got, want)
	}
	// the base64 of the same list is the same list
	wrapped := base64.StdEncoding.EncodeToString([]byte(aLinkList))
	s2, err := Parse([]byte(wrapped))
	if err != nil {
		t.Fatalf("a base64 list: %v", err)
	}
	if strings.Join(s2.Names(), "|") != strings.Join(want, "|") {
		t.Fatalf("a base64 list reads as %q", s2.Names())
	}
	// the links' own fields are mihomo's
	p := proxiesOf(t, s)
	anytls := p["|🇺🇸| US 01 | X2"]
	if anytls["type"] != "anytls" || anytls["server"] != "ddy.jc777.cc" || anytls["port"] != 61299 || anytls["password"] != "1daf560f-3476-4b44-94dd-cc3830e124c3" {
		t.Fatalf("anytls: %+v", anytls)
	}
	if anytls["sni"] != "mgzz2.ntjs.example" || anytls["skip-cert-verify"] != true || anytls["client-fingerprint"] != "chrome" {
		t.Fatalf("anytls: %+v", anytls)
	}
	ss := p["|🇭🇰| HK 1"]
	if ss["type"] != "ss" || ss["cipher"] != "chacha20-ietf-poly1305" || ss["password"] != "pw1" {
		t.Fatalf("ss: %+v", ss)
	}
	vless := p["JP reality"]
	if vless["type"] != "vless" || vless["uuid"] != "7e6f0dd5-edd9-4897-b345-c76c75959d6e" || vless["flow"] != "xtls-rprx-vision" {
		t.Fatalf("vless: %+v", vless)
	}
	if vless["tls"] != true || vless["servername"] != "www.tesla.com" {
		t.Fatalf("vless: %+v", vless)
	}
	reality, _ := vless["reality-opts"].(map[string]any)
	if reality["public-key"] != "1oFF68yaRW178GtUQCnEGguB7vaw9rxCyHD7bv-H3DM" || reality["short-id"] != "af23c85497b1d7eb" {
		t.Fatalf("vless reality: %+v", reality)
	}
	trojan := p["US trojan"]
	if trojan["type"] != "trojan" || trojan["password"] != "pw2" || trojan["sni"] != "la.example.com" {
		t.Fatalf("trojan: %+v", trojan)
	}
	ws, _ := trojan["ws-opts"].(map[string]any)
	if trojan["network"] != "ws" || ws["path"] != "/ws" {
		t.Fatalf("trojan ws: %+v", trojan)
	}
	hy := p["LAX HY2"]
	if hy["type"] != "hysteria2" || hy["obfs"] != "salamander" || hy["obfs-password"] != "x" || hy["skip-cert-verify"] != true {
		t.Fatalf("hysteria2: %+v", hy)
	}
	vm := p["US vmess"]
	if vm["type"] != "vmess" || vm["uuid"] != "11111111-2222-3333-4444-555555555555" || vm["alterId"] != 0 || vm["tls"] != true {
		t.Fatalf("vmess: %+v", vm)
	}
	ws2, _ := vm["ws-opts"].(map[string]any)
	if vm["network"] != "ws" || ws2["path"] != "/vm" {
		t.Fatalf("vmess ws: %+v", vm)
	}
}

// proxiesOf is the subscription's proxies by name, as mihomo reads them.
func proxiesOf(t *testing.T, s *Subscription) map[string]map[string]any {
	t.Helper()
	list, _ := s.doc["proxies"].([]any)
	out := map[string]map[string]any{}
	for _, x := range list {
		m := x.(map[string]any)
		out[m["name"].(string)] = m
	}
	return out
}

// TestALinkListWithNothingItReads says what it saw: a list of a kind this
// doesn't read is a message, not an empty subscription.
func TestALinkListWithNothingItReads(t *testing.T) {
	if _, err := Parse([]byte("ssr://bm90LWEtbGlzdC1pdC1yZWFkcw\nhttp://x/y\n")); err == nil || !strings.Contains(err.Error(), "ssr") {
		t.Fatalf("err %v", err)
	}
}

// TestTwoLinksNamedAlikeStayTwoNodes: mihomo can't hold two proxies of one
// name, and a port is a hash of the name, so the second is numbered.
func TestTwoLinksNamedAlikeStayTwoNodes(t *testing.T) {
	list := strings.Join([]string{
		"anytls://pw@a.example.com:443#HK%2001",
		"anytls://pw@b.example.com:443#HK%2001",
		"anytls://pw@c.example.com:443#HK%2001",
	}, "\n")
	s, err := Parse([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.Names(), "|"); got != "HK 01|HK 01 2|HK 01 3" {
		t.Fatalf("names %q", got)
	}
}

// TestAClashDocumentIsReadBeforeAList: a vendor's own file is what it says
// it is, and a Clash document is read as one.
func TestAClashDocumentIsReadBeforeAList(t *testing.T) {
	s, err := Parse([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Nodes) != 2 || s.Nodes[0].Name != "JP Tokyo 01" {
		t.Fatalf("names %v", s.Names())
	}
}
