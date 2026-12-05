package gateway

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
	"github.com/dieqiyun/uni-switch/backend/internal/provider"
)

func TestAPIKeyGroupRequestsNeverCrossGroups(t *testing.T) {
	fresh(t)
	v := &keyedUpstream{refuse: map[string]bool{"first": true}}
	serveOn(t, "relay", "first", []string{"m"}, v, "second")
	p, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	p.KeyGroups = true
	p.KeyName = "Basic"
	p.Keys[0].Name = "Premium"
	p.Fallback = []string{"relay/m"}
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	request := func(key string) (int, string) {
		return postAs(t, New(), "qa-groups", fmt.Sprintf(`{"model":"relay/~key/%s/m","messages":[{"role":"user","content":"hi"}]}`, provider.KeyID(key)))
	}
	code, body := request("second")
	if code != 200 || !strings.Contains(body, "from second") || !slices.Equal(v.asked(), []string{"second"}) {
		t.Fatalf("Premium request used another group's key: %d %s %v", code, body, v.asked())
	}
	v.reset()
	code, body = request("first")
	if code < 400 || len(v.asked()) == 0 || slices.ContainsFunc(v.asked(), func(k string) bool { return k != "first" }) {
		t.Fatalf("rate-limited group crossed to another key: %d %s %v", code, body, v.asked())
	}
}

func TestKeyGroupPickerRenameAndReplacement(t *testing.T) {
	fresh(t)
	v := &keyedUpstream{}
	serveOn(t, "relay", "first", []string{"m"}, v, "second")
	p, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	p.KeyGroups, p.KeyName, p.Keys[0].Name = true, "普通组", "普通组"
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	list := func() map[string]string {
		var models []catalog.Model
		for _, e := range provider.Catalog() {
			if e.Provider.KeyGroup() {
				m := modelObject(e)
				if m["display_name"] != e.Label() || m["name"] != e.Label() {
					t.Fatalf("model names: %v", m)
				}
				models = append(models, catalog.Model{ID: e.ID, Name: e.Label()})
			}
		}
		ids, err := provider.KeyGroupPickerIDs(models)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	first, second := "relay/~key/"+provider.KeyID("first")+"/m", "relay/~key/"+provider.KeyID("second")+"/m"
	ids := list()
	old := ids[second]
	if !strings.Contains(old, "普通组") || ids[first] == old || strings.Contains(old, provider.KeyID("second")) {
		t.Fatal(ids)
	}
	if err := provider.RenameKey("relay", provider.KeyID("second"), "高级组"); err != nil {
		t.Fatal(err)
	}
	newName := list()[second]
	if !strings.Contains(newName, "高级组") {
		t.Fatal(newName)
	}
	for _, name := range []string{old, newName, second} {
		v.reset()
		code, body := postAs(t, New(), "qa-readable", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]}`, name))
		if code != 200 || !slices.Equal(v.asked(), []string{"second"}) {
			t.Fatalf("%s: %d %s %v", name, code, body, v.asked())
		}
	}
	if _, _, err := provider.ReplaceKey("relay", provider.KeyID("second"), "replacement"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{old, newName} {
		if _, _, ok := provider.Resolve(name); ok {
			t.Fatalf("reused old selection %q", name)
		}
	}
	if got := list()["relay/~key/"+provider.KeyID("replacement")+"/m"]; got == newName || !strings.Contains(got, "高级组") {
		t.Fatal(got)
	}
}
