package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
	"github.com/dieqiyun/uni-switch/backend/internal/filelock"
	"github.com/dieqiyun/uni-switch/backend/internal/lastgood"
	"github.com/dieqiyun/uni-switch/backend/internal/steady"
)

type legacyProvider struct {
	Summary struct {
		ID, Family, Name, BaseURL, Model, AuthMode string
		CodexOptions                               struct {
			UpstreamProtocol, Protocol, ClaudeProtocol string
			ContextWindow                              int
			Models                                     []struct {
				ID            string
				Enabled       *bool
				ContextWindow int
			}
		}
	}
	Key          string `json:"api_key"`
	BalanceToken string `json:"balance_access_token"`
}

func (old legacyProvider) convert(id string) (Provider, error) {
	s := old.Summary
	options := s.CodexOptions
	base := strings.TrimRight(strings.TrimSpace(s.BaseURL), "/")
	u, err := url.Parse(base)
	if id == "" || s.ID != id || s.Name == "" || old.Key == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return Provider{}, errors.New("旧数据库含有无效的供应商记录")
	}
	p := Provider{ID: id, Name: s.Name, Key: old.Key, BalanceToken: old.BalanceToken, Contexts: map[string]int{}}
	protocol := options.UpstreamProtocol
	if protocol == "" {
		switch s.Family {
		case "codex":
			protocol = options.Protocol
			if protocol == "" {
				protocol = "openai"
			}
		case "claude":
			protocol = options.ClaudeProtocol
			if protocol == "" {
				protocol = "anthropic"
			}
		}
	}
	switch protocol {
	case "openai":
		chat := strings.HasSuffix(base, "/chat/completions")
		switch u.Path {
		case "", "/":
			base += "/v1"
		default:
			for _, suffix := range []string{"/chat/completions", "/responses", "/messages"} {
				if prefix, ok := strings.CutSuffix(base, suffix); ok {
					base = prefix
					break
				}
			}
		}
		if chat {
			p.Chat, p.BaseAPI = base, string(Chat)
		} else {
			p.Responses, p.BaseAPI = base, string(Responses)
		}
		p.OpenAIXAPIKey = s.AuthMode == AuthXAPIKey
	case "anthropic":
		p.Anthropic, p.BaseAPI = DetectBase(base, Anthropic), string(Anthropic)
		p.UnversionedMessages = strings.HasSuffix(base, "/messages") && !strings.HasSuffix(base, "/v1/messages")
		p.AuthHeader = s.AuthMode
	default:
		return Provider{}, errors.New("旧数据库含有无法识别的协议")
	}
	if options.ContextWindow > 0 {
		p.Contexts["*"] = options.ContextWindow
	}
	defaultEnabled := s.Model != ""
	for _, model := range options.Models {
		if model.ContextWindow > 0 {
			p.Contexts[model.ID] = model.ContextWindow
		}
		if model.Enabled != nil && !*model.Enabled {
			if model.ID == s.Model {
				defaultEnabled = false
			}
			continue
		}
		if model.ID != s.Model {
			p.Models = append(p.Models, model.ID)
		}
	}
	if defaultEnabled {
		p.Models = append([]string{s.Model}, p.Models...)
	}
	p.NoModels = len(options.Models) > 0 && len(p.Models) == 0
	return normalize(p), nil
}

func (p Provider) UpstreamPath(proto Protocol, path string) string {
	if p.UnversionedMessages && proto == Anthropic && (path == "/v1/messages" || strings.HasPrefix(path, "/v1/messages/")) {
		return strings.TrimPrefix(path, "/v1")
	}
	return path
}

// ImportLegacySQLite restores the desktop catalog used through v0.5.27.
func ImportLegacySQLite() error {
	path := Path()
	database := filepath.Join(filepath.Dir(path), "uni-switch.db")
	if _, err := os.Stat(database); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	unlock, held := filelock.Lock(path+".migration.lock", filelock.Wait)
	if !held {
		return errors.New("无法锁定供应商配置以迁移旧数据库")
	}
	defer unlock()
	root := map[string]json.RawMessage{}
	data, err := steady.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(bytes.TrimPrefix(data, utf8BOM), &root); err != nil || root == nil {
			return ErrUnreadable
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if string(root["legacySQLiteImported"]) == "true" {
		return nil
	}
	var current []json.RawMessage
	var deleted []Deleted
	if raw := root["providers"]; raw != nil {
		if err := json.Unmarshal(raw, &current); err != nil {
			return err
		}
	}
	if raw := root["deleted"]; raw != nil {
		if err := json.Unmarshal(raw, &deleted); err != nil {
			return err
		}
	}
	known := map[string]bool{}
	remember := func(id string, was []string, gave []Gave) {
		known[strings.ToLower(id)] = true
		for _, name := range was {
			known[strings.ToLower(name)] = true
		}
		for _, entry := range gave {
			known[strings.ToLower(entry.ID)] = true
		}
	}
	for _, raw := range current {
		var p Provider
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		remember(p.ID, p.Was, p.Gave)
	}
	for _, entry := range deleted {
		remember(entry.ID, entry.Was, entry.Gave)
	}
	db, err := openReadOnly(database)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query("SELECT id, data FROM providers ORDER BY rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return err
		}
		if known[strings.ToLower(id)] {
			continue
		}
		var old legacyProvider
		if err := json.Unmarshal(raw, &old); err != nil {
			return errors.New("旧供应商记录无法解码")
		}
		p, err := old.convert(id)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(p)
		if err != nil {
			return err
		}
		current = append(current, encoded)
		known[p.ID] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	root["providers"], err = json.Marshal(current)
	if err != nil {
		return err
	}
	root["legacySQLiteImported"] = json.RawMessage("true")
	data, err = json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	if err := lastgood.Keep(path, validProviders, 0o600); err != nil {
		return err
	}
	if err := writePrivate(path, append(data, '\n')); err != nil {
		return err
	}
	catalog.Touched()
	return nil
}
