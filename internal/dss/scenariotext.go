package dss

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A scenario as a paragraph of configuration rather than as a payload.
//
// The definition DSS answers with is a few hundred lines of JSON of which four
// fifths are fields nobody edits — `creationTag`, `runConditionStatuses`,
// `refreshHiveMetastore` — and the handful that matter are buried in them. This
// renders the handful, in the words the rest of this window uses, as something
// a person can read in one look, paste into a ticket and diff against another
// instance.
//
// **It is a view, and it is lossy on purpose.** Which makes the one rule about
// it non-negotiable: it says so. The last line counts the fields it does not
// carry and names the first of them, because a reader who takes this for the
// whole scenario will believe the diff of two of them is the whole difference.
//
// Nothing is ever written *from* this text. Saving an edited one means
// rendering the definition as it currently is, comparing the two renderings,
// and turning each difference into one of the named changes the write path
// already has — so the payload that reaches DSS is still the one that was read,
// with fields replaced. See PlanScenarioEdits.

// ScenarioText is the parsed form of that paragraph.
type ScenarioText struct {
	ID     string
	Name   string
	Active bool

	// Triggers are rendered and not parsed back: a schedule has a grammar this
	// client does not own, and a period written here could not be turned into a
	// change without inventing one. They are marked read-only in the text.
	Triggers []string

	Steps []ScenarioTextStep
}

// ScenarioTextStep is one step, as much of it as this format carries.
type ScenarioTextStep struct {
	// Builds is what a build step writes. Empty for every other kind.
	Builds []string

	// Mode is the build mode in French, matching what the panel's menu offers.
	Mode string

	// Line is what a step that is not a build reads as — "envoie un rapport",
	// "lance AVAL". Carried so the text is complete, compared so a step that
	// moved is seen, and not editable: only a build step has a shape this
	// format knows how to change.
	Line string

	Enabled bool

	// Note is what could not be read of this step, kept as a trailing comment
	// so the text does not read as though everything in it was understood.
	Note string
}

// modeWords maps a DSS build mode to the words the panel uses, and back.
var modeWords = map[string]string{
	"RECURSIVE_BUILD":            "ce qui manque en amont",
	"RECURSIVE_FORCED_BUILD":     "tout l'amont, de force",
	"NON_RECURSIVE_FORCED_BUILD": "cet objet seul",
	"RECURSIVE_MISSING_ONLY":     "ce qui manque en amont",
}

// RenderScenario writes a scenario as the configuration paragraph.
func RenderScenario(settings map[string]any) string {
	v := ReadScenario(settings)
	var b strings.Builder

	fmt.Fprintf(&b, "scénario: %s\n", v.ID)
	if v.Name != "" && v.Name != v.ID {
		fmt.Fprintf(&b, "nom: %s\n", v.Name)
	}
	fmt.Fprintf(&b, "actif: %s\n", oui(v.Active))

	if len(v.Triggers) > 0 {
		b.WriteString("\n# les déclencheurs se lisent ici et se changent dans le panneau :\n")
		b.WriteString("# leur période a une grammaire que ce client ne connaît pas assez pour l'écrire.\n")
		b.WriteString("déclencheurs:\n")
		for _, t := range v.Triggers {
			words := t.Summary
			if words == "" {
				words = t.Type
			}
			line := "  - " + words
			if t.Reason != "" {
				line += "   # " + t.Reason
			}
			b.WriteString(line + "\n")
		}
	}

	if len(v.Steps) > 0 {
		b.WriteString("\nétapes:\n")
		for _, s := range v.Steps {
			b.WriteString(renderStep(s))
		}
	}

	if hidden := hiddenFields(settings); len(hidden) > 0 {
		fmt.Fprintf(&b, "\n# %d champs de DSS ne sont pas représentés ici (%s).\n",
			len(hidden), strings.Join(first(hidden, 4), ", "))
		b.WriteString("# Ils sont conservés tels quels : ce texte est une vue, pas la définition.\n")
	}
	return b.String()
}

func renderStep(s StepView) string {
	var b strings.Builder
	if s.Effect == StepBuilds {
		fmt.Fprintf(&b, "  - construit: %s\n", strings.Join(s.Builds, ", "))
		if mode := modeOf(s); mode != "" {
			fmt.Fprintf(&b, "    mode: %s\n", mode)
		}
	} else {
		line := "  - " + firstRuneLower(s.Summary)
		b.WriteString(line + "\n")
	}
	if !s.Enabled {
		b.WriteString("    désactivée: oui\n")
	}
	if s.Reason != "" {
		fmt.Fprintf(&b, "    # %s\n", s.Reason)
	}
	return b.String()
}

