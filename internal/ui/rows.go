package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"dku/internal/dss"
)

// A dataset's rows: read, counted, and compared with another instance's.
//
// Every read decides here where it goes. A table on a database this client
// can write SQL for is asked directly — through DSS's query API, on the
// dataset's own connection — whenever the question is one the database
// answers better: a filter, an order, a draw at random. Everything else, and
// anything the database path refuses or fails on, goes through DSS's data
// endpoint, and the answer says which one it was and why.

// rowsError is a refusal with the status it is answered with.
type rowsError struct {
	status int
	msg    string
	hint   string
}

func (e *rowsError) Error() string { return e.msg }

func writeRowsError(w http.ResponseWriter, err error) {
	if re, ok := err.(*rowsError); ok {
		writeJSON(w, re.status, errorResponse{Error: re.msg, Hint: re.hint})
		return
	}
	writeError(w, err)
}

// datasetSource is what a read of a dataset needs to know about it.
type datasetSource struct {
	schema []dss.Column
	plan   *dss.TablePlan
	why    string // why plan is nil

	// fromTable says the definition declares no schema and the columns were
	// read from the table itself; noSchema, that it declares none and they
	// could not be (why says why).
	fromTable bool
	noSchema  string
}

func (s *Server) datasetSource(ctx context.Context, client *dss.Client, project, name string) (*datasetSource, error) {
	def, err := client.Dataset(ctx, project, name)
	if err != nil {
		return nil, err
	}
	src := &datasetSource{schema: dss.SchemaOf(def)}
	vars, err := s.variableSources(ctx, client, project, false)
	if err != nil {
		// Without the variables a table name with ${…} in it cannot be
		// written; one without any still can, and PlanTable says which.
		vars = cachedVars{src: dss.VarSources{Project: project}}
	}
	src.plan, src.why = dss.PlanTable(def, vars.src)
	// A table pointed at and never built has no schema in DSS, and DSS's data
	// endpoint reads through that schema: it gave nothing. The table knows its
	// columns, so it is asked.
	if len(src.schema) == 0 {
		if src.plan == nil {
			src.noSchema = src.why
		} else if cols, err := client.TableColumns(ctx, project, src.plan); err != nil {
			src.noSchema = "la table n'a pas pu être interrogée : " + dssMessage(err)
		} else {
			src.schema, src.fromTable = cols, true
		}
	}
	return src, nil
}

// readRows reads a dataset as spec asks, from the database when that is
// the better place and possible, from DSS otherwise.
func (s *Server) readRows(ctx context.Context, client *dss.Client, project, name string, spec dss.ReadSpec) (*dss.DatasetRead, error) {
	src, err := s.datasetSource(ctx, client, project, name)
	if err != nil {
		return nil, err
	}
	return s.readFrom(ctx, client, project, name, src, spec)
}

