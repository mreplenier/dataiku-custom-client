package main

// What each project runs on its own.
//
// A scenario is the only thing in DSS that writes to the flow with nobody
// watching, and the client reads one three ways: a step names what it builds, or
// is understood to build nothing, or is not understood at all and says so. All
// three branches have to be reachable from here, or two thirds of that reading
// is never looked at — so these scenarios are deliberately of different shapes
// rather than three copies of a nightly build. One holds a python step, one is
// nothing but a script, one is switched off, one runs another.
//
// The payloads are spelled the way a real instance spells them, which a probe
// against one settled: a step's objects under `builds` with an `itemId`, its
// build mode under `jobType`, a change trigger typed `ds_modified` with what it
// watches under `watches`, a schedule under `params` with `frequency` —値
// capitalised as "Monthly", not shouted — and `hour`. The client tolerates a few
// other spellings; a demo that used them would be proving the fallbacks work and
// nothing about what arrives from DSS.
//
// One exception, and it is deliberate. No step of any real project probed
// carried `enabled` or `disabled`, so most steps here carry none either and the
// client offers no switch for them. One scenario does carry it, because the
// client has to keep working on an instance that does.
//
// They also carry fields nothing here reads — `versionTag`, `runConditionType`,
// `maxRetriesOnFail`. That is the point: a write is what a read returned with
// only the changed fields replaced, and these are what disappears the day it
// stops being.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// scenario is one scenario as this demo holds it.
type scenario struct {
	// settings are what the settings endpoint answers with and what a save
	// replaces, whole. Held as the raw map for the same reason the client holds
	// it that way: anything narrower loses the fields this version does not know.
	settings map[string]any

	// payload is the script of a script-bodied scenario. A step-based one has
	// none, and no payload endpoint either — here as on a real instance.
	payload string

	// lastRunFailed forces this scenario's most recent run to be a failure.
	// Something has to be broken for a run history to be worth opening, and
	// which one it is should be a decision rather than a draw.
	lastRunFailed bool
}

// scenarioModifiedOn is when every scenario here was last saved. Fixed rather
// than taken from the clock: the demo has to answer the same thing twice.
const scenarioModifiedOn int64 = 1_735_689_600_000 // 2025-01-01T00:00:00Z

// withScenarios gives each project what it runs on its own.
//
// Separate from the flow generators because a scenario names its project key and
// a generator does not know it — and called after the flow has settled, because
// a step names the objects the flow ended up with.
func withScenarios(projects map[string]*project) {
	for key, p := range projects {
		p.addScenarios(key)
	}
}

func (p *project) addScenarios(key string) {
	switch key {
	case "SINISTRES":
		p.addSinistresScenarios(key)
	case "TARIFICATION":
		p.addTarificationScenarios(key)
	case "RISQUE":
		p.addRisqueScenarios(key)
	}
}

func (p *project) addScenario(s *scenario) {
	id, _ := s.settings["id"].(string)
	if id == "" {
		return
	}
	if _, held := p.scenarios[id]; !held {
		p.scenarioOrder = append(p.scenarioOrder, id)
	}
	p.scenarios[id] = s
}

// ---- the scenarios themselves ----

