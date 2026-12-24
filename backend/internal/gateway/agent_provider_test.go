package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dieqiyun/uni-switch/backend/internal/access"
	"github.com/dieqiyun/uni-switch/backend/internal/provider"
)

func TestClientProviderSwitchKeepsGroupAndRestrictions(t *testing.T) {
	fresh(t)
	backend := &keyedUpstream{}
	upstream := httptest.NewServer(backend)
	t.Cleanup(upstream.Close)
	for _, id := range []string{"old", "current"} {
		if err := provider.Save(provider.Provider{ID: id, Name: id, Key: id, Keys: []provider.KeyAccount{{Key: id + "-pro"}}, KeyGroups: true,
			Chat: upstream.URL + "/v1", Anthropic: upstream.URL, Models: []string{"shared"}}); err != nil {
			t.Fatal(err)
		}
	}
	old := "old/~key/" + provider.KeyID("old-pro") + "/shared"
	basic := "current/~key/" + provider.KeyID("current") + "/shared"
	pro := "current/~key/" + provider.KeyID("current-pro") + "/shared"
	selectModel := func(model string) {
		t.Helper()
		if err := provider.SetAgentSelection("claude", "current", model); err != nil {
			t.Fatal(err)
		}
	}
	gateway := New().Front()
	check := func(path, model, key string, want int, upstreamKeys ...string) {
		t.Helper()
		backend.reset()
		request := httptest.NewRequest("POST", "http://localhost/v1/"+path, strings.NewReader(`{"model":"`+model+`","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`))
		request.RemoteAddr = "127.0.0.1:32100"
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("User-Agent", "claude-cli/2.0.1")
		response := httptest.NewRecorder()
		gateway.ServeHTTP(response, request)
		if response.Code != want || !slices.Equal(backend.asked(), upstreamKeys) {
			t.Fatalf("%s %s: %d %s, used %v, want %d %v", path, model, response.Code, response.Body, backend.asked(), want, upstreamKeys)
		}
	}
	selectModel(pro)
	check("messages", old, TokenFor("claude"), 200, "current-pro")
	check("messages/count_tokens", old, TokenFor("claude"), 200, "current-pro")
	check("chat/completions", basic, TokenFor("claude"), 200, "current")
	check("messages", "old/~key/gone/shared", TokenFor("claude"), 403)
	check("messages", "current/~key/gone/shared", TokenFor("claude"), 404)
	keys, secrets := newCaller(t, "Old only")
	if _, err := access.Update("models-key", access.Change{Key: keys[0].ID, Models: []string{"old/*"}}); err != nil {
		t.Fatal(err)
	}
	check("messages", old, secrets[0], 403)
	selectModel(basic)
	check("messages", old, TokenFor("claude"), 200, "current")
	if err := provider.SetHiddenModels("claude", []string{basic}); err != nil {
		t.Fatal(err)
	}
	check("messages", old, TokenFor("claude"), 403)
	if err := provider.SetDisabledModels([]string{"current/shared"}); err != nil {
		t.Fatal(err)
	}
	selectModel(pro)
	check("messages", old, TokenFor("claude"), 403)
	if err := provider.SetDisabledModels(nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := provider.ReplaceKey("current", provider.KeyID("current-pro"), "replacement"); err != nil {
		t.Fatal(err)
	}
	check("messages", old, TokenFor("claude"), 403)
}

func TestClientProviderSwitchLegacyCodexConfig(t *testing.T) {
	fresh(t)
	backend := &keyedUpstream{}
	serveOn(t, "old", "old-key", []string{"old"}, backend)
	serveOn(t, "current", "current-key", []string{"new"}, backend)
	if err := provider.SetAgentProvider("codex", "current"); err != nil {
		t.Fatal(err)
	}
	wasStandIn, wasSide := StandIn, CodexSideModel
	t.Cleanup(func() { StandIn, CodexSideModel = wasStandIn, wasSide })
	StandIn = func(agent, model string) string {
		if agent != "codex" || model != "old/old" {
			t.Errorf("unexpected stand-in for %q %q", agent, model)
		}
		return "current/new"
	}
	for _, path := range []string{"/v1/responses", CodexPath + "/responses"} {
		if path == CodexPath+"/responses" {
			StandIn = nil
			CodexSideModel = func() string { return "current/new" }
		}
		backend.reset()
		request := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(`{"model":"old/old","stream":true,"input":[{"role":"user","content":"continue"}]}`))
		request.RemoteAddr = "127.0.0.1:32100"
		request.Header.Set("User-Agent", "codex_cli_rs/0.177.0")
		response := httptest.NewRecorder()
		New().Front().ServeHTTP(response, request)
		if response.Code != 200 || !slices.Equal(backend.asked(), []string{"current-key"}) {
			t.Fatalf("%s: %d %s, used %v", path, response.Code, response.Body, backend.asked())
		}
	}
	for _, path := range []string{"/v1" + AlphaSearchPath, CodexPath + AlphaSearchPath} {
		response := codexSearchPost(New().Handler(), path, `{"model":"old/old","commands":{}}`)
		if response.Code != 200 || !strings.Contains(response.Body.String(), "current/new") {
			t.Fatalf("%s still on old model: %d %s", path, response.Code, response.Body)
		}
	}
}

func TestClientProviderSelectionKeepsCodexNativeCallsOffChatGPT(t *testing.T) {
	var official int
	chatgpt(t, func(w http.ResponseWriter, r *http.Request) { official++; w.WriteHeader(500) })
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"type":"response.completed","response":{"id":"selected-provider","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "chosen", Name: "Chosen", Key: "synthetic", Responses: up.URL + "/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetAgentProvider("codex", "chosen"); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, model := range []string{"m1", "unknown-native-model"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(`{"model":"`+model+`","stream":true,"input":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer chatgpt-synthetic")
		req.Header.Set("User-Agent", "codex_cli_rs/0.100.0")
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "selected-provider") {
			t.Fatalf("bare model did not use selection: %d %s", rec.Code, rec.Body)
		}
		if official != 0 {
			t.Fatal("native request spent ChatGPT instead of the selected provider")
		}
	}
	// A side-call helper must not bypass the selection by relaying directly.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", CodexPath+"/responses", nil)
	req.Header.Set("Authorization", "Bearer uni-switch-codex")
	s.codexUpstreamOn(rec, req, "/responses", []byte(`{"model":"gpt-5.5"}`), nil)
	if rec.Code != 403 || official != 0 {
		t.Fatal("direct native relay bypassed the selected provider")
	}
}

func TestClientProviderSelectionBlocksOtherProviderAndFallback(t *testing.T) {
	plan := &fake{t: t, ctype: "application/json", code: 402, reply: `{"error":{"message":"Insufficient Balance"}}`}
	spare := &fake{t: t, ctype: "application/json", reply: `{"id":"from-spare","choices":[]}`}
	twoProviders(t, plan, spare)
	if err := provider.SetAgentProvider("codex", "plan"); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, model := range []string{"plan/m1", "m1", "spare/m2"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer uni-switch-codex")
		s.Handler().ServeHTTP(rec, req)
		if rec.Code < 400 {
			t.Fatalf("%s: %d %s", model, rec.Code, rec.Body)
		}
		if spare.calls != 0 {
			t.Fatalf("%s spent another provider", model)
		}
		if model == "spare/m2" && rec.Code != 403 {
			t.Fatalf("expected explicit provider refusal: %d %s", rec.Code, rec.Body)
		}
	}
}
