package kernel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestWatchRefreshFetchesADueOnlineSubscription: the runtime timer fetches
// an enabled online subscription once it is a day old, and leaves a local
// file and a turned-off subscription alone however old they are.
func TestWatchRefreshFetchesADueOnlineSubscription(t *testing.T) {
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		w.Write([]byte(clashYAML))
	}))
	defer srv.Close()
	t.Cleanup(func() {
		os.RemoveAll(filepath.Dir(KeptPath("online")))
		os.RemoveAll(filepath.Dir(KeptPath("local")))
	})

	localDoc := strings.Replace(clashYAML, "JP Tokyo 01", "MY OWN 01", 1)
	if err := os.MkdirAll(filepath.Dir(KeptPath("local")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(KeptPath("local"), []byte(localDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	localAt := now.Add(-2 * fetchedEvery)
	offAt := now.Add(-2 * fetchedEvery)
	m := New()
	if _, err := m.SetState(State{Subscriptions: []Source{
		{ID: "online", URL: srv.URL, Enabled: true, FetchedAt: now.Add(-fetchedEvery + 150*time.Millisecond)},
		{ID: "local", File: "mine.yaml", Enabled: true, FetchedAt: localAt},
		{ID: "off", URL: srv.URL, Enabled: false, FetchedAt: offAt},
	}}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.WatchRefresh(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	deadline := time.Now().Add(5 * time.Second)
	for {
		s := m.State()
		if len(s.Subscriptions) == 3 && s.Subscriptions[0].FetchedAt.After(now) {
			if got := fetches.Load(); got != 1 {
				t.Fatalf("the vendor was asked %d times, want once for the online subscription", got)
			}
			if s.Subscriptions[1].FetchedAt != localAt {
				t.Fatalf("the local subscription's read time moved: %v", s.Subscriptions[1].FetchedAt)
			}
			if s.Subscriptions[2].FetchedAt != offAt {
				t.Fatalf("the turned-off subscription's read time moved: %v", s.Subscriptions[2].FetchedAt)
			}
			kept, err := os.ReadFile(KeptPath("local"))
			if err != nil || string(kept) != localDoc {
				t.Fatalf("the local file was rewritten: %v %q", err, kept)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the due online subscription was not fetched: %+v", m.State().Subscriptions)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestStaleAndNextRefreshSkipLocalAndTurnedOff holds which subscriptions
// the runtime timer looks at: only enabled ones with an address.
func TestStaleAndNextRefreshSkipLocalAndTurnedOff(t *testing.T) {
	m := New()
	old := time.Now().Add(-3 * fetchedEvery)
	if _, err := m.SetState(State{Subscriptions: []Source{
		{ID: "local", File: "mine.yaml", Enabled: true, FetchedAt: old},
		{ID: "off", URL: "https://off.example.com/sub", Enabled: false, FetchedAt: old},
	}}); err != nil {
		t.Fatal(err)
	}
	if m.Stale() {
		t.Fatal("a local file or a turned-off subscription is due a fetch")
	}
	if got := m.nextRefresh(); got != refreshEvery {
		t.Fatalf("next refresh in %s, want %s", got, refreshEvery)
	}

	fresh := time.Now()
	if _, err := m.SetState(State{Subscriptions: []Source{
		{ID: "local", File: "mine.yaml", Enabled: true, FetchedAt: old},
		{ID: "off", URL: "https://off.example.com/sub", Enabled: false, FetchedAt: old},
		{ID: "online", URL: "https://sub.example.com/clash", Enabled: true, FetchedAt: fresh},
	}}); err != nil {
		t.Fatal(err)
	}
	if m.Stale() {
		t.Fatal("a fresh online subscription is due a fetch")
	}
	if got := m.nextRefresh(); got <= 0 || got > fetchedEvery || got < fetchedEvery-2*time.Second {
		t.Fatalf("next refresh in %s, want close to %s", got, fetchedEvery)
	}

	if _, err := m.SetState(State{Subscriptions: []Source{
		{ID: "online", URL: "https://sub.example.com/clash", Enabled: true, FetchedAt: old},
	}}); err != nil {
		t.Fatal(err)
	}
	if !m.Stale() {
		t.Fatal("an online subscription last read days ago is not due a fetch")
	}
	if got := m.nextRefresh(); got != 0 {
		t.Fatalf("next refresh in %s, want now", got)
	}
}
