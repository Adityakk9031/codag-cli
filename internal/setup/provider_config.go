package setup

import (
	"fmt"
	"sort"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
)

// This file exposes a non-interactive path to the per-provider credentials
// that stepProviders() otherwise prompts for. `codag config set
// datadog.api_key <value>` routes here so scripts/CI can populate
// cfg.Providers without a TTY, and so the "set later via `codag config set
// <provider>.<field>`" hints printed during setup are actually true.

// secretFields are credential fields masked on display (vs. host/org, which
// are non-sensitive and shown in full).
var secretFields = map[string]bool{
	"api_key":    true,
	"app_key":    true,
	"auth_token": true,
}

// lookupProvider finds a cloudProvider by its map key (case-insensitive).
func lookupProvider(key string) (cloudProvider, bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	for _, p := range cloudProviders {
		if p.Key == key {
			return p, true
		}
	}
	return cloudProvider{}, false
}

func providerHasField(p cloudProvider, field string) bool {
	for _, f := range p.Fields {
		if f.Field == field {
			return true
		}
	}
	return false
}

func providerFieldNames(p cloudProvider) []string {
	names := make([]string, 0, len(p.Fields))
	for _, f := range p.Fields {
		names = append(names, f.Field)
	}
	return names
}

// ProviderKeys returns the sorted list of known provider keys, for error
// messages and help text.
func ProviderKeys() []string {
	keys := make([]string, 0, len(cloudProviders))
	for _, p := range cloudProviders {
		keys = append(keys, p.Key)
	}
	sort.Strings(keys)
	return keys
}

// normalizeField lower-cases and accepts dashes as a friendly alias for the
// underscore field names (so `datadog.api-key` resolves to `api_key`).
func normalizeField(field string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(field)), "-", "_")
}

// SetProviderField sets one credential field (e.g. provider "datadog", field
// "api_key") on cfg.Providers, validating both the provider key and the field
// name. It mutates cfg in place but does NOT persist — the caller saves via
// config.Save.
func SetProviderField(cfg *config.Config, provider, field, value string) error {
	p, ok := lookupProvider(provider)
	if !ok {
		return fmt.Errorf("unknown provider %q (valid: %s)", provider, strings.Join(ProviderKeys(), ", "))
	}
	field = normalizeField(field)
	if !providerHasField(p, field) {
		return fmt.Errorf("provider %q has no field %q (valid: %s)", p.Key, field, strings.Join(providerFieldNames(p), ", "))
	}
	if cfg.Providers == nil {
		cfg.Providers = map[string]config.ProviderAuth{}
	}
	entry := cfg.Providers[p.Key]
	setField(&entry, field, value)
	cfg.Providers[p.Key] = entry
	return nil
}

// DescribeProviderField returns a print-ready value for `codag config get
// <provider>.<field>`: secret fields are masked, host/org are shown in full,
// and an unset field renders as "(unset)". Validates provider and field.
func DescribeProviderField(cfg *config.Config, provider, field string) (string, error) {
	p, ok := lookupProvider(provider)
	if !ok {
		return "", fmt.Errorf("unknown provider %q (valid: %s)", provider, strings.Join(ProviderKeys(), ", "))
	}
	field = normalizeField(field)
	if !providerHasField(p, field) {
		return "", fmt.Errorf("provider %q has no field %q (valid: %s)", p.Key, field, strings.Join(providerFieldNames(p), ", "))
	}
	var raw string
	if cfg != nil && cfg.Providers != nil {
		raw = getField(cfg.Providers[p.Key], field)
	}
	if raw == "" {
		return "(unset)", nil
	}
	if secretFields[field] {
		return maskKey(raw), nil
	}
	return raw, nil
}
