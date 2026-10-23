package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"dku/internal/config"
	"dku/internal/dss"
	"dku/internal/secret"
)

// The settings API never sends a secret back to the frontend. It reports only
// whether a secret exists and where it came from, and accepts a new value as an
// explicit field. A GET that returned keys would put them in the page's memory,
// in any devtools network log, and in whatever the WebView caches — for no gain,
// since a field the user cannot read is exactly as editable as one they can.

// SecretState describes a secret without revealing it.
type SecretState struct {
	// Configured is true when a value is resolvable from any source.
	Configured bool `json:"configured"`

	// Source names where the effective value comes from, in the user's terms.
	Source string `json:"source,omitempty"`

	// EnvVar is the environment variable that overrides everything else, shown
	// so the user knows the escape hatch exists.
	EnvVar string `json:"envVar"`

	// FromEnv means the environment currently wins. The UI disables the field in
	// that case: saving a value that an export silently overrides is the kind of
	// thing people debug for an hour.
	FromEnv bool `json:"fromEnv"`

	// InFile means the value is sitting in plaintext in config.json. The UI
	// offers to move it into the secret store, which is what the next save does.
	InFile bool `json:"inFile"`
}

// SettingsInstance is one instance as the settings panel sees it.
type SettingsInstance struct {
	Name               string      `json:"name"`
	URL                string      `json:"url"`
	Role               string      `json:"role"`
	InsecureSkipVerify bool        `json:"insecureSkipVerify"`
	Writable           bool        `json:"writable"`
	Key                SecretState `json:"key"`

	// Variables is the declared instance variables as the panel edits them.
	Variables string `json:"variables"`
}

// SettingsSnowflake is the direct Snowflake connection.
type SettingsSnowflake struct {
	Account     string      `json:"account"`
	Warehouse   string      `json:"warehouse"`
	Role        string      `json:"role"`
	Database    string      `json:"database"`
	Schema      string      `json:"schema"`
	Connections []string    `json:"connections"`
	Token       SecretState `json:"token"`
}

// SettingsFormatStep is one step of « Formater », and whether it is on.
type SettingsFormatStep struct {
	dss.FormatStep
	On bool `json:"on"`
}

// SettingsLintRule is one rule of the linter, and whether it is on.
type SettingsLintRule struct {
	dss.SQLRule
	On bool `json:"on"`
}

// SettingsGitLab is the GitLab section.
type SettingsGitLab struct {
	URL   string      `json:"url"`
	Group string      `json:"group"`
	Token SecretState `json:"token"`
}

// StorageInfo tells the user where their settings live and how well the secrets
// are protected. Stating the mechanism plainly, including when it is "not
// encrypted", is the point: a settings screen that stays quiet about this
// implies a guarantee it may not be providing.
type StorageInfo struct {
	ConfigPath  string `json:"configPath"`
	SecretsPath string `json:"secretsPath"`
	Encrypted   bool   `json:"encrypted"`
	Scheme      string `json:"scheme"`
	Detail      string `json:"detail"`
}

// SettingsResponse is the whole settings payload.
type SettingsResponse struct {
	Instances       []SettingsInstance `json:"instances"`
	GitLab          SettingsGitLab     `json:"gitlab"`
	DefaultInstance string             `json:"defaultInstance"`
	MirrorRoot      string             `json:"mirrorRoot"`
	Storage         StorageInfo        `json:"storage"`

	// IgnoreRunAs leaves the user a scenario runs as out of every comparison.
	IgnoreRunAs bool `json:"ignoreRunAs"`

	// Theme is the theme the window opens in; see config.Config.Theme.
	Theme string `json:"theme"`

	// SQLKeywords is how the formatter writes SQL's words.
	SQLKeywords string `json:"sqlKeywords"`

	// SQLNames is the case columns are shown in, and the completion writes
	// columns and tables in.
	SQLNames string `json:"sqlNames"`

	// SQLFormat and SQLLint are the formatter's steps and the linter's rules,
	// each with whether it is on: the panel draws its switches from them.
	SQLFormat []SettingsFormatStep `json:"sqlFormat"`
	SQLLint   []SettingsLintRule   `json:"sqlLint"`

	Snowflake SettingsSnowflake `json:"snowflake"`
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.settingsSnapshot())
	case http.MethodPost:
		s.saveSettings(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) settingsSnapshot() *SettingsResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settingsSnapshotLocked()
}