func (s *Server) readFrom(ctx context.Context, client *dss.Client, project, name string, src *datasetSource, spec dss.ReadSpec) (*dss.DatasetRead, error) {
	// A term that does not fit the schema is refused before anything is sent,
	// so that it reads as what it is rather than as DSS failing.
	if _, err := dss.FilterFormula(spec.Filter, src.schema); err != nil {
		return nil, &rowsError{status: http.StatusBadRequest, msg: err.Error()}
	}
	if spec.Sort != nil && !hasColumn(src.schema, spec.Sort.Column) {
		return nil, &rowsError{status: http.StatusBadRequest, msg: "la colonne " + spec.Sort.Column + " n'est pas dans le schéma du dataset"}
	}
	for _, c := range spec.Columns {
		if !hasColumn(src.schema, c) {
			return nil, &rowsError{status: http.StatusBadRequest, msg: "la colonne " + c + " n'est pas dans le schéma du dataset"}
		}
	}

	// Without a schema in DSS, its data endpoint has nothing to read through:
	// the table is the only place the rows can come from.
	wantsDB := len(spec.Filter) > 0 || spec.Sort != nil || spec.Random || src.fromTable
	// A connection read directly is read directly for everything, the first
	// rows included: that is what was set up, and DSS's data endpoint would
	// read the same table through other rights.
	if src.plan != nil && client.DirectName(src.plan.Target) != "" {
		wantsDB = true
	}
	fallback := ""
	refusedKey := ""
	if src.plan != nil {
		refusedKey = client.Instance().Name + "/" + src.plan.Target.Connection
		if why, ok := s.sqlRefused.Load(refusedKey); ok && wantsDB {
			fallback = why.(string)
		}
	}
	if src.plan != nil && wantsDB && fallback == "" {
		res, err := client.DatasetTableSample(ctx, project, src.plan, dss.SampleLimit, spec)
		if err == nil {
			if src.fromTable {
				res.Notes = append([]string{noSchemaNote}, res.Notes...)
			}
			return res, nil
		}
		if dss.IsForbidden(err) {
			fallback = "la clé n'a pas le droit d'interroger la connexion " + src.plan.Target.Connection
			s.sqlRefused.Store(refusedKey, fallback)
		} else {
			fallback = "la base n'a pas pu être interrogée directement : " + dssMessage(err)
		}
		log.Printf("ui: lecture directe de %s/%s refusée, lue par DSS: %v", project, name, err)
	} else if src.plan == nil && wantsDB {
		fallback = src.why
	}

	// Through DSS: it does not sort, and whether it applies its sampling
	// before or after its filter is not documented — the two together would
	// be rows nobody could describe.
	dssSpec := spec
	dssSpec.Sort = nil
	if spec.Random && len(spec.Filter) > 0 {
		return nil, &rowsError{status: http.StatusUnprocessableEntity,
			msg: "Tirage au hasard et filtre ensemble : seulement quand la base peut être interrogée directement (" + fallback + ")."}
	}
	res, err := client.DatasetSample(ctx, project, name, src.schema, dss.SampleLimit, dssSpec)
	if err != nil {
		if len(src.schema) == 0 {
			return nil, &rowsError{status: http.StatusUnprocessableEntity, msg: "Ce dataset n'a pas de schéma dans DSS — il n'a jamais été calculé — et sa table ne s'est pas laissé lire directement (" +
				firstNonEmptyStr(src.noSchema, fallback) + ") : DSS n'en lit pas les lignes (" + dssMessage(err) + "). Calculer le schéma depuis la recipe qui l'écrit, ou dans DSS, le rendra lisible."}
		}
		return nil, err
	}
	if len(src.schema) == 0 && len(res.Columns) > 0 {
		res.Notes = append([]string{"Ce dataset n'a pas de schéma dans DSS : les colonnes sont celles que DSS a rendues avec les lignes, sans leur type."}, res.Notes...)
	}
	res.Source.Fallback = fallback
	if client.HasDirect() {
		switch {
		case src.plan == nil:
			res.Source.Why = src.why
		case fallback != "":
			res.Source.Why = fallback
		default:
			res.Source.Why = "la connexion " + src.plan.Target.Connection + " n'est pas dans les réglages de lecture directe"
		}
	}
	res.Queryable = src.plan != nil && fallback == ""
	if src.plan == nil {
		res.QueryNote = src.why
	} else if fallback != "" {
		res.QueryNote = fallback
	}
	if spec.Sort != nil {
		res.Notes = append([]string{"Le tri n'a pas pu être fait par la base (" + fallback + ") : ce sont les lignes lues qui sont triées, à l'écran."}, res.Notes...)
	}
	return res, nil
}

// noSchemaNote heads a read of a dataset whose schema was never computed.
const noSchemaNote = "Ce dataset n'a pas de schéma dans DSS (jamais calculé) : les colonnes et les lignes viennent directement de la table."

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func hasColumn(schema []dss.Column, name string) bool {
	for _, c := range schema {
		if c.Name == name {
			return true
		}
	}
	return false
}

// readSpecOf reads the spec a page sends: JSON in the `spec` parameter.
func readSpecOf(r *http.Request) (dss.ReadSpec, error) {
	var spec dss.ReadSpec
	if raw := r.URL.Query().Get("spec"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &spec); err != nil {
			return spec, &rowsError{status: http.StatusBadRequest, msg: "lecture illisible : " + err.Error()}
		}
	}
	return spec, nil
}

