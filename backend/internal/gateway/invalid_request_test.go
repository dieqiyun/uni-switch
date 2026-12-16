package gateway

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestLoopbackJSONTransport(t *testing.T) {
	server, upstream := fasted(t)
	const original = `{"model":"oa/gpt-6.1-sol","input":"你好\u0000"}`
	if raw := original + "\r\n"; string(jsonEnvelope([]byte(raw))) != raw {
		t.Fatal("changed valid request whitespace")
	}
	compressor, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer compressor.Close()
	for _, raw := range []string{original + "\x00\x00", "\xef\xbb\xbf" + original + "\r\n\x00"} {
		var wire bytes.Buffer
		encoder := gzip.NewWriter(&wire)
		encoder.Write([]byte(raw))
		encoder.Close()
		for encoding, data := range map[string][]byte{"": []byte(raw), "gzip": wire.Bytes(), "zstd": compressor.EncodeAll([]byte(raw), nil)} {
			request := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(data))
			request.Header.Set("Authorization", "Bearer "+TokenFor("codex"))
			request.Header.Set("Content-Encoding", encoding)
			reply := httptest.NewRecorder()
			server.Handler().ServeHTTP(reply, request)
			if reply.Code != 200 {
				t.Fatalf("%q: %d %s", encoding, reply.Code, reply.Body)
			}
			_, _, _, sent := upstream.last(t)
			if sent["input"] != "你好\x00" {
				t.Fatalf("input changed: %v", sent)
			}
		}
	}
	for _, raw := range []string{original + "\x00{}", original + original, original + " garbage", `{"model":"private","input":"cut`, "{\x00}"} {
		_, _, err := requestModel([]byte(raw))
		if err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("invalid body diagnosis: %v", err)
		}
	}
}

func TestInvalidRequestParsers(t *testing.T) {
	for _, parse := range []struct {
		name string
		read func([]byte) (*Request, error)
	}{
		{"chat", parseChat}, {"responses", parseResponses},
		{"anthropic", parseAnthropic}, {"gemini", parseGemini},
	} {
		for _, body := range []string{"", " \r\n\t", "null", "[]", `{"model":`, `{"stream":true,"model":`, `{"model":"secret-value"} trailing`, `{"tools":[{"name":"echo"}]} trailing`, `{"generation_config":{}} trailing`, `{"model":42}`} {
			t.Run(parse.name+"/"+body, func(t *testing.T) {
				_, err := parse.read([]byte(body))
				if err == nil || !strings.HasPrefix(err.Error(), "invalid request: ") {
					t.Fatalf("invalid envelope accepted: %v", err)
				}
				if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "cannot unmarshal") || strings.Contains(err.Error(), "unexpected end") {
					t.Fatalf("raw parser details escaped: %v", err)
				}
				if strings.TrimSpace(body) == "" && !strings.Contains(err.Error(), "empty") {
					t.Fatalf("empty body needs an actionable message: %v", err)
				}
			})
		}
	}
}

func TestInvalidRequestHTTPShapes(t *testing.T) {
	fresh(t)
	s := New()
	for _, path := range []string{"/v1/chat/completions", "/chat/completions", "/v1/responses", "/responses", CodexPath + "/responses", "/v1/messages", "/messages", "/v1/messages/count_tokens", "/v1beta/models/qa:generateContent", "/v1beta/models/qa:streamGenerateContent?alt=sse", "/v1beta/models/qa:countTokens"} {
		for _, body := range []string{"", " \n", "null", "[]", `{"model":`, `{"stream":true,"model":`, `{"model":"qa","generation_config":{}} trailing`, `{"model":42}`} {
			// Gemini takes its model from the URL and replaces the body model.
			if strings.Contains(path, "v1beta") && body == `{"model":42}` {
				continue
			}
			t.Run(path+"/"+body, func(t *testing.T) {
				r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				r.Header.Set("Authorization", "Bearer "+Token)
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, r)
				var reply struct {
					Error struct {
						Code    any    `json:"code"`
						Type    string `json:"type"`
						Message string `json:"message"`
						Status  string `json:"status"`
					} `json:"error"`
				}
				if w.Code != 400 || !strings.Contains(w.Header().Get("Content-Type"), "application/json") || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
					t.Fatalf("want JSON 400: %d %s", w.Code, w.Body)
				}
				if reply.Error.Type != "invalid_request_error" || !strings.HasPrefix(reply.Error.Message, "invalid request: ") || reply.Error.Code == nil {
					t.Fatalf("missing structured error fields: %s", w.Body)
				}
				if strings.Contains(path, "v1beta") {
					if reply.Error.Code != float64(400) || reply.Error.Status != "INVALID_ARGUMENT" {
						t.Fatalf("Gemini dialect lost: %s", w.Body)
					}
				} else if reply.Error.Code != "invalid_request" {
					t.Fatalf("want stable invalid_request code: %s", w.Body)
				}
			})
		}
	}
}
