package main

// The deployed copy of the projects.
//
// The flow comparison answers "is what is running over there the project I have
// in front of me", and a demo where both instances hold the same thing answers
// it with "yes" and shows nothing. So the second instance serves the projects as
// they would be a few weeks after a deployment: a step that has since been added
// on design is missing, something nobody cleaned up is still there, a table has
// been re-pointed, a schema has gained a column, and a recipe was rewritten in
// another language.
//
// Every change is made by name and guarded, so this stays a description of the
// drift rather than a second generator that has to be kept in step with the
// first.

import "strings"

// driftedProjects builds the projects again and ages them.
func driftedProjects(scale int) map[string]*project {
	projects := map[string]*project{
		"SINISTRES":    syntheticProject(scale),
		"TARIFICATION": tarificationProject(),
		"RISQUE":       risqueProject(),
	}

	// The automation node runs on its own locals, and here they lag: the date
	// the nightly build closes on is a month behind design's, which only shows
	// by reading the variables on both sides.
	for _, p := range projects {
		p.variables["local"] = map[string]any{"date_arrete": "2026-08-31", "schema_cible": "DKU_PROD"}
	}

	if p := projects["SINISTRES"]; p != nil {
		// A step added on design since the last deployment: over here it does
		// not exist yet.
		p.removeObject("compute_sinistres_par_garantie")
		p.removeObject("sinistres_par_garantie")

		// And one nobody removed when it was dropped from design.
		p.createDataset(map[string]any{
			"name": "export_reglementaire_2024", "type": "Snowflake",
			"params": map[string]any{
				"connection": "snowflake_prod", "catalog": "ANALYTICS",
				"schema": "DKU", "table": "EXPORT_REGLEMENTAIRE_2024",
			},
		}, "")

		// A table that was re-pointed here and never on design — the difference
		// that a flow read side by side never shows.
		repoint(p, "sinistres_scores", map[string]any{
			"connection": "snowflake_rec", "schema": "DKU_REC",
		})

		// And a recipe rewritten since.
		retype(p, "compute_export_bi", "python")
	}

	if p := projects["TARIFICATION"]; p != nil {
		repoint(p, "assiette", map[string]any{"connection": "pg_dwh_old"})

		// A Python script patched on the automation node and never on design:
		// same recipe, same type, other code. The comparison has to read Python
		// as it reads SQL, and this is what says whether it does.
		code := p.payload("compute_modele_tarif")
		p.edited["compute_modele_tarif"] = strings.Replace(code,
			"df = df[df[\"montant_prime\"] > 0]\n",
			"df = df[df[\"montant_prime\"] >= 0]\n# Correctif prod : les primes nulles sont gardées.\n", 1)
	}

	if p := projects["RISQUE"]; p != nil {
		p.removeObject("compute_test_migration")
		p.removeObject("test_migration")
		retype(p, "compute_ratio_solvabilite", "python")
	}

	for _, p := range projects {
		p.settleSchemas()
		p.freshen()
	}

	// Columns last, and that order is the whole of why it works: settleSchemas
	// derives every dataset's schema from the recipe that writes it, so a column
	// removed before it runs is a column it puts straight back.
	trim(projects["SINISTRES"], "portefeuille_tarife", 1)
	trim(projects["TARIFICATION"], "features_temporelles", 2)

	// Scenarios drift differently from flows: nobody rewrites one, it is left in
	// another state. Switched off after an incident, moved into the night window
	// and never moved back, a step nobody removed, one written since and never
	// deployed.
	withScenarios(projects)

	// An automation node runs every scenario as its service account: the drift
	// that is not one, and that the comparison can be told to leave out.
	for _, p := range projects {
		for _, s := range p.scenarios {
			s.settings["runAsUser"] = "svc_dss_prod"
		}
	}

	if p := projects["SINISTRES"]; p != nil {
		// The silent production failure, and the reason a scenario comparison is
		// worth having at all: the nightly build is off here and on over there.
		// Both flows read the same, and nothing has been built for a fortnight.
		setScenarioActive(p, "BUILD_NOCTURNE", false)
	}
	if p := projects["TARIFICATION"]; p != nil {
		setTriggerHour(p, "ALERTE_DERIVE", 5)
		// A threshold tuned on design and never deployed. The two scripts read
		// alike to everything but a line-by-line comparison.
		if s := p.scenarios["ALERTE_DERIVE"]; s != nil {
			s.payload = strings.Replace(s.payload, "SEUIL = 0.08", "SEUIL = 0.05", 1)
		}
	}
	if p := projects["RISQUE"]; p != nil {
		// A step dropped from design since, still running here every month.
		appendStep(p, "BALE_MENSUEL", scenarioStep("s-finrep", "Export FINREP", "exec_sql", true,
			map[string]any{
				"connection": "pg_dwh",
				"sql":        "INSERT INTO dku.finrep SELECT * FROM dku.rwa_credit",
			}))
		// A retention changed on one side only: both steps read "Exécute du
		// SQL", and only the query says they are not the same step.
		setStepParam(p, "BALE_MENSUEL", "s-purge", "sql",
			"DELETE FROM dku.tmp_bale WHERE date_valeur < current_date - 30")
		// And a build eased off after a slow night: from "everything upstream,
		// forced" to "only what is missing".
		setStepParam(p, "BALE_MENSUEL", "s-rwa", "jobType", "RECURSIVE_BUILD")
		// A script held in the settings, eased off on one side: compared as a
		// script, line by line, and not as one long settings string.
		if s := p.scenarios["RECALCUL_RATIOS"]; s != nil {
			custom := s.settings["params"].(map[string]any)["customScript"].(map[string]any)
			custom["script"] = strings.Replace(custom["script"].(string), "RECURSIVE_FORCED_BUILD", "RECURSIVE_BUILD", 1)
		}
		// And one written on design since the deployment, which this instance
		// has never heard of.
		dropScenario(p, "CONTROLES_QUOTIDIENS")
	}

	// The two drifts a column count cannot see, and that the schema comparison
	// exists for: a column that changed type where it stands, and two columns
	// that swapped places. Both leave the schema the same size, so the flow
	// comparison says nothing about them — and a recipe that writes by position
	// cares about the second one more than about a column added at the end.
	retypeColumn(projects["SINISTRES"], "contrats_enrichis", "montant_prime", "string")
	swapColumns(projects["SINISTRES"], "contrats_enrichis", 1, 2)
	return projects
}

