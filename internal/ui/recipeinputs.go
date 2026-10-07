package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

// inputsRequest changes what a recipe reads.
type inputsRequest struct {
	Instance string   `json:"instance"`
	Project  string   `json:"project"`
	Name     string   `json:"name"`
	Add      []string `json:"add"`
	Remove   []string `json:"remove"`
}

// InputsResponse is the recipe's inputs once written, and what the change
// leaves to do by hand.
type InputsResponse struct {
	Inputs []string `json:"inputs"`
	// Notes say what the write did not do: the code of a code recipe is not
	// rewritten, and a dataset added is not read until the code reads it.
	Notes []string `json:"notes,omitempty"`
}

// handleRecipeInputs adds and removes a recipe's inputs. The write is the
// recipe as just read, with only its inputs block changed.
func (s *Server) handleRecipeInputs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body inputsRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project, body.Name = strings.TrimSpace(body.Project), strings.TrimSpace(body.Name)
	if body.Project == "" || body.Name == "" || len(body.Add)+len(body.Remove) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project, name et add ou remove requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if inst := client.Instance(); !inst.Writable() {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: fmt.Sprintf("L'instance %s est en lecture seule (rôle %s).", inst.Name, inst.Role)})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// An input read downstream of the recipe would make the flow a loop.
	// Checked on the graph, which this window has almost always just loaded.
	if graph, err := s.graphFor(ctx, client, body.Project); err == nil {
		if loop := downstreamOf(graph, body.Name, body.Add); loop != "" {
			writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: loop + " est en aval de " + body.Name + " : le lire ferait une boucle dans le flow."})
			return
		}
	}

	current, err := client.Recipe(ctx, body.Project, body.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	changed, err := dss.EditRecipeInputs(current.Recipe, body.Add, body.Remove)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}
	resp := &InputsResponse{Inputs: dss.RecipeInputs(current.Recipe)}
	if !changed {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if err := client.SaveRecipe(ctx, body.Project, body.Name, current); err != nil {
		writeError(w, err)
		return
	}
	// The flow's shape changed: an edge more or less.
	s.forget(client.Instance().Name + "/" + body.Project)
	resp.Notes = codeNotes(current, body.Add, body.Remove)
	writeJSON(w, http.StatusOK, resp)
}

// downstreamOf names the first of refs that the recipe reaches, "" when none.
func downstreamOf(g *model.Graph, recipe string, refs []string) string {
	next := map[string][]string{}
	for _, e := range g.Edges {
		next[e.From] = append(next[e.From], e.To)
	}
	seen := map[string]bool{}
	stack := []string{recipe}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, m := range next[n] {
			if !seen[m] {
				seen[m] = true
				stack = append(stack, m)
			}
		}
	}
	for _, r := range refs {
		if seen[r] {
			return r
		}
	}
	return ""
}

// codeNotes says what an input change leaves in the code. Only for a code
// recipe, and only as a reading of the text: the dataset's name appearing in
// the code or not, which is what a person would search for — never a claim
// about what the code does with it.
func codeNotes(rp *dss.RecipeAndPayload, add, remove []string) []string {
	if !dss.IsCodeRecipe(rp.Type()) {
		return nil
	}
	code := strings.ToLower(rp.Payload)
	var notes []string
	for _, a := range add {
		if !strings.Contains(code, strings.ToLower(bare(a))) {
			notes = append(notes, fmt.Sprintf("%s est une entrée, mais son nom n'apparaît pas dans le code : il reste à l'y lire.", a))
		}
	}
	for _, r := range remove {
		if strings.Contains(code, strings.ToLower(bare(r))) {
			notes = append(notes, fmt.Sprintf("%s n'est plus une entrée, mais son nom apparaît toujours dans le code.", r))
		}
	}
	return notes
}

func bare(ref string) string {
	if i := strings.LastIndex(ref, "."); i >= 0 {
		return ref[i+1:]
	}
	return ref
}
