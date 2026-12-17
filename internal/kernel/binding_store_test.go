package kernel

import "testing"

func TestBindingStoresBelongToTheirManagers(t *testing.T) {
	ownState(t)
	first, second := aWriter(t), aWriter(t)
	a, b := New(WithBindings(first)), New(WithBindings(second))
	bind := Bind{Provider: "codex", User: "alice@example.test"}
	if err := a.WriteAccountProxy(bind, "http://127.0.0.1:20001"); err != nil {
		t.Fatal(err)
	}
	if err := b.WriteProviderProxy("codex", "direct"); err != nil {
		t.Fatal(err)
	}
	if len(first.written) != 1 || first.written["codex/alice@example.test"] == "" || len(second.written) != 1 || second.written["codex"] != "direct" {
		t.Fatalf("stores crossed managers: %v, %v", first.written, second.written)
	}
	if err := New().WriteAccountProxy(bind, "direct"); err != ErrNoWriter {
		t.Fatalf("unconfigured manager wrote a proxy: %v", err)
	}
}

func TestFirstAccountProxyIsAdoptedAsANodeBind(t *testing.T) {
	ownState(t)
	plan := aPlanFor(t, "one", []Pick{{Sub: "one", Node: "JP Tokyo 01"}})
	store := aWriter(t)
	store.proxies = []AccountProxy{{Provider: "codex", User: "alice@example.test", Addr: plan.Bindings[0].ProxyAddress()}}
	m := New(WithBindings(store))
	if _, err := m.ApplyBinds(plan); err != nil {
		t.Fatal(err)
	}
	binds := m.Binds()
	if len(binds) != 1 || binds[0].Node != "JP Tokyo 01" {
		t.Fatalf("first sign-in proxy was not adopted: %+v", binds)
	}
	state := m.State()
	state.Binds[0].Node = "changed outside the manager"
	if m.Binds()[0].Node != "JP Tokyo 01" {
		t.Fatal("State exposed the manager's bindings")
	}
}
