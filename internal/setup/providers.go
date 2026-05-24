package setup

import "github.com/codag-megalith/codag-cli/internal/config"

// providerField is one credential field a cloud provider needs.
type providerField struct {
	Label string // shown in the prompt, e.g. "API key"
	Field string // the JSON key on config.ProviderAuth (api_key, app_key, ...)
}

// cloudProvider describes a provider whose tool needs codag-side auth
// (i.e. uses a REST API rather than a local CLI).
type cloudProvider struct {
	Key      string          // map key on Config.Providers (datadog, sentry, ...)
	Name     string          // human-readable
	AuthHint string          // where to find the keys
	Fields   []providerField // ordered list of fields to prompt for
}

// cloudProviders is the list iterated by the retained provider-auth prompt.
// Order matters — iterated top-to-bottom in the prompt.
var cloudProviders = []cloudProvider{
	{
		Key:      "datadog",
		Name:     "Datadog",
		AuthHint: "API + Application key from https://app.datadoghq.com/organization-settings/api-keys",
		Fields: []providerField{
			{Label: "API key", Field: "api_key"},
			{Label: "Application key", Field: "app_key"},
		},
	},
	{
		Key:      "sentry",
		Name:     "Sentry",
		AuthHint: "Auth token from https://sentry.io/settings/account/api/auth-tokens/  (scopes: project:read, event:read)",
		Fields: []providerField{
			{Label: "Auth token", Field: "auth_token"},
			{Label: "Organization slug", Field: "org"},
		},
	},
	{
		Key:      "newrelic",
		Name:     "New Relic",
		AuthHint: "User key from https://one.newrelic.com/api-keys",
		Fields: []providerField{
			{Label: "User key", Field: "api_key"},
			{Label: "Account ID", Field: "org"},
		},
	},
	{
		Key:      "axiom",
		Name:     "Axiom",
		AuthHint: "API token from https://app.axiom.co/profile",
		Fields: []providerField{
			{Label: "API token", Field: "api_key"},
			// `org` field is overloaded — for Axiom it stores the dataset
			// name (Axiom's APL queries are dataset-scoped, not org-scoped).
			// Override per-run via CODAG_AXIOM_DATASET.
			{Label: "Dataset name", Field: "org"},
		},
	},
	{
		Key:      "splunk",
		Name:     "Splunk",
		AuthHint: "REST API token + your splunkcloud or self-hosted host",
		Fields: []providerField{
			{Label: "Auth token", Field: "auth_token"},
			{Label: "Host (e.g. https://prd-foo.splunkcloud.com:8089)", Field: "host"},
		},
	},
	{
		Key:      "elastic",
		Name:     "Elastic / Kibana",
		AuthHint: "API key + Elasticsearch host",
		Fields: []providerField{
			{Label: "API key", Field: "api_key"},
			{Label: "Host (e.g. https://es.example.com:9200)", Field: "host"},
		},
	},
	{
		Key:      "betterstack",
		Name:     "Better Stack (Logtail)",
		AuthHint: "Source token from https://logs.betterstack.com/team/<id>/sources",
		Fields: []providerField{
			{Label: "Source token", Field: "api_key"},
		},
	},
}

// getField/setField are tiny helpers around the ProviderAuth dataclass.
// They keep setup.go agnostic to which fields exist on the struct.
func getField(pa config.ProviderAuth, name string) string {
	switch name {
	case "api_key":
		return pa.APIKey
	case "app_key":
		return pa.AppKey
	case "auth_token":
		return pa.AuthToken
	case "host":
		return pa.Host
	case "org":
		return pa.Org
	}
	return ""
}

func setField(pa *config.ProviderAuth, name, value string) {
	switch name {
	case "api_key":
		pa.APIKey = value
	case "app_key":
		pa.AppKey = value
	case "auth_token":
		pa.AuthToken = value
	case "host":
		pa.Host = value
	case "org":
		pa.Org = value
	}
}