func (p *project) addSinistresScenarios(key string) {
	// The nightly build: the shape that reads in full. A schedule that can be
	// put into words, steps that name what they write, a step that writes
	// nothing and is known to.
	p.addScenario(&scenario{
		settings: scenarioSettings(key, "BUILD_NOCTURNE", "Build nocturne", "step_based", true,
			[]any{trigger("t-nuit", "Chaque nuit", "temporal", map[string]any{
				"repeatFrequency": 1,
				"frequency":       "Daily",
				"hour":            2,
				"minute":          30,
				"timezone":        "SERVER",
			})},
			[]any{
				p.buildStep("s-socle", "Socle sinistres", "RECURSIVE_BUILD", true,
					p.refs("sinistres_scores", "portefeuille_tarife")...),
				p.buildStep("s-kpi", "Indicateurs", "NON_RECURSIVE_FORCED_BUILD", true,
					p.refs("kpi_agence", "kpi_segment")...),
				// Switched off after an incident and never switched back on,
				// which is what actually becomes of a step somebody doubts — and
				// what the client must not count among what this builds.
				p.buildStep("s-export", "Export BI", "RECURSIVE_BUILD", false,
					p.refs("export_bi")...),
				scenarioStep("s-rapport", "Rapport aux métiers", "send_report", true,
					map[string]any{"reporterId": "mail-metiers"}),
			}),
	})

	// Triggered by the source rather than by the clock, and ending in another
	// scenario: the chain is read from the step, not from a list somewhere.
	p.addScenario(&scenario{
		settings: scenarioSettings(key, "REFRESH_SINISTRES", "Rafraîchissement sinistres", "step_based", true,
			[]any{trigger("t-maj", "Quand la source bouge", "ds_modified", map[string]any{
				// What a real instance answers: the watched objects under
				// `watches`, in the same {itemId, type} shape a build step uses.
				"triggerWhenAllFire": false,
				"watches":            p.watchItems("src_sinistres", "src_quittances"),
			})},
			[]any{
				p.buildStep("s-scores", "Scores sinistres", "RECURSIVE_BUILD", true,
					p.refs("sinistres_scores", "sinistres_par_client")...),
				scenarioStep("s-chaine", "Enchaîne l'export", "run_scenario", true,
					map[string]any{"scenarioId": "EXPORT_HEBDO", "runAsync": false}),
			}),
	})

	// Set off by what the nightly build writes, rather than by the clock: the
	// link between two scenarios that no step names, and the one the scenario
	// map exists to draw. It ends by running a subroutine, and by running one
	// that was deleted since — a call to nothing, which DSS only reports when
	// the night comes.
	p.addScenario(&scenario{
		settings: scenarioSettings(key, "ALERTE_KPI", "Alerte indicateurs", "step_based", true,
			[]any{trigger("t-kpi", "Quand les indicateurs bougent", "ds_modified", map[string]any{
				"triggerWhenAllFire": false,
				"watches":            p.watchItems("kpi_agence"),
			})},
			[]any{
				scenarioStep("s-seuils", "Seuils d'alerte", "check_dataset", true,
					map[string]any{"checks": []any{"kpi_agence non vide"}}),
				scenarioStep("s-notif", "Prévient les métiers", "run_scenario", true,
					map[string]any{"scenarioId": "NOTIF_METIERS", "runAsync": true}),
				scenarioStep("s-archive", "Archive l'année", "run_scenario", true,
					map[string]any{"scenarioId": "ARCHIVE_2023", "runAsync": false}),
			}),
	})

	// A subroutine: no trigger, never run on its own, called by another.
	p.addScenario(&scenario{
		settings: scenarioSettings(key, "NOTIF_METIERS", "Notification métiers", "step_based", true,
			[]any{},
			[]any{
				scenarioStep("s-mail", "Mail aux métiers", "send_report", true,
					map[string]any{"reporterId": "mail-metiers"}),
			}),
	})

	// Off, and its last run failed. The two facts belong to each other: somebody
	// switched it off the morning after, and nobody has been back since.
	p.addScenario(&scenario{
		lastRunFailed: true,
		settings: scenarioSettings(key, "EXPORT_HEBDO", "Export hebdomadaire", "step_based", false,
			[]any{trigger("t-hebdo", "Lundi et vendredi", "temporal", map[string]any{
				"repeatFrequency": 1,
				"frequency":       "Weekly",
				"daysOfWeek":      []any{"MONDAY", "FRIDAY"},
				"hour":            6,
				"minute":          15,
			})},
			[]any{
				p.buildStep("s-export", "Export BI", "RECURSIVE_FORCED_BUILD", true,
					p.refs("export_bi")...),
				scenarioStep("s-rapport", "Rapport à la direction", "send_report", true,
					map[string]any{"reporterId": "mail-direction"}),
			}),
	})
}

func (p *project) addTarificationScenarios(key string) {
	// The one that covers less than it looks like it does: two objects named,
	// and a python step at the end that writes something nothing declares.
	p.addScenario(&scenario{
		settings: scenarioSettings(key, "SCORING_TARIFS", "Scoring tarifaire", "step_based", true,
			[]any{trigger("t-4h", "Toutes les quatre heures", "temporal", map[string]any{
				"repeatFrequency": 4,
				"frequency":       "Hourly",
			})},
			[]any{
				p.buildStep("s-scores", "Scores et grille", "RECURSIVE_BUILD", true,
					p.refs("scores_test", "grille_tarifaire")...),
				scenarioStep("s-metriques", "Métriques du modèle", "compute_metrics", true,
					map[string]any{"computeMetrics": true}),
				scenarioStep("s-publication", "Publication de la grille", "custom_python", true,
					map[string]any{"script": "publish_grid(env=\"prod\")"}),
			}),
	})

	// Nothing but a script. It builds a dataset on line thirty and there is no
	// way to know that without running it, which is exactly what the client
	// refuses to guess at.
	p.addScenario(&scenario{
		payload: alerteDerivePython,
		settings: scenarioSettings(key, "ALERTE_DERIVE", "Alerte dérive", "custom_python", true,
			[]any{trigger("t-matin", "Chaque matin", "temporal", map[string]any{
				"repeatFrequency": 1,
				"frequency":       "Daily",
				"hour":            7,
				"minute":          0,
			})},
			nil),
	})
}

