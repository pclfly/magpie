package kernel

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// aVendor serves a subscription: the user's header is what it gates on,
// as a real one does, and a path answers as that vendor would.
func aVendor(t *testing.T, body string, status int, wantHeader string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantHeader != "" && r.Header.Get("User-Agent") != wantHeader {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Write([]byte(body))
	}))
}

func TestFetchKeepsTheListAndTheHeaderIsSent(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "clash-verge/v2.0")
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	s, err := Fetch(context.Background(), "", srv.URL, map[string]string{"User-Agent": "clash-verge/v2.0"})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Nodes) != 2 {
		t.Fatalf("nodes %v", s.Names())
	}
	// the copy kept last is the same document, and is what the kernel
	// starts from when the vendor can't be reached
	kept, err := Loaded("")
	if err != nil {
		t.Fatalf("the kept copy: %v", err)
	}
	if strings.Join(kept.Names(), "|") != strings.Join(s.Names(), "|") {
		t.Fatalf("kept %v", kept.Names())
	}
}

func TestFetchRefusesARefusalAndKeepsNothing(t *testing.T) {
	srv := aVendor(t, "", http.StatusUnauthorized, "")
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	_, err := Fetch(context.Background(), "", srv.URL, nil)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(SubscriptionPath()); err == nil {
		t.Fatal("a refused answer was kept as the list")
	}
}

func TestFetchKeepsABrokenAnswerAside(t *testing.T) {
	srv := aVendor(t, "<html>maintenance</html>", 0, "")
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	if _, err := Fetch(context.Background(), "", srv.URL, nil); err == nil {
		t.Fatal("a page was taken for a subscription")
	}
	// the answer is kept beside the list, under a name that says so, and
	// never over the list itself
	entries, err := os.ReadDir(filepath.Dir(SubscriptionPath()))
	if err != nil {
		t.Fatal(err)
	}
	var broken bool
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".broken") {
			broken = true
		}
	}
	if !broken {
		t.Fatalf("the broken answer wasn't kept: %v", entries)
	}
}

func TestCheckURLRefusesWhatIsNotHTTP(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want bool
	}{
		{"https://sub.example.com/x", true},
		{"http://sub.example.com/x", true},
		{"", true},
		{"file:///etc/passwd", false},
		{"/etc/passwd", false},
		{"ftp://x/y", false},
	} {
		err := CheckURL(c.raw)
		if (err == nil) != c.want {
			t.Errorf("%q: err %v", c.raw, err)
		}
	}
}

// TestASecondSubscriptionsCopyIsItsOwn is what a list of subscriptions
// means for the copies: each keeps its own file, and the first one's stays
// where it was, so an upgrade doesn't make a vendor's list look unfetched.
func TestASecondSubscriptionsCopyIsItsOwn(t *testing.T) {
	srv := aVendor(t, clashYAML, 0, "")
	defer srv.Close()
	t.Cleanup(func() {
		os.Remove(SubscriptionPath())
		os.RemoveAll(filepath.Dir(KeptPath("abc12345")))
	})
	if _, err := Fetch(context.Background(), "abc12345", srv.URL, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(KeptPath("abc12345")); err != nil {
		t.Fatalf("the second subscription's copy: %v", err)
	}
	if _, err := Loaded(""); err == nil {
		t.Fatal("the first subscription's copy was written for the second")
	}
	s, err := Loaded("abc12345")
	if err != nil || len(s.Nodes) != 2 {
		t.Fatalf("the second subscription's copy: %v %v", s, err)
	}
}

// TestFetchSendsTheUsersAgent: what the user named is what the ask sends —
// a vendor gates its list on it — and a Clash document is a subscription,
// so there is no second ask.
func TestFetchSendsTheUsersAgent(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("User-Agent"))
		w.Write([]byte(clashYAML))
	}))
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	if _, err := Fetch(context.Background(), "", srv.URL, map[string]string{"User-Agent": "mine/1"}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "mine/1" {
		t.Fatalf("asked with %q", got)
	}
}

// TestFetchFallsBackToAClashClient: a vendor answers only a Clash client's
// agent, and is asked again as one — the file its own client writes.
func TestFetchFallsBackToAClashClient(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "clash.meta/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write([]byte(clashYAML))
	}))
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	s, err := Fetch(context.Background(), "", srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if asked != 2 {
		t.Fatalf("asked %d times, want the plain ask and the Clash one", asked)
	}
	if len(s.Nodes) != 2 {
		t.Fatalf("nodes %v", s.Names())
	}
}

// TestFetchKeepsALinkListWithoutAskingAgain: a list of links is a
// subscription as it is, and the whole of one whose Clash file has a few
// nodes — no second ask.
func TestFetchKeepsALinkListWithoutAskingAgain(t *testing.T) {
	asked := 0
	body := base64.StdEncoding.EncodeToString([]byte(aLinkList))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Write([]byte(body))
	}))
	defer srv.Close()
	t.Cleanup(func() { os.Remove(SubscriptionPath()) })
	s, err := Fetch(context.Background(), "", srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("asked %d times, want one", asked)
	}
	if len(s.Nodes) != 6 {
		t.Fatalf("nodes %v", s.Names())
	}
	// and the kept copy is the list, which a start reads again
	kept, err := Loaded("")
	if err != nil || len(kept.Nodes) != 6 {
		t.Fatalf("the kept copy: %v %v", kept, err)
	}
}
