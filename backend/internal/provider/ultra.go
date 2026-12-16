package provider

import (
	"regexp"
	"slices"

	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
)

// datedSuffix is a snapshot's date after a model's id (-2026-09-14, -20260914).
var datedSuffix = regexp.MustCompile(`-(\d{4}-\d{2}-\d{2}|\d{8})$`)

// OffersUltra reports whether Codex offers its Ultra on the model, by the id
// a vendor serves it under: openai/gpt-6.1-sol on a relay, a dated snapshot,
// and a relay's rename the catalog reads as one of them (codex-gpt-6.1-sol,
// "[A]gpt-6.1-sol", one the user said is gpt-6.1-sol), whose levels are
// that model's already (provider.borrowedEfforts) and stopped at max.
func OffersUltra(model string) bool {
	return catalog.CodexFamily(model).Name != ""
}

// ListedEfforts keeps explicit limits and fills in Codex modes that a
// plain API model list cannot describe. Persistent requires Responses.
func (p Provider) ListedEfforts(m catalog.Model) []string {
	if listed, ok := catalog.CodexLevels(m.Codex); ok {
		return p.codexModes(m.ID, listed, false)
	}
	return p.codexModes(m.ID, effortsOf(m), m.Provider == "" && len(m.Codex) == 0)
}

func (p Provider) codexModes(model string, levels []string, unlisted bool) []string {
	if p.Account != nil && p.Account.Agent == "codex" {
		return levels
	}
	if len(levels) == 0 && unlisted && p.Account == nil && OffersUltra(model) && !catalog.Lists(model) {
		levels = []string{"low", "medium", "high", "xhigh", "max"}
	}
	listed := slices.Contains(levels, "persistent")
	if !listed && (len(levels) == 0 || p.Responses == "" || !catalog.CodexFamily(model).Persistent()) {
		return levels
	}
	supported := p.Account == nil && p.Responses != "" && !p.IsBedrock() && !p.IsVertex() && !p.IsPlugin()
	if supported {
		apis := p.APIs(model)
		supported = len(apis) == 0 || slices.Contains(apis, Responses)
	}
	if listed && !supported {
		return slices.DeleteFunc(slices.Clone(levels), func(level string) bool { return level == "persistent" })
	}
	if !listed && supported && slices.Contains(levels, "max") {
		return append(slices.Clone(levels), "persistent")
	}
	return levels
}

func withUltra(model string, levels []string) []string {
	if at := slices.Index(levels, "max"); at >= 0 && !slices.Contains(levels, "ultra") && OffersUltra(model) {
		return slices.Insert(slices.Clone(levels), at+1, "ultra")
	}
	return levels
}