// ratiosPython is the script a script-bodied scenario carries in its own
// settings, under params.customScript — the other place a script can live.
const ratiosPython = `# Recalcul des ratios de solvabilité, à la demande de la direction des risques.
from dataiku.scenario import Scenario

scenario = Scenario()
scenario.build_dataset("ratio_solvabilite", build_mode="RECURSIVE_FORCED_BUILD")
scenario.add_report_item("Ratios recalculés")
`

func (p *project) addRisqueScenarios(key string) {
	// A script, held in the settings rather than behind the payload endpoint.
	ratios := scenarioSettings(key, "RECALCUL_RATIOS", "Recalcul des ratios", "custom_python", true, []any{}, nil)
	ratios["params"].(map[string]any)["customScript"] = map[string]any{
		"script":       ratiosPython,
		"envSelection": map[string]any{"envMode": "INHERIT"},
	}
	p.addScenario(&scenario{settings: ratios})

	// Two triggers, on purpose. The monthly one is a real shape a real instance
	// answers with, and the client puts it into words. The second is a kind it
	// has never seen: it comes back named, with its period explicitly unread,
	// which is the behaviour that matters most and which nothing else here
	// would exercise. An SQL step is one the client cannot read at all, and one
	// object belongs to another project: the untidy project gets the untidy
	// scenario.
	p.addScenario(&scenario{
		lastRunFailed: false,
		settings: scenarioSettings(key, "BALE_MENSUEL", "Bâle III mensuel", "step_based", true,
			[]any{
				trigger("t-mois", "La première semaine", "temporal", map[string]any{
					"repeatFrequency": 1,
					"frequency":       "Monthly",
					"monthlyRunOn":    "FIRST_WEEK",
					"hour":            3,
					"minute":          0,
				}),
				trigger("t-sonde", "Quand la sonde le dit", "custom_python", map[string]any{
					"script": "# décide en Python s'il faut partir\n",
				}),
			},
			[]any{
				p.buildStep("s-rwa", "RWA", "RECURSIVE_FORCED_BUILD", true,
					p.refs("rwa_credit", "rwa_marche", "rwa_operationnel")...),
				p.buildStep("s-portefeuille", "Portefeuille assurance", "RECURSIVE_BUILD", true,
					"SINISTRES.portefeuille"),
				scenarioStep("s-controles", "Contrôles ACPR", "check_dataset", true,
					map[string]any{"checks": []any{"expositions_nettes non vide"}}),
				scenarioStep("s-purge", "Purge des tables de travail", "exec_sql", true,
					map[string]any{
						"connection": "pg_dwh",
						"sql":        "DELETE FROM dku.tmp_bale WHERE date_valeur < current_date - 90",
					}),
			}),
	})

	p.addScenario(&scenario{
		settings: scenarioSettings(key, "CONTROLES_QUOTIDIENS", "Contrôles quotidiens", "step_based", true,
			[]any{trigger("t-matin", "Avant l'ouverture", "temporal", map[string]any{
				"repeatFrequency": 1,
				"frequency":       "Daily",
				"hour":            5,
				"minute":          15,
			})},
			[]any{
				scenarioStep("s-integrite", "Contrôles d'intégrité", "check_dataset", true,
					map[string]any{"checks": []any{"expositions non vide"}}),
				p.buildStep("s-nettes", "Expositions nettes", "RECURSIVE_BUILD", true,
					p.refs("expositions_nettes")...),
				// Emptying is a write and not a build: naming the object matters,
				// calling it covered does not. A clear step carries no build mode
				// and names its objects under `items`, which is the other key the
				// client reads for that reason.
				scenarioStep("s-vide", "Vide les études ad-hoc", "clear_items", true,
					map[string]any{"items": []any{p.buildItem(p.ref("etude_bale4"))}}),
			}),
	})
}

