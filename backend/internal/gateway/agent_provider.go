package gateway

import (
	"net/http"
	"strings"

	"github.com/dieqiyun/uni-switch/backend/internal/provider"
)

// Native account traffic has no uni-switch attribution key. Recognize the
// client's own headers as well, including before its agent registry is ready.
func clientSelection(r *http.Request) (string, string) {
	id := agentOf(r)
	if selected := provider.AgentProvider(id); selected != "" || id == "claude-desktop" {
		return id, selected
	}
	if fromCodex(r.Header) {
		id = "codex"
	} else if fromClaudeCode(r.Header) {
		id = "claude"
	} else {
		return id, ""
	}
	return id, provider.AgentProvider(id)
}

func clientProvider(r *http.Request) string {
	_, selected := clientSelection(r)
	return selected
}

func selectedModel(agent, selected, asked string) string {
	model := provider.AgentProviderModel(agent)
	if model == "" {
		if agent == "codex" && CodexSideModel != nil {
			model = CodexSideModel()
		}
		if model == "" && StandIn != nil {
			model = StandIn(agent, asked)
		}
		model, _ = askedAt(model)
		model = unprefixed(strings.TrimSuffix(model, "[1m]"))
	}
	if !provider.AgentShowsModel(agent, selected, model) {
		return ""
	}
	return model
}

func clientRoute(r *http.Request, asked string) (route, selected, refusal string) {
	agent, selected := clientSelection(r)
	if selected == "" || strings.HasPrefix(asked, selected+"/") {
		return asked, selected, ""
	}
	id := strings.TrimSuffix(asked, "[1m]")
	if _, tail, qualified := strings.Cut(id, "/"); qualified {
		previous, bare, found := provider.Resolve(id)
		if !found && strings.HasPrefix(tail, "~key/") {
			return "", selected, "This API key group is no longer available; choose a model in uni-switch."
		}
		if found && previous.ID != selected && id != bare {
			if message, off := idOff(id); off {
				return "", selected, message
			}
			if target := selectedModel(agent, selected, asked); target != "" {
				return target, selected, ""
			}
			return "", selected, "This client uses provider " + selected + "; choose a model from that provider or change the selection in uni-switch."
		}
	}
	return selected + "/" + asked, selected, ""
}
