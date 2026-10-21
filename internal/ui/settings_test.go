package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"dku/internal/config"
	"dku/internal/dss"
	"dku/internal/secret"
)

// newSettingsServer builds a server backed by a throwaway config directory, so a
// save writes a real file that the assertions can read back.
func newSettingsServer(t *testing.T, dssURL string) (*Server, *secret.Store, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DKU_CONFIG_DIR", dir)
	// The env fallback would otherwise mask whether a key actually reached the
	// trousseau; these tests are specifically about the store.
	t.Setenv("DKU_DEV_API_KEY", "")
	t.Setenv("DKU_GITLAB_TOKEN", "")

	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances: []config.Instance{
			{Name: "dev", URL: dssURL, Role: config.RoleDesign},
			{Name: "prod", URL: "https://dss-prod.invalid", Role: config.RoleAutomation},
		},
		GitLab: config.GitLab{URL: "https://gitlab.invalid", Group: "dataiku"},
	}
	store, err := secret.Open(dir)
	if err != nil {
		t.Fatalf("secret.Open: %v", err)
	}
	s, err := New(cfg, store)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s, store, dir
}

func postJSON(t *testing.T, s *Server, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
	req.Header.Set("X-DKU-Token", s.Token())
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func decodeSettings(t *testing.T, rec *httptest.ResponseRecorder) SettingsResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out SettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding settings: %v — body %s", err, rec.Body.String())
	}
	return out
}

func ptr(s string) *string { return &s }

// The single most important property of this endpoint: a key that went in never
// comes back out. The frontend has no legitimate use for the value.
func TestSettingsNeverReturnsSecretValues(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)

	const key = "dkuapi-DO-NOT-LEAK-ME-9182"
	postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: []instanceUpdate{
			{Name: "dev", URL: "https://dss-dev.invalid", Role: "design", APIKey: ptr(key)},
		},
		GitLab:          &gitlabUpdate{URL: "https://gitlab.invalid", Group: "g", Token: ptr("glpat-secret-token")},
		DefaultInstance: "dev",
	})

	rec := request(t, s, "/api/settings")
	body := rec.Body.String()
	if strings.Contains(body, key) {
		t.Error("the API key was echoed back to the frontend")
	}
	if strings.Contains(body, "glpat-secret-token") {
		t.Error("the GitLab token was echoed back to the frontend")
	}

	got := decodeSettings(t, rec)
	if !got.Instances[0].Key.Configured {
		t.Error("the key should be reported as configured")
	}
	if !got.GitLab.Token.Configured {
		t.Error("the GitLab token should be reported as configured")
	}
}

func TestSavedKeyGoesToTheTrousseauNotTheConfigFile(t *testing.T) {
	s, store, dir := newSettingsServer(t, fakeDSS(t, 4, nil).URL)

	const key = "dkuapi-STORED-IN-TROUSSEAU-77"
	rec := postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: []instanceUpdate{
			{Name: "dev", URL: "https://dss-dev.invalid", Role: "design", APIKey: ptr(key)},
		},
		DefaultInstance: "dev",
	})
	decodeSettings(t, rec)

	if got, ok := store.Get("instance:dev:apiKey"); !ok || got != key {
		t.Errorf("trousseau holds %q (present %v), want the saved key", got, ok)
	}

	raw, err := os.ReadFile(config.Path())
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}
	if strings.Contains(string(raw), key) {
		t.Error("the key was written into config.json, which is meant to stay shareable")
	}
	if _, err := os.Stat(secret.Path(dir)); err != nil {
		t.Errorf("secrets file missing: %v", err)
	}
}

// An untouched key sitting in plaintext in config.json is migrated on the next
// save. This is the whole reason the settings panel flags it in amber.
func TestPlaintextKeyIsMigratedOutOfTheConfigFile(t *testing.T) {
	s, store, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)

	s.mu.Lock()
	s.cfg.Instances[0].APIKey = "dkuapi-LEGACY-PLAINTEXT-42"
	s.mu.Unlock()

	before := decodeSettings(t, request(t, s, "/api/settings"))
	if !before.Instances[0].Key.InFile {
		t.Fatal("a plaintext key should be reported as inFile so the UI can warn about it")
	}

	// APIKey is nil: the user changed something else and never touched the field.
	rec := postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: []instanceUpdate{
			{Name: "dev", URL: "https://dss-dev.invalid", Role: "design", APIKey: nil},
		},
		DefaultInstance: "dev",
	})
	after := decodeSettings(t, rec)

	if got, ok := store.Get("instance:dev:apiKey"); !ok || got != "dkuapi-LEGACY-PLAINTEXT-42" {
		t.Errorf("the key should have moved into the trousseau, got %q (present %v)", got, ok)
	}
	if after.Instances[0].Key.InFile {
		t.Error("after migration the key should no longer be reported as being in the file")
	}
	if !after.Instances[0].Key.Configured {
		t.Error("migration must not lose the key")
	}
}

