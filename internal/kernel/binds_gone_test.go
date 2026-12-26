package kernel

import (
	"errors"
	"os"
	"testing"
)

// ownState is a state of this test's own: the package's tests share one
// home, and a bind another test left in kernel.json must not be read here.
func ownState(t *testing.T) {
	t.Helper()
	if err := os.Remove(StatePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(StatePath()) })
}

// A bind of a provider that is gone is taken out of the state at the next
// start: nothing could write its address, since the provider isn't there to
// hold one, and the page has no provider to take it back on — so every
// start would ask again and say so. A bind of a provider that is there
// stays, whatever else is wrong with it.
func TestABindOfAProviderThatIsGoneIsTakenOut(t *testing.T) {
	ownState(t)
	written := aWriter(t)
	written.exists = func(id string) bool { return id != "gone" }

	m := New(WithBindings(written))
	if _, err := m.SetBind(Bind{Provider: "codex", User: "a@example.com", Sub: "one", Node: "JP Tokyo 01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetBind(Bind{Provider: "gone", User: "b@example.com", Sub: "one", Node: "US LA 02"}); err != nil {
		t.Fatal(err)
	}
	plan := aPlanFor(t, "one", []Pick{{Sub: "one", Node: "JP Tokyo 01"}, {Sub: "one", Node: "US LA 02"}})
	if _, err := m.ApplyBinds(plan); err != nil {
		t.Fatal(err)
	}
	binds := m.Binds()
	if len(binds) != 1 || binds[0].Provider != "codex" {
		t.Fatalf("binds %+v: a bind of a provider that is gone was kept", binds)
	}
	if _, ok := written.written["gone/b@example.com"]; ok {
		t.Fatal("an address was written for a provider that is gone")
	}
	// and it stays out: a manager made afresh reads kernel.json, as one
	// after a restart does
	if again := New(); len(again.Binds()) != 1 {
		t.Fatalf("binds after a restart: %+v", again.Binds())
	}
}

// A bind whose provider is there is kept when its node is gone: the page
// says so and the account's address is left as it was, which fails the
// request rather than sending it out through another node.
func TestABindOfAProviderThatIsThereIsKeptWhenItsNodeIsGone(t *testing.T) {
	ownState(t)
	written := aWriter(t)
	written.exists = func(string) bool { return true }

	m := New(WithBindings(written))
	if _, err := m.SetBind(Bind{Provider: "codex", User: "a@example.com", Sub: "one", Node: "JP Tokyo 01"}); err != nil {
		t.Fatal(err)
	}
	other := aPlanFor(t, "one", []Pick{{Sub: "one", Node: "US LA 02"}})
	stale, err := m.ApplyBinds(other)
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 1 || stale[0].Node != "JP Tokyo 01" {
		t.Fatalf("stale %+v", stale)
	}
	if binds := m.Binds(); len(binds) != 1 || binds[0].Node != "JP Tokyo 01" {
		t.Fatalf("binds %+v: a bind whose node is gone was taken out", binds)
	}
}

// A bind of a key that was removed or replaced at its provider is taken
// out at the next start: the provider no longer has that key, so no
// account row can show it and no request can use it, and counting it made
// the page say accounts go out through a node the account list never had.
func TestABindOfAKeyThatIsGoneIsTakenOut(t *testing.T) {
	ownState(t)
	written := aWriter(t)
	written.exists = func(string) bool { return true }
	written.account = func(provider, user, key string) bool { return key == "live-key" }

	m := New(WithBindings(written))
	if _, err := m.SetBind(Bind{Provider: "relay", Key: "live-key", Sub: "one", Node: "JP Tokyo 01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetBind(Bind{Provider: "relay", Key: "gone-key", Sub: "one", Node: "JP Tokyo 01"}); err != nil {
		t.Fatal(err)
	}
	plan := aPlanFor(t, "one", []Pick{{Sub: "one", Node: "JP Tokyo 01"}})
	if _, err := m.ApplyBinds(plan); err != nil {
		t.Fatal(err)
	}
	binds := m.Binds()
	if len(binds) != 1 || binds[0].Key != "live-key" {
		t.Fatalf("binds %+v: the bind of a key the provider no longer holds was kept", binds)
	}
	if _, ok := written.written["relay/gone-key"]; ok {
		t.Fatal("an address was written for a key the provider no longer holds")
	}
	// and it stays out across a restart, as kernel.json holds it
	if again := New(); len(again.Binds()) != 1 || again.Binds()[0].Key != "live-key" {
		t.Fatalf("binds after a restart: %+v", again.Binds())
	}
}
