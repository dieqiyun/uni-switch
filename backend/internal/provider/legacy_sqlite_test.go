package provider

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const legacySchema = `CREATE TABLE providers (id TEXT PRIMARY KEY, family TEXT NOT NULL, data TEXT NOT NULL)`
const legacyOpenAI = `INSERT INTO providers VALUES ('old-openai','"codex"','{"summary":{"id":"old-openai","family":"codex","name":"旧中转","baseUrl":"https://relay.example","model":"first","authMode":"bearer","codexOptions":{"contextWindow":32000,"models":[{"id":"second","contextWindow":16000},{"id":"hidden","enabled":false},{"id":"first"}]}},"api_key":"synthetic-old"}')`
const legacyClaude = `INSERT INTO providers VALUES ('old-claude','"claude"','{"summary":{"id":"old-claude","family":"claude","name":"旧 Claude","baseUrl":"https://relay.example/prefix/v1/messages","model":"off","authMode":"x-api-key","codexOptions":{"models":[{"id":"off","enabled":false}]}},"api_key":"synthetic-claude"}')`

func TestLegacySQLiteUpgrade(t *testing.T) {
	autolistHome(t)
	path := Path()
	database := filepath.Join(filepath.Dir(path), "uni-switch.db")
	if err := ImportLegacySQLite(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("clean install created a catalog")
	}
	sqliteFixture(t, database, legacySchema, legacyOpenAI, legacyClaude)
	before := readLegacyFixture(t, database)
	if err := ImportLegacySQLite(); err != nil {
		t.Fatal(err)
	}
	f, err := read()
	if err != nil || len(f.Providers) != 2 || !f.LegacySQLiteImported {
		t.Fatal("incomplete migration", err)
	}
	a, b := f.Providers[0], f.Providers[1]
	if a.Name != "旧中转" || a.Responses != "https://relay.example/v1" || a.Key != "synthetic-old" || !slices.Equal(a.Models, []string{"first", "second"}) || a.Contexts["*"] != 32000 || a.Contexts["second"] != 16000 {
		t.Fatal("OpenAI settings changed")
	}
	if b.Anthropic != "https://relay.example/prefix" || b.BaseAPI != string(Anthropic) || b.Key != "synthetic-claude" || b.AuthHeader != AuthXAPIKey || !b.NoModels || len(b.Models) != 0 {
		t.Fatal("Claude settings changed")
	}
	if !bytes.Equal(before, readLegacyFixture(t, database)) {
		t.Fatal("legacy database changed")
	}
	f.Providers = f.Providers[1:]
	if err := store(f); err != nil {
		t.Fatal(err)
	}
	current := readLegacyFixture(t, path)
	if err := ImportLegacySQLite(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(current, readLegacyFixture(t, path)) {
		t.Fatal("restart rewrote config or restored a deleted provider")
	}
}

func TestLegacySQLiteMergeAndRetry(t *testing.T) {
	autolistHome(t)
	path := Path()
	database := filepath.Join(filepath.Dir(path), "uni-switch.db")
	sqliteFixture(t, database, legacySchema, legacyOpenAI, legacyClaude, `INSERT INTO providers VALUES ('bad','"codex"','broken')`)
	current := []byte(`{"providers":[{"id":"old-openai","name":"已修改","key":"new-key","futureField":42}],"futureSetting":true,"deleted":[{"id":"old-deleted"}]}`)
	if err := os.WriteFile(path, current, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ImportLegacySQLite(); err == nil {
		t.Fatal("invalid record accepted")
	}
	if !bytes.Equal(current, readLegacyFixture(t, path)) {
		t.Fatal("partial migration overwrote current config")
	}
	sqliteFixture(t, database, `DELETE FROM providers WHERE id='bad'`, `INSERT INTO providers VALUES ('old-deleted','"codex"','unused')`)
	if err := ImportLegacySQLite(); err != nil {
		t.Fatal(err)
	}
	f, err := read()
	if err != nil || len(f.Providers) != 2 || f.Providers[0].Name != "已修改" || f.Providers[0].Key != "new-key" || f.Providers[1].ID != "old-claude" {
		t.Fatal("merge replaced existing choices", err)
	}
	result := string(readLegacyFixture(t, path))
	if !strings.Contains(result, `"futureSetting": true`) || !strings.Contains(result, `"futureField": 42`) {
		t.Fatal("merge dropped unrelated configuration")
	}
}

func TestLegacySQLiteExplicitOpenAIEndpoint(t *testing.T) {
	var old legacyProvider
	old.Summary.ID, old.Summary.Name, old.Key = "chat", "旧 Chat", "test-only"
	old.Summary.Family, old.Summary.CodexOptions.UpstreamProtocol = "claude", "openai"
	old.Summary.AuthMode, old.Summary.BaseURL = AuthXAPIKey, "https://relay.example/chat/completions/"
	p, err := old.convert("chat")
	if err != nil || p.Chat != "https://relay.example" || p.BaseAPI != string(Chat) || AuthHeaders(p, Chat)["x-api-key"] != old.Key {
		t.Fatal("explicit endpoint or auth lost", err)
	}
	old.Summary.CodexOptions.UpstreamProtocol = "anthropic"
	old.Summary.BaseURL = "https://relay.example/api/messages"
	p, err = old.convert("chat")
	if err != nil || p.Anthropic+p.UpstreamPath(Anthropic, "/v1/messages") != old.Summary.BaseURL {
		t.Fatal("explicit Messages URL changed", err)
	}
}

func readLegacyFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
