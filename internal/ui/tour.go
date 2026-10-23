package ui

import (
	"context"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

// The guided tour: a dozen steps that walk someone new through the window on
// one of their own projects rather than on screenshots.
//
// The steps are written here and not in the page because half of each one is
// a choice about the project — which dataset has a lineage worth lighting,
// which recipe has code to open, which table has columns to follow — and the
// other half is saying so when the project has none. The page only places the
// card and waits for the gesture.

// TourStep is one stop of the tour.
//
// Title and Body are French text with two marks the page renders: [Ctrl+K]
// is a chord, drawn as keys; {NAME} is an object of the flow, drawn as a name.
type TourStep struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`

	// Target is what the step points at on the page, as a CSS selector: the
	// union of whichever matches are on screen. Node is an object of the flow
	// instead, by id; OnSelection says the selection, when there is one, is a
	// better thing to point at than Node — the step is about what was picked.
	Target      string `json:"target,omitempty"`
	Node        string `json:"node,omitempty"`
	OnSelection bool   `json:"onSelection,omitempty"`

	// Await is the gesture that moves the tour on, for a step that asks for
	// one: a signal the page sends ("flow", "fit", "select", "lineage"), or
	// "shown:<selector>" / "hidden:<selector>" for a panel that appears or
	// goes. A step without one moves on with its button.
	Await string `json:"await,omitempty"`

	// Missing is why the step cannot be shown on this project. The step is
	// still in the tour, with this in place of its gesture: a feature the
	// project has nothing for is still a feature, and leaving it out would let
	// someone conclude the window cannot do it.
	Missing string `json:"missing,omitempty"`
}

// TourResponse is the tour for one project, or its opening step alone when
// no project is open yet.
type TourResponse struct {
	Project string     `json:"project,omitempty"`
	Steps   []TourStep `json:"steps"`
}

// openStep is the one step that needs no project: choosing one.
var openStep = TourStep{
	ID:     "open",
	Title:  "Ouvrir un projet",
	Body:   "Tout part du flow d'un projet. Cherchez-en un ici, ou choisissez-le dans la liste : un clic, ou [↑] [↓] puis [Entrée].",
	Target: "#home-search",
	Await:  "flow",
}

func (s *Server) handleTour(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	projectKey := strings.TrimSpace(q.Get("project"))
	if projectKey == "" {
		writeJSON(w, http.StatusOK, TourResponse{Steps: []TourStep{openStep}})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	key := client.Instance().Name + "/" + projectKey

	// The tour starts on a flow already on screen, so its graph is in the cache
	// whatever its age: which object makes a good example does not go stale in
	// a minute the way a build state does.
	graph := s.graphForNames(key)
	if graph == nil {
		writeJSON(w, http.StatusConflict, errorResponse{Error: "Le flow de ce projet n'est pas encore lu : ouvrez-le avant la visite."})
		return
	}

	// The schemas are read with the flow and kept a minute; past that they are
	// read again, since the column step is the one choice they decide.
	var schemas []dss.DatasetSchema
	var schemaErr error
	if hit := s.columnsForNames(key); hit != nil {
		schemas = hit.payload.Datasets
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		start := time.Now()
		schemas, schemaErr = client.Schemas(ctx, projectKey)
		if schemaErr != nil {
			log.Printf("ui: schémas de %s indisponibles pour la visite: %v", key, schemaErr)
		} else {
			s.storeColumns(key, projectKey, client.Instance().Name, schemas, time.Since(start).Milliseconds())
		}
	}

	writeJSON(w, http.StatusOK, TourResponse{Project: projectKey, Steps: planTour(graph, schemas, schemaErr)})
}

// columnsForNames is the column index kept for a project, however old: like
// graphForNames, for a question its age does not spoil.
func (s *Server) columnsForNames(key string) *cachedColumns {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	return s.columns[key]
}

// planTour writes the tour for one project: the steps, and the objects they
// point at.
func planTour(g *model.Graph, schemas []dss.DatasetSchema, schemaErr error) []TourStep {
	reach := newReach(g)
	example := lineageExample(g, reach)
	recipe := recipeExample(g, reach, example)
	columns, columnsWhy := columnsExample(g, schemas, schemaErr, example)

	steps := []TourStep{
		{
			ID:    "canvas",
			Title: "Le flow du projet",
			Body:  "Il se lit de gauche à droite, dans l'ordre où tout se calcule. De loin, ce sont ses zones ; la molette zoome jusqu'aux datasets et aux recipes, un glisser déplace. Appuyez sur [F] pour tout remettre à l'écran.",
			Await: "fit",
		},
	}

	sel := TourStep{ID: "select", Title: "Choisir un objet", Await: "select"}
	switch {
	case len(g.Nodes) == 0:
		sel.Body = "Un clic sélectionne un objet : ce qu'il lit et ce qui le lit restent allumés, le reste s'efface."
		sel.Missing = "Ce projet est vide : il n'a encore rien à sélectionner."
	case example == "":
		sel.Body = "Un clic sélectionne un objet : ce qu'il lit et ce qui le lit restent allumés, le reste s'efface."
		sel.Missing = "Ce projet n'a aucun dataset à lui : cliquez sur n'importe quelle carte."
	default:
		sel.Node = example
		sel.Body = "Cliquez sur " + nameMark(g, example) + ". Ce qu'il lit et ce qui le lit restent allumés, le reste s'efface : c'est son lineage."
	}
	lineage := TourStep{
		ID:          "lineage",
		Title:       "Cadrer le lineage",
		Body:        "[L] ajuste l'écran à tout ce que la sélection allume, [I] l'isole dans une mise en page à lui. La pastille en bas dit toujours ce qui est allumé.",
		Node:        example,
		OnSelection: true,
		Await:       "lineage",
	}
	if len(g.Nodes) == 0 {
		lineage.Missing = sel.Missing
	}
	steps = append(steps, sel,
		TourStep{
			ID:     "inspector",
			Title:  "L'inspecteur",
			Body:   "Ce que DSS dit de l'objet, sans rien ouvrir : où il vit, son dernier build, sa zone, ses colonnes. [B] le construit, [Maj+B] construit d'abord ce qui manque en amont.",
			Target: "#inspector",
		},
		lineage,
	)

	col := TourStep{ID: "columns", Title: "Suivre les colonnes", Await: "shown:#columns"}
	if columns == "" {
		col.Body = "[Maj+L] ouvre le lineage des colonnes d'un dataset : d'où vient chacune, par quelle recipe."
		col.Missing = columnsWhy
	} else {
		col.Node = columns
		col.Body = "Sélectionnez " + nameMark(g, columns) + " et appuyez sur [Maj+L] : chacune de ses colonnes, d'où elle vient et par quelle recipe. Ce que la lecture du SQL n'a pas pu trancher est dit, pas deviné."
	}
	steps = append(steps, col)
	if columns != "" {
		steps = append(steps, TourStep{
			ID:     "columns-out",
			Title:  "Revenir au flow",
			Body:   "Survolez une colonne pour lire son chemin, puis [Échap] pour revenir au flow, sur le même dataset.",
			Target: "#lineage-pill",
			Await:  "hidden:#columns",
		})
	}

	edit := TourStep{ID: "edit", Title: "Ouvrir le code", Await: "shown:#editor"}
	if recipe == "" {
		edit.Body = "[E] ouvre le code de la recipe sélectionnée."
		edit.Missing = "Ce projet n'a aucune recipe de code : l'éditeur n'a rien à y montrer."
	} else {
		edit.Node = recipe
		edit.Body = "Sélectionnez " + nameMark(g, recipe) + " et appuyez sur [E]."
	}
	steps = append(steps, edit)
	if recipe != "" {
		steps = append(steps, TourStep{
			ID:     "editor",
			Title:  "L'éditeur",
			Body:   "Le code est coloré, complété, et le SQL vérifié au fil de la frappe. [Ctrl+Entrée] montre le résultat de la requête, [Ctrl+S] enregistre dans DSS — jamais tout seul. [Échap] referme.",
			Target: "#editor",
			Await:  "hidden:#editor",
		})
	}

	return append(steps,
		TourStep{
			ID:     "palette",
			Title:  "Tout chercher",
			Body:   "[Ctrl+K] ouvre la palette : un objet, une colonne, un projet, un scénario, du code ou une commande. Chaque commande y montre son raccourci.",
			Target: "#search-btn",
			Await:  "shown:#palette",
		},
		TourStep{
			ID:    "palette-kinds",
			Title: "Chercher par type",
			Body:  "Tapez [:] puis un nom de colonne pour trouver les datasets qui la portent, [$] pour chercher dans le code de toute l'instance. [Tab] passe d'un type à l'autre, [Échap] referme.",
			// The whole palette rather than its row of types: a card laid
			// beside the row covers the results it is about.
			Target: "#palette .palette-inner",
			Await:  "hidden:#palette",
		},
		TourStep{
			ID:     "project",
			Title:  "Le reste du projet",
			Body:   "Dans la barre : comparer à une autre instance, les durées des builds, les changements récents [H], les scénarios [A]. [V] ouvre les variables du projet, [Q] la console SQL.",
			Target: "#compare-btn, #timing-btn, #changes-btn, #scenarios-btn",
		},
		TourStep{
			ID:     "end",
			Title:  "Vous avez fait le tour",
			Body:   "Tous les raccourcis sont derrière ce bouton [Ctrl+Maj+?], et cette visite aussi, pour la refaire sur un autre projet.",
			Target: "#shortcuts-btn",
		},
	)
}

// nameMark is an object's name as the step text marks it.
func nameMark(g *model.Graph, id string) string {
	n, _ := g.Node(id)
	name := n.Name
	if name == "" {
		name = id
	}
	return "{" + name + "}"
}

// reach places every object on the project's chains: how many steps the
// longest path to it takes (up), and the longest path from it (down).
//
// Not how many objects its lineage holds, which is what a click lights and
// would be the exact measure: counting that for every dataset is a walk of
// the flow per dataset, three quarters of a second on ten thousand objects,
// to choose one example. The depths come out of one pass in topological order
// and pick the same kind of object — the middle of a long chain.
type reach struct {
	up, down   []int
	succ, pred [][]int
}

func newReach(g *model.Graph) *reach {
	n := len(g.Nodes)
	r := &reach{succ: g.Successors(), pred: g.Predecessors(), up: make([]int, n), down: make([]int, n)}
	// Kahn's order. An object on a cycle — DSS does not forbid one through a
	// foreign proxy — never comes out of it and keeps depths of zero, which
	// only makes it a worse example.
	in := make([]int, n)
	for i := range r.pred {
		in[i] = len(r.pred[i])
	}
	order := make([]int, 0, n)
	for i := range in {
		if in[i] == 0 {
			order = append(order, i)
		}
	}
	for k := 0; k < len(order); k++ {
		i := order[k]
		for _, j := range r.succ[i] {
			r.up[j] = max(r.up[j], r.up[i]+1)
			if in[j]--; in[j] == 0 {
				order = append(order, j)
			}
		}
	}
	for k := len(order) - 1; k >= 0; k-- {
		i := order[k]
		for _, j := range r.succ[i] {
			r.down[i] = max(r.down[i], r.down[j]+1)
		}
	}
	return r
}

// lineage is the set of objects upstream and downstream of i.
func (r *reach) lineage(i int) map[int]bool {
	out := map[int]bool{i: true}
	for _, adj := range [][][]int{r.pred, r.succ} {
		stack := []int{i}
		for len(stack) > 0 {
			k := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, j := range adj[k] {
				if !out[j] {
					out[j] = true
					stack = append(stack, j)
				}
			}
		}
	}
	return out
}

// lineageExample is the dataset whose lineage best shows what a lineage is:
// one in the middle of a chain, with as much upstream as downstream. A source
// table lights only what follows it and a final output only what precedes it,
// which shows half the idea; the middle of the longest chain shows both. Of
// two in the same place, the one with more around it: its lineage is wider.
func lineageExample(g *model.Graph, r *reach) string {
	type rank struct{ lo, sum, degree int }
	better := func(a, b rank) int {
		switch {
		case a.lo != b.lo:
			return a.lo - b.lo
		case a.sum != b.sum:
			return a.sum - b.sum
		}
		return a.degree - b.degree
	}
	best, bestRank := -1, rank{}
	for i, n := range g.Nodes {
		if n.Kind != model.KindDataset || n.Foreign() {
			continue
		}
		k := rank{min(r.up[i], r.down[i]), r.up[i] + r.down[i], len(r.pred[i]) + len(r.succ[i])}
		if c := better(k, bestRank); best < 0 || c > 0 || (c == 0 && n.Name < g.Nodes[best].Name) {
			best, bestRank = i, k
		}
	}
	if best < 0 {
		return ""
	}
	return g.Nodes[best].ID
}

// recipeExample is a recipe whose code the editor can open: SQL first, since
// it is what the editor does most for — completion, the linter, the result —
// and one in the lineage just lit before one elsewhere, so the view does not
// jump across the project between two steps.
func recipeExample(g *model.Graph, r *reach, near string) string {
	var lit map[int]bool
	if i := g.Index(near); i >= 0 {
		lit = r.lineage(i)
	}
	type cand struct {
		i        int
		sql, lit bool
	}
	var cands []cand
	for i, n := range g.Nodes {
		if n.Kind != model.KindRecipe || n.Foreign() || !dss.IsCodeRecipe(n.SubType) {
			continue
		}
		cands = append(cands, cand{i, strings.Contains(strings.ToLower(n.SubType), "sql"), lit[i]})
	}
	if len(cands) == 0 {
		return ""
	}
	sort.SliceStable(cands, func(a, b int) bool {
		x, y := cands[a], cands[b]
		if x.sql != y.sql {
			return x.sql
		}
		if x.lit != y.lit {
			return x.lit
		}
		return g.Nodes[x.i].Name < g.Nodes[y.i].Name
	})
	return g.Nodes[cands[0].i].ID
}

// columnsExample is a dataset whose column lineage has something to follow:
// it has a schema, and so does a dataset on the other side of a recipe. The
// lineage example is kept when it qualifies — it is already selected, and the
// step is then a single key. Otherwise the dataset with the most such
// neighbours, those written by SQL first: a SQL recipe is what the column
// lineage reads expressions from.
//
// The second value is why there is none, when there is none.
func columnsExample(g *model.Graph, schemas []dss.DatasetSchema, schemaErr error, prefer string) (string, string) {
	if schemaErr != nil {
		return "", "Les schémas de ce projet n'ont pas pu être lus : " + schemaErr.Error()
	}
	hasCols := make(map[string]bool, len(schemas))
	for _, d := range schemas {
		if len(d.Columns) > 0 {
			hasCols[d.Name] = true
		}
	}
	if len(hasCols) == 0 {
		return "", "Aucun dataset de ce projet n'a de schéma connu : le lineage des colonnes n'a rien à suivre."
	}
	succ, pred := g.Successors(), g.Predecessors()
	// neighbours counts the datasets with a schema one recipe away, and
	// whether one of those recipes is SQL.
	neighbours := func(i int) (n int, sql bool) {
		for _, adj := range [][][]int{pred, succ} {
			for _, rec := range adj[i] {
				if g.Nodes[rec].Kind != model.KindRecipe {
					continue
				}
				if strings.Contains(strings.ToLower(g.Nodes[rec].SubType), "sql") {
					sql = true
				}
				for _, side := range [][][]int{pred, succ} {
					for _, d := range side[rec] {
						if d != i && hasCols[g.Nodes[d].Name] {
							n++
						}
					}
				}
			}
		}
		return n, sql
	}
	if i := g.Index(prefer); i >= 0 && hasCols[g.Nodes[i].Name] {
		if n, _ := neighbours(i); n > 0 {
			return prefer, ""
		}
	}
	best, bestN, bestSQL := -1, 0, false
	for i, node := range g.Nodes {
		if node.Kind != model.KindDataset || node.Foreign() || !hasCols[node.Name] {
			continue
		}
		n, sql := neighbours(i)
		if n == 0 {
			continue
		}
		better := best < 0 || (sql && !bestSQL) ||
			(sql == bestSQL && (n > bestN || (n == bestN && node.Name < g.Nodes[best].Name)))
		if better {
			best, bestN, bestSQL = i, n, sql
		}
	}
	if best < 0 {
		return "", "Aucun dataset de ce projet n'a de schéma de part et d'autre d'une recipe : le lineage des colonnes n'a rien à relier."
	}
	return g.Nodes[best].ID, ""
}