func (s *Server) handleDatasetData(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	name := strings.TrimSpace(q.Get("name"))
	if project == "" || name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et name requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	spec, err := readSpecOf(r)
	if err != nil {
		writeRowsError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	res, err := s.readRows(ctx, client, project, name, spec)
	if err != nil {
		writeRowsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// CountResponse is how many rows pass a filter, counted by the database.
type CountResponse struct {
	Count int64  `json:"count"`
	SQL   string `json:"sql"`
}

// handleDatasetCount counts the rows of a dataset — those that pass the
// filter — in its database. Only there: DSS's data endpoint would have to
// stream the whole dataset to count it, and its own record count is a metric
// computed at some point in the past, which is another answer.
func (s *Server) handleDatasetCount(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	name := strings.TrimSpace(q.Get("name"))
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	spec, err := readSpecOf(r)
	if err != nil {
		writeRowsError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	src, err := s.datasetSource(ctx, client, project, name)
	if err != nil {
		writeError(w, err)
		return
	}
	if src.plan == nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: "Comptage impossible : " + src.why + "."})
		return
	}
	if _, err := dss.FilterFormula(spec.Filter, src.schema); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	n, sql, err := client.TableCount(ctx, project, src.plan, spec.Filter)
	if err != nil {
		if dss.IsForbidden(err) {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "Le comptage a échoué : " + dssMessage(err), Hint: sql})
		return
	}
	writeJSON(w, http.StatusOK, &CountResponse{Count: n, SQL: sql})
}

// DataDiffResponse is a dataset's rows compared on two instances.
type DataDiffResponse struct {
	*dss.DataDiff
	Here       string            `json:"here"`
	There      string            `json:"there"`
	Summary    string            `json:"summary"`
	Candidates []string          `json:"candidates"`
	Sources    [2]dss.ReadSource `json:"sources"`
	Notes      []string          `json:"notes,omitempty"`
}

