package profile

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Describe renders the answers stored in one JSONB column as plain-language
// bullet lines grouped by section, for use inside the AI companion's prompt.
// It uses each question's "prompt" phrase from the shared config, so the wording
// stays in one place. Unanswered questions are skipped; the result is "" when
// nothing was answered.
func (c *Config) Describe(store string, raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		return ""
	}

	var b strings.Builder
	for _, s := range c.Sections {
		if s.Store != store {
			continue
		}
		src := top
		if s.Group != "" {
			g, ok := top[s.Group].(map[string]any)
			if !ok {
				continue
			}
			src = g
		}
		var lines []string
		for _, f := range s.Fields {
			if line := c.describeField(f, src[f.Key]); line != "" {
				lines = append(lines, "- "+line)
			}
		}
		if len(lines) > 0 {
			fmt.Fprintf(&b, "%s:\n%s\n", s.Title, strings.Join(lines, "\n"))
		}
	}
	return strings.TrimSpace(b.String())
}

func (c *Config) describeField(f Field, v any) string {
	switch f.Type {
	case "scale":
		n, ok := v.(float64)
		if !ok {
			return ""
		}
		return fmt.Sprintf("%s: %d out of %d (%s to %s)", f.Prompt, int(n), c.Scale.Max, strings.ToLower(f.Low), strings.ToLower(f.High))
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return ""
		}
		if b {
			return f.Prompt + ": yes"
		}
		return f.Prompt + ": no"
	case "list":
		arr, ok := v.([]any)
		if !ok || len(arr) == 0 {
			return ""
		}
		items := make([]string, 0, len(arr))
		for _, it := range arr {
			if s, ok := it.(string); ok && s != "" {
				items = append(items, s)
			}
		}
		if len(items) == 0 {
			return ""
		}
		return f.Prompt + ": " + strings.Join(items, ", ")
	default: // text, textarea, select
		s, ok := v.(string)
		if !ok || s == "" {
			return ""
		}
		return f.Prompt + ": " + s
	}
}
