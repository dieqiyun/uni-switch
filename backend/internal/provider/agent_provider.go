package provider

import (
	"errors"
	"slices"
	"strings"

	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
	"github.com/dieqiyun/uni-switch/backend/internal/settings"
)

// UseEntries includes fetched models that may be selected explicitly without
// changing the provider or the client's filters just by opening the picker.
func UseEntries(agent, id string) []Entry {
	p, err := Find(id)
	if err != nil || p.ID != id || !p.On() || p.DecideOnly() || p.ServesNone() || p.waitsForPicks() {
		return nil
	}
	if names, limited := VisibleTo(agent); limited && !Shows(names, Entry{Provider: *p, Family: p.Family}) {
		return nil
	}
	available := p.Available()
	models := p.ExposedOf(available)
	if _, fetched := p.Fetched(); fetched && p.ownList() && !p.BestInFamily && (len(p.Models) > 0 || len(models) < len(available)) {
		seen := make(map[string]bool, len(models))
		for _, m := range models {
			seen[m.ID] = true
		}
		for _, m := range p.servable(available) {
			if !seen[m.ID] {
				models = append(models, m)
			}
		}
	}
	entries := appendModelEntries(nil, *p, models, disabledNow(), retiredNow(), heldSettings())
	hidden := HiddenModels(agent)
	return slices.DeleteFunc(entries, func(e Entry) bool { return hidden[e.ID] })
}

// IncludeForUse adds a validated choice to an older provider selection.
// The undo function restores just this edit if applying the client fails.
func IncludeForUse(choice Entry) (func() error, error) {
	p := choice.Provider
	available := p.Available()
	exposed := p.ExposedOf(available)
	if slices.ContainsFunc(exposed, func(m catalog.Model) bool { return m.ID == choice.Model }) {
		return nil, nil
	}
	selected := slices.Clone(p.PicksOf(available))
	if len(selected) == 0 {
		for _, m := range exposed {
			selected = append(selected, m.ID)
		}
	}
	selected = append(selected, choice.Model)
	var from []string
	for _, m := range available {
		from = append(from, m.ID)
	}
	change := func(was, baseline, models, listed []string) error {
		f, err := read()
		if err != nil {
			return err
		}
		for index := range f.Providers {
			q := &f.Providers[index]
			if q.ID == p.ID && !q.NoModels && !q.Off && slices.Equal(q.Models, was) && slices.Equal(q.PickedFrom, baseline) {
				q.Models, q.PickedFrom = models, listed
				return store(f)
			}
		}
		return errors.New("provider selection changed, reopen the model picker")
	}
	if err := change(p.Models, p.PickedFrom, selected, from); err != nil {
		return nil, err
	}
	return func() error { return change(selected, from, p.Models, p.PickedFrom) }, nil
}

// AgentProvider is the provider explicitly selected for a client. An absent
// selection preserves the client's existing routing behavior.
func AgentProvider(agent string) string {
	return heldSettings().AgentProviders[strings.ToLower(strings.TrimSpace(agent))]
}

func AgentProviderModel(agent string) string {
	return heldSettings().AgentProviderModels[strings.ToLower(strings.TrimSpace(agent))]
}

func AgentShowsModel(agent, selected, model string) bool {
	if !strings.HasPrefix(model, selected+"/") {
		return false
	}
	shown := catalogKept(agent).shown
	for index := range shown {
		if shown[index].ID == model && shown[index].Provider.ID == selected {
			return true
		}
	}
	return false
}

func SetAgentProvider(agent, id string) error {
	return SetAgentSelection(agent, id, "")
}

func SetAgentSelection(agent, id, model string) error {
	agent = strings.ToLower(strings.TrimSpace(agent))
	if agent == "" {
		return errors.New("no agent")
	}
	if model != "" && (id == "" || !strings.HasPrefix(model, id+"/")) {
		return errors.New("model does not belong to the selected provider")
	}
	s, err := settings.LoadChecked()
	if err != nil {
		return err
	}
	if s.AgentProviders[agent] == id && s.AgentProviderModels[agent] == model {
		return nil
	}
	if id == "" {
		delete(s.AgentProviders, agent)
	} else {
		if s.AgentProviders == nil {
			s.AgentProviders = map[string]string{}
		}
		s.AgentProviders[agent] = id
	}
	if model == "" {
		delete(s.AgentProviderModels, agent)
	} else {
		if s.AgentProviderModels == nil {
			s.AgentProviderModels = map[string]string{}
		}
		s.AgentProviderModels[agent] = model
	}
	if err := settings.Save(s); err != nil {
		return err
	}
	catalog.Touched()
	return nil
}
