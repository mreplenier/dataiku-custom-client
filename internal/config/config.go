// Package config loads the multi-instance configuration.
//
// The four DSS instances (dev, int, rec, prod) are described in one file, but
// only dev is writable in practice, so every mutating operation checks the
// instance's Role before proceeding. That check lives in the config layer
// rather than in each caller: an accidental write against prod is the kind of
// mistake that should be impossible to make, not merely discouraged.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Role says what an instance may be used for.
type Role string

const (
	// RoleDesign is a design node: projects can be read and written.
	RoleDesign Role = "design"
	// RoleAutomation is an automation node: bundles land here, and the client
	// treats project objects as read-only.
	RoleAutomation Role = "automation"
)

// Instance is one DSS deployment.
type Instance struct {
	// Name is the short handle used on the command line and in the UI
	// ("dev", "int", "rec", "prod").
	Name string `json:"name"`

	// URL is the base URL of the DSS instance, without the /public/api suffix.
	URL string `json:"url"`

	Role Role `json:"role"`

	// APIKey is optional in the file. Leaving it out and supplying the key
	// through the environment instead keeps it off disk, which is the
	// recommended setup; see APIKeyEnvVar.
	APIKey string `json:"apiKey,omitempty"`

	// InsecureSkipVerify disables TLS verification. Some internal DSS
	// deployments sit behind a certificate the workstation does not trust;
	// this exists so that case is an explicit, visible opt-in rather than
	// something worked around silently.
	InsecureSkipVerify bool `json:"insecureSkipVerify,omitempty"`

	// Variables are instance-wide DSS variables whose value the person declared
	// because the key cannot read them (that is an admin endpoint). They are
	// used only for what the client runs itself, never written back to DSS.
	Variables map[string]string `json:"variables,omitempty"`
}

// APIKeyEnvVar is the environment variable consulted when APIKey is empty,
// e.g. DKU_DEV_API_KEY for the instance named "dev".
func (i Instance) APIKeyEnvVar() string {
	return "DKU_" + strings.ToUpper(strings.ReplaceAll(i.Name, "-", "_")) + "_API_KEY"
}

// Secrets is the subset of the secret store this package needs. Keeping it as
// an interface avoids a dependency cycle and lets callers resolve keys without
// a store at all.
type Secrets interface {
	Get(name string) (string, bool)
}

// SecretName is the store key holding this instance's API key.
func (i Instance) SecretName() string { return "instance:" + i.Name + ":apiKey" }

// ResolveAPIKey returns the instance's API key and where it came from.
//
// Precedence is environment, then secret store, then the config file. The
// environment wins because it is the most explicit and most transient: someone
// exporting a key for one run expects it to take effect, and a stale value
// saved in the UI months earlier should not silently override it.
func (i Instance) ResolveAPIKey(store Secrets) (key, source string, err error) {
	env := i.APIKeyEnvVar()
	if v := os.Getenv(env); v != "" {
		return v, "$" + env, nil
	}
	if store != nil {
		if v, ok := store.Get(i.SecretName()); ok {
			return v, "trousseau local", nil
		}
	}
	if i.APIKey != "" {
		return i.APIKey, "fichier de configuration", nil
	}
	return "", "", fmt.Errorf("l'instance %q n'a pas de clé d'API : renseignez-la dans les réglages ou exportez %s", i.Name, env)
}

// ResolvedAPIKey resolves without a secret store, for the command-line paths
// that run before one is opened.
func (i Instance) ResolvedAPIKey() (key, source string, err error) {
	return i.ResolveAPIKey(nil)
}

// Writable reports whether project objects may be modified on this instance.
func (i Instance) Writable() bool { return i.Role == RoleDesign }

// GitLab holds the settings for the mirror repositories.
type GitLab struct {
	// URL is the GitLab base URL, e.g. https://gitlab.example.com.
	URL string `json:"url"`

	// Group is the namespace that holds one repository per DSS project.
	Group string `json:"group"`

	// Token is a personal access token with api scope. As with API keys,
	// leaving it empty and exporting DKU_GITLAB_TOKEN keeps it off disk.
	Token string `json:"token,omitempty"`
}

// GitLabSecretName is the store key holding the GitLab token.
const GitLabSecretName = "gitlab:token"