// alerteDerivePython is the body of the script-bodied scenario.
//
// Real enough to make the point the client's reading rests on: it builds a
// dataset, under a condition, and nothing outside the code says so.
const alerteDerivePython = `# -*- coding: utf-8 -*-
# Alerte dérive : compare la distribution des primes estimées du jour à celle de
# la veille, et ne reconstruit la grille que si l'écart dépasse le seuil toléré.
import dataiku
from dataiku.scenario import Scenario

SEUIL = 0.08

scenario = Scenario()

scores = dataiku.Dataset("scores_test")
df = scores.get_dataframe(columns=["date_effet", "montant_prime"])

jour = df[df["date_effet"] == df["date_effet"].max()]["montant_prime"]
veille = df[df["date_effet"] < df["date_effet"].max()]["montant_prime"]
ecart = abs(jour.mean() - veille.mean()) / max(veille.mean(), 1.0)

scenario.set_scenario_variables(ecart_prime=float(ecart))

if ecart > SEUIL:
    scenario.add_report_item("Dérive de %.1f %% sur la prime moyenne" % (100 * ecart))
    scenario.build_dataset("grille_tarifaire", build_mode="RECURSIVE_BUILD")
else:
    print("Pas de dérive : %.3f" % ecart)
`

// ---- building the payloads ----

// scenarioSettings is one scenario's settings in the shape DSS answers with.
// steps nil is a scenario whose body is a script: it has params, like every
// scenario, and no steps in them.
func scenarioSettings(projectKey, id, name, scenarioType string, active bool, triggers, steps []any) map[string]any {
	params := map[string]any{"reporters": []any{}}
	if steps != nil {
		params["steps"] = steps
	}
	return map[string]any{
		"projectKey": projectKey,
		"id":         id,
		"name":       name,
		"type":       scenarioType,
		"active":     active,
		"triggers":   triggers,
		"params":     params,
		"tags":       []any{},
		"checklists": map[string]any{"checklists": []any{}},
		// Who the scenario runs as. The deployed copy runs everything as a
		// service account, which is the difference a real comparison is full of.
		"runAsUser": "meplenier",
		// Read by nothing in this client. DSS uses it to refuse a save made
		// against a version somebody else has replaced since, and it is exactly
		// the kind of field a write built from a struct would silently drop —
		// which is why the demo carries it.
		"versionTag": map[string]any{
			"versionNumber":  3,
			"lastModifiedBy": map[string]any{"login": "meplenier"},
			"lastModifiedOn": scenarioModifiedOn,
		},
	}
}

// trigger is one entry of the trigger list. DSS keeps a trigger's period under
// `params`, which is where the client looks first.
func trigger(id, name, triggerType string, params map[string]any) map[string]any {
	return map[string]any{
		"id":     id,
		"name":   name,
		"type":   triggerType,
		"active": true,
		"delay":  0,
		"params": params,
	}
}

// scenarioStep is one entry of the step list. Not named step: sql.go already has
// a type by that name, and the two have nothing to do with each other.
func scenarioStep(id, name, stepType string, enabled bool, params map[string]any) map[string]any {
	return map[string]any{
		"id":   id,
		"name": name,
		"type": stepType,
		// DSS spells the off switch this way round: the step stays in the list
		// and stops running.
		"enabled": enabled,
		"params":  params,
		// Carried, not read. See the note on versionTag above.
		"runConditionType":    "RUN_IF_STATUS_MATCH",
		"delayBetweenRetries": 10,
		"maxRetriesOnFail":    0,
	}
}

// buildStep is a step that writes flow objects and says which. DSS names the
// list `builds` and each entry's object `itemId`.
func (p *project) buildStep(id, name, mode string, enabled bool, refs ...string) map[string]any {
	items := make([]any, 0, len(refs))
	for _, ref := range refs {
		items = append(items, p.buildItem(ref))
	}
	return scenarioStep(id, name, "build_flowitem", enabled, map[string]any{
		// jobType, not buildMode: that is what a real instance answers with.
		"jobType": mode,
		"builds":  items,
	})
}

// dssObjectTypes are the flow's node types in the words a scenario step uses for
// the same objects. A step that built a saved model and called it a dataset
// would be this demo contradicting the flow it serves.
var dssObjectTypes = map[string]string{
	"COMPUTABLE_DATASET":                "DATASET",
	"COMPUTABLE_FOLDER":                 "MANAGED_FOLDER",
	"COMPUTABLE_SAVED_MODEL":            "SAVED_MODEL",
	"COMPUTABLE_MODEL_EVALUATION_STORE": "MODEL_EVALUATION_STORE",
}

