package agent

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/dieqiyun/uni-switch/backend/internal/gateway"
	"github.com/dieqiyun/uni-switch/backend/internal/provider"
)

var usingProvider sync.Mutex

// ProviderModels keeps the Use picker independent of the previous provider's
// catalog restriction, so switching to another provider remains possible.
func (a *Agent) ProviderModels(id string) []Option {
	out := []Option{}
	for _, e := range provider.UseEntries(a.ListsFor(), id) {
		out = append(out, Option{Value: e.ID, Ref: e.ID, Label: e.Label(), Context: e.Context})
	}
	return out
}

// UseProvider applies an explicit provider/model choice. Claude Code's page
// configures its CLI and Desktop adapters together; Desktop needs its own
// third-party deployment profile and tier aliases, not only CLI environment.
func (a *Agent) UseProvider(id, model string) (err error) {
	usingProvider.Lock()
	defer usingProvider.Unlock()
	entries := provider.UseEntries(a.ListsFor(), id)
	index := slices.IndexFunc(entries, func(e provider.Entry) bool { return e.ID == model })
	if index < 0 {
		return fmt.Errorf("%s: select an enabled model from provider %s", a.Name, id)
	}
	targets := []*Agent{a}
	if a.ID == "claude" || a.ID == "claude-desktop" {
		other := "claude-desktop"
		if a.ID == other {
			other = "claude"
		}
		twin, findErr := Find(other)
		if findErr != nil {
			return findErr
		}
		targets = append(targets, twin)
	}
	type before struct {
		a        *Agent
		provider string
		model    string
		wired    bool
		values   map[string]string
		picks    []string
	}
	undo, err := provider.IncludeForUse(entries[index])
	if err != nil {
		return err
	}
	var saved []before
	defer func() {
		if err == nil {
			return
		}
		for _, old := range saved {
			if old.picks != nil {
				err = errors.Join(err, provider.SetPickedModels(old.a.ListsFor(), old.picks))
			}
		}
		if undo != nil {
			err = errors.Join(err, undo())
		}
		for i := len(saved) - 1; i >= 0; i-- {
			old := saved[i]
			err = errors.Join(err, provider.SetAgentSelection(old.a.ListsFor(), old.provider, old.model))
			if !old.wired {
				err = errors.Join(err, old.a.Disconnect())
			} else {
				for _, f := range old.a.Fields {
					if f.Get() != old.values[f.Key] {
						err = errors.Join(err, old.a.Apply(f.Key, old.values[f.Key]))
					}
				}
				if old.a.Sync != nil {
					err = errors.Join(err, old.a.Sync())
				}
			}
		}
	}()
	for _, target := range targets {
		client := target.ListsFor()
		saved = append(saved, before{a: target, provider: provider.AgentProvider(client), model: provider.AgentProviderModel(client), wired: target.Wired(), values: target.Values()})
		if picked, only := provider.PickedModels(client); only && !picked[model] {
			previous := slices.AppendSeq([]string{}, maps.Keys(picked))
			if err = provider.SetPickedModels(client, append(previous, model)); err != nil {
				return err
			}
			saved[len(saved)-1].picks = previous
		}
		if err = provider.SetAgentSelection(client, id, model); err != nil {
			return err
		}
		apply := func(key, value string) error {
			spelled, e := target.Spell(key, value)
			if e == nil {
				e = target.Pick(key, spelled)
			}
			if e != nil {
				return fmt.Errorf("%s: %w", target.Name, e)
			}
			return nil
		}
		if target.ID == "claude-desktop" {
			if err = apply("provider", uniSwitchID); err != nil {
				return err
			}
			for _, tier := range gateway.DesktopTierNames {
				if err = apply(tier, model); err != nil {
					return err
				}
			}
			if err = apply("subagent_model", model); err != nil {
				return err
			}
		} else if target.Field("model") != nil {
			if err = apply("model", model); err != nil {
				return err
			}
			// Explicit overrides from the previous provider must follow the
			// new main model instead of keeping a different provider alive.
			for _, f := range target.Fields {
				if f.Follows == "model" && strings.TrimSpace(f.Get()) != "" {
					if err = apply(f.Key, ""); err != nil {
						return err
					}
				}
			}
		} else if err = target.Connect(); err != nil {
			return err
		}
		if target.Sync != nil {
			if err = target.Sync(); err != nil {
				return fmt.Errorf("%s: %w", target.Name, err)
			}
		}
	}
	return nil
}
