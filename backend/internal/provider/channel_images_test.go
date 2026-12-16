package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
	"github.com/dieqiyun/uni-switch/backend/internal/codexcat"
	"github.com/dieqiyun/uni-switch/backend/internal/settings"
)

// Keep the channel's native vision facts separate from the image input
// offered in Codex, including models with no known vision support.
func TestChannelModelsReachCodexWithImages(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755)
	if err := os.WriteFile(catalog.CachePath(), []byte(`{
	  "openai":{"models":{"gpt-5.5":{"id":"gpt-5.5","modalities":{"input":["text","image"],"output":["text"]},"limit":{"context":400000,"output":128000}}}},
	  "deepseek":{"models":{"deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash","modalities":{"input":["text"],"output":["text"]},"limit":{"context":1000000,"output":65536}}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)

	p := Provider{ID: "litelln-nyro"}
	// the user said the channel's own nyro-gpt-5.5-tj, which models.dev
	// doesn't know, takes images
	s := settings.Settings{ModelImages: map[string]bool{"litelln-nyro/nyro-gpt-5.5-tj": true}}
	var ms []catalog.Model
	for _, id := range []string{"nyro-gpt-5.5", "nyro-deepseek-v4.1-flash", "nyro-gpt-5.5-tj"} {
		e := entryFor(p, catalog.Model{ID: id}, s)
		if e.Images != (id != "nyro-deepseek-v4.1-flash") {
			t.Errorf("%s native image support = %v", id, e.Images)
		}
		ms = append(ms, catalog.Model{ID: e.ID, Name: e.Name, Images: e.Images})
	}
	var cat struct {
		Models []struct {
			Slug       string   `json:"slug"`
			Modalities []string `json:"input_modalities"`
		} `json:"models"`
	}
	if err := json.Unmarshal(codexcat.CatalogAt(ms, ""), &cat); err != nil {
		t.Fatal(err)
	}
	for _, m := range cat.Models {
		if !slices.Contains(m.Modalities, "image") {
			t.Errorf("%s: input_modalities %v, want image", m.Slug, m.Modalities)
		}
	}
	if len(cat.Models) != 3 {
		t.Fatalf("catalog has %d models", len(cat.Models))
	}
}
