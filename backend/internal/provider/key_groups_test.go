package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/dieqiyun/uni-switch/backend/internal/settings"
)

func TestKeyGroupRefreshFollowsFullList(t *testing.T) {
	for _, mode := range []string{"all", "default", "subset", "none", "rule"} {
		t.Run(mode, func(t *testing.T) {
			autolistHome(t)
			var old []string
			for index := range manyModels + 3 {
				old = append(old, fmt.Sprintf("qa-%02d", index))
			}
			server := newRelayList(t, old...)
			relay := Provider{ID: "relay", Name: "Relay", Key: "qa-basic", KeyGroups: true, Chat: server.srv.URL + "/v1"}
			switch mode {
			case "all":
				relay.Models = old
			case "subset":
				relay.Models = old[:1]
			case "none":
				relay.NoModels = true
			case "rule":
				relay.Models, relay.AutoInclude = old, []string{"gpt-*"}
			}
			if err := Save(relay); err != nil {
				t.Fatal(err)
			}
			refetchRelay(t, relay.ID)
			server.set(append(slices.Clone(old), "gpt-6.3-astra", "qa-next")...)
			refetchRelay(t, relay.ID)
			served := servedIDs(t, relay.ID)
			if mode == "none" || mode == "subset" {
				if !slices.Equal(served, relay.Models) {
					t.Fatalf("explicit selection changed: %v", served)
				}
			} else if mode == "rule" {
				if !slices.Contains(served, "gpt-6.3-astra") || slices.Contains(served, "qa-next") {
					t.Fatalf("inclusion rule ignored: %v", served)
				}
			} else if len(served) != len(old)+2 || !slices.Contains(served, "gpt-6.3-astra") || !slices.Contains(served, "qa-next") {
				t.Fatalf("missing refreshed models: %v", served)
			}
			if mode == "all" {
				if err := SetModels(relay.ID, old); err != nil {
					t.Fatal(err)
				}
				refetchRelay(t, relay.ID)
				if got := servedIDs(t, relay.ID); !slices.Equal(got, old) {
					t.Fatalf("explicitly unchecked additions came back: %v", got)
				}
			}
		})
	}
}

func TestLegacyKeyGroupRefreshUsesPreviousList(t *testing.T) {
	prefillHome(t)
	lists := &relayLists{by: map[string][]string{"qa-basic": {"old", "basic"}, "qa-pro": {"old", "pro"}}}
	server := lists.serve(t)
	p := Provider{ID: "relay", Name: "Relay", Chat: server.URL + "/v1", Key: "qa-basic", Keys: []KeyAccount{{Key: "qa-pro"}}, KeyGroups: true, Models: []string{"old", "basic", "pro"}}
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := p.fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	lists.set("qa-pro", "old", "pro", "gpt-6.3-astra")
	refetchRelay(t, p.ID)
	entries, _ := CatalogFor("codex")
	var matches []string
	for _, e := range entries {
		if e.Model == "gpt-6.3-astra" {
			matches = append(matches, e.ID)
		}
	}
	if !slices.Equal(matches, []string{"relay/~key/" + KeyID("qa-pro") + "/gpt-6.3-astra"}) {
		t.Fatalf("wrong group for newly listed model: %v", matches)
	}
}

