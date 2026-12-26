package nodebinds

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/kernel"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) {
	os.Exit(testenv.RunIn(m, func(string) { testenv.Offline() }))
}

// These boundaries keep provider changes out of the kernel and local node
// dependencies out of the official provider package.
func TestNodeBindingDependencies(t *testing.T) {
	for dir, forbidden := range map[string][]string{
		"../kernel":   {"provider", "nodebinds", "gui", "pluginrt"},
		"../provider": {"kernel", "nodebinds"},
	} {
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range files {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			name := filepath.Join(dir, entry.Name())
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range file.Imports {
				path, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				for _, dep := range forbidden {
					root := "github.com/yetone/magpie/internal/" + dep
					if path == root || strings.HasPrefix(path, root+"/") {
						t.Errorf("%s imports %s across the node binding boundary", name, path)
					}
				}
			}
		}
	}
	file, err := parser.ParseFile(token.NewFileSet(), "store.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
			t.Error("the adapter must be supplied by the plugin, with no init registration")
		}
	}
}

func TestStorePersistsProxiesThroughProviderAPI(t *testing.T) {
	const id = "node-fixture"
	key := provider.KeyID("fixture-key")
	if err := provider.Save(provider.Provider{ID: id, Chat: "https://example.test/v1", Key: "fixture-key"}); err != nil {
		t.Fatal(err)
	}
	store := Store{}
	if !store.ProviderExists(id) || store.ProviderExists("absent-fixture") {
		t.Fatal("provider existence differs from the provider API")
	}
	if err := store.WriteProviderProxy(id, " http://127.0.0.1:19000 "); err != nil {
		t.Fatal(err)
	}
	bind := kernel.Bind{Provider: id, Key: key}
	if err := store.WriteAccountProxy(bind, " http://127.0.0.1:19001 "); err != nil {
		t.Fatal(err)
	}
	p, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Proxy != "http://127.0.0.1:19000" || p.AccountProxies[key] != "http://127.0.0.1:19001" || len(p.AccountProxies) != 1 {
		t.Fatalf("proxy or key fingerprint changed: %+v", p.AccountProxies)
	}
	found := false
	for _, proxy := range store.AccountProxies() {
		if proxy.Provider == id {
			found = proxy.Key == key && proxy.User == "" && proxy.Addr == p.AccountProxies[key]
		}
	}
	if !found {
		t.Fatal("the manager cannot discover the key's saved proxy")
	}
	if err := store.WriteAccountProxy(kernel.Bind{Provider: id}, "direct"); err == nil {
		t.Fatal("a bind without an account or key was accepted")
	}
	if err := store.WriteAccountProxy(bind, ""); err != nil {
		t.Fatal(err)
	}
	p, err = provider.Find(id)
	if err != nil || len(p.AccountProxies) != 0 {
		t.Fatalf("clearing a key's proxy failed: %v, %+v", err, p)
	}
	if err := store.WriteProviderProxy("absent-fixture", "direct"); err == nil {
		t.Fatal("a missing provider was created by a proxy write")
	}
}

// TestStoreKnowsTheKeysAProviderHolds: a key replaced or removed at its
// provider is no longer one of its KeyList IDs, so the bind it left is
// reported gone and the kernel can drop it.
func TestStoreKnowsTheKeysAProviderHolds(t *testing.T) {
	const id = "node-keys-fixture"
	if err := provider.Save(provider.Provider{ID: id, Chat: "https://example.test/v1", Key: "live-fixture-key"}); err != nil {
		t.Fatal(err)
	}
	store := Store{}
	if !store.AccountExists(id, "", provider.KeyID("live-fixture-key")) {
		t.Fatal("a key the provider holds was reported gone")
	}
	if store.AccountExists(id, "", "a-key-the-provider-no-longer-holds") {
		t.Fatal("a key the provider no longer holds was reported present")
	}
	if store.AccountExists("absent-fixture", "", provider.KeyID("live-fixture-key")) {
		t.Fatal("a missing provider was reported as holding a key")
	}
}
