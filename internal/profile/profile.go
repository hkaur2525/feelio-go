// Package profile validates and describes family-member profile data using the
// shared question config (frontend/lib/profile-questions.json).
package profile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hkaur2525/feelio/frontend"
)

// SchemaVersion is stamped on every stored JSONB section.
const SchemaVersion = 1

// Stores are the JSONB columns on family_members.
var Stores = []string{"profile", "interests", "psychological_profile", "social_needs"}

const (
	maxText     = 200
	maxTextarea = 2000
	maxListLen  = 20
	maxItemLen  = 80
)

// Config mirrors profile-questions.json.
type Config struct {
	Version  int                    `json:"version"`
	Scale    struct{ Min, Max int } `json:"scale"`
	Sections []Section              `json:"sections"`
}

// Section is one step of the profile form.
type Section struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Store       string  `json:"store"` // JSONB column
	Group       string  `json:"group"` // optional nested object key inside the column
	Fields      []Field `json:"fields"`
}

// Field is a single question.
type Field struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // text | textarea | select | bool | scale | list
	Hint    string   `json:"hint"`
	Prompt  string   `json:"prompt"`
	Low     string   `json:"low"`
	High    string   `json:"high"`
	Options []string `json:"options"`
	ShowIf  *struct {
		Key    string `json:"key"`
		Equals any    `json:"equals"`
	} `json:"showIf"`
}

// Load parses the embedded question config.
func Load() (*Config, error) {
	var c Config
	if err := json.Unmarshal(frontend.ProfileQuestions, &c); err != nil {
		return nil, fmt.Errorf("parse profile questions: %w", err)
	}
	if c.Version != SchemaVersion {
		return nil, fmt.Errorf("profile questions version %d != %d", c.Version, SchemaVersion)
	}
	for _, s := range c.Sections {
		if !slices.Contains(Stores, s.Store) {
			return nil, fmt.Errorf("section %q has unknown store %q", s.ID, s.Store)
		}
	}
	return &c, nil
}

// MustLoad is Load that panics (the config is embedded, so failure is a build bug).
func MustLoad() *Config {
	c, err := Load()
	if err != nil {
		panic(err)
	}
	return c
}

// Validate checks raw (a JSON object) for the given store and returns a
// normalised copy with schema_version set and empty answers removed. Errors are
// keyed by "store.field" (or "store.group.field").
func (c *Config) Validate(store string, raw json.RawMessage) (json.RawMessage, map[string]string) {
	errs := map[string]string{}
	in := map[string]any{}
	if t := bytes.TrimSpace(raw); len(t) > 0 && !bytes.Equal(t, []byte("null")) {
		dec := json.NewDecoder(bytes.NewReader(t))
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil {
			errs[store] = "must be a JSON object"
			return nil, errs
		}
	}

	out := map[string]any{"schema_version": SchemaVersion}
	known := map[string]bool{"schema_version": true}

	for _, s := range c.Sections {
		if s.Store != store {
			continue
		}
		var src map[string]any
		var dst map[string]any
		prefix := store
		if s.Group == "" {
			src, dst = in, out
		} else {
			known[s.Group] = true
			prefix = store + "." + s.Group
			g, present := in[s.Group]
			if present && g != nil {
				m, ok := g.(map[string]any)
				if !ok {
					errs[prefix] = "must be an object"
					continue
				}
				src = m
			}
			dst = map[string]any{}
		}

		fieldKnown := map[string]bool{}
		for _, f := range s.Fields {
			fieldKnown[f.Key] = true
			if s.Group == "" {
				known[f.Key] = true
			}
			v, present := src[f.Key]
			if !present || v == nil {
				continue
			}
			norm, msg := c.validateField(f, v)
			if msg != "" {
				errs[prefix+"."+f.Key] = msg
				continue
			}
			if norm != nil {
				dst[f.Key] = norm
			}
		}
		if s.Group != "" {
			for k := range src {
				if !fieldKnown[k] {
					errs[prefix+"."+k] = "unknown field"
				}
			}
			if len(dst) > 0 {
				out[s.Group] = dst
			}
		}
	}

	if v, ok := in["schema_version"]; ok {
		if n, isNum := v.(json.Number); !isNum || n.String() != fmt.Sprint(SchemaVersion) {
			errs[store+".schema_version"] = fmt.Sprintf("must be %d", SchemaVersion)
		}
	}
	for k := range in {
		if !known[k] {
			errs[store+"."+k] = "unknown field"
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	b, err := json.Marshal(out)
	if err != nil {
		errs[store] = "could not encode"
		return nil, errs
	}
	return b, nil
}

// validateField returns the normalised value (nil to omit) or an error message.
func (c *Config) validateField(f Field, v any) (any, string) {
	switch f.Type {
	case "text", "textarea":
		s, ok := v.(string)
		if !ok {
			return nil, "must be text"
		}
		s = strings.TrimSpace(s)
		limit := maxText
		if f.Type == "textarea" {
			limit = maxTextarea
		}
		if utf8.RuneCountInString(s) > limit {
			return nil, fmt.Sprintf("must be at most %d characters", limit)
		}
		if s == "" {
			return nil, ""
		}
		return s, ""
	case "select":
		s, ok := v.(string)
		if !ok {
			return nil, "must be text"
		}
		if s = strings.TrimSpace(s); s == "" {
			return nil, ""
		}
		if !slices.Contains(f.Options, s) {
			return nil, "is not an allowed option"
		}
		return s, ""
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return nil, "must be true or false"
		}
		return b, ""
	case "scale":
		n, ok := v.(json.Number)
		if !ok {
			return nil, "must be a whole number"
		}
		i, err := n.Int64()
		if err != nil || int(i) < c.Scale.Min || int(i) > c.Scale.Max {
			return nil, fmt.Sprintf("must be between %d and %d", c.Scale.Min, c.Scale.Max)
		}
		return i, ""
	case "list":
		arr, ok := v.([]any)
		if !ok {
			return nil, "must be a list"
		}
		if len(arr) > maxListLen {
			return nil, fmt.Sprintf("at most %d items", maxListLen)
		}
		items := make([]string, 0, len(arr))
		for _, it := range arr {
			s, ok := it.(string)
			if !ok {
				return nil, "items must be text"
			}
			if s = strings.TrimSpace(s); s == "" {
				continue
			}
			if utf8.RuneCountInString(s) > maxItemLen {
				return nil, fmt.Sprintf("items must be at most %d characters", maxItemLen)
			}
			items = append(items, s)
		}
		if len(items) == 0 {
			return nil, ""
		}
		return items, ""
	}
	return nil, "unsupported field type"
}