func (s *Server) instanceKeyState(inst config.Instance) SecretState {
	state := SecretState{EnvVar: inst.APIKeyEnvVar(), InFile: inst.APIKey != ""}
	if _, source, err := inst.ResolveAPIKey(s.secrets()); err == nil {
		state.Configured = true
		state.Source = source
		state.FromEnv = strings.HasPrefix(source, "$")
	}
	return state
}

func (s *Server) snowflakeTokenState(sf config.Snowflake) SecretState {
	state := SecretState{EnvVar: "DKU_SNOWFLAKE_TOKEN", InFile: sf.Token != ""}
	if _, source, err := sf.ResolveToken(s.secrets()); err == nil {
		state.Configured = true
		state.Source = source
		state.FromEnv = strings.HasPrefix(source, "$")
	}
	return state
}

func (s *Server) gitlabTokenState(gl config.GitLab) SecretState {
	state := SecretState{EnvVar: "DKU_GITLAB_TOKEN", InFile: gl.Token != ""}
	if _, source, err := gl.ResolveToken(s.secrets()); err == nil {
		state.Configured = true
		state.Source = source
		state.FromEnv = strings.HasPrefix(source, "$")
	}
	return state
}

func (s *Server) storageInfo() StorageInfo {
	info := StorageInfo{
		ConfigPath:  config.Path(),
		SecretsPath: secret.Path(config.Dir()),
		Encrypted:   secret.Encrypted(),
		Scheme:      secret.Scheme(),
	}
	if info.Encrypted {
		info.Detail = "Chiffré par DPAPI avec votre compte Windows : le fichier est illisible sur une autre machine ou sous un autre compte."
	} else {
		info.Detail = "Non chiffré sur cette plateforme : le fichier est lisible par votre compte seul. Pour éviter tout stockage sur disque, utilisez les variables d'environnement."
	}
	if s.store == nil {
		info.Detail = "Trousseau indisponible : les clés saisies ici ne seront pas conservées. Utilisez les variables d'environnement."
	}
	return info
}

// settingsUpdate is the accepted body. Secrets are pointers so that three
// intentions stay distinguishable: absent means "leave it alone", empty string
// means "delete it", and a value means "replace it". A plain string field would
// force the UI to echo the current secret back on every save just to avoid
// wiping it.
type settingsUpdate struct {
	Instances       []instanceUpdate `json:"instances"`
	GitLab          *gitlabUpdate    `json:"gitlab"`
	DefaultInstance string           `json:"defaultInstance"`
	MirrorRoot      string           `json:"mirrorRoot"`

	// A pointer, like the secrets: absent leaves the preference alone, so a
	// body that predates it does not switch it off.
	IgnoreRunAs *bool            `json:"ignoreRunAs"`
	Theme       *string          `json:"theme"`
	SQLKeywords *string          `json:"sqlKeywords"`
	SQLNames    *string          `json:"sqlNames"`
	Snowflake   *snowflakeUpdate `json:"snowflake"`

	// What is switched off, by id, as the config keeps it. Pointers: absent
	// leaves the choice alone, and an empty list switches everything back on.
	SQLFormatOff *[]string `json:"sqlFormatOff"`
	SQLLintOff   *[]string `json:"sqlLintOff"`
}

// snowflakeUpdate is the Snowflake section of a save; the token as the
// GitLab one: absent leaves it, empty deletes it, a value replaces it.
type snowflakeUpdate struct {
	Account     string   `json:"account"`
	Warehouse   string   `json:"warehouse"`
	Role        string   `json:"role"`
	Database    string   `json:"database"`
	Schema      string   `json:"schema"`
	Connections []string `json:"connections"`
	Token       *string  `json:"token"`
}

type instanceUpdate struct {
	Name               string  `json:"name"`
	URL                string  `json:"url"`
	Role               string  `json:"role"`
	InsecureSkipVerify bool    `json:"insecureSkipVerify"`
	APIKey             *string `json:"apiKey"`
	Variables          *string `json:"variables"`
}