func TestAPIKeyGroupPicksRespectClientAndKeyOwnership(t *testing.T) {
	prefillHome(t)
	lists := &relayLists{by: map[string][]string{
		"qa-basic": {"old", "shared", "basic-only"},
		"qa-pro":   {"old", "shared", "pro-only"},
	}}
	server := lists.serve(t)
	relay := Provider{ID: "relay", Name: "Relay", Chat: server.URL + "/v1", Key: "qa-basic", KeyGroups: true,
		Keys: []KeyAccount{{Key: "qa-pro"}}, Models: []string{"old"}}
	if err := Save(relay); err != nil {
		t.Fatal(err)
	}
	if _, err := relay.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := SetOnlyPicked("zcode", true); err != nil {
		t.Fatal(err)
	}
	key := KeyID("qa-pro")
	picks := []string{"shared", "pro-only", "basic-only"}
	if err := SetAccountModelPicks("relay", key, []string{"old", "shared", "pro-only", "basic-only"}, picks); err != nil {
		t.Fatal(err)
	}
	if err := ShowModelPicks("zcode", "relay", key, picks); err != nil {
		t.Fatal(err)
	}
	stored, err := Find("relay")
	if err != nil || !slices.Contains(stored.Models, "old") || slices.Contains(stored.Models, "basic-only") {
		t.Fatalf("group changed unrelated provider models: %v %v", IDs(), err)
	}
	shown, _ := CatalogFor("zcode")
	if len(shown) != 4 || ModelOff("zcode")("relay/~key/"+key+"/pro-only") || !ModelOff("zcode")("relay/~key/"+KeyID("qa-basic")+"/shared") {
		t.Fatalf("wrong picks for group: %v", Labels(shown))
	}
}

func TestAPIKeyGroupsHaveIndependentCatalogAndRoutes(t *testing.T) {
	prefillHome(t)
	lists := &relayLists{by: map[string][]string{
		"qa-basic": {"shared", "basic-only"},
		"qa-pro":   {"shared", "pro-only"},
		"qa-empty": {},
	}}
	srv := lists.serve(t)
	p := Provider{ID: "relay", Name: "蝶祈云API", Chat: srv.URL + "/v1", Key: "qa-basic", KeyName: "普通组", KeyGroups: true,
		Keys: []KeyAccount{{Key: "qa-pro", Name: "高级组"}, {Key: "qa-empty", Name: "空组"}}}
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := settings.Save(settings.Settings{PlainNames: true}); err != nil {
		t.Fatal(err)
	}
	es := Catalog()
	if len(es) != 4 {
		t.Fatalf("group catalog has %d entries, want 4: %+v", len(es), IDs())
	}
	labels := Labels(es)
	for i, e := range es {
		q, model, ok := Resolve(e.ID)
		if !ok || model != e.Model || !q.KeyGroup() {
			t.Fatalf("group selection does not resolve: %s", e.ID)
		}
		keys, unlisted, barred, _ := q.KeysFor(model, nil)
		if len(keys) != 1 || len(unlisted)+len(barred) != 0 {
			t.Fatalf("selection %s can reach other groups: %+v", e.ID, keys)
		}
		group := "普通组"
		if keys[0].Key == "qa-pro" {
			group = "高级组"
		}
		if labels[i] != e.Name+" · "+group+" · 蝶祈云API" {
			t.Errorf("group label %q", labels[i])
		}
		if strings.Contains(e.ID+labels[i], "qa-") {
			t.Fatal("credential appears in client catalog")
		}
	}
	for _, id := range []string{"relay/shared", "shared"} {
		q, model, ok := Resolve(id)
		if !ok || model != "shared" || q.KeyGroup() {
			t.Errorf("legacy selection lost ordinary routing: %s", id)
		}
	}
	proID := "relay/~key/" + KeyID("qa-pro") + "/shared"
	if err := RenameKey("relay", KeyID("qa-pro"), "专属组"); err != nil {
		t.Fatal(err)
	}
	if e, ok := EntryOf(proID); !ok || e.Label() != "shared · 专属组 · 蝶祈云API" {
		t.Fatalf("renamed group lost stable selection: %+v", e)
	}
	lists.set("qa-pro", "pro-only", "new-only")
	p2, _ := Find("relay")
	if _, _, err := p2.Refetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := Resolve(proID); ok {
		t.Fatal("removed group model still resolves")
	}
	if !slices.Contains(IDs(), "relay/~key/"+KeyID("qa-pro")+"/new-only") {
		t.Fatal("new group model missing after refresh")
	}
	if err := SetKeyOn("relay", KeyID("qa-pro"), false); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := Resolve("relay/~key/" + KeyID("qa-pro") + "/pro-only"); ok {
		t.Fatal("disabled key group still resolves")
	}
	if _, _, ok := Resolve("relay/~key/unknown/shared"); ok {
		t.Fatal("unknown key alias resolves as an upstream model")
	}
}
