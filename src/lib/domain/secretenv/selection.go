package secretenv

import (
	"errors"
	"strings"
)

// Selection names project bindings only. It conveys no provider settings or authority.
type Selection struct {
	Environment string   `yaml:"environment" json:"environment"`
	Bindings    []string `yaml:"bindings" json:"bindings"`
}

// Validate checks an explicit selection without reading configuration or resolving values.
func (s Selection) Validate() error {
	if s.Environment == "" || strings.TrimSpace(s.Environment) != s.Environment || strings.ContainsAny(s.Environment, "\x00\r\n") {
		return errors.New("forward_secrets requires a named environment")
	}

	if len(s.Bindings) == 0 || len(s.Bindings) > maxBindings {
		return errors.New("forward_secrets requires between 1 and 256 binding names")
	}

	seen := make(map[string]bool, len(s.Bindings))
	for _, name := range s.Bindings {
		key := strings.ToUpper(name)
		if !variableName.MatchString(name) || seen[key] {
			return errors.New("forward_secrets requires unique environment variable names")
		}
		seen[key] = true
	}
	return nil
}
