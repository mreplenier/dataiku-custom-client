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

// driftedProjects builds the projects again and ages them.
func driftedProjects(scale int) map[string]*project {
	projects := map[string]*project{
		"SINISTRES":    syntheticProject(scale),
		"TARIFICATION": tarificationProject(),
		"RISQUE":       risqueProject(),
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
	return projects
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
