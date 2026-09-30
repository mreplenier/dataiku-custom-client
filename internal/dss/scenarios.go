package dss

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"dku/internal/model"
)

// Scenarios: what a project runs on its own, and what that touches.
//
// A scenario is the only thing in DSS that writes to the flow without anybody
// asking. Which makes two questions worth answering that a flow alone cannot:
// what does this scenario build, and — the one nobody can ask today — what does
// *no* scenario build.
//
// Answering either means reading steps, and a step is only sometimes readable.
// `build_flowitem` names the objects it writes; `exec_sql` and `custom_python`
// write whatever their code writes and name nothing. So the reading here is
// deliberately three-valued: a step builds known objects, or is understood and
// builds nothing, or is not understood at all — and only the last one makes a
// scenario's coverage partial. Folding the third into the second would let this
// client say "no scenario builds this table" about a table a Python step writes
// every night, which is the worst kind of wrong answer: a confident one.
//
// The settings travel as map[string]any for the usual reason — a write is what
// a read returned with only the changed fields replaced, and a struct of the
// fields this version happens to know would delete the rest.

// Scenario is one entry of the project's scenario listing.
type Scenario struct {
	ID   string `json:"id"`
	Name string `json:"name"`

	// Type is "step_based" or "custom_python" on the instances seen so far, and
	// decides what the payload is: a list of steps, or a script.
	Type string `json:"type"`

	Active bool `json:"active"`
}

