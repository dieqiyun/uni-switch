package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"strings"

	"github.com/dieqiyun/uni-switch/backend/internal/catalog"
	"github.com/dieqiyun/uni-switch/backend/internal/filelock"
	"github.com/dieqiyun/uni-switch/backend/internal/filememo"
	"github.com/dieqiyun/uni-switch/backend/internal/settings"
)

// ID-only pickers display the model ID verbatim. Keep their human-readable
// spellings bound to the original qualified route, even after a rename or key
// replacement. Resolving the route still requires a live, exposed key group.
func keyAliasesPath() string { return filepath.Join(settings.Dir(), "key-group-aliases.json") }

func parseKeyAliases(b []byte) (map[string]string, error) {
	var aliases map[string]string
	err := json.Unmarshal(b, &aliases)
	return aliases, err
}

// KeyGroupPickerIDs returns the spellings for clients with no model name field.
func KeyGroupPickerIDs(models []catalog.Model) (map[string]string, error) {
	out := map[string]string{}
	for _, m := range models {
		_, tail, _ := strings.Cut(m.ID, "/")
		if strings.HasPrefix(tail, "~key/") {
			out[m.ID] = "「" + strings.Join(strings.Fields(m.Name), " ") + "」"
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	path := keyAliasesPath()
	unlock, held := filelock.Lock(path+".lock", filelock.Wait)
	if !held {
		return nil, errors.New("could not lock key group model names")
	}
	defer unlock()
	saved, err := filememo.ReadNow("key-group-aliases", path, parseKeyAliases)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	aliases := maps.Clone(saved)
	if aliases == nil {
		aliases = map[string]string{}
	}
	// Use catalog order for the initial numbering of duplicate display names.
	for _, m := range models {
		base, ok := out[m.ID]
		if !ok {
			continue
		}
		name := base
		for n := 2; aliases[name] != "" && aliases[name] != m.ID; n++ {
			name = fmt.Sprintf("%s (%d)", base, n)
		}
		aliases[name], out[m.ID] = m.ID, name
	}
	if len(aliases) != len(saved) {
		b, err := json.Marshal(aliases)
		if err != nil {
			return nil, err
		}
		if err := writePrivate(path, b); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// KeyGroupRoute leaves IDs without a recorded spelling untouched.
func KeyGroupRoute(id string) string {
	if !strings.HasPrefix(id, "「") {
		return id
	}
	aliases, err := filememo.Read("key-group-aliases", keyAliasesPath(), parseKeyAliases)
	if err == nil && aliases[id] != "" {
		return aliases[id]
	}
	return id
}