// A nil apiKey means "leave it alone". Anything else would force the frontend to
// echo the secret back on every unrelated edit.
func TestUntouchedKeyFieldIsPreserved(t *testing.T) {
	s, store, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	store.Set("instance:dev:apiKey", "dkuapi-KEEP-ME")

	rec := postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: []instanceUpdate{
			{Name: "dev", URL: "https://dss-dev-renamed.invalid", Role: "design", APIKey: nil},
		},
		DefaultInstance: "dev",
	})
	got := decodeSettings(t, rec)

	if v, ok := store.Get("instance:dev:apiKey"); !ok || v != "dkuapi-KEEP-ME" {
		t.Errorf("key = %q (present %v), want it untouched", v, ok)
	}
	if got.Instances[0].URL != "https://dss-dev-renamed.invalid" {
		t.Errorf("URL = %q, want the edited value", got.Instances[0].URL)
	}
}

// An emptied field is a deletion, not a no-op: otherwise there is no way to
// remove a key through the UI at all.
func TestEmptyKeyFieldDeletesTheSecret(t *testing.T) {
	s, store, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	store.Set("instance:dev:apiKey", "dkuapi-GOING-AWAY")

	rec := postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: []instanceUpdate{
			{Name: "dev", URL: "https://dss-dev.invalid", Role: "design", APIKey: ptr("")},
		},
		DefaultInstance: "dev",
	})
	got := decodeSettings(t, rec)

	if _, ok := store.Get("instance:dev:apiKey"); ok {
		t.Error("an emptied field should delete the stored key")
	}
	if got.Instances[0].Key.Configured {
		t.Error("the key should be reported as absent")
	}
}

func TestRemovedInstanceLosesItsStoredKey(t *testing.T) {
	s, store, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	store.Set("instance:dev:apiKey", "dkuapi-dev")
	store.Set("instance:prod:apiKey", "dkuapi-prod")

	rec := postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: []instanceUpdate{
			{Name: "dev", URL: "https://dss-dev.invalid", Role: "design"},
		},
		DefaultInstance: "dev",
	})
	decodeSettings(t, rec)

	if _, ok := store.Get("instance:prod:apiKey"); ok {
		t.Error("a removed instance should not leave its credential behind")
	}
	if _, ok := store.Get("instance:dev:apiKey"); !ok {
		t.Error("the surviving instance must keep its key")
	}
}

// The environment is the most explicit source, so it wins — and the UI has to say
// so, because a field that silently has no effect is a trap.
func TestEnvironmentOverrideIsReportedAsSuch(t *testing.T) {
	s, store, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	store.Set("instance:dev:apiKey", "dkuapi-from-store")
	t.Setenv("DKU_DEV_API_KEY", "dkuapi-from-env")

	got := decodeSettings(t, request(t, s, "/api/settings"))
	key := got.Instances[0].Key
	if !key.FromEnv {
		t.Error("fromEnv should be true when the environment supplies the key")
	}
	if key.EnvVar != "DKU_DEV_API_KEY" {
		t.Errorf("envVar = %q", key.EnvVar)
	}
	if !strings.Contains(key.Source, "DKU_DEV_API_KEY") {
		t.Errorf("source = %q, want it to name the variable", key.Source)
	}
}

// A rejected form must not leave the trousseau half-written: the config and the
// secrets have to move together or not at all.
func TestInvalidSettingsAreRejectedWithoutTouchingTheStore(t *testing.T) {
	s, store, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	store.Set("instance:dev:apiKey", "dkuapi-original")

	rec := postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: []instanceUpdate{
			{Name: "dev", URL: "not-a-url", Role: "design", APIKey: ptr("dkuapi-should-not-land")},
		},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 — body %s", rec.Code, rec.Body.String())
	}
	if v, _ := store.Get("instance:dev:apiKey"); v != "dkuapi-original" {
		t.Errorf("key = %q, want the original: a rejected save must change nothing", v)
	}
	if _, err := os.Stat(config.Path()); err == nil {
		t.Error("a rejected save should not have written a config file")
	}
}

