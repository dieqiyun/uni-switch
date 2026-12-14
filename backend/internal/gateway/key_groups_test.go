package gateway

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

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
	if rests := RestsUnder("relay"); len(rests) != 0 {
		t.Fatalf("rate-limited group was set aside: %+v", rests)
	}
	v.mu.Lock()
	delete(v.refuse, "first")
	v.mu.Unlock()
	v.reset()
	if code, body = request("first"); code != 200 || !slices.Equal(v.asked(), []string{"first"}) {
		t.Fatalf("recovered group was not immediately usable: %d %s %v", code, body, v.asked())
	}
}

func TestMultipleKeyGroupsStayAvailableAfterFailures(t *testing.T) {
	fresh(t)
	serveOn(t, "relay", "first", []string{"m"}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusGone)
		fmt.Fprint(w, `{"error":{"type":"ModelDeprecated","message":"Model m has been deprecated."}}`)
	}), "second")
	stored, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	server := New()
	prior := keyCandidate(*stored, provider.KeyOn{KeyAccount: stored.Keys[0], Of: 2}, "m", nil)
	if rest := server.restAfter(prior, 402, nil, []byte(openAICreditsGone)); rest.Failures == 0 {
		t.Fatal("ordinary key rotation lost its credit rest")
	}
	stored.KeyGroups = true
	if err := provider.Save(*stored); err != nil {
		t.Fatal(err)
	}
	restartRests()
	if _, held := restOf(prior.restKey()); held {
		t.Fatal("restored a legacy credit rest on a grouped key")
	}
	for _, key := range stored.KeysOn() {
		group := keyCandidate(*stored, provider.KeyOn{KeyAccount: key, Of: 2}, "m", nil)
		for _, status := range []int{401, 402, 403, 429, 502, 503} {
			if rest := server.restAfter(group, status, nil, nil); rest.By != "off" || rest.Until.After(time.Now()) {
				t.Errorf("group put on hold after %d: %+v", status, rest)
			}
		}
		for range slowRests + 1 {
			if _, held := restSlow(group, time.Now()); held {
				t.Error("slow group put on hold")
			}
		}
	}
	model := "relay/~key/" + provider.KeyID("second") + "/m"
	code, _ := postAs(t, server, "qa-groups", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]}`, model))
	if code < 400 || provider.Retired("relay", "m") || len(provider.Catalog()) != 2 {
		t.Fatalf("one group retired the provider's model: %d %v", code, provider.IDs())
	}
	provider.Retire("relay", "m")
	if len(provider.Catalog()) != 2 {
		t.Fatalf("a legacy retirement hid the groups: %v", provider.IDs())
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
