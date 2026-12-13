package registry

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// MiseCandidate identifies a platform-eligible backend and its concrete selection rule.
type MiseCandidate struct {
	ID             string
	AcceptsVersion func(string) bool
}

// MiseCandidates enumerates all eligible Aqua backends in manifest order. The predicate
// reuses ordinary resolution, including precedence when multiple version windows overlap.
func MiseCandidates(source *schema.ToolchainRegistry, name string, offline bool) ([]MiseCandidate, error) {
	defer perf.Track(nil, "registry.MiseCandidates")()
	short := strings.TrimPrefix(name, misePrefix)
	if IsNamedMiseLocator(name) {
		_, parsed, err := parseNamedMise(short)
		if err != nil {
			return nil, err
		}
		short = parsed
	}
	c, err := readMiseSource(source, offline)
	if err != nil {
		return nil, err
	}
	entry, ok := c.entries[short]
	if !ok {
		entry, ok = c.entries[c.aliases[short]]
		if !ok {
			return nil, ErrToolNotFound
		}
	}
	return candidatesForEntry(&entry), nil
}

func candidatesForEntry(entry *miseEntry) []MiseCandidate {
	var candidates []MiseCandidate
	seen := map[string]bool{}
	for _, raw := range entry.Backends {
		single := *entry
		single.Backends = []any{raw}
		id, err := backendTarget(&single, "")
		if err != nil {
			continue
		}
		if !seen[id] {
			seen[id] = true
			candidates = append(candidates, MiseCandidate{id, func(v string) bool {
				selected, err := backendTarget(entry, v)
				return err == nil && selected == id
			}})
		}
		_, opts := backendInfo(raw)
		_, capped := opts[maxVersionKey]
		_, floored := opts["min_version"]
		if !capped && !floored {
			// Every remaining concrete version chooses this or an earlier backend.
			break
		}
	}
	return candidates
}