func TestSettingsSaveInvalidatesTheFlowCache(t *testing.T) {
	var hits int32
	s, _, _ := newSettingsServer(t, fakeDSS(t, 8, &hits).URL)
	dssURL := s.cfg.Instances[0].URL
	s.store.Set("instance:dev:apiKey", "test-key")

	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("first flow: %d — %s", rec.Code, rec.Body.String())
	}
	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("cached flow: %d", rec.Code)
	}
	if hits != 1 {
		t.Fatalf("DSS hits = %d, want 1 (the second read should come from cache)", hits)
	}

	decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances:       []instanceUpdate{{Name: "dev", URL: dssURL, Role: "design"}},
		DefaultInstance: "dev",
	}))

	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("flow after save: %d — %s", rec.Code, rec.Body.String())
	}
	if hits != 2 {
		t.Errorf("DSS hits = %d, want 2: a settings change must invalidate the cache", hits)
	}
}

func TestStorageInfoIsTruthfulAboutEncryption(t *testing.T) {
	s, _, dir := newSettingsServer(t, fakeDSS(t, 4, nil).URL)

	got := decodeSettings(t, request(t, s, "/api/settings"))
	if got.Storage.Encrypted != secret.Encrypted() {
		t.Errorf("encrypted = %v, want %v", got.Storage.Encrypted, secret.Encrypted())
	}
	if got.Storage.Scheme != secret.Scheme() {
		t.Errorf("scheme = %q, want %q", got.Storage.Scheme, secret.Scheme())
	}
	if !strings.HasPrefix(got.Storage.SecretsPath, dir) {
		t.Errorf("secretsPath = %q, want it under %q", got.Storage.SecretsPath, dir)
	}
	if got.Storage.Detail == "" {
		t.Error("the storage detail must say something: silence implies a guarantee")
	}
}

func TestConnectionTestUsesTheSubmittedValues(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	dssURL := s.cfg.Instances[0].URL

	// A URL that is not saved anywhere, and a key typed into the form.
	rec := postJSON(t, s, "/api/settings/test", instanceUpdate{
		Name: "scratch", URL: dssURL, Role: "design", APIKey: ptr("typed-key"),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d — %s", rec.Code, rec.Body.String())
	}
	var res TestResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !res.OK {
		t.Fatalf("test failed: %s / %s", res.Message, res.Hint)
	}
	if res.Projects != 2 {
		t.Errorf("projects = %d, want 2", res.Projects)
	}
}

func TestConnectionTestWithoutKeyExplainsWhatToDo(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)

	rec := postJSON(t, s, "/api/settings/test", instanceUpdate{
		Name: "nokey", URL: "https://dss.invalid", Role: "design",
	})
	var res TestResult
	json.Unmarshal(rec.Body.Bytes(), &res)
	if res.OK {
		t.Error("a test without a key cannot succeed")
	}
	if !strings.Contains(res.Hint, "DKU_NOKEY_API_KEY") {
		t.Errorf("hint = %q, want it to name the environment variable", res.Hint)
	}
}

func TestSettingsEndpointsRequireTheToken(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	for _, path := range []string{"/api/settings", "/api/settings/test"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s without a token: status = %d, want 403", path, rec.Code)
		}
	}
}

// Without a store there is nowhere to put a key, and the panel has to say so
// rather than accepting input that quietly evaporates.
func TestStorageInfoWarnsWhenThereIsNoStore(t *testing.T) {
	t.Setenv("DKU_CONFIG_DIR", t.TempDir())
	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances:       []config.Instance{{Name: "dev", URL: "https://dss.invalid", Role: config.RoleDesign}},
	}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	got := decodeSettings(t, request(t, s, "/api/settings"))
	if !strings.Contains(got.Storage.Detail, "indisponible") {
		t.Errorf("detail = %q, want it to flag the missing trousseau", got.Storage.Detail)
	}
}

// Leaving run-as out of comparisons is a preference that survives a save that
// does not mention it: a body without the field is not a request to switch it
// off.
func TestIgnoreRunAsIsSavedAndKeptWhenAbsent(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	instances := []instanceUpdate{{Name: "dev", URL: "https://dss-dev.invalid", Role: "design"}}
	on := true

	got := decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: instances, DefaultInstance: "dev", IgnoreRunAs: &on,
	}))
	if !got.IgnoreRunAs || !s.diffOptions().IgnoreRunAs {
		t.Fatalf("ignoreRunAs = %v, options = %+v, want it on", got.IgnoreRunAs, s.diffOptions())
	}

	got = decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: instances, DefaultInstance: "dev",
	}))
	if !got.IgnoreRunAs {
		t.Error("a save without the field switched the preference off")
	}
}