// handleDataDiff reads the same rows of one dataset on two instances and
// matches them by key. The rows read on one side only are then asked of the
// other directly, so that « absente » is said only of a row the other side,
// asked, did not have.
func (s *Server) handleDataDiff(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	name := strings.TrimSpace(q.Get("name"))
	against := strings.TrimSpace(q.Get("against"))
	if project == "" || name == "" || against == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, name et against requis"})
		return
	}
	here, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	there, err := s.client(against)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	spec, err := readSpecOf(r)
	if err != nil {
		writeRowsError(w, err)
		return
	}
	// The comparison is of rows, not of what is on screen: every column, and
	// neither a draw at random — two draws are two different sets — nor a
	// chosen order, which the key replaces.
	spec.Columns, spec.Random, spec.Sort = nil, false, nil
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()

	// Each step reads both instances at once: they are two different
	// servers, and every step waits on the slower of the two anyway.
	var hereSrc, thereSrc *datasetSource
	var thereErr error
	both(func() { hereSrc, err = s.datasetSource(ctx, here, project, name) },
		func() { thereSrc, thereErr = s.datasetSource(ctx, there, project, name) })
	if err != nil {
		writeError(w, err)
		return
	}
	if err := thereErr; err != nil {
		if dss.IsNotFound(err) {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "le dataset " + name + " est introuvable sur " + there.Instance().Name})
			return
		}
		writeError(w, err)
		return
	}

	key := strings.TrimSpace(q.Get("key"))
	// Sorted by the key on both sides when both databases can be asked: the
	// two reads then cover the same keys, and few need asking twice.
	read := func(client *dss.Client, src *datasetSource, sortKey string) (*dss.DatasetRead, error) {
		sp := spec
		if sortKey != "" && src.plan != nil && hereSrc.plan != nil && thereSrc.plan != nil {
			sp.Sort = &dss.SortKey{Column: sortKey}
		}
		res, err := s.readFrom(ctx, client, project, name, src, sp)
		if err == nil && sp.Sort != nil && res.Sorted == nil {
			// One side could not sort after all: its first rows are not the
			// same as the other side's, and the lookups cover the difference.
			res.Notes = res.Notes[1:]
		}
		return res, err
	}
	var hereRows, thereRows *dss.DatasetRead
	readBoth := func() error {
		var hereErr error
		both(func() { hereRows, hereErr = read(here, hereSrc, key) },
			func() { thereRows, thereErr = read(there, thereSrc, key) })
		if hereErr != nil {
			return hereErr
		}
		if thereErr != nil {
			return fmt.Errorf("%s : %w", there.Instance().Name, thereErr)
		}
		return nil
	}
	if key != "" {
		if !hasColumn(hereSrc.schema, key) || !hasColumn(thereSrc.schema, key) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "la clé " + key + " n'est pas une colonne des deux côtés"})
			return
		}
		if err := readBoth(); err != nil {
			writeRowsError(w, err)
			return
		}
	} else {
		// The key is chosen from what this side's rows show, so this side
		// is read first; the reads by the key follow, on both at once.
		if hereRows, err = read(here, hereSrc, ""); err != nil {
			writeRowsError(w, err)
			return
		}
	}
	candidates := dss.KeyCandidates(hereRows.DataSample)
	if key == "" {
		if len(candidates) == 0 {
			writeJSON(w, http.StatusUnprocessableEntity, errorResponse{
				Error: "Aucune colonne n'identifie les lignes lues (toujours remplie, jamais deux fois la même valeur) : choisir une clé.",
			})
			return
		}
		key = candidates[0]
		if !hasColumn(thereSrc.schema, key) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "la clé " + key + " n'est pas une colonne sur " + there.Instance().Name + " : en choisir une autre"})
			return
		}
		if hereSrc.plan != nil && thereSrc.plan != nil {
			err = readBoth()
		} else {
			thereRows, err = read(there, thereSrc, key)
			if err != nil {
				err = fmt.Errorf("%s : %w", there.Instance().Name, err)
			}
		}
		if err != nil {
			writeRowsError(w, err)
			return
		}
	}

	hh, hr := headerOf(hereRows.DataSample), hereRows.Rows
	th, tr := headerOf(thereRows.DataSample), thereRows.Rows
	askThere, askHere, err := dss.MissingKeys(hh, hr, th, tr, key)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}
	// The lookups: unfiltered, since a row that fails the filter on one side
	// only is a row that changed, not one that is missing.
	lookup := func(client *dss.Client, src *datasetSource, keys []string) ([]string, [][]string, bool) {
		if len(keys) == 0 {
			return nil, nil, true
		}
		res, err := s.readFrom(ctx, client, project, name, src, dss.ReadSpec{Filter: []dss.FilterTerm{{Column: key, Op: "in", Values: keys}}})
		if err != nil || (res.Filter != nil && res.Filter.Ignored > 0) || res.More {
			log.Printf("ui: recherche des clés de %s/%s sur %s impossible: %v", project, name, client.Instance().Name, err)
			return nil, nil, false
		}
		return headerOf(res.DataSample), res.Rows, true
	}
	var lh, lh2 []string
	var lr, lr2 [][]string
	var okThere, okHere bool
	both(func() { lh, lr, okThere = lookup(there, thereSrc, askThere) },
		func() { lh2, lr2, okHere = lookup(here, hereSrc, askHere) })
	if okThere && lh != nil {
		tr = append(tr, reorder(lh, lr, th)...)
	}
	if okHere && lh2 != nil {
		hr = append(hr, reorder(lh2, lr2, hh)...)
	}
	diff, err := dss.CompareRows(hh, hr, th, tr, key, hereSrc.schema, okHere, okThere)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}
	var notes []string
	if !okThere || !okHere {
		notes = append(notes, "Les lignes lues d'un seul côté n'ont pas pu être cherchées de l'autre : elles restent non vérifiées.")
	}
	if len(hereRows.Cut) > 0 || len(thereRows.Cut) > 0 {
		notes = append(notes, "Les valeurs coupées à l'affichage sont comparées sur leur début seulement.")
	}
	if len(spec.Filter) > 0 {
		notes = append(notes, "Les lignes comparées sont celles qui passent le filtre ; une ligne qui ne le passe plus que d'un côté apparaît comme modifiée.")
	}
	writeJSON(w, http.StatusOK, &DataDiffResponse{
		DataDiff:   diff,
		Here:       here.Instance().Name,
		There:      there.Instance().Name,
		Summary:    diff.Summary(here.Instance().Name, there.Instance().Name),
		Candidates: candidates,
		Sources:    [2]dss.ReadSource{hereRows.Source, thereRows.Source},
		Notes:      notes,
	})
}

// both runs two reads at once and waits for the two.
func both(a, b func()) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		b()
	}()
	a()
	wg.Wait()
}

func headerOf(s *dss.DataSample) []string {
	out := make([]string, len(s.Columns))
	for i, c := range s.Columns {
		out[i] = c.Name
	}
	return out
}

// reorder puts rows read under one header into another's column order.
func reorder(from []string, rows [][]string, to []string) [][]string {
	pos := map[string]int{}
	for i, h := range from {
		pos[h] = i
	}
	out := make([][]string, len(rows))
	for r, row := range rows {
		rec := make([]string, len(to))
		for j, h := range to {
			if i, ok := pos[h]; ok && i < len(row) {
				rec[j] = row[i]
			}
		}
		out[r] = rec
	}
	return out
}