type gitlabUpdate struct {
	URL   string  `json:"url"`
	Group string  `json:"group"`
	Token *string `json:"token"`
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var body settingsUpdate
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{
			Error: fmt.Sprintf("corps de requête invalide : %v", err),
		})
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	next := &config.Config{
		DefaultInstance: strings.TrimSpace(body.DefaultInstance),
		MirrorRoot:      strings.TrimSpace(body.MirrorRoot),
		Sandboxes:       s.cfg.Sandboxes,
		GitLab:          s.cfg.GitLab,
		Compare:         s.cfg.Compare,
		Snowflake:       s.cfg.Snowflake,
	}
	if body.IgnoreRunAs != nil {
		next.Compare.IgnoreRunAs = *body.IgnoreRunAs
	}
	next.Theme = s.cfg.Theme
	if body.Theme != nil {
		if !slices.Contains(config.Themes, *body.Theme) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: fmt.Sprintf("thème inconnu : %q", *body.Theme)})
			return
		}
		next.Theme = *body.Theme
	}
	next.SQLKeywords = s.cfg.SQLKeywords
	if body.SQLKeywords != nil {
		if !slices.Contains(config.SQLKeywordCases, *body.SQLKeywords) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: fmt.Sprintf("casse inconnue : %q", *body.SQLKeywords)})
			return
		}
		next.SQLKeywords = *body.SQLKeywords
	}
	next.SQLNames = s.cfg.SQLNames
	if body.SQLNames != nil {
		if !slices.Contains(config.SQLKeywordCases, *body.SQLNames) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: fmt.Sprintf("casse inconnue : %q", *body.SQLNames)})
			return
		}
		next.SQLNames = *body.SQLNames
	}
	next.SQLFormatOff, next.SQLLintOff = s.cfg.SQLFormatOff, s.cfg.SQLLintOff
	if body.SQLFormatOff != nil {
		off, err := knownIDs(*body.SQLFormatOff, dss.KnownFormatStep, "étape de formatage")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		next.SQLFormatOff = off
	}
	if body.SQLLintOff != nil {
		off, err := knownIDs(*body.SQLLintOff, dss.KnownLintRule, "règle du linter")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		next.SQLLintOff = off
	}
	if body.GitLab != nil {
		next.GitLab.URL = strings.TrimSpace(body.GitLab.URL)
		next.GitLab.Group = strings.TrimSpace(body.GitLab.Group)
	}

	// Index the current instances so a key already on disk can be carried over
	// or migrated rather than lost.
	previous := map[string]config.Instance{}
	for _, inst := range s.cfg.Instances {
		previous[inst.Name] = inst
	}

	// pending secrets are applied only once the config validates, so a rejected
	// form cannot leave the trousseau half-updated.
	type pendingSecret struct {
		name  string
		value string
	}
	var pending []pendingSecret

	live := map[string]bool{}
	for _, in := range body.Instances {
		inst := config.Instance{
			Name:               strings.TrimSpace(in.Name),
			URL:                strings.TrimRight(strings.TrimSpace(in.URL), "/"),
			Role:               config.Role(strings.TrimSpace(in.Role)),
			InsecureSkipVerify: in.InsecureSkipVerify,
		}
		old := previous[inst.Name]
		inst.Variables = old.Variables
		if in.Variables != nil {
			vars, err := config.ParseDeclared(*in.Variables)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: fmt.Sprintf("Variables d'instance de %s : %v", inst.Name, err)})
				return
			}
			inst.Variables = vars
		}

		switch {
		case in.APIKey != nil && s.store != nil:
			// A new value (or a deletion) goes to the trousseau, and the
			// plaintext copy in config.json is dropped either way.
			pending = append(pending, pendingSecret{inst.SecretName(), strings.TrimSpace(*in.APIKey)})
		case in.APIKey != nil:
			// No trousseau available: keeping the value in the config file at
			// least honours the user's action, and storageInfo already told them
			// it would not be encrypted.
			inst.APIKey = strings.TrimSpace(*in.APIKey)
		case old.APIKey != "" && s.store != nil:
			// Untouched plaintext key: this is the migration. Every save moves it
			// out of the shareable config file into the trousseau.
			pending = append(pending, pendingSecret{inst.SecretName(), old.APIKey})
		default:
			inst.APIKey = old.APIKey
		}

		live[inst.Name] = true
		next.Instances = append(next.Instances, inst)
	}

	if sf := body.Snowflake; sf != nil {
		next.Snowflake.Account = strings.TrimSpace(sf.Account)
		next.Snowflake.Warehouse = strings.TrimSpace(sf.Warehouse)
		next.Snowflake.Role = strings.TrimSpace(sf.Role)
		next.Snowflake.Database = strings.TrimSpace(sf.Database)
		next.Snowflake.Schema = strings.TrimSpace(sf.Schema)
		next.Snowflake.Connections = uniqueNonEmpty(sf.Connections)
		switch {
		case sf.Token != nil && s.store != nil:
			pending = append(pending, pendingSecret{config.SnowflakeSecretName, strings.TrimSpace(*sf.Token)})
			next.Snowflake.Token = ""
		case sf.Token != nil:
			next.Snowflake.Token = strings.TrimSpace(*sf.Token)
		}
	}
	if next.Snowflake.Token != "" && s.store != nil {
		pending = append(pending, pendingSecret{config.SnowflakeSecretName, next.Snowflake.Token})
		next.Snowflake.Token = ""
	}

	if body.GitLab != nil && body.GitLab.Token != nil && s.store != nil {
		pending = append(pending, pendingSecret{config.GitLabSecretName, strings.TrimSpace(*body.GitLab.Token)})
		next.GitLab.Token = ""
	} else if body.GitLab != nil && body.GitLab.Token != nil {
		next.GitLab.Token = strings.TrimSpace(*body.GitLab.Token)
	} else if next.GitLab.Token != "" && s.store != nil {
		pending = append(pending, pendingSecret{config.GitLabSecretName, next.GitLab.Token})
		next.GitLab.Token = ""
	}

	if err := next.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{
			Error: err.Error(),
			Hint:  "Chaque instance a besoin d'un nom, d'une URL en http(s) et d'un rôle design ou automation.",
		})
		return
	}
	if next.MirrorRoot == "" {
		next.MirrorRoot = config.DefaultMirrorRoot()
	}

	if err := config.Save(next); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: err.Error()})
		return
	}

	if s.store != nil {
		for _, p := range pending {
			s.store.Set(p.name, p.value)
		}
		// Drop keys belonging to instances that no longer exist, so a removed or
		// renamed instance does not leave its credential behind indefinitely.
		for _, name := range s.store.Names() {
			inst, ok := instanceFromSecretName(name)
			if ok && !live[inst] {
				s.store.Delete(name)
			}
		}
		if err := s.store.Save(); err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResponse{
				Error: fmt.Sprintf("configuration enregistrée mais le trousseau a échoué : %v", err),
			})
			return
		}
	}

	s.cfg = next
	// Every cache here is keyed by instance name but holds what came back from
	// a URL and a key, so a settings change invalidates them wholesale.
	// Rebuilding costs one round trip and is obviously correct, which a
	// targeted eviction would not be.
	s.clients = map[string]*dss.Client{}
	s.forgetEarly()
	// A new key may hold the right the old one lacked.
	s.sqlRefused.Clear()
	s.cacheMu.Lock()
	s.cache = map[string]*cachedFlow{}
	s.columns = map[string]*cachedColumns{}
	s.details = map[string]*detailsJob{}
	s.cacheMu.Unlock()
	// The code index included: it is the longest-lived of them, and a recipe
	// saved afterwards would patch the old instance's sources with the new
	// one's payload.
	s.search.forget()
	s.hist.forget()

	writeJSON(w, http.StatusOK, s.settingsSnapshotLocked())
}

