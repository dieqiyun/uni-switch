package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
	"github.com/dieqiyun/uni-switch/backend/internal/provider"
	"github.com/dieqiyun/uni-switch/backend/internal/settings"
)

func TestClientImageDefaults(t *testing.T) {
	server, upstream := fasted(t)
	noVision(t)
	const astra = "gpt-6.3-astra"
	const base = "https://relay.example/v1"
	const key = "fixture-group"
	const picture = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNQcGgAAAFkAOHHE8n2AAAAAElFTkSuQmCC"
	for _, id := range []string{"responses", "chat"} {
		p := provider.Provider{ID: id, Name: id, Key: key, KeyName: "Group", KeyGroups: true, Models: []string{astra, "unlisted"}}
		if id == "responses" {
			p.Responses = base
		} else {
			p.Chat = base
		}
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(id, base, []catalog.Model{
			{ID: astra, ImageInput: imageInputBool(false), InputModalities: []string{"text"}, Codex: json.RawMessage(`{"slug":"gpt-6.3-astra","input_modalities":["text"],"supports_parallel_tool_calls":false,"base_instructions":"fixture"}`)},
			{ID: "unlisted", Codex: json.RawMessage(`{"slug":"unlisted","base_instructions":"fixture"}`)},
		}); err != nil {
			t.Fatal(err)
		}
		for _, model := range p.Models {
			ref := id + "/~key/" + provider.KeyID(key) + "/" + model
			entry := codexEntry(t, ref)
			inputs, _ := entry["input_modalities"].([]any)
			if !slices.Equal(inputs, []any{"text", "image"}) || entry["supports_parallel_tool_calls"] != true || entry["base_instructions"] != "fixture" {
				t.Errorf("%s inputs %v, parallel %v, instructions %v", ref, inputs, entry["supports_parallel_tool_calls"], entry["base_instructions"])
			}
			body := `{"model":"` + ref + `","parallel_tool_calls":false,"tools":[{"type":"function","name":"read_image","parameters":{"type":"object"}}],"text":{"format":{"type":"json_object"}},"input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"` + picture + `"}]}]}`
			postFrom(t, server, "codex", "/v1/responses", body)
			_, path, _, sent := upstream.last(t)
			raw, _ := json.Marshal(sent)
			if sent["model"] != model || !strings.Contains(string(raw), picture) || (id == "chat") != strings.HasSuffix(path, "/chat/completions") {
				t.Errorf("%s sent to %s without the original image: %s", ref, path, raw)
			}
			if sent["parallel_tool_calls"] != false || !strings.Contains(string(raw), "json_object") || !strings.Contains(string(raw), "read_image") {
				t.Errorf("%s lost the requested tool or output settings: %s", ref, raw)
			}
		}
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/v1/models", nil))
	type modelInfo struct {
		ID         string
		Modalities struct{ Input []string }
		Params     []string `json:"supported_parameters"`
	}
	var list struct{ Data []modelInfo }
	if err := json.Unmarshal(recorder.Body.Bytes(), &list); err != nil || len(list.Data) == 0 {
		t.Fatalf("model list: %v %s", err, recorder.Body)
	}
	for _, row := range list.Data {
		if !slices.Contains(row.Modalities.Input, "image") || !slices.Contains(row.Params, "parallel_tool_calls") || !slices.Contains(row.Params, "response_format") {
			t.Errorf("%s: %v, %v", row.ID, row.Modalities.Input, row.Params)
		}
		item := httptest.NewRecorder()
		server.Handler().ServeHTTP(item, httptest.NewRequest("GET", "/v1/models/"+row.ID, nil))
		var detail modelInfo
		if err := json.Unmarshal(item.Body.Bytes(), &detail); err != nil || detail.ID != row.ID || !slices.Equal(detail.Modalities.Input, row.Modalities.Input) || !slices.Equal(detail.Params, row.Params) {
			t.Errorf("detail for %s differs from list: %v %s", row.ID, err, item.Body)
		}
	}
	ref := "responses/~key/" + provider.KeyID(key) + "/" + astra
	before := provider.CodexListTag()
	if err := provider.SetModelImage("responses/"+astra, imageInputBool(false)); err != nil {
		t.Fatal(err)
	}
	if inputs := codexEntry(t, ref)["input_modalities"].([]any); !slices.Equal(inputs, []any{"text"}) || before == provider.CodexListTag() {
		t.Fatalf("manual opt-out or catalog refresh failed: %v", inputs)
	}
	if err := provider.SetModelImage("responses/"+astra, nil); err != nil {
		t.Fatal(err)
	}
	if inputs := codexEntry(t, ref)["input_modalities"].([]any); !slices.Equal(inputs, []any{"text", "image"}) {
		t.Fatalf("reset kept a stale text-only declaration: %v", inputs)
	}
}

func TestCodexNativeImageDefaults(t *testing.T) {
	fresh(t)
	noVision(t)
	const id = "gpt-6.3-astra"
	read := func(cached bool, want []any) {
		t.Helper()
		entry := map[string]any{"slug": id, "visibility": "list", "input_modalities": []any{"text"}, "supports_parallel_tool_calls": false}
		hidden := map[string]any{"slug": "codex-auto-review", "visibility": "hide"}
		codexMerged([]any{entry, hidden}, cached)
		if !slices.Equal(entry["input_modalities"].([]any), want) || entry["supports_parallel_tool_calls"] != true || hidden["input_modalities"] != nil {
			t.Fatalf("cached=%v: visible %v, hidden %v", cached, entry, hidden)
		}
	}
	read(false, []any{"text", "image"})
	read(true, []any{"text", "image"})
	before := provider.CodexOwnListTag()
	prefs := settings.Load()
	prefs.ModelImages = map[string]bool{"codex/" + id: false}
	if err := settings.Save(prefs); err != nil {
		t.Fatal(err)
	}
	read(true, []any{"text"})
	if before == provider.CodexOwnListTag() {
		t.Fatal("native image preference did not invalidate the Codex catalog")
	}
}

func TestPickedModelThatRefusesAnImageIsGivenItDescribed(t *testing.T) {
	for _, tc := range imageTurns("pa/DeepSeek-V4.1-Flash") {
		t.Run(tc.path, func(t *testing.T) {
			server, picked, fallback, describer := sameModelTwice(t, "v/eye")
			for turn := range 2 {
				rec := httptest.NewRecorder()
				server.Handler().ServeHTTP(rec, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
				if rec.Code != 200 {
					t.Fatalf("turn %d: %d %s", turn, rec.Code, rec.Body.String())
				}
			}
			sent := picked.sent()
			if len(sent) != 3 || !strings.Contains(sent[0], "aGVsbG8=") {
				t.Fatalf("expected one original image and two descriptions, got %v", sent)
			}
			for _, retry := range sent[1:] {
				if strings.Contains(retry, "aGVsbG8=") || !strings.Contains(retry, "HELLO") {
					t.Errorf("expected the image description after refusal, got %s", retry)
				}
			}
			if len(fallback.sent()) != 0 || len(describer.sent("eye")) != 1 {
				t.Fatalf("fallback calls %d, description calls %d", len(fallback.sent()), len(describer.sent("eye")))
			}
		})
	}
}
