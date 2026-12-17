package clipboard

import (
	"sort"
	"strings"
)

// TextCandidates returns the MIME types from the list that represent plain
// text, ordered from most reliable (explicit UTF-8) to least reliable.
//
// Types such as text/html, text/uri-list, image/*, and the like are not
// included: they are considered non-text content and should be pasted
// normally.
func TextCandidates(types []string) []string {
	type candidate struct {
		mime     string
		priority int
		order    int
	}
	var candidates []candidate
	for i, raw := range types {
		mime := strings.TrimSpace(raw)
		if mime == "" {
			continue
		}
		if p := textPriority(mime); p > 0 {
			candidates = append(candidates, candidate{mime: mime, priority: p, order: i})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].priority != candidates[j].priority {
			return candidates[i].priority > candidates[j].priority
		}
		return candidates[i].order < candidates[j].order
	})
	out := make([]string, len(candidates))
	for i, c := range candidates {
		out[i] = c.mime
	}
	return out
}

func textPriority(mime string) int {
	lower := strings.ToLower(strings.TrimSpace(mime))
	switch lower {
	case "utf8_string":
		return 90
	case "string", "text":
		return 40
	}

	parts := strings.Split(lower, ";")
	base := strings.TrimSpace(parts[0])
	if base != "text/plain" {
		return 0
	}
	charset := ""
	for _, p := range parts[1:] {
		p = strings.TrimSpace(p)
		if k, v, ok := strings.Cut(p, "="); ok && strings.TrimSpace(k) == "charset" {
			charset = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	switch charset {
	case "":
		return 85
	case "utf-8", "utf8":
		return 100
	case "us-ascii", "ascii":
		return 95
	default:
		// Could be Latin-1 etc. It will only be used if the bytes are valid
		// UTF-8; text actually in another encoding is treated as non-text.
		return 50
	}
}