// The theme a window opens in is saved, kept by a save that does not mention
// it, refused when it is not one of the four, and stamped on the page so the
// inline script can apply it before the first paint.
func TestTheStartThemeIsSavedAndStampedOnThePage(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	instances := []instanceUpdate{{Name: "dev", URL: "https://dss-dev.invalid", Role: "design"}}
	dark := "dark"

	got := decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: instances, DefaultInstance: "dev", Theme: &dark,
	}))
	if got.Theme != "dark" {
		t.Fatalf("theme = %q, want dark", got.Theme)
	}
	got = decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: instances, DefaultInstance: "dev",
	}))
	if got.Theme != "dark" {
		t.Errorf("a save without the field changed the theme to %q", got.Theme)
	}
	if page := request(t, s, "/").Body.String(); !strings.Contains(page, `data-start-theme="dark"`) {
		t.Errorf("the page does not carry the start theme")
	}

	purple := "purple"
	rec := postJSON(t, s, "/api/settings", settingsUpdate{Instances: instances, DefaultInstance: "dev", Theme: &purple})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown theme was accepted: %d", rec.Code)
	}
}

// The case « Formater » writes SQL's words in is a setting, and the formatter
// follows it.
func TestTheSQLKeywordCaseDrivesTheFormatter(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	instances := []instanceUpdate{{Name: "dev", URL: "https://dss-dev.invalid", Role: "design"}}
	upper := "upper"
	if got := decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: instances, DefaultInstance: "dev", SQLKeywords: &upper,
	})); got.SQLKeywords != "upper" {
		t.Fatalf("sqlKeywords = %q", got.SQLKeywords)
	}
	rec := postJSON(t, s, "/api/recipe/format", formatRequest{Type: "sql_query", Code: "select a from t  \n"})
	var res FormatResponse
	if err := json.NewDecoder(rec.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res.Code != "SELECT a FROM t\n" || res.Changes == 0 {
		t.Errorf("formaté = %q (%d)", res.Code, res.Changes)
	}
	if rec := postJSON(t, s, "/api/recipe/format", formatRequest{Type: "python", Code: "x"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("du Python formaté comme du SQL : %d", rec.Code)
	}
}

func TestDeclaredInstanceVariablesAreSavedKeptAndRefusedWhenMalformed(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	decl := "snowflake_env = DEV\n"
	save := func(vars *string) *httptest.ResponseRecorder {
		return postJSON(t, s, "/api/settings", settingsUpdate{
			Instances:       []instanceUpdate{{Name: "dev", URL: "https://dss-dev.invalid", Role: "design", Variables: vars}},
			DefaultInstance: "dev",
		})
	}
	if got := decodeSettings(t, save(&decl)); got.Instances[0].Variables != decl {
		t.Fatalf("variables = %q", got.Instances[0].Variables)
	}
	if got := decodeSettings(t, save(nil)); got.Instances[0].Variables != decl {
		t.Errorf("an untouched field must keep the declaration, got %q", got.Instances[0].Variables)
	}
	bad := "snowflake_env"
	if rec := save(&bad); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// The marks follow the text in the field: a console says where the text runs,
// a recipe says what it is, and only SQL is read.
func TestLintReadsTheTextItIsSent(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	read := func(req lintRequest) LintResponse {
		t.Helper()
		var res LintResponse
		if err := json.NewDecoder(postJSON(t, s, "/api/sql/lint", req).Body).Decode(&res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	sql := "SELECT * FROM t JOIN u"
	if res := read(lintRequest{Type: "sql_query", Code: sql}); len(res.Notes) != 2 {
		t.Errorf("recipe : %+v", res.Notes)
	}
	if res := read(lintRequest{Context: "console", Code: sql}); len(res.Notes) != 1 || res.Notes[0].Rule != "join-without-on" {
		t.Errorf("console : %+v", res.Notes)
	}
	if res := read(lintRequest{Type: "python", Code: sql}); res.Notes == nil || len(res.Notes) != 0 {
		t.Errorf("python : %+v", res.Notes)
	}
	// The columns are judged against the inputs the editor was opened with.
	inputs := []dss.InputSchema{{Dataset: "t", Columns: []dss.Column{{Name: "A"}}}}
	if res := read(lintRequest{Type: "sql_query", Code: "SELECT b FROM t\n", Inputs: inputs}); len(res.Notes) != 1 || res.Notes[0].Rule != "unknown-column" {
		t.Errorf("colonne : %+v", res.Notes)
	}
}

// What is switched off is kept, handed back as the list of switches, refused
// when it names nothing, left alone by a save that does not mention it, and in
// force for the next reading and the next formatting.
func TestSwitchedOffSQLRulesAndStepsAreKeptAndFollowed(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	instances := []instanceUpdate{{Name: "dev", URL: "https://dss-dev.invalid", Role: "design"}}
	lintOf := func(code string) (rules []string) {
		rec := postJSON(t, s, "/api/sql/lint", lintRequest{Type: "sql_query", Context: "recipe", Code: code})
		var res LintResponse
		if err := json.NewDecoder(rec.Body).Decode(&res); err != nil {
			t.Fatal(err)
		}
		for _, n := range res.Notes {
			rules = append(rules, n.Rule)
		}
		return rules
	}
	code := "SELECT *\nFROM t\n\tWHERE a = NULL\n"
	if got := strings.Join(lintOf(code), " "); got != "select-star whitespace null-comparison" {
		t.Fatalf("par défaut : %q", got)
	}

	lintOff, fmtOff := []string{"select-star", "select-star"}, []string{"tabs"}
	got := decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: instances, DefaultInstance: "dev", SQLLintOff: &lintOff, SQLFormatOff: &fmtOff,
	}))
	on := func() (off []string) {
		for _, r := range got.SQLLint {
			if !r.On {
				off = append(off, r.ID)
			}
		}
		for _, st := range got.SQLFormat {
			if !st.On {
				off = append(off, st.ID)
			}
		}
		return off
	}
	if strings.Join(on(), " ") != "select-star tabs" || len(got.SQLLint) != len(dss.LintRules) {
		t.Fatalf("interrupteurs : %v (%d règles)", on(), len(got.SQLLint))
	}
	// The tab is kept by the formatter, so it is no longer a remark either.
	if got := strings.Join(lintOf(code), " "); got != "null-comparison" {
		t.Errorf("après réglage : %q", got)
	}
	rec := postJSON(t, s, "/api/recipe/format", formatRequest{Type: "sql_query", Code: "select a\n\tfrom t  \n"})
	var res FormatResponse
	if err := json.NewDecoder(rec.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res.Code != "select a\n\tfrom t\n" {
		t.Errorf("formaté : %q", res.Code)
	}

	got = decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{Instances: instances, DefaultInstance: "dev"}))
	if strings.Join(on(), " ") != "select-star tabs" {
		t.Errorf("une sauvegarde muette a changé les interrupteurs : %v", on())
	}
	none := []string{}
	got = decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: instances, DefaultInstance: "dev", SQLLintOff: &none, SQLFormatOff: &none,
	}))
	if len(on()) != 0 {
		t.Errorf("tout rallumé : %v encore coupés", on())
	}

	typo := []string{"select-start"}
	if rec := postJSON(t, s, "/api/settings", settingsUpdate{Instances: instances, DefaultInstance: "dev", SQLLintOff: &typo}); rec.Code != http.StatusBadRequest {
		t.Errorf("une règle inconnue a été acceptée : %d", rec.Code)
	}
	if rec := postJSON(t, s, "/api/settings", settingsUpdate{Instances: instances, DefaultInstance: "dev", SQLFormatOff: &typo}); rec.Code != http.StatusBadRequest {
		t.Errorf("une étape inconnue a été acceptée : %d", rec.Code)
	}
}