// ResolveToken returns the GitLab token, with the same precedence as API keys.
func (g GitLab) ResolveToken(store Secrets) (token, source string, err error) {
	if v := os.Getenv("DKU_GITLAB_TOKEN"); v != "" {
		return v, "$DKU_GITLAB_TOKEN", nil
	}
	if store != nil {
		if v, ok := store.Get(GitLabSecretName); ok {
			return v, "trousseau local", nil
		}
	}
	if g.Token != "" {
		return g.Token, "fichier de configuration", nil
	}
	return "", "", fmt.Errorf("aucun jeton GitLab : renseignez-le dans les réglages ou exportez DKU_GITLAB_TOKEN")
}

// Config is the whole configuration file.
type Config struct {
	Instances []Instance `json:"instances"`
	GitLab    GitLab     `json:"gitlab"`

	// DefaultInstance is the instance used when none is named. It defaults to
	// the first design instance.
	DefaultInstance string `json:"defaultInstance,omitempty"`

	// MirrorRoot is where per-project git working copies are kept.
	MirrorRoot string `json:"mirrorRoot,omitempty"`

	// Sandboxes maps a DSS project key to the sandbox project this user works
	// in for that project, e.g. {"MYPROJ": "MYPROJ_DEV_ALICE"}. Needed because
	// the sandboxes are created by an administrator rather than by this tool,
	// so their keys cannot be derived.
	Sandboxes map[string]string `json:"sandboxes,omitempty"`

	// Compare holds what the comparison between instances leaves out.
	Compare Compare `json:"compare,omitempty"`

	// Theme is the theme the window opens in: "light", "dark", "system" to
	// follow the OS, or empty for whichever was last chosen with the toggle.
	Theme string `json:"theme,omitempty"`

	// SQLKeywords is how « Formater » writes SQL's words: "upper", "lower",
	// or empty to leave them as written.
	SQLKeywords string `json:"sqlKeywords,omitempty"`

	// SQLNames is the case column names are shown in throughout the app, and
	// the case the completion writes the columns and tables it offers in, with
	// the same values as SQLKeywords; empty keeps them as the dataset's schema
	// spells them. The JSON key predates the wider reach and is kept so that a
	// saved choice survives.
	SQLNames string `json:"sqlNames,omitempty"`

	// SQLLintOff and SQLFormatOff are the linter's rules and the formatter's
	// steps the person switched off, by id. What is off is stored rather than
	// what is on, so that a rule added later is on until they say otherwise.
	SQLLintOff   []string `json:"sqlLintOff,omitempty"`
	SQLFormatOff []string `json:"sqlFormatOff,omitempty"`

	// Snowflake is a direct connection to Snowflake, read in place of DSS's
	// query API for the DSS connections it names.
	Snowflake Snowflake `json:"snowflake,omitempty"`
}

// Snowflake is how to reach a Snowflake account directly, and which DSS
// connections it answers for. The token is a programmatic access token; as
// with API keys it lives in the trousseau, or in DKU_SNOWFLAKE_TOKEN.
type Snowflake struct {
	Account     string   `json:"account,omitempty"`
	Warehouse   string   `json:"warehouse,omitempty"`
	Role        string   `json:"role,omitempty"`
	Database    string   `json:"database,omitempty"`
	Schema      string   `json:"schema,omitempty"`
	Connections []string `json:"connections,omitempty"`
	Token       string   `json:"token,omitempty"`
}

// SnowflakeSecretName is the store key holding the Snowflake token.
const SnowflakeSecretName = "snowflake:token"

// Enabled says the direct connection is configured to answer for something.
func (s Snowflake) Enabled() bool {
	return strings.TrimSpace(s.Account) != "" && len(s.Connections) > 0
}

// ResolveToken returns the Snowflake token, with the same precedence as API
// keys: the environment, the trousseau, the file.
func (s Snowflake) ResolveToken(store Secrets) (token, source string, err error) {
	if v := os.Getenv("DKU_SNOWFLAKE_TOKEN"); v != "" {
		return v, "$DKU_SNOWFLAKE_TOKEN", nil
	}
	if store != nil {
		if v, ok := store.Get(SnowflakeSecretName); ok {
			return v, "trousseau local", nil
		}
	}
	if s.Token != "" {
		return s.Token, "fichier de configuration", nil
	}
	return "", "", fmt.Errorf("aucun jeton Snowflake : renseignez-le dans les réglages ou exportez DKU_SNOWFLAKE_TOKEN")
}

// SQLKeywordCases are the values SQLKeywords and SQLNames may take, empty included.
var SQLKeywordCases = []string{"", "upper", "lower"}

// Themes are the values Theme may take, empty included.
var Themes = []string{"", "light", "dark", "system"}

// Compare are the comparison's preferences.
type Compare struct {
	// IgnoreRunAs leaves out the user a scenario runs as, which an automation
	// node sets to a service account on every scenario it holds.
	IgnoreRunAs bool `json:"ignoreRunAs,omitempty"`
}

