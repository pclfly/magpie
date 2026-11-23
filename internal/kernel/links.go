package kernel

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// A vendor answers a Clash client with a Clash file and everyone else with
// a list of node links — base64, one URI a line (朵朵机场's Clash file has
// three of its nodes and its list 29). This reads that list: the links
// mihomo runs, each as the proxy the client that wrote the link would send
// (ss, vmess, vless, trojan, hysteria2, anytls, tuic), with the link's
// fragment as the node's name.

// linksOf is the text of a link list: b itself when it holds links, else
// base64 of it.
func linksOf(b []byte) string {
	s := strings.TrimSpace(string(b))
	if strings.Contains(s, "://") {
		return s
	}
	// a base64 body may be wrapped; its padding may be left out
	flat := strings.Join(strings.Fields(s), "")
	if flat == "" {
		return s
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding,
	} {
		if out, err := enc.DecodeString(flat); err == nil && strings.Contains(string(out), "://") {
			return string(out)
		}
	}
	if pad := len(flat) % 4; pad != 0 {
		if out, err := base64.RawStdEncoding.DecodeString(flat + strings.Repeat("=", 4-pad)); err == nil && strings.Contains(string(out), "://") {
			return string(out)
		}
	}
	return s
}

// parseLinks is the subscription a vendor's link list holds. A line that
// isn't a link this reads — an empty one, a comment, a scheme mihomo has no
// proxy for — is passed over; one that is a link it can't read names the
// line. No link at all is ErrNoNodes, saying what the list held instead.
func parseLinks(b []byte) (*Subscription, error) {
	text := linksOf(b)
	var proxies []any
	seen := map[string]int{}
	var schemes []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "://") {
			continue
		}
		scheme := strings.ToLower(line[:strings.Index(line, "://")])
		p, ok, err := linkProxy(line)
		if err != nil {
			return nil, err
		}
		if !ok {
			if len(schemes) < 4 && !slicesContains(schemes, scheme) {
				schemes = append(schemes, scheme)
			}
			continue
		}
		// two links may name a node alike: mihomo can't hold two proxies of
		// one name, and a port is a hash of the name
		name, _ := p["name"].(string)
		if n := seen[name]; n > 0 {
			seen[name] = n + 1
			name = name + " " + strconv.Itoa(n+1)
			p["name"] = name
		}
		seen[name] = 1
		proxies = append(proxies, p)
	}
	if len(proxies) == 0 {
		if len(schemes) > 0 {
			return nil, fmt.Errorf("%w: it lists %s links, which this reads not", ErrNoNodes, strings.Join(schemes, ", "))
		}
		return nil, ErrNoNodes
	}
	s := &Subscription{Nodes: make([]Node, 0, len(proxies)), doc: map[string]any{"proxies": proxies}}
	for _, x := range proxies {
		p := x.(map[string]any)
		name, _ := p["name"].(string)
		typ, _ := p["type"].(string)
		s.Nodes = append(s.Nodes, Node{Name: name, Type: typ, Proxy: name})
	}
	return s, nil
}

// slicesContains is a name in a short list, kept without importing slices
// for four words.
func slicesContains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// linkProxy is one link as mihomo's proxy, and whether this reads its
// scheme at all.
func linkProxy(line string) (map[string]any, bool, error) {
	scheme := strings.ToLower(line[:strings.Index(line, "://")])
	body := line[strings.Index(line, "://")+3:]
	// a fragment is the node's name, percent-encoded as a URL's is
	name := ""
	if i := strings.Index(body, "#"); i >= 0 {
		raw, err := url.PathUnescape(body[i+1:])
		if err != nil {
			raw = body[i+1:]
		}
		name = strings.TrimSpace(raw)
		body = body[:i]
	}
	switch scheme {
	case "vmess":
		// the whole link is base64 of a JSON object, no user part
		return vmessProxy(body, name)
	case "ss", "vless", "trojan", "hysteria2", "hy2", "anytls", "tuic":
	default:
		return nil, false, nil
	}
	u, err := url.Parse(scheme + "://" + body)
	if err != nil || u.Hostname() == "" {
		return nil, true, fmt.Errorf("the link %q has no address", scheme+"://"+body)
	}
	port, _ := strconv.Atoi(u.Port())
	if port == 0 {
		return nil, true, fmt.Errorf("the link %q has no port", scheme+"://"+body)
	}
	q := u.Query()
	if name == "" {
		name = scheme + "-" + u.Hostname() + ":" + u.Port()
	}
	p := map[string]any{"name": name, "type": scheme, "server": u.Hostname(), "port": port}
	switch scheme {
	case "ss":
		ssProxy(p, u, q)
	case "vless":
		vlessProxy(p, u, q)
	case "trojan":
		p["password"], _ = url.PathUnescape(u.User.Username())
		p["udp"] = true
		tlsOpts(p, q, "sni")
		nestedNet(p, q)
	case "hysteria2", "hy2":
		p["type"] = "hysteria2"
		p["password"], _ = url.PathUnescape(u.User.Username())
		tlsOpts(p, q, "sni")
		if o := first(q, "obfs"); o != "" {
			p["obfs"] = o
			if v := first(q, "obfs-password", "obfsPassword", "obfs-password"); v != "" {
				p["obfs-password"] = v
			}
		}
	case "anytls":
		p["password"], _ = url.PathUnescape(u.User.Username())
		tlsOpts(p, q, "sni")
		if fp := first(q, "fp", "client-fingerprint"); fp != "" {
			p["client-fingerprint"] = fp
		}
	case "tuic":
		// tuic://uuid:password@host:port
		p["uuid"] = u.User.Username()
		if pass, ok := u.User.Password(); ok {
			p["password"], _ = url.PathUnescape(pass)
		}
		tlsOpts(p, q, "sni")
		if cc := first(q, "congestion_control", "congestion-controller"); cc != "" {
			p["congestion-controller"] = cc
		}
	}
	return p, true, nil
}