// ListScenarios returns the project's scenarios.
func (c *Client) ListScenarios(ctx context.Context, projectKey string) ([]Scenario, error) {
	var raw []map[string]any
	path := "/projects/" + escape(projectKey) + "/scenarios/"
	if err := c.get(ctx, path, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Scenario, 0, len(raw))
	for _, s := range raw {
		out = append(out, Scenario{
			ID:     firstString(s, "id", "scenarioId"),
			Name:   firstString(s, "name", "id"),
			Type:   firstString(s, "type", "scenarioType"),
			Active: boolAt(s, "active", "enabled"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ScenarioDefinition is one scenario as DSS holds it: its settings, verbatim,
// and — for a scenario whose body is a script rather than steps — that script.
//
// Both halves are kept as they arrived. The settings are the round-trip unit;
// the script is wherever the instance keeps it, which is not the same place on
// every version, and PayloadFrom says which one this read found.
type ScenarioDefinition struct {
	Settings map[string]any `json:"settings"`
	Payload  string         `json:"payload,omitempty"`

	// PayloadRead says whether the script was found. A script that could not
	// be read and a scenario that has no script are the same empty string
	// otherwise, and only one of them is safe to save back.
	PayloadRead bool `json:"payloadRead"`

	// PayloadFrom is where the script was read, and so where a save writes it:
	// ScriptInSettings, ScriptEndpointText or ScriptEndpointObject.
	PayloadFrom string `json:"payloadFrom,omitempty"`

	// PayloadNote is why the script could not be read, when it could not: the
	// place the reading stopped, said where the script would have been shown.
	PayloadNote string `json:"payloadNote,omitempty"`
}

// Where a script-bodied scenario's script lives. Three answers because three
// shapes are plausible and none has been read off a real instance yet: the
// settings may carry it under params.customScript.script, and the payload
// endpoint may answer with the text itself or with {"script": text}. Each read
// records which one it found, and a save writes back into that one and in
// that shape — never into a place the read did not find it.
const (
	ScriptInSettings     = "settings"
	ScriptEndpointText   = "payload"
	ScriptEndpointObject = "payload.script"
)

// ScenarioDef reads one scenario whole.
//
// The script is looked for only on the types that have one, and a failure there
// costs the script rather than the scenario: the settings alone already answer
// what it builds and when.
func (c *Client) ScenarioDef(ctx context.Context, projectKey, id string) (*ScenarioDefinition, error) {
	base := "/projects/" + escape(projectKey) + "/scenarios/" + escape(id)
	def := &ScenarioDefinition{}
	if err := c.get(ctx, base+"/", nil, &def.Settings); err != nil {
		return nil, err
	}
	if !scenarioHasScript(def.Settings) {
		return def, nil
	}
	if text, ok := settingsScript(def.Settings); ok {
		def.Payload, def.PayloadRead, def.PayloadFrom = text, true, ScriptInSettings
		return def, nil
	}
	var raw json.RawMessage
	if err := c.get(ctx, base+"/payload", scriptQuery, &raw); err != nil {
		def.PayloadNote = "script illisible : " + err.Error()
		return def, nil
	}
	def.Payload, def.PayloadFrom, def.PayloadNote = readPayload(raw)
	def.PayloadRead = def.PayloadFrom != ""
	return def, nil
}

// scriptQuery is what DSS's own Python client sends with every payload call:
// the payload endpoint serves more than one kind of script, and the extension
// is how it is told which.
var scriptQuery = url.Values{"extension": {"py"}}

// settingsScript is the script when the settings carry it themselves.
func settingsScript(settings map[string]any) (string, bool) {
	params, _ := settings["params"].(map[string]any)
	custom, _ := params["customScript"].(map[string]any)
	text, ok := custom["script"].(string)
	return text, ok
}

// SetSettingsScript replaces the script the settings carry, and only where
// settingsScript found it.
func SetSettingsScript(settings map[string]any, text string) bool {
	if _, ok := settingsScript(settings); !ok {
		return false
	}
	settings["params"].(map[string]any)["customScript"].(map[string]any)["script"] = text
	return true
}

// readPayload reads what the payload endpoint answered: the text itself, or an
// object holding it under "script". Anything else is said, not guessed at.
func readPayload(raw json.RawMessage) (text, from, note string) {
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, ScriptEndpointText, ""
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil {
		if t, ok := obj["script"].(string); ok {
			return t, ScriptEndpointObject, ""
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return "", "", "script introuvable : l'instance a répondu un objet sans champ script (" + strings.Join(keys, ", ") + ")"
	}
	return "", "", "script illisible : réponse de l'instance dans une forme inconnue"
}

// scenarioHasScript reports whether this scenario's body is a script. Matched
// on a substring rather than against a fixed list, for the same reason
// IsCodeRecipe is: the type is a string DSS has extended before.
func scenarioHasScript(settings map[string]any) bool {
	t := strings.ToLower(firstString(settings, "type", "scenarioType"))
	return strings.Contains(t, "python") || strings.Contains(t, "custom")
}

// SaveScenario writes a scenario's settings back.
//
// What is written must be what ScenarioDef returned with only the intended
// change applied; see the note on the package. Callers get that by passing back
// the map they were given.
func (c *Client) SaveScenario(ctx context.Context, projectKey, id string, settings map[string]any) error {
	path := "/projects/" + escape(projectKey) + "/scenarios/" + escape(id) + "/"
	return c.put(ctx, path, nil, settings, nil)
}

// SaveScenarioPayload writes a script-bodied scenario's script to the payload
// endpoint, in the shape from says the read found there. A script read from
// the settings is saved with them, by SetSettingsScript and SaveScenario.
func (c *Client) SaveScenarioPayload(ctx context.Context, projectKey, id, payload, from string) error {
	path := "/projects/" + escape(projectKey) + "/scenarios/" + escape(id) + "/payload"
	switch from {
	case ScriptEndpointText:
		return c.put(ctx, path, scriptQuery, payload, nil)
	case ScriptEndpointObject:
		return c.put(ctx, path, scriptQuery, map[string]any{"script": payload}, nil)
	}
	return fmt.Errorf("le script n'a pas été lu sur l'endpoint payload : il ne peut pas y être écrit")
}

// ---- reading what a scenario does ----

// StepEffect is how well a step's effect on the flow is understood.
type StepEffect string

const (
	// StepBuilds names objects it writes.
	StepBuilds StepEffect = "builds"
	// StepNoBuild is understood and writes nothing to the flow.
	StepNoBuild StepEffect = "no_build"
	// StepUnread is not understood: it may write anything, and says so.
	StepUnread StepEffect = "unread"
)

// StepView is one step, as much of it as could be read.
type StepView struct {
	Index   int        `json:"index"`
	Name    string     `json:"name"`
	Type    string     `json:"type"`
	Enabled bool       `json:"enabled"`
	Effect  StepEffect `json:"effect"`

	// Summary is the step in one line of French, for anything that shows a
	// step without room to lay it out.
	Summary string `json:"summary"`

	// Action is the verb alone — "Construit", "Lance", "Vide". Split out of
	// Summary because the inspector lays a step out rather than printing it:
	// the verb is the heading, the refs are chips under it, and gluing them
	// into one sentence here would force the page to take it apart again.
	Action string `json:"action"`

	// Mode is the build mode in French, when the step is a build and the mode
	// is one this client can name. Empty otherwise — an unnamed mode shows no
	// chip rather than a raw DSS constant.
	Mode string `json:"mode,omitempty"`

	// Builds are the flow refs this step writes, when it says so.
	Builds []string `json:"builds,omitempty"`

	// Clears are the flow refs this step empties. Kept apart from Builds for
	// the reason readStep gives: emptying is a write, and not a build.
	Clears []string `json:"clears,omitempty"`

	// Scenarios are the scenarios this step runs, which is how scenario chains
	// are read.
	Scenarios []string `json:"scenarios,omitempty"`

	// Toggleable is whether this step carries an on/off field of its own.
	//
	// It usually does not: four real projects held not one step with `enabled`
	// or `disabled` on it. Writing one in would be writing a field the instance
	// does not read — a switch that appears to work and does nothing, which is
	// worse than no switch. So the control is offered only where the instance
	// has shown the field exists, the same rule a trigger's hour follows.
	Toggleable bool `json:"toggleable"`

	// Reason is why the effect could not be read. Set exactly when Effect is
	// StepUnread, and shown rather than folded away.
	Reason string `json:"reason,omitempty"`

	// Code is the body of a step that is code, set on every such step: with the
	// text when it was found, with a Note when it was not.
	Code *StepCode `json:"code,omitempty"`
}

// StepCode is the query or the script a code step runs.
//
// It is what makes a code step editable, and it is read, never assumed: the
// field is the one a real step was found carrying, as a string. A step whose
// code is not where this client looks comes back with Field empty and a Note,
// and nothing will be written into it — putting a query under a key the
// instance does not read would be a save that appears to work and changes
// nothing.
type StepCode struct {
	// Language is "sql" or "python", which is also what the page colours by.
	Language string `json:"language"`

	// Field is the key under the step's params that holds the text.
	Field string `json:"field,omitempty"`
	Text  string `json:"text"`

	// Connection is where a SQL step runs, when it says so: a query means
	// nothing without the database it is run against.
	Connection string `json:"connection,omitempty"`

	Note string `json:"note,omitempty"`
}

// codeFields are the keys a code step's text is looked for under, per type,
// in order. `sql` and `script` are what the demo serves and what DSS's own
// scenario editor saves; the probe in zzprobe_test.go prints what a real
// instance carries, and this list grows only from that.
var codeFields = map[string]struct {
	language string
	keys     []string
}{
	"exec_sql":      {"sql", []string{"sql"}},
	"custom_python": {"python", []string{"script", "code"}},
	"exec_python":   {"python", []string{"script", "code"}},
}

// ReadStepCode reads a step's code, when the step is one whose body is code.
// Nil for every other step. Exported because the write path asks it where the
// text lives: a save goes to the field a read found, and nowhere else.
func ReadStepCode(raw map[string]any) *StepCode {
	spec, ok := codeFields[firstString(raw, "type", "stepType")]
	if !ok {
		return nil
	}
	code := &StepCode{Language: spec.language}
	params, _ := raw["params"].(map[string]any)
	for _, key := range spec.keys {
		if text, ok := params[key].(string); ok {
			code.Field, code.Text = key, text
			break
		}
	}
	if code.Field == "" {
		code.Note = "le code de cette étape n'a pas été trouvé dans ses paramètres : il ne peut pas être lu ni modifié d'ici"
		return code
	}
	if spec.language == "sql" {
		code.Connection = firstString(params, "connection")
	}
	return code
}

// TriggerView is one trigger, phrased when it can be and named when it cannot.
type TriggerView struct {
	Type    string `json:"type"`
	Active  bool   `json:"active"`
	Summary string `json:"summary"`

	// Datasets are what a change-triggered scenario watches.
	Datasets []string `json:"datasets,omitempty"`

	// Reason is why the schedule could not be put into words. A trigger whose
	// period is not understood is named and left without one rather than given
	// an hour it does not have.
	Reason string `json:"reason,omitempty"`
}

// ScenarioView is everything that can be said about a scenario without
// guessing. It is derived from the settings and never written back.
type ScenarioView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Active bool   `json:"active"`

	// All three are lists, empty rather than absent: a caller that has to guard
	// against null before iterating or counting will forget, and a scenario
	// with no steps at all is a real shape — that is what a script-bodied one
	// looks like.
	Triggers []TriggerView `json:"triggers"`
	Steps    []StepView    `json:"steps"`

	// Builds is every flow ref the readable steps write, deduplicated. It is
	// what the coverage of a flow is painted from — by the callers that also
	// check Active, because a scenario that is switched off builds nothing at
	// all, whatever its steps say.
	Builds []string `json:"builds"`

	// Partial is true when a step's effect could not be read, which means this
	// scenario may write objects that are not in Builds. Every count drawn from
	// Builds has to carry it.
	Partial bool `json:"partial"`

	// Note is what could not be read of the scenario as a whole.
	Note string `json:"note,omitempty"`
}

// ReadScenario interprets a scenario's settings.
//
// Pure, and separate from the fetch, because the rules that matter are here:
// which steps name what they write, and what is said about the ones that do
// not.
func ReadScenario(settings map[string]any) *ScenarioView {
	v := &ScenarioView{
		ID:       firstString(settings, "id", "scenarioId"),
		Name:     firstString(settings, "name", "id"),
		Type:     firstString(settings, "type", "scenarioType"),
		Active:   boolAt(settings, "active", "enabled"),
		Triggers: []TriggerView{},
		Steps:    []StepView{},
		Builds:   []string{},
	}
	if settings == nil {
		v.Note = "scénario illisible : aucune définition n'a été rendue."
		return v
	}

	for i, raw := range mapsAt(settings, "triggers") {
		v.Triggers = append(v.Triggers, readTrigger(raw, i))
	}

	params, _ := settings["params"].(map[string]any)
	steps := mapsAt(params, "steps")
	if params == nil {
		// A script-bodied scenario has no steps, and that is not a gap. One
		// that should have had them and did not is.
		if !scenarioHasScript(settings) {
			v.Note = "aucun paramètre lisible dans ce scénario : ni étapes, ni rapporteurs."
		}
	}
	seen := map[string]bool{}
	for i, raw := range steps {
		step := readStep(raw, i)
		v.Steps = append(v.Steps, step)
		if step.Effect == StepUnread && step.Enabled {
			v.Partial = true
		}
		// Only an enabled step builds anything. A disabled one is in the list
		// because somebody may re-enable it, not because it runs.
		if !step.Enabled {
			continue
		}
		for _, ref := range step.Builds {
			if !seen[ref] {
				seen[ref] = true
				v.Builds = append(v.Builds, ref)
			}
		}
	}
	sort.Strings(v.Builds)

	if scenarioHasScript(settings) {
		// A script writes whatever it writes and declares nothing, so a
		// scenario of this kind covers nothing this client can name — which is
		// a fact about the reading, not about the scenario.
		v.Partial = true
		if v.Note == "" {
			v.Note = "scénario écrit en code : ce qu'il construit n'est pas déclaré et ne peut pas être lu d'ici."
		}
	}
	return v
}

// buildStepTypes are the step types that write to the flow and say what they
// write. Everything else either provably writes nothing or is unreadable, and
// the two are kept apart by knownIdleSteps below.
var buildStepTypes = map[string]bool{
	"build_flowitem": true,
	"build":          true,
}

// knownIdleSteps are the step types this client understands well enough to say
// they put nothing new in the flow. Being on this list is a claim, so it holds
// only the ones whose whole job is something else.
// The spellings here are the ones a real instance answers with, not the ones
// that looked plausible: a census over 55 projects and 2903 steps turned up
// `set_project_vars` and `define_vars` where this list had guessed
// `set_project_variables` and `define_scenario_variables`. A key that never
// matches costs a step its reading and shows it as unreadable forever, silently
// — so these are only ever added from something an instance actually returned.
var knownIdleSteps = map[string]string{
	"send_report":         "Envoie un rapport",
	"compute_metrics":     "Calcule des métriques",
	"check_dataset":       "Exécute des contrôles",
	"check_consistency":   "Vérifie la cohérence du flow",
	"set_project_vars":    "Modifie des variables de projet",
	"define_vars":         "Définit des variables de scénario",
	"kill_scenario":       "Arrête un scénario",
	"create_bundle":       "Crée un bundle",
	"package_api_service": "Paquette un service d'API",
}

// codeSteps are the steps whose body is code. They are named — a page that
// shows "Étape custom_python" is showing DSS's vocabulary — but they stay
// unread: what a script writes is not declared anywhere, and 297 of the 2903
// steps on the instance measured are one of these. Naming them without
// downgrading them to "writes nothing" is the whole distinction the three-valued
// reading exists for.
var codeSteps = map[string]string{
	"custom_python": "Exécute du Python",
	"exec_sql":      "Exécute du SQL",
	"exec_python":   "Exécute du Python",
	"custom_step":   "Exécute une étape personnalisée",
}

func readStep(raw map[string]any, i int) StepView {
	_, hasEnabled := raw["enabled"]
	_, hasDisabled := raw["disabled"]
	step := StepView{
		Index:      i + 1,
		Type:       firstString(raw, "type", "stepType"),
		Name:       firstString(raw, "name", "id"),
		Enabled:    !boolAt(raw, "disabled") && boolDefault(raw, true, "enabled", "active"),
		Toggleable: hasEnabled || hasDisabled,
	}
	if step.Name == "" {
		step.Name = step.Type
	}
	params, _ := raw["params"].(map[string]any)

	switch {
	case buildStepTypes[step.Type]:
		step.Effect = StepBuilds
		step.Builds = buildRefs(params)
		step.Action = "Construit"
		// jobType is what a real instance calls it; buildMode is read too
		// because it costs nothing and this client had guessed that first.
		step.Mode = buildModeWords[strings.ToUpper(firstString(params, "jobType", "buildMode"))]
		step.Summary = buildSummary(step.Builds, firstString(params, "jobType", "buildMode"))
		if len(step.Builds) == 0 {
			// The step is a build and named nothing this client could resolve,
			// which is a gap rather than a build of nothing.
			step.Effect = StepUnread
			step.Reason = "étape de construction dont les objets n'ont pas pu être lus"
		}
	case step.Type == "run_scenario":
		step.Effect = StepNoBuild
		step.Action = "Lance"
		step.Scenarios = scenarioRefs(params)
		if len(step.Scenarios) > 0 {
			step.Summary = "Lance " + strings.Join(step.Scenarios, ", ")
		} else {
			step.Summary = "Lance un autre scénario"
		}
	case step.Type == "clear_items":
		// Emptying is a write, and not a build: the objects end up with no
		// data. Naming them matters, claiming they are covered does not.
		step.Effect = StepNoBuild
		step.Action = "Vide"
		// Deliberately not Builds: emptying an object is a write, and the
		// opposite of building it. Putting these refs in Builds would let the
		// coverage answer "a scenario builds this every night" about a table a
		// scenario empties every night.
		step.Clears = buildRefs(params)
		step.Summary = "Vide " + humanRefs(step.Clears)
	case knownIdleSteps[step.Type] != "":
		step.Effect = StepNoBuild
		step.Action = knownIdleSteps[step.Type]
		step.Summary = knownIdleSteps[step.Type]
	case codeSteps[step.Type] != "":
		step.Effect = StepUnread
		step.Action = codeSteps[step.Type]
		step.Summary = codeSteps[step.Type]
		step.Reason = "ce que ce code écrit n'est déclaré nulle part et ne peut pas être lu d'ici"
		step.Code = ReadStepCode(raw)
	default:
		step.Effect = StepUnread
		step.Action = "Étape " + step.Type
		step.Summary = "Étape " + step.Type
		step.Reason = "étape " + step.Type + " : ce qu'elle écrit n'est pas déclaré"
	}
	return step
}

// buildRefs reads the objects a build step names, in the flow's own spelling.
func buildRefs(params map[string]any) []string {
	var out []string
	for _, item := range mapsAt(params, "builds", "watches", "items", "objects") {
		name := firstString(item, "itemId", "id", "name", "datasetName")
		if name == "" {
			continue
		}
		// A step may name an object of another project, which the flow spells
		// PROJECTKEY.name — the same convention everywhere else here.
		if project := firstString(item, "projectKey"); project != "" {
			name = project + "." + name
		}
		out = append(out, name)
	}
	return out
}

func scenarioRefs(params map[string]any) []string {
	var out []string
	if id := firstString(params, "scenarioId", "scenario"); id != "" {
		out = append(out, id)
	}
	for _, item := range mapsAt(params, "scenarios") {
		if id := firstString(item, "scenarioId", "id", "name"); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// buildModeWords are the build modes in the words the rest of this window uses
// for them. An unrecognised mode leaves the summary without one rather than
// mislabelling what a scenario does to a table every night.
var buildModeWords = map[string]string{
	"RECURSIVE_BUILD":            "ce qui manque en amont",
	"RECURSIVE_FORCED_BUILD":     "tout l'amont, de force",
	"NON_RECURSIVE_FORCED_BUILD": "cet objet seul",
	"RECURSIVE_MISSING_ONLY":     "ce qui manque en amont",
}

func buildSummary(refs []string, mode string) string {
	out := "Construit " + humanRefs(refs)
	if words := buildModeWords[strings.ToUpper(mode)]; words != "" {
		out += " — " + words
	}
	return out
}

// humanRefs names the first object and counts the rest: a step that builds
// forty datasets has a name worth reading and thirty-nine that are not.
func humanRefs(refs []string) string {
	switch len(refs) {
	case 0:
		return "des objets non nommés"
	case 1:
		return refs[0]
	}
	return fmt.Sprintf("%s et %d autre(s)", refs[0], len(refs)-1)
}

func readTrigger(raw map[string]any, i int) TriggerView {
	t := TriggerView{
		Type:   firstString(raw, "type", "triggerType"),
		Active: boolDefault(raw, true, "active", "enabled"),
	}
	params, _ := raw["params"].(map[string]any)
	if params == nil {
		params = raw
	}

	switch t.Type {
	case "temporal":
		t.Summary, t.Reason = temporalWords(params)
	case "ds_modified", "dataset_modified", "dataset_change":
		// A real instance spells it ds_modified and puts what it watches under
		// `watches`, with the same {itemId, type} shape a build step uses.
		t.Datasets = buildRefs(params)
		if len(t.Datasets) == 0 {
			t.Datasets = stringsAt(params, "datasetsRefs", "datasets")
		}
		if len(t.Datasets) == 0 {
			t.Summary = "Quand un dataset change"
			t.Reason = "déclencheur sur changement dont les datasets n'ont pas pu être lus"
		} else {
			t.Summary = "Quand " + humanRefs(t.Datasets) + " change"
		}
	case "":
		t.Type = fmt.Sprintf("déclencheur %d", i+1)
		t.Reason = "déclencheur sans type lisible"
	default:
		// Named, not phrased. There are trigger types this client has never
		// seen and will not invent a schedule for.
		t.Summary = "Déclencheur " + t.Type
		t.Reason = "déclencheur " + t.Type + " : sa période n'est pas lue ici"
	}
	return t
}

// temporalWords puts a time trigger into words, and refuses to when the fields
// it found do not add up to one.
//
// This is the single place in the scenario reading where an invented answer
// would be believed and acted on — "tous les jours à 02:00" is the sort of
// sentence nobody re-checks. So it phrases only the shapes whose fields are all
// present and unambiguous, and everything else comes back named with its period
// unread. The probe in zzprobe_test.go is what will grow this list; until it
// has been run against a real instance, the shapes below are the ones the demo
// serves and nothing more is claimed.
func temporalWords(params map[string]any) (summary, reason string) {
	hour, hasHour := intAt(params, "hour", "startHour")
	minute, _ := intAt(params, "minute", "startMinute")
	unit := strings.ToUpper(firstString(params, "repeatFrequencyUnit", "unit", "frequency"))
	every, hasEvery := intAt(params, "repeatFrequency", "every")

	at := fmt.Sprintf("%02dh%02d", hour, minute)
	switch unit {
	case "DAILY", "DAY", "DAYS":
		if !hasHour {
			return "Tous les jours", "heure du déclencheur quotidien non lue"
		}
		if hasEvery && every > 1 {
			return fmt.Sprintf("Tous les %d jours à %s", every, at), ""
		}
		return "Tous les jours à " + at, ""
	case "HOURLY", "HOUR", "HOURS":
		if hasEvery && every > 1 {
			return fmt.Sprintf("Toutes les %d heures", every), ""
		}
		return "Toutes les heures", ""
	case "WEEKLY", "WEEK", "WEEKS":
		days := stringsAt(params, "daysOfWeek", "days")
		if len(days) == 0 {
			return "Toutes les semaines", "jours de la semaine non lus"
		}
		if !hasHour {
			return "Le " + strings.Join(daysInFrench(days), ", "), "heure du déclencheur hebdomadaire non lue"
		}
		return "Le " + strings.Join(daysInFrench(days), ", ") + " à " + at, ""
	case "MONTHLY", "MONTH", "MONTHS":
		when := monthlyWords[strings.ToUpper(firstString(params, "monthlyRunOn"))]
		if when == "" {
			return "Tous les mois", "jour du mois non lu"
		}
		if !hasHour {
			return "Tous les mois, " + when, "heure du déclencheur mensuel non lue"
		}
		return "Tous les mois, " + when + " à " + at, ""
	}
	if hasHour {
		// An hour and no period: worth showing, and explicitly not a schedule.
		return "À " + at, "période du déclencheur non lue : seule l'heure a pu être lue"
	}
	return "Déclencheur temporel", "période du déclencheur non lue"
}

// monthlyRunOn is how DSS says which part of the month. Only the spellings a
// real instance has been seen to answer with are translated; anything else
// leaves the trigger monthly and its day unread.
var monthlyWords = map[string]string{
	"FIRST_WEEK":  "la première semaine",
	"SECOND_WEEK": "la deuxième semaine",
	"THIRD_WEEK":  "la troisième semaine",
	"FOURTH_WEEK": "la quatrième semaine",
	"LAST_WEEK":   "la dernière semaine",
	"LAST_DAY":    "le dernier jour",
	"ON_THE_DAY":  "le jour dit",
}

var frenchDays = map[string]string{
	"MONDAY": "lundi", "TUESDAY": "mardi", "WEDNESDAY": "mercredi",
	"THURSDAY": "jeudi", "FRIDAY": "vendredi", "SATURDAY": "samedi", "SUNDAY": "dimanche",
}

func daysInFrench(days []string) []string {
	out := make([]string, 0, len(days))
	for _, d := range days {
		if fr := frenchDays[strings.ToUpper(d)]; fr != "" {
			out = append(out, fr)
		} else {
			out = append(out, d)
		}
	}
	return out
}

// ---- small readers over the untyped payload ----

func boolAt(m map[string]any, keys ...string) bool {
	return boolDefault(m, false, keys...)
}

func boolDefault(m map[string]any, fallback bool, keys ...string) bool {
	for _, k := range keys {
		if b, ok := m[k].(bool); ok {
			return b
		}
	}
	return fallback
}

func intAt(m map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return int(v), true
		case int:
			return v, true
		}
	}
	return 0, false
}

// mapsAt reads a list of objects under the first key that holds one.
func mapsAt(m map[string]any, keys ...string) []map[string]any {
	for _, k := range keys {
		list, ok := m[k].([]any)
		if !ok {
			continue
		}
		out := make([]map[string]any, 0, len(list))
		for _, item := range list {
			if entry, ok := item.(map[string]any); ok {
				out = append(out, entry)
			}
		}
		return out
	}
	return nil
}

func stringsAt(m map[string]any, keys ...string) []string {
	for _, k := range keys {
		list, ok := m[k].([]any)
		if !ok {
			continue
		}
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// ---- history ----

// ScenarioRun is one past execution.
type ScenarioRun struct {
	ID string `json:"id"`

	// Outcome is SUCCESS, FAILED, WARNING or ABORTED as DSS spells them, and
	// empty when the instance did not say — a run left unmarked is honest, one
	// marked wrongly is not.
	Outcome string `json:"outcome,omitempty"`

	// Start and End are milliseconds since the epoch, zero when unknown. A run
	// still going has an end of zero, which is not a duration of zero.
	Start int64 `json:"start,omitempty"`
	End   int64 `json:"end,omitempty"`

	// Trigger is what set it off, when DSS says so: a schedule and a hand are
	// different explanations for the same run.
	Trigger string `json:"trigger,omitempty"`
}

// Running reports whether this run had not finished when it was read.
func (r ScenarioRun) Running() bool { return r.End == 0 && r.Start != 0 }

// ScenarioRuns reads a scenario's recent executions, newest first.
//
// Client-only endpoint, like most of what a scenario is: read defensively and
// treated as decoration over the settings, which already answer what a scenario
// builds and when it is meant to.
func (c *Client) ScenarioRuns(ctx context.Context, projectKey, id string, limit int) ([]ScenarioRun, error) {
	if limit <= 0 {
		limit = 10
	}
	var raw []map[string]any
	path := "/projects/" + escape(projectKey) + "/scenarios/" + escape(id) + "/get-last-runs/"
	if err := c.get(ctx, path, url.Values{"limit": {strconv.Itoa(limit)}}, &raw); err != nil {
		return nil, err
	}
	out := make([]ScenarioRun, 0, len(raw))
	for _, r := range raw {
		// The outcome sits under `result` on the instances seen so far and at
		// the root on none of them — but a run that reports one at the root is
		// reporting the same thing, and a run reporting neither has to come
		// back unmarked rather than as a success.
		result, _ := r["result"].(map[string]any)
		run := ScenarioRun{
			ID:      firstString(r, "runId", "id"),
			Outcome: strings.ToUpper(firstString(r, "outcome", "status")),
			Trigger: firstString(r, "triggerType", "trigger"),
		}
		if run.Outcome == "" && result != nil {
			run.Outcome = strings.ToUpper(firstString(result, "outcome", "status"))
		}
		run.Start, _ = int64At(r, "start", "startTime", "started")
		run.End, _ = int64At(r, "end", "endTime", "ended")
		if result != nil {
			if run.Start == 0 {
				run.Start, _ = int64At(result, "start", "startTime")
			}
			if run.End == 0 {
				run.End, _ = int64At(result, "end", "endTime")
			}
		}
		out = append(out, run)
	}
	return out, nil
}

func int64At(m map[string]any, keys ...string) (int64, bool) {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return int64(v), true
		case int64:
			return v, true
		}
	}
	return 0, false
}

// RunScenario asks DSS to run one now.
//
// The answer carries whatever handle this version uses for the run it just
// started; it is returned as read rather than reshaped, because the only thing
// this client does with it is ask about it again.
func (c *Client) RunScenario(ctx context.Context, projectKey, id string) (string, error) {
	path := "/projects/" + escape(projectKey) + "/scenarios/" + escape(id) + "/run"
	var out map[string]any
	if err := c.post(ctx, path, nil, map[string]any{}, &out); err != nil {
		return "", err
	}
	return firstString(out, "runId", "id", "triggerId"), nil
}

// ---- coverage ----

// Coverage is what builds what, and what nothing builds.
type Coverage struct {
	// ByObject maps a flow ref to the active scenarios that build it, in id
	// order. Inactive scenarios are absent on purpose: one that is switched off
	// declares what it would build and builds nothing.
	ByObject map[string][]string `json:"byObject"`

	// Orphans are objects that a recipe produces — so something is meant to
	// build them — and that no active scenario does.
	//
	// Objects with no producer are not orphans. A source table nobody builds is
	// a source table, and listing it here would bury the real answer under
	// every input the project has.
	Orphans []string `json:"orphans"`

	// Unsure names the scenarios that write something this client could not
	// read. They are the reason Orphans is a list of candidates and not a
	// proof: an object on it may be built by one of these every night.
	Unsure []string `json:"unsure"`
}

// CoverageOf crosses what the scenarios say they build with what the flow says
// is built at all.
func CoverageOf(g *model.Graph, scenarios []*ScenarioView) *Coverage {
	cov := &Coverage{ByObject: map[string][]string{}, Orphans: []string{}, Unsure: []string{}}
	for _, s := range scenarios {
		if s == nil {
			continue
		}
		if s.Partial {
			cov.Unsure = append(cov.Unsure, s.ID)
		}
		if !s.Active {
			continue
		}
		for _, ref := range s.Builds {
			cov.ByObject[ref] = append(cov.ByObject[ref], s.ID)
		}
	}
	for _, list := range cov.ByObject {
		sort.Strings(list)
	}
	sort.Strings(cov.Unsure)

	if g == nil {
		return cov
	}
	// Produced by a recipe is what makes an object one somebody meant to build.
	produced := map[string]bool{}
	kind := make(map[string]model.NodeKind, len(g.Nodes))
	for _, n := range g.Nodes {
		kind[n.ID] = n.Kind
	}
	for _, e := range g.Edges {
		if kind[e.From] == model.KindRecipe {
			produced[e.To] = true
		}
	}
	for _, n := range g.Nodes {
		if n.Kind == model.KindRecipe || !produced[n.ID] || len(cov.ByObject[n.ID]) > 0 {
			continue
		}
		cov.Orphans = append(cov.Orphans, n.ID)
	}
	sort.Strings(cov.Orphans)
	return cov
}

// ---- creating ----

// NewScenario is a scenario built from one that already works here.
//
// The rule this file shares with dataset creation: a new definition is a *copy*
// of one the instance already accepts, with the identity and the history
// removed — never a literal written here. A scenario's shape moves between DSS
// versions far more than a dataset's, and a body invented in this client is
// exactly the guessed payload the round-trip rule exists to prevent.
//
// So when there is nothing to copy, this refuses and says why. That is not a
// gap to be filled later with a template; it is the answer.
func (c *Client) NewScenario(ctx context.Context, projectKey, from, id, name string) (map[string]any, error) {
	if from == "" {
		return nil, fmt.Errorf("aucun scénario à copier : le premier scénario d'un projet se crée dans DSS, les suivants s'en inspireront")
	}
	source, err := c.ScenarioDef(ctx, projectKey, from)
	if err != nil {
		return nil, fmt.Errorf("modèle %s illisible : %w", from, err)
	}
	def := cleanScenario(source.Settings, id, name)

	path := "/projects/" + escape(projectKey) + "/scenarios/"
	var out map[string]any
	if err := c.post(ctx, path, nil, def, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// cleanScenario strips from a copied definition everything that belonged to the
// scenario it was copied from rather than to the shape being reused.
//
// Two kinds of thing go. What identifies the original — its id, its name, the
// version DSS is tracking it at — because a copy that kept them would be a
// second scenario claiming to be the first. And what is its *past*: the last
// run, the next one DSS had planned. A copy has no history, and one carrying
// its model's would be a lie the first run would then have to argue with.
//
// The new scenario comes back **inactive**, whatever the original was. Creating
// something that starts writing to the flow on a schedule nobody has read yet
// is not a default anyone should have to undo.
func cleanScenario(def map[string]any, id, name string) map[string]any {
	out := deepCopy(def)
	for _, key := range []string{
		"versionTag", "creationTag", "checklists", "customFields",
		"lastRun", "nextRun", "lastRunOn", "lastSuccessfulRun",
	} {
		delete(out, key)
	}
	out["id"] = id
	out["name"] = name
	out["active"] = false
	return out
}