// The case the completion writes names in is a setting, and the scope follows it.
func TestTheSQLNamesCaseDrivesTheCompletion(t *testing.T) {
	s, _, _ := newSettingsServer(t, fakeDSS(t, 4, nil).URL)
	instances := []instanceUpdate{{Name: "dev", URL: "https://dss-dev.invalid", Role: "design"}}
	upper := "upper"
	if got := decodeSettings(t, postJSON(t, s, "/api/settings", settingsUpdate{
		Instances: instances, DefaultInstance: "dev", SQLNames: &upper,
	})); got.SQLNames != "upper" {
		t.Fatalf("sqlNames = %q", got.SQLNames)
	}
	rec := postJSON(t, s, "/api/recipe/scope", map[string]any{
		"type": "sql_query", "text": "SELECT  FROM clients", "caret": len("SELECT "), "ask": "columns",
		"inputs": []dss.InputSchema{{Dataset: "clients", Columns: []dss.Column{{Name: "client_id"}}}},
	})
	var got dss.Scope
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Relations) != 1 || got.Relations[0].Columns[0].Name != "CLIENT_ID" {
		t.Errorf("got %+v", got)
	}
	bad := "title"
	if rec := postJSON(t, s, "/api/settings", settingsUpdate{Instances: instances, DefaultInstance: "dev", SQLNames: &bad}); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown case was accepted: %d", rec.Code)
	}
}