func (p *project) buildItem(ref string) map[string]any {
	objType := dssObjectTypes[p.nodes[ref].Type]
	if objType == "" {
		objType = "DATASET"
	}
	item := map[string]any{"type": objType, "partitionsSpec": ""}
	// The flow spells an object another project owns PROJECTKEY.name; a step
	// carries the two halves apart, and the client puts them back together.
	if key, name, ok := strings.Cut(ref, "."); ok {
		item["projectKey"], item["itemId"] = key, name
		return item
	}
	item["itemId"] = ref
	return item
}

// ref is this project's own name for a generated flow object.
//
// SINISTRES' chains are repeated by -scale, which suffixes every name, so a
// scenario that spelled `kpi_agence` outright would name an object that is not
// in the flow the moment the demo is run at scale 2.
//
// A name that resolves to nothing comes back unchanged rather than dropped: it
// then reaches the flow as a ref the graph does not hold, which is what
// scenarios_test.go looks for. Quietly removing it would turn a typo into a step
// that builds one object less than it says.
func (p *project) ref(base string) string {
	if _, ok := p.nodes[base]; ok {
		return base
	}
	for _, candidate := range p.order {
		rest, ok := strings.CutPrefix(candidate, base+"_")
		if !ok {
			continue
		}
		if _, err := strconv.Atoi(rest); err == nil {
			return candidate
		}
	}
	return base
}

func (p *project) refs(bases ...string) []string {
	out := make([]string, 0, len(bases))
	for _, base := range bases {
		out = append(out, p.ref(base))
	}
	return out
}

// watchItems is what a change trigger watches, in the same {itemId, type} shape
// a build step's objects use — which is what a real instance answers.
func (p *project) watchItems(bases ...string) []any {
	out := make([]any, 0, len(bases))
	for _, base := range bases {
		out = append(out, p.buildItem(p.ref(base)))
	}
	return out
}

// anyOf is a list of strings as a payload carries it. The client reads a JSON
// array, and a []string in a map is not one until it has been through the wire.
func anyOf(items []string) []any {
	out := make([]any, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}
	return out
}

// ---- what the endpoints answer ----

// scenariosJSON is the project's scenario listing.
//
// Every field is copied out of the scenario's own settings rather than held
// beside them, so a save that switches one off shows up here too — the listing
// is where the client reads `active`, and a listing that disagreed with the
// settings would be a bug this demo could never show.
func (p *project) scenariosJSON() string {
	listed := []string{"id", "name", "type", "active", "projectKey", "tags", "versionTag"}
	out := make([]map[string]any, 0, len(p.scenarioOrder))
	for _, id := range p.scenarioOrder {
		entry := map[string]any{}
		for _, field := range listed {
			if v, ok := p.scenarios[id].settings[field]; ok {
				entry[field] = v
			}
		}
		out = append(out, entry)
	}
	payload, _ := json.Marshal(out)
	return string(payload)
}

// scenarioRunCount is how many past runs the demo remembers per scenario.
const scenarioRunCount = 8

// scenarioRunsJSON is a scenario's recent runs, newest first — the order the
// endpoint's name promises.
//
// Deterministic, from the scenario's id: the same demo shows the same history
// twice, so a screenshot of it means something.
func (p *project) scenarioRunsJSON(projectKey, id string, now time.Time) string {
	s := p.scenarios[id]
	hour, minute := scenarioSchedule(s, id)
	period := scenarioPeriod(s)
	out := make([]map[string]any, 0, scenarioRunCount)
	for i := 0; i < scenarioRunCount; i++ {
		r := newRNG(fmt.Sprintf("scenario-run:%s:%d", id, i))
		outcome := "SUCCESS"
		switch n := r.next(10); {
		case n < 1:
			outcome = "FAILED"
		case n < 3:
			outcome = "WARNING"
		}
		if i == 0 && s.lastRunFailed {
			outcome = "FAILED"
		}
		duration := int64(45_000 + r.next(19*60_000))
		if outcome == "FAILED" {
			// A run that failed stopped where it failed, so it cost a fraction
			// of a whole one. A history where the failures took as long as the
			// successes would make a duration chart lie about what went wrong.
			duration /= 3
		}
		at := now.Add(-time.Duration(i) * period)
		if period >= 24*time.Hour {
			// The most recent slot that has actually come round, then one
			// period back per run. Snapping each run to the scenario's hour
			// independently put the newest one in the future whenever that hour
			// had not come round yet — a history reading "à venir · Réussi" —
			// and shifting only that one made it collide with the next.
			last := now.Truncate(24 * time.Hour).
				Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
			if last.After(now) {
				last = last.Add(-period)
			}
			at = last.Add(-time.Duration(i) * period)
		} else {
			at = at.Truncate(time.Hour)
		}
		start := at.UnixMilli()
		out = append(out, map[string]any{
			// DSS names a run after the instant it started, to the millisecond.
			"runId":      runID(start),
			"scenarioId": id,
			"projectKey": projectKey,
			"start":      start,
			"end":        start + duration,
			// The outcome lives under `result`, which is where Dataiku's own
			// client reads it from (ScenarioRun.outcome).
			"result": map[string]any{
				"outcome":       outcome,
				"scenarioRunId": runID(start),
			},
			"trigger": map[string]any{"type": triggerTypeOf(s), "name": id},
		})
	}
	payload, _ := json.Marshal(out)
	return string(payload)
}