// first is the first of names the query has, "" when it has none.
func first(q url.Values, names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(q.Get(n)); v != "" {
			return v
		}
	}
	return ""
}

// truthy is a query's switch: 1, true, yes, on.
func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// tlsQ is whether a link's query asks for TLS: security=tls, reality or
// xtls, or tls=1.
func tlsQ(q url.Values) bool {
	switch strings.ToLower(strings.TrimSpace(q.Get("security"))) {
	case "tls", "reality", "xtls":
		return true
	}
	return truthy(q.Get("tls"))
}

// tlsOpts is a link's TLS settings as mihomo's, for the proxies that are
// TLS by nature — trojan, hysteria2, anytls, tuic have no switch of their
// own: the server name, a certificate the link says not to check, and the
// ALPN.
func tlsOpts(p map[string]any, q url.Values, sniKey string) {
	if sni := first(q, sniKey, "sni", "peer", "servername"); sni != "" {
		p[sniKey] = sni
	}
	if truthy(first(q, "allowInsecure", "insecure", "skip-cert-verify")) {
		p["skip-cert-verify"] = true
	}
	if alpn := first(q, "alpn"); alpn != "" {
		var list []any
		for _, a := range strings.Split(alpn, ",") {
			if a = strings.TrimSpace(a); a != "" {
				list = append(list, a)
			}
		}
		if len(list) > 0 {
			p["alpn"] = list
		}
	}
}

// nestedNet is a link's transport as mihomo's: the network, and where it
// keeps its path and host.
func nestedNet(p map[string]any, q url.Values) {
	net := strings.ToLower(first(q, "type", "network"))
	switch net {
	case "", "tcp", "raw":
		if h := first(q, "headerType"); h == "http" {
			p["network"] = "http"
			opts := map[string]any{}
			if path := first(q, "path"); path != "" {
				if opts["path"] = strings.Split(path, ","); len(opts["path"].([]string)) == 1 {
					opts["path"] = path
				}
			}
			if host := first(q, "host"); host != "" {
				opts["headers"] = map[string]any{"Host": strings.Split(host, ",")}
			}
			if len(opts) > 0 {
				p["http-opts"] = opts
			}
		}
		return
	case "ws":
		p["network"] = "ws"
		opts := map[string]any{}
		if path := first(q, "path"); path != "" {
			opts["path"] = path
		}
		if host := first(q, "host"); host != "" {
			opts["headers"] = map[string]any{"Host": host}
		}
		if len(opts) > 0 {
			p["ws-opts"] = opts
		}
	case "grpc":
		p["network"] = "grpc"
		if svc := first(q, "serviceName", "grpc-service-name"); svc != "" {
			p["grpc-opts"] = map[string]any{"grpc-service-name": svc}
		}
	case "h2", "http":
		p["network"] = "h2"
		opts := map[string]any{}
		if host := first(q, "host"); host != "" {
			opts["host"] = strings.Split(host, ",")
		}
		if path := first(q, "path"); path != "" {
			opts["path"] = path
		}
		if len(opts) > 0 {
			p["h2-opts"] = opts
		}
	}
}

