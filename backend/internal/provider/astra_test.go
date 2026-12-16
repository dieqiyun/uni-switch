package provider

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
	"github.com/dieqiyun/uni-switch/backend/internal/settings"
)

func TestAstraCatalogLevels(t *testing.T) {
	relay := Provider{ID: "relay", Responses: "http://127.0.0.1:1/v1"}
	for _, id := range []string{"gpt-6.3-astra", "openai/gpt-6.3-astra-2026-12-10", "gpt-6.2-sol", "gpt-6.2-astra"} {
		entry := entryFor(relay, catalog.Model{ID: id}, settings.Settings{})
		want := []string{"low", "medium", "high", "xhigh", "max", "ultra"}
		if id != "gpt-6.2-sol" && id != "gpt-6.2-astra" {
			want = append(want, "persistent")
		}
		if !slices.Equal(entry.Efforts, want) || !entry.AgentsV2 {
			t.Errorf("%s: %v, agents v2 %v", id, entry.Efforts, entry.AgentsV2)
		}
	}
	for _, id := range []string{"gpt-6-luna", "gpt-6.3-astra-mini", "gpt-6.2-sol-fast", "other"} {
		if OffersUltra(id) {
			t.Errorf("unexpected Ultra for %s", id)
		}
	}
	account := Provider{ID: "codex", Account: &Account{Agent: "codex"}}
	limitedModel := catalog.Model{ID: "gpt-6.3-astra", Efforts: []string{"high", "max"}}
	if entry := entryFor(account, limitedModel, settings.Settings{}); !slices.Equal(entry.Efforts, limitedModel.Efforts) {
		t.Fatal("added modes that the account did not list")
	}
	model := catalog.Model{ID: "gpt-6.3-astra", Efforts: []string{"low", "high", "max"}}
	chat := Provider{ID: "chat", Chat: relay.Responses}
	if entry := entryFor(chat, model, settings.Settings{}); slices.Contains(entry.Efforts, "persistent") {
		t.Fatal("Persistent offered for Chat")
	}
	model.Efforts = append(model.Efforts, "persistent")
	if entry := entryFor(chat, model, settings.Settings{}); slices.Contains(entry.Efforts, "persistent") {
		t.Fatal("Persistent leaked from the catalog to Chat")
	}
	limited := settings.Settings{ModelEfforts: map[string][]string{"relay/gpt-6.3-astra": {"high"}}}
	if entry := entryFor(relay, model, limited); !slices.Equal(entry.Efforts, []string{"high"}) || entry.AgentsV2 {
		t.Fatalf("ignored selected levels: %v", entry.Efforts)
	}
	model.Codex = json.RawMessage(`{"slug":"gpt-6.3-astra","shell_type":"unified_exec","base_instructions":"test","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]}`)
	if entry := entryFor(relay, model, settings.Settings{}); !slices.Equal(entry.Efforts, []string{"low", "high"}) {
		t.Fatalf("ignored vendor levels: %v", entry.Efforts)
	}
}