func runID(start int64) string {
	return strings.ReplaceAll(
		time.UnixMilli(start).UTC().Format("2006-01-02-15-04-05.000"), ".", "-")
}

// scenarioSchedule is the hour a scenario's runs are placed at: its own, when a
// temporal trigger gives one. A scenario triggered by a dataset change has no
// hour of its own, so it gets one of its own making rather than everybody's
// runs landing at midnight.
func scenarioSchedule(s *scenario, id string) (hour, minute int) {
	for _, raw := range triggersOf(s) {
		params, _ := raw["params"].(map[string]any)
		h, ok := numAt(params, "hour")
		if !ok {
			continue
		}
		m, _ := numAt(params, "minute")
		return h, m
	}
	r := newRNG("scenario-hour:" + id)
	return 5 + r.next(14), 5 * r.next(12)
}

// scenarioPeriod is how far apart a scenario's runs are: its own period, when a
// temporal trigger declares one. A history that put a monthly scenario's eight
// runs on eight consecutive nights would be a demo making up the one thing the
// panel is read for.
//
// A period nobody here understands falls back to a day rather than to nothing —
// this is the demo's own arithmetic, not an answer given to the client about
// what a scenario does.
func scenarioPeriod(s *scenario) time.Duration {
	for _, raw := range triggersOf(s) {
		params, _ := raw["params"].(map[string]any)
		unit, _ := params["frequency"].(string)
		every, ok := numAt(params, "repeatFrequency")
		if !ok || every < 1 {
			every = 1
		}
		switch strings.ToUpper(unit) {
		case "HOURLY":
			return time.Duration(every) * time.Hour
		case "DAILY":
			return time.Duration(every) * 24 * time.Hour
		case "WEEKLY":
			return time.Duration(every) * 7 * 24 * time.Hour
		case "MONTHLY":
			return 30 * 24 * time.Hour
		}
	}
	return 24 * time.Hour
}

func triggerTypeOf(s *scenario) string {
	for _, raw := range triggersOf(s) {
		if t, _ := raw["type"].(string); t != "" {
			return t
		}
	}
	return "manual"
}

func triggersOf(s *scenario) []map[string]any {
	if s == nil {
		return nil
	}
	list, _ := s.settings["triggers"].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if raw, ok := item.(map[string]any); ok {
			out = append(out, raw)
		}
	}
	return out
}

// numAt reads a number out of a payload that may have been through JSON: an
// hour written here as an int comes back from a save as a float64, and the demo
// has to answer the same way before and after one.
func numAt(m map[string]any, key string) (int, bool) {
	switch v := m[key].(type) {
	case int:
		return v, true
	case float64:
		return int(v), true
	}
	return 0, false
}

// hasScript is the demo side of the question the client asks before it fetches a
// payload. Matched on the type rather than on whether a script happens to be
// stored, so a save that empties one still answers instead of 404ing.
func (s *scenario) hasScript() bool {
	t, _ := s.settings["type"].(string)
	t = strings.ToLower(t)
	return strings.Contains(t, "python") || strings.Contains(t, "custom")
}

// servesPayload is whether the payload endpoint answers for this scenario: a
// script-bodied one whose script is not already in its settings. The two
// places are both served, one per scenario, because which one a real instance
// uses has not been read off one yet — and the client has to find the script
// in either without being told.
func (s *scenario) servesPayload() bool {
	if !s.hasScript() {
		return false
	}
	params, _ := s.settings["params"].(map[string]any)
	_, inSettings := params["customScript"]
	return !inSettings
}