// retypeColumn changes one column's type and leaves everything else where it is.
func retypeColumn(p *project, dataset, name, newType string) {
	if p == nil {
		return
	}
	cols := append([]column{}, p.columnsOf(dataset)...)
	for i := range cols {
		if cols[i].Name == name {
			cols[i].Type = newType
			p.schemaOverride[dataset] = cols
			return
		}
	}
}

// swapColumns exchanges two columns of a declared schema.
func swapColumns(p *project, dataset string, i, j int) {
	if p == nil {
		return
	}
	cols := append([]column{}, p.columnsOf(dataset)...)
	if i < 0 || j < 0 || i >= len(cols) || j >= len(cols) {
		return
	}
	cols[i], cols[j] = cols[j], cols[i]
	p.schemaOverride[dataset] = cols
}

// repoint moves a dataset's address without touching anything else.
func repoint(p *project, name string, params map[string]any) {
	if _, ok := p.nodes[name]; !ok {
		return
	}
	over := p.datasetParams[name]
	if over == nil {
		over = map[string]any{}
		p.datasetParams[name] = over
	}
	for k, v := range params {
		over[k] = v
	}
}

// trim drops the last n columns a dataset declares, which is what a schema looks
// like from the far side of a deployment that has not happened yet.
func trim(p *project, name string, n int) {
	if p == nil {
		return
	}
	cols := p.columnsOf(name)
	if len(cols) <= n {
		return
	}
	p.schemaOverride[name] = append([]column{}, cols[:len(cols)-n]...)
}

// retype rewrites a recipe in another language. The payload goes with it: a
// python recipe still serving SQL would be a demo contradicting itself.
func retype(p *project, name, recipeType string) {
	if _, ok := p.recipeTypes[name]; !ok {
		return
	}
	p.recipeTypes[name] = recipeType
	p.recipeKinds[name] = "python"
	n := p.nodes[name]
	n.RecipeType = recipeType
	p.nodes[name] = n
}

// setScenarioActive switches a scenario on or off where it stands.
func setScenarioActive(p *project, id string, active bool) {
	if s := p.scenarios[id]; s != nil {
		s.settings["active"] = active
	}
}

// setTriggerHour moves the hour of a scenario's first temporal trigger, and
// leaves everything else — the period, the minute, the other triggers — alone.
func setTriggerHour(p *project, id string, hour int) {
	s := p.scenarios[id]
	if s == nil {
		return
	}
	for _, raw := range triggersOf(s) {
		params, ok := raw["params"].(map[string]any)
		if !ok {
			continue
		}
		if _, has := numAt(params, "hour"); has {
			params["hour"] = hour
			return
		}
	}
}

// appendStep adds a step at the end of a scenario, which is what a step dropped
// from design looks like from the far side of a deployment.
func appendStep(p *project, id string, added map[string]any) {
	s := p.scenarios[id]
	if s == nil {
		return
	}
	params, ok := s.settings["params"].(map[string]any)
	if !ok {
		return
	}
	steps, _ := params["steps"].([]any)
	params["steps"] = append(steps, added)
}

// setStepParam changes one parameter of one step, found by its id, and leaves
// the rest of the step as it was.
func setStepParam(p *project, id, stepID, key string, value any) {
	s := p.scenarios[id]
	if s == nil {
		return
	}
	params, _ := s.settings["params"].(map[string]any)
	steps, _ := params["steps"].([]any)
	for _, raw := range steps {
		step, _ := raw.(map[string]any)
		if step == nil || step["id"] != stepID {
			continue
		}
		if sp, ok := step["params"].(map[string]any); ok {
			sp[key] = value
		}
		return
	}
}

// dropScenario removes a scenario entirely, for the one that exists on design
// and nowhere else.
func dropScenario(p *project, id string) {
	if _, held := p.scenarios[id]; !held {
		return
	}
	delete(p.scenarios, id)
	kept := p.scenarioOrder[:0]
	for _, other := range p.scenarioOrder {
		if other != id {
			kept = append(kept, other)
		}
	}
	p.scenarioOrder = kept
}