// Instance looks up an instance by name.
func (c *Config) Instance(name string) (Instance, error) {
	if name == "" {
		name = c.DefaultInstance
	}
	if name == "" {
		for _, i := range c.Instances {
			if i.Role == RoleDesign {
				return i, nil
			}
		}
		return Instance{}, fmt.Errorf("no instance named and no design instance configured")
	}
	for _, i := range c.Instances {
		if i.Name == name {
			return i, nil
		}
	}
	return Instance{}, fmt.Errorf("unknown instance %q (configured: %s)", name, strings.Join(c.instanceNames(), ", "))
}

func (c *Config) instanceNames() []string {
	names := make([]string, 0, len(c.Instances))
	for _, i := range c.Instances {
		names = append(names, i.Name)
	}
	return names
}

// Validate reports every problem it finds rather than only the first, because
// a first-run config usually has more than one thing wrong with it and fixing
// them one round-trip at a time is tedious.
func (c *Config) Validate() error {
	var problems []string
	if len(c.Instances) == 0 {
		problems = append(problems, "no instances configured")
	}
	seen := map[string]bool{}
	for _, i := range c.Instances {
		switch {
		case i.Name == "":
			problems = append(problems, "an instance has no name")
		case seen[i.Name]:
			problems = append(problems, fmt.Sprintf("duplicate instance name %q", i.Name))
		}
		seen[i.Name] = true
		if i.URL == "" {
			problems = append(problems, fmt.Sprintf("instance %q has no url", i.Name))
		} else if !strings.HasPrefix(i.URL, "http://") && !strings.HasPrefix(i.URL, "https://") {
			problems = append(problems, fmt.Sprintf("instance %q url must start with http:// or https://", i.Name))
		}
		if i.Role != RoleDesign && i.Role != RoleAutomation {
			problems = append(problems, fmt.Sprintf("instance %q has role %q, want %q or %q", i.Name, i.Role, RoleDesign, RoleAutomation))
		}
	}
	if c.DefaultInstance != "" && !seen[c.DefaultInstance] {
		problems = append(problems, fmt.Sprintf("defaultInstance %q is not a configured instance", c.DefaultInstance))
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid configuration:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

// Dir returns the configuration directory, honouring DKU_CONFIG_DIR so that
// tests and side-by-side setups do not touch the real one.
func Dir() string {
	if d := os.Getenv("DKU_CONFIG_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "dku")
		}
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "dku")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".config", "dku")
}

// Path is the configuration file's location.
func Path() string { return filepath.Join(Dir(), "config.json") }

// DefaultMirrorRoot is where per-project git working copies go when MirrorRoot is
// left unset. It is a function rather than a constant because Dir() depends on
// the environment.
func DefaultMirrorRoot() string { return filepath.Join(Dir(), "mirrors") }

// Load reads and validates the configuration, filling in derived defaults.
func Load() (*Config, error) {
	path := Path()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Both remedies are named because they suit different users: the
			// settings window is the one that also stores the API key, while `dku
			// init` writes a file that can be edited or version-controlled.
			return nil, fmt.Errorf("aucune configuration dans %s — lancez `dku settings` pour la créer dans la fenêtre, ou `dku init` pour un fichier à éditer", path)
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if c.MirrorRoot == "" {
		c.MirrorRoot = DefaultMirrorRoot()
	}
	if c.Sandboxes == nil {
		c.Sandboxes = map[string]string{}
	}
	return &c, nil
}

// Save writes the configuration with owner-only permissions, since it may hold
// API keys and a GitLab token.
func Save(c *Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", Dir(), err)
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	// Write to a temporary file and rename, so an interrupted save cannot
	// leave a truncated config behind.
	tmp := Path() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, Path()); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("replacing %s: %w", Path(), err)
	}
	return nil
}

// Example is the configuration written by `dku init`, kept in one place so the
// documentation and the generated file cannot drift apart.
func Example() *Config {
	return &Config{
		DefaultInstance: "dev",
		Instances: []Instance{
			{Name: "dev", URL: "https://dss-dev.example.com", Role: RoleDesign},
			{Name: "int", URL: "https://dss-int.example.com", Role: RoleAutomation},
			{Name: "rec", URL: "https://dss-rec.example.com", Role: RoleAutomation},
			{Name: "prod", URL: "https://dss-prod.example.com", Role: RoleAutomation},
		},
		GitLab:    GitLab{URL: "https://gitlab.example.com", Group: "dataiku"},
		Sandboxes: map[string]string{},
	}
}