// knownIDs refuses an id the lists in dss do not have, and drops repeats: a
// typo kept in the file would be a switch that looks set and does nothing.
func knownIDs(ids []string, known func(string) bool, what string) ([]string, error) {
	var out []string
	for _, id := range ids {
		if !known(id) {
			return nil, fmt.Errorf("%s inconnue : %q", what, id)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// settingsSnapshotLocked is settingsSnapshot for callers already holding mu.
func (s *Server) settingsSnapshotLocked() *SettingsResponse {
	cfg := s.cfg
	instances := make([]SettingsInstance, 0, len(cfg.Instances))
	for _, inst := range cfg.Instances {
		instances = append(instances, SettingsInstance{
			Name:               inst.Name,
			URL:                inst.URL,
			Role:               string(inst.Role),
			InsecureSkipVerify: inst.InsecureSkipVerify,
			Writable:           inst.Writable(),
			Key:                s.instanceKeyState(inst),
			Variables:          config.DeclaredText(inst.Variables),
		})
	}
	return &SettingsResponse{
		Instances:       instances,
		GitLab:          SettingsGitLab{URL: cfg.GitLab.URL, Group: cfg.GitLab.Group, Token: s.gitlabTokenState(cfg.GitLab)},
		DefaultInstance: cfg.DefaultInstance,
		MirrorRoot:      cfg.MirrorRoot,
		Storage:         s.storageInfo(),
		IgnoreRunAs:     cfg.Compare.IgnoreRunAs,
		Theme:           cfg.Theme,
		SQLKeywords:     cfg.SQLKeywords,
		SQLNames:        cfg.SQLNames,
		SQLFormat:       formatStepsFor(cfg),
		SQLLint:         lintRulesFor(cfg),
		Snowflake: SettingsSnowflake{
			Account: cfg.Snowflake.Account, Warehouse: cfg.Snowflake.Warehouse, Role: cfg.Snowflake.Role,
			Database: cfg.Snowflake.Database, Schema: cfg.Snowflake.Schema,
			Connections: append([]string{}, cfg.Snowflake.Connections...),
			Token:       s.snowflakeTokenState(cfg.Snowflake),
		},
	}
}

func formatStepsFor(cfg *config.Config) []SettingsFormatStep {
	off := idSet(cfg.SQLFormatOff)
	out := make([]SettingsFormatStep, 0, len(dss.FormatSteps))
	for _, st := range dss.FormatSteps {
		out = append(out, SettingsFormatStep{FormatStep: st, On: !off[st.ID]})
	}
	return out
}

func lintRulesFor(cfg *config.Config) []SettingsLintRule {
	off := idSet(cfg.SQLLintOff)
	out := make([]SettingsLintRule, 0, len(dss.LintRules))
	for _, r := range dss.LintRules {
		out = append(out, SettingsLintRule{SQLRule: r, On: !off[r.ID]})
	}
	return out
}

// instanceFromSecretName reverses config.Instance.SecretName.
func instanceFromSecretName(name string) (string, bool) {
	const prefix, suffix = "instance:", ":apiKey"
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return "", false
	}
	return name[len(prefix) : len(name)-len(suffix)], true
}

// TestResult is the outcome of a connection probe.
type TestResult struct {
	OK        bool   `json:"ok"`
	Message   string `json:"message"`
	Hint      string `json:"hint,omitempty"`
	LatencyMS int64  `json:"latencyMs"`

	// Projects is how many the key can see. Zero with OK true is a real and
	// confusing state — the key authenticates but has no project rights — so it
	// is reported rather than hidden behind a green tick.
	Projects int `json:"projects"`
}

// handleTestConnection probes an instance using the values currently in the
// form, without saving them. Testing the saved config instead would force the
// user to persist a URL they are not yet sure about.
func (s *Server) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in instanceUpdate
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: fmt.Sprintf("corps de requête invalide : %v", err)})
		return
	}

	inst := config.Instance{
		Name:               strings.TrimSpace(in.Name),
		URL:                strings.TrimRight(strings.TrimSpace(in.URL), "/"),
		Role:               config.Role(in.Role),
		InsecureSkipVerify: in.InsecureSkipVerify,
	}
	if inst.URL == "" {
		writeJSON(w, http.StatusOK, TestResult{Message: "Renseignez l'URL de l'instance avant de tester."})
		return
	}

	key := ""
	if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" {
		key = strings.TrimSpace(*in.APIKey)
	} else {
		s.mu.Lock()
		saved, err := s.cfg.Instance(inst.Name)
		s.mu.Unlock()
		if err == nil {
			key, _, _ = saved.ResolveAPIKey(s.secrets())
		}
	}
	if key == "" {
		writeJSON(w, http.StatusOK, TestResult{
			Message: "Aucune clé d'API à tester.",
			Hint:    "Saisissez une clé dans le champ, ou exportez " + inst.APIKeyEnvVar() + ".",
		})
		return
	}

	client, err := dss.NewWithKey(inst, key, dss.WithTimeout(15*time.Second))
	if err != nil {
		writeJSON(w, http.StatusOK, TestResult{Message: err.Error()})
		return
	}
	// One attempt only: a settings test should report a flaky instance rather
	// than quietly retry until it looks healthy.
	client.MaxRetries = 0

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	start := time.Now()
	projects, err := client.ListProjects(ctx)
	latency := time.Since(start).Milliseconds()

	if err != nil {
		res := TestResult{Message: err.Error(), LatencyMS: latency}
		switch {
		case dss.IsForbidden(err):
			res.Hint = "L'instance a répondu, mais la clé est refusée ou sans droits. Vérifiez qu'elle est active et personnelle."
		case dss.IsNotFound(err):
			res.Hint = "URL joignable mais /public/api absent : l'URL pointe peut-être sur un reverse proxy ou un autre service."
		default:
			res.Hint = "Vérifiez l'URL, le VPN, et le certificat TLS de l'instance."
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	res := TestResult{OK: true, LatencyMS: latency, Projects: len(projects)}
	switch {
	case len(projects) == 0:
		res.Message = "Authentification réussie, mais aucun projet visible."
		res.Hint = "La clé fonctionne ; il lui manque des droits de lecture sur les projets."
	default:
		res.Message = fmt.Sprintf("Connecté — %d projet(s) visible(s).", len(projects))
	}
	writeJSON(w, http.StatusOK, res)
}