// ssProxy is a Shadowsocks link: SIP002 (userinfo plain or base64) with
// mihomo's cipher, password and, when the link names one, its plugin.
func ssProxy(p map[string]any, u *url.URL, q url.Values) {
	method, password := "", ""
	userinfo := u.User.String()
	if dec, err := base64.RawStdEncoding.DecodeString(pad4(userinfo)); err == nil && strings.Contains(string(dec), ":") {
		method, password, _ = strings.Cut(string(dec), ":")
	} else if dec, err := base64.StdEncoding.DecodeString(pad4(userinfo)); err == nil && strings.Contains(string(dec), ":") {
		method, password, _ = strings.Cut(string(dec), ":")
	} else if m, pw, ok := strings.Cut(userinfo, ":"); ok {
		method, password = m, pw
	}
	// a name-only userinfo with the password in the query is not SIP002
	p["cipher"] = strings.TrimSpace(method)
	p["password"], _ = url.PathUnescape(strings.TrimSpace(password))
	p["udp"] = true
	plugin := first(q, "plugin")
	if plugin == "" {
		return
	}
	parts := strings.Split(plugin, ";")
	opts := map[string]any{}
	for _, kv := range parts[1:] {
		k, v, _ := strings.Cut(kv, "=")
		switch strings.TrimSpace(k) {
		case "obfs":
			opts["mode"] = v
		case "obfs-host":
			opts["host"] = v
		case "host":
			opts["host"] = v
		case "path":
			opts["path"] = v
		case "tls":
			opts["tls"] = true
		case "mode":
			if v == "websocket" || v == "ws" {
				opts["mode"] = "websocket"
			}
		}
	}
	switch strings.TrimSpace(parts[0]) {
	case "obfs-local", "simple-obfs", "obfs":
		p["plugin"] = "obfs"
	case "v2ray-plugin":
		p["plugin"] = "v2ray-plugin"
	case "":
		return
	default:
		p["plugin"] = strings.TrimSpace(parts[0])
	}
	if len(opts) > 0 {
		p["plugin-opts"] = opts
	}
}

// pad4 is b made a whole number of base64 groups, still unpadded.
func pad4(b string) string {
	if n := len(b) % 4; n != 0 {
		return b + strings.Repeat("=", 4-n)
	}
	return b
}

// vmessProxy is a vmess link: base64 of the object the client wrote.
func vmessProxy(body, name string) (map[string]any, bool, error) {
	raw, err := base64.RawStdEncoding.DecodeString(pad4(body))
	if err != nil {
		if raw, err = base64.StdEncoding.DecodeString(pad4(body)); err != nil {
			return nil, true, fmt.Errorf("the vmess link isn't base64: %w", err)
		}
	}
	var v struct {
		PS   string `json:"ps"`
		Add  string `json:"add"`
		Port any    `json:"port"`
		ID   string `json:"id"`
		Aid  any    `json:"aid"`
		Scy  string `json:"scy"`
		Net  string `json:"net"`
		Host string `json:"host"`
		Path string `json:"path"`
		TLS  string `json:"tls"`
		SNI  string `json:"sni"`
		ALPN string `json:"alpn"`
		FP   string `json:"fp"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, true, fmt.Errorf("the vmess link isn't JSON: %w", err)
	}
	if name == "" {
		name = strings.TrimSpace(v.PS)
	}
	if name == "" {
		name = "vmess-" + v.Add
	}
	if v.Add == "" || v.ID == "" {
		return nil, true, errors.New("a vmess link without its address or id")
	}
	port, _ := strconv.Atoi(fmt.Sprint(v.Port))
	aid, _ := strconv.Atoi(fmt.Sprint(v.Aid))
	p := map[string]any{"name": name, "type": "vmess", "server": v.Add, "port": port, "uuid": v.ID, "alterId": aid, "cipher": "auto", "udp": true}
	if v.Scy != "" {
		p["cipher"] = v.Scy
	}
	q := url.Values{}
	if v.TLS == "tls" {
		p["tls"] = true
	}
	if v.SNI != "" {
		p["servername"] = v.SNI
	}
	if v.FP != "" {
		p["client-fingerprint"] = v.FP
	}
	if v.ALPN != "" {
		q.Set("alpn", v.ALPN)
	}
	if v.Net != "" {
		q.Set("type", v.Net)
	}
	if v.Host != "" {
		q.Set("host", v.Host)
	}
	if v.Path != "" {
		q.Set("path", v.Path)
	}
	nestedNet(p, q)
	if v.TLS == "tls" {
		if alpn := v.ALPN; alpn != "" {
			var list []any
			for _, a := range strings.Split(alpn, ",") {
				if a = strings.TrimSpace(a); a != "" {
					list = append(list, a)
				}
			}
			if len(list) > 0 {
				p["alpn"] = list
			}
		}
	}
	return p, true, nil
}

// vlessProxy is a VLESS link: its id, its flow, and the transport and TLS
// the query names — a reality's key and short id in mihomo's own fields.
func vlessProxy(p map[string]any, u *url.URL, q url.Values) {
	p["uuid"] = u.User.Username()
	p["udp"] = true
	if flow := first(q, "flow"); flow != "" {
		p["flow"] = flow
	}
	if fp := first(q, "fp", "client-fingerprint"); fp != "" {
		p["client-fingerprint"] = fp
	}
	if sni := first(q, "sni", "servername", "peer"); sni != "" {
		p["servername"] = sni
	}
	if tlsQ(q) {
		p["tls"] = true
		if truthy(first(q, "allowInsecure", "insecure", "skip-cert-verify")) {
			p["skip-cert-verify"] = true
		}
	}
	if pk := first(q, "pbk", "public-key"); pk != "" {
		p["reality-opts"] = map[string]any{"public-key": pk, "short-id": first(q, "sid", "short-id")}
		p["tls"] = true
	}
	nestedNet(p, q)
}
