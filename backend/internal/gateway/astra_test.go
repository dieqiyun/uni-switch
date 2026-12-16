package gateway

import (
	"testing"

	"github.com/dieqiyun/uni-switch/backend/internal/provider"
)

func TestAstraEffortOnWire(t *testing.T) {
	server, upstream := fasted(t)
	for _, route := range []struct{ id, responses, chat string }{
		{"astra", "https://relay.example/v1", ""},
		{"chat", "", "https://relay.example/v1"},
	} {
		if err := provider.Save(provider.Provider{ID: route.id, Name: route.id, Key: "test", Responses: route.responses, Chat: route.chat, ChatGPTTier: "ultrafast", Models: []string{"gpt-6.3-astra"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ id, path, effort, want string }{
		{"astra", "responses", "disabled", "disabled"},
		{"astra", "responses", "persistent", "disabled"},
		{"astra", "responses", "ultra", "xhigh"},
		{"astra", "responses", "max", "max"},
		{"astra", "chat/completions", "persistent", "disabled"},
		{"astra", "chat/completions", "ultra", "xhigh"},
		{"chat", "responses", "ultra", "xhigh"},
		{"chat", "responses", "disabled", "max"},
		{"chat", "chat/completions", "persistent", "max"},
	} {
		body := `{"model":"` + tc.id + `/gpt-6.3-astra","input":"hi","reasoning":{"effort":"` + tc.effort + `"}}`
		if tc.path != "responses" {
			body = `{"model":"` + tc.id + `/gpt-6.3-astra","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"` + tc.effort + `"}`
		}
		postFrom(t, server, "codex", "/v1/"+tc.path, body)
		_, _, _, sent := upstream.last(t)
		effort := sent["reasoning_effort"]
		if reasoning, ok := sent["reasoning"].(map[string]any); ok {
			effort = reasoning["effort"]
		}
		if effort != tc.want || sent["service_tier"] != "ultrafast" {
			t.Errorf("%+v: sent %v", tc, sent)
		}
	}
}
