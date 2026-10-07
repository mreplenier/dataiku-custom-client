package config

import (
	"fmt"
	"sort"
	"strings"
)

// ParseDeclared reads the text the settings panel edits: one `name = value`
// per line, blank lines and `#` comments ignored. A line that is neither is
// refused with its number, rather than skipped — a variable silently dropped
// is a query run against the wrong database.
func ParseDeclared(text string) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" || strings.ContainsAny(name, " \t${}") {
			return nil, fmt.Errorf("ligne %d : « nom = valeur » attendu", i+1)
		}
		out[name] = strings.TrimSpace(value)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// DeclaredText is ParseDeclared's inverse, sorted so two reads agree.
func DeclaredText(vars map[string]string) string {
	names := make([]string, 0, len(vars))
	for k := range vars {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, k := range names {
		fmt.Fprintf(&b, "%s = %s\n", k, vars[k])
	}
	return b.String()
}