// modeOf pulls the mode back out of a summary the reader put into words. The
// summary is where the mode was translated; re-deriving it here would be a
// second translation to keep in step with the first.
func modeOf(s StepView) string {
	for _, words := range []string{
		"tout l'amont, de force", "ce qui manque en amont", "cet objet seul",
	} {
		if strings.Contains(s.Summary, words) {
			return words
		}
	}
	return ""
}

// hiddenFields is everything in the definition this text does not carry, named
// so the reader knows how much of the scenario is not in front of them.
func hiddenFields(settings map[string]any) []string {
	shown := map[string]bool{"id": true, "name": true, "active": true, "triggers": true, "params": true}
	var out []string
	for k := range settings {
		if !shown[k] {
			out = append(out, k)
		}
	}
	// The step fields this format drops are counted as one: naming every
	// `runConditionType` of every step would be a list longer than the text.
	if params, ok := settings["params"].(map[string]any); ok {
		if steps, ok := params["steps"].([]any); ok && len(steps) > 0 {
			out = append(out, "les réglages de chaque étape")
		}
		for k := range params {
			if k != "steps" {
				out = append(out, "params."+k)
			}
		}
	}
	sort.Strings(out)
	return out
}

func first(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(append([]string{}, list[:n]...), "…")
}

func oui(b bool) string {
	if b {
		return "oui"
	}
	return "non"
}

// firstRuneLower lowercases the first *rune*, not the first byte: "Étape" is
// two bytes there, and cutting between them is how a summary comes back as
// mojibake.
func firstRuneLower(s string) string {
	for i, r := range s {
		return string(unicode.ToLower(r)) + s[i+utf8.RuneLen(r):]
	}
	return s
}

// DiffScenarioText compares two renderings line by line, with the same
// machinery a recipe's code uses — which is the whole point of having a
// rendering: two scenarios become two texts, and a difference becomes a diff
// instead of a sentence someone had to write.
func DiffScenarioText(here, there string) []DiffLine {
	return fold(diffLines(strings.Split(here, "\n"), strings.Split(there, "\n")))
}

// ScenarioDiff is one scenario compared to itself on another instance, as text.
type ScenarioDiff struct {
	ID    string `json:"id"`
	Here  string `json:"here"`
	There string `json:"there"`

	Identical bool       `json:"identical"`
	Lines     []DiffLine `json:"lines,omitempty"`

	// Missing says which side does not have this scenario at all, which is a
	// difference a line-by-line comparison would report as "everything was
	// removed" — technically true and useless.
	Missing string `json:"missing,omitempty"`
}

// CompareScenario renders both sides and diffs the renderings.
//
// Comparing the definitions themselves would answer with three hundred lines of
// which the twenty that matter are buried — `versionTag` differs on any two
// instances, and so does every `lastModifiedOn`. The rendering is the part a
// deployment is about.
func CompareScenario(ctx context.Context, here, there *Client, projectKey, id string) (*ScenarioDiff, error) {
	out := &ScenarioDiff{ID: id}

	a, errHere := here.ScenarioDef(ctx, projectKey, id)
	b, errThere := there.ScenarioDef(ctx, projectKey, id)
	switch {
	case errHere != nil && errThere != nil:
		return nil, errHere
	case errThere != nil:
		out.Missing = "there"
		out.Here = RenderScenario(a.Settings)
		return out, nil
	case errHere != nil:
		out.Missing = "here"
		out.There = RenderScenario(b.Settings)
		return out, nil
	}

	out.Here = RenderScenario(a.Settings)
	out.There = RenderScenario(b.Settings)
	if out.Here == out.There {
		out.Identical = true
		return out, nil
	}
	out.Lines = DiffScenarioText(out.Here, out.There)
	return out, nil
}

// ---- lire le texte ----

