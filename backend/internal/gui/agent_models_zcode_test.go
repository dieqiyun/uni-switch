package gui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dieqiyun/uni-switch/backend/internal/agent"
	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
	"github.com/dieqiyun/uni-switch/backend/internal/provider"
)

func TestZCodeExistingProviderModelPicks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	dir := filepath.Join(home, ".zcode", "v2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"relay", "other"} {
		if err := provider.Save(provider.Provider{ID: id, Name: id, Key: "qa-" + id, KeyName: "Basic", KeyGroups: true, Chat: "http://127.0.0.1:1/v1", Models: []string{"old", "hidden"}}); err != nil {
			t.Fatal(err)
		}
	}
	handler := Handler(nil, nil)
	post := func(path, body string) {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("POST", "/api/"+path, strings.NewReader(body)))
		if recorder.Code != 200 {
			t.Fatalf("%s: %d %s", path, recorder.Code, recorder.Body)
		}
	}
	base := "relay/~key/" + provider.KeyID("qa-relay") + "/"
	other := "other/~key/" + provider.KeyID("qa-other") + "/old"
	post("agents/use-provider/zcode", `{"provider":"relay","model":"`+base+`old"}`)
	post("agent-models/zcode", `{"only":true}`)
	post("agent-models/zcode", `{"shown":["`+base+`old"]}`)
	if err := provider.SetOnlyPicked("codex", true); err != nil {
		t.Fatal(err)
	}
	previous := catalog.Changed
	catalog.Changed = agent.SyncCatalogSoon
	defer func() {
		agent.SyncCatalogSettled()
		catalog.Changed = previous
	}()
	post("provider/save", `{"id":"relay","name":"relay","chat":"http://127.0.0.1:1/v1","models":["old","hidden","new"],"modelClient":"zcode","modelPicks":["new"]}`)
	agent.SyncCatalogSettled()
	if picked, only := provider.PickedModels("zcode"); !only || !picked[base+"new"] || !picked[base+"old"] || picked[base+"hidden"] || !picked[other] {
		t.Errorf("picks after adding a model: %v", picked)
	}
	if !provider.ModelOff("codex")(base + "new") {
		t.Error("another client's picks changed")
	}
	if count := modelCount("zcode"); count.Listed != 3 || count.Shown != 2 {
		t.Errorf("client menu: %+v", count)
	}
	for _, file := range []string{"config.json", "provider_config.json"} {
		contents, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || !strings.Contains(string(contents), "new · Basic · relay") || strings.Contains(string(contents), "hidden · Basic") || strings.Contains(string(contents), "Basic · other") {
			t.Errorf("wrong models in %s: %v %s", file, err, contents)
		}
	}
	post("agent-models/zcode", `{"only":false}`)
	if err := provider.SetHiddenModels("zcode", []string{other}); err != nil {
		t.Fatal(err)
	}
	post("agent-models/zcode", `{"hidden":["`+base+`hidden","`+base+`new"]}`)
	post("provider/save", `{"id":"relay","name":"relay","chat":"http://127.0.0.1:1/v1","models":["old","hidden","new"]}`)
	if !provider.ModelOff("zcode")(base + "new") {
		t.Error("an unrelated save restored a hidden model")
	}
	post("provider/save", `{"id":"relay","name":"relay","chat":"http://127.0.0.1:1/v1","models":["old","hidden","new"],"modelClient":"zcode","modelPicks":["new"]}`)
	if hidden := provider.HiddenModels("zcode"); len(hidden) != 2 || !hidden[other] || !hidden[base+"hidden"] {
		t.Errorf("explicit re-selection changed other hidden models: %v", hidden)
	}
	agent.SyncCatalogSettled()
	path := filepath.Join(dir, "provider_config.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stale := strings.ReplaceAll(string(contents), "new · Basic", "stale · Basic")
	if err := os.WriteFile(path, []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	post("provider/save", `{"id":"relay","name":"relay","chat":"http://127.0.0.1:1/v1","models":["old","hidden","new"],"modelClient":"zcode","modelPicks":["new"]}`)
	agent.SyncCatalogSettled()
	if repaired, err := os.ReadFile(path); err != nil || !strings.Contains(string(repaired), "new · Basic · relay") {
		t.Errorf("re-selecting a checked model failed to refresh a stale ZCode list: %v", err)
	}
}

// ZCode's row picks which of uni-switch's models its picker lists, as every
// other agent's does (#1508, NovaTrailX: settings.hiddenModels had no
// zcode, and both its files got every model). Through the page's own
// handlers: its row has the line and the menu, the list takes one out, the
// row counts one fewer, and the files uni-switch writes for it leave it out.
func TestZCodeModelList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1", "m2"}}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".zcode", "v2")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"provider":{"mine":{"name":"Mine","kind":"openai"}}}`), 0o644)
	h := Handler(nil, nil)
	call := func(path, body string, out any) {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("%s %d %s", path, rec.Code, rec.Body)
		}
		json.Unmarshal(rec.Body.Bytes(), out)
	}
	row := func() agentJSON {
		var s stateJSON
		call("/api/state", "", &s)
		for _, a := range s.Agents {
			if a.ID == "zcode" {
				return a
			}
		}
		t.Fatalf("no zcode in %+v", s.Agents)
		return agentJSON{}
	}
	var s stateJSON
	call("/api/agents/connect/zcode", "{}", &s)
	r := row()
	if !r.Wired || !r.Menu || r.Models == nil || r.Models.Shown != 2 || r.Models.Listed != 2 {
		t.Fatalf("connected, its row: wired %v, menu %v, models %+v", r.Wired, r.Menu, r.Models)
	}
	var list struct {
		Models []agentModelJSON
		Count  *modelCountJSON
	}
	call("/api/agent-models/zcode", "", &list)
	if len(list.Models) != 2 {
		t.Fatalf("its list: %+v", list.Models)
	}
	call("/api/agent-models/zcode", `{"hidden":["relay/m2"]}`, &list)
	if list.Count == nil || list.Count.Shown != 1 {
		t.Fatalf("one taken out: %+v", list.Count)
	}
	if got := provider.HiddenModels("zcode"); !got["relay/m2"] || len(got) != 1 {
		t.Fatalf("settings.hiddenModels.zcode: %v", got)
	}
	if r := row(); r.Models == nil || r.Models.Shown != 1 || r.Models.Listed != 2 {
		t.Fatalf("its row after: %+v", r.Models)
	}
	// what a change to the catalog runs (catalog.Changed)
	agent.SyncCatalog()
	var c struct {
		Provider map[string]struct {
			Models map[string]any `json:"models"`
		} `json:"provider"`
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	json.Unmarshal(b, &c)
	if _, ok := c.Provider["mine"]; !ok {
		t.Fatalf("the user's own provider went: %s", b)
	}
	var ids []string
	for id := range c.Provider["uni-switch"].Models {
		ids = append(ids, id)
	}
	if !slices.Equal(ids, []string{"relay/m1"}) {
		t.Fatalf("config.json lists %v", ids)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "provider_config.json"))
	if !strings.Contains(string(b), `"personalModelIds":["relay/m1"]`) {
		t.Fatalf("provider_config.json: %s", b)
	}
}