// ParseScenario reads the paragraph back.
//
// A parser for one fixed, shallow shape rather than a YAML one: the schema is
// four keys and a list, the repository carries no dependency for this, and a
// general parser would accept a hundred documents this format has no meaning
// for. What it does not understand, it refuses on, naming the line — an edit
// half-applied is worse than one refused.
func ParseScenario(text string) (*ScenarioText, error) {
	out := &ScenarioText{}
	section := ""
	for n, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		at := func(what string) error {
			return fmt.Errorf("ligne %d : %s — %q", n+1, what, trimmed)
		}

		// A top-level key: no indentation.
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(trimmed, "-") {
			key, value, ok := strings.Cut(trimmed, ":")
			if !ok {
				return nil, at("ni clé ni entrée de liste")
			}
			key, value = strings.TrimSpace(key), strings.TrimSpace(value)
			section = ""
			switch key {
			case "scénario", "scenario":
				out.ID = value
			case "nom":
				out.Name = value
			case "actif":
				b, err := parseOui(value)
				if err != nil {
					return nil, at(err.Error())
				}
				out.Active = b
			case "déclencheurs", "declencheurs":
				section = "triggers"
			case "étapes", "etapes":
				section = "steps"
			default:
				return nil, at("clé inconnue " + key)
			}
			continue
		}

		switch section {
		case "triggers":
			if !strings.HasPrefix(trimmed, "- ") {
				return nil, at("entrée de déclencheur attendue")
			}
			out.Triggers = append(out.Triggers, commentless(strings.TrimPrefix(trimmed, "- ")))
		case "steps":
			if strings.HasPrefix(trimmed, "- ") {
				step, err := parseStepHead(commentless(strings.TrimPrefix(trimmed, "- ")))
				if err != nil {
					return nil, at(err.Error())
				}
				out.Steps = append(out.Steps, step)
				continue
			}
			if len(out.Steps) == 0 {
				return nil, at("attribut d'étape sans étape")
			}
			if err := parseStepAttr(&out.Steps[len(out.Steps)-1], commentless(trimmed)); err != nil {
				return nil, at(err.Error())
			}
		default:
			return nil, at("ligne hors de toute section")
		}
	}
	if out.ID == "" {
		return nil, fmt.Errorf("la première ligne doit nommer le scénario (scénario: …)")
	}
	return out, nil
}

func parseStepHead(body string) (ScenarioTextStep, error) {
	step := ScenarioTextStep{Enabled: true}
	if rest, ok := strings.CutPrefix(body, "construit:"); ok {
		for _, name := range strings.Split(rest, ",") {
			if name = strings.TrimSpace(name); name != "" {
				step.Builds = append(step.Builds, name)
			}
		}
		if len(step.Builds) == 0 {
			return step, fmt.Errorf("une étape de construction sans objet")
		}
		return step, nil
	}
	// Anything else is a step this format shows and does not edit. It is kept
	// as it reads so that moving or removing it is still expressible.
	step.Line = body
	return step, nil
}

func parseStepAttr(step *ScenarioTextStep, body string) error {
	key, value, ok := strings.Cut(body, ":")
	if !ok {
		return fmt.Errorf("attribut d'étape attendu")
	}
	key, value = strings.TrimSpace(key), strings.TrimSpace(value)
	switch key {
	case "mode":
		if !slices.Contains(modeList(), value) {
			return fmt.Errorf("mode inconnu %q", value)
		}
		step.Mode = value
	case "désactivée", "desactivee":
		b, err := parseOui(value)
		if err != nil {
			return err
		}
		step.Enabled = !b
	default:
		return fmt.Errorf("attribut d'étape inconnu %q", key)
	}
	return nil
}

func modeList() []string {
	return []string{"ce qui manque en amont", "tout l'amont, de force", "cet objet seul"}
}

// ModeConstant is the DSS spelling of a mode named in French, for turning a
// parsed line back into a named change.
func ModeConstant(words string) string {
	for k, v := range modeWords {
		if v == words && k != "RECURSIVE_MISSING_ONLY" {
			return k
		}
	}
	return ""
}

func parseOui(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "oui", "true", "yes":
		return true, nil
	case "non", "false", "no":
		return false, nil
	}
	return false, fmt.Errorf("attendait oui ou non, pas %q", value)
}

// commentless drops a trailing comment, which the rendering writes and a reader
// may leave in place.
func commentless(s string) string {
	if i := strings.Index(s, "#"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// TextOf is a step as the rendering writes it, for comparing two parses.
func (s ScenarioTextStep) TextOf() string {
	if len(s.Builds) > 0 {
		return "construit:" + strings.Join(s.Builds, ",") + "|" + s.Mode
	}
	return s.Line
}
