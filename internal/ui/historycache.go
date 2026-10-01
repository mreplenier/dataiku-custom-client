package ui

// Each project's history, read in the background as soon as its flow is, so
// that the Historique tab opens on an answer rather than on a second of
// reading.
//
// The project's log names no files — a commit is an author, a message and a
// date — so an object's commits are only found by asking the log filtered on
// each of its files: two requests a recipe, more across renames. That is the
// reading done here for every recipe, dataset and scenario of the project, in
// the background lane, once.
//
// It is kept by the commit it was read at, never by age. Opening a history
// asks for the newest commit (one short request); when it is still the one the
// cache was read at, the cache is the answer. When the project has moved, the
// diff between the two commits names the files that changed, and only the
// objects living in those files are read again — a save in DSS's own window
// costs one object, not the project.

import (
	"context"
	"sync"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

// historyObjectCount is how many of an object's commits are kept.
const historyObjectCount = 30

type histories struct {
	mu sync.Mutex
	by map[string]*projectHistory // by instance/project
}

type projectHistory struct {
	// head is the newest commit the rest was read at; empty until read.
	head   string
	log    []dss.Commit // the project's own log, where the bundles are
	logErr string
	people map[string]string

	objects map[string]*objectHistory // by objectKey

	// filling says a background reading is under way, so a second flow
	// fetch does not start another.
	filling bool

	// loaded says the copy kept on disk has been looked at, found or not;
	// stored is what that copy holds, so that a reading that changed nothing
	// does not write it again.
	loaded bool
	stored storedMark

	// prog is the latest background reading's progress, kept once it is over
	// so the loading indicator can still say how it ended.
	prog *progress
}

type objectHistory struct {
	commits []dss.Commit
	files   []string
	more    bool
}

func objectKey(kind, name string) string { return kind + ":" + name }

func (h *histories) project(key string) *projectHistory {
	if h.by == nil {
		h.by = map[string]*projectHistory{}
	}
	ph := h.by[key]
	if ph == nil {
		ph = &projectHistory{objects: map[string]*objectHistory{}}
		h.by[key] = ph
	}
	return ph
}

func (h *histories) forget() {
	h.mu.Lock()
	h.by = nil
	h.mu.Unlock()
}

// historyState is what one request reads of the cache, copied out of the lock.
type historyState struct {
	head   string
	log    []dss.Commit
	logErr string
	people map[string]string
	object *objectHistory
}

// syncHistory brings the project's cache to its newest commit and returns it,
// with the object's entry when okey names one that is still valid.
func (s *Server) syncHistory(ctx context.Context, key string, client *dss.Client, project, okey string) (*historyState, error) {
	newest, _, err := client.GitLog(ctx, project, "", "", 1)
	if err != nil {
		return nil, err
	}
	head := ""
	if len(newest) > 0 {
		head = newest[0].ID
	}
	snap := s.historySnapshot(key, okey)
	if snap.head == head && (snap.log != nil || snap.logErr != "") {
		return snap, nil
	}

	// The project moved, or was never read: the project's log again, and the
	// files the commits in between touched.
	log, _, logErr := client.GitLog(ctx, project, "", "", historyBundleScan)
	var touched map[string]bool
	if snap.head != "" && snap.head == head {
		// Kept from an earlier session, at the commit that is still the
		// newest: nothing changed, and there is nothing to diff.
		touched = map[string]bool{}
	} else if snap.head != "" && head != "" {
		if patch, err := client.GitDiff(ctx, project, snap.head, head); err == nil {
			touched = touchedFiles(patch)
		}
	}
	s.hist.mu.Lock()
	ph := s.hist.project(key)
	if ph.head == snap.head {
		ph.head = head
		ph.log, ph.logErr = log, ""
		if logErr != nil {
			ph.log, ph.logErr = nil, logErr.Error()
		}
		dropTouched(ph.objects, touched)
		if logErr == nil {
			restampBundles(ph.objects, log)
		}
	}
	s.hist.mu.Unlock()
	return s.historySnapshot(key, okey), nil
}

// restampBundles gives the commits kept for each object the bundles the
// project's log, just read, says they carry. A bundle is a tag, and tagging
// moves no commit: an object kept since before it was built would otherwise
// never show it. Commits older than the log keep what they had.
func restampBundles(objects map[string]*objectHistory, projectLog []dss.Commit) {
	tags := make(map[string][]dss.BundleTag, len(projectLog))
	for _, c := range projectLog {
		tags[c.ID] = c.Bundles
	}
	for k, o := range objects {
		changed := false
		for _, c := range o.commits {
			if b, ok := tags[c.ID]; ok && !sameBundles(b, c.Bundles) {
				changed = true
				break
			}
		}
		if !changed {
			continue
		}
		// A copy: a request may be encoding the old slice right now.
		commits := append([]dss.Commit(nil), o.commits...)
		for i := range commits {
			if b, ok := tags[commits[i].ID]; ok {
				commits[i].Bundles = b
			}
		}
		objects[k] = &objectHistory{commits: commits, files: o.files, more: o.more}
	}
}

func sameBundles(a, b []dss.BundleTag) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// touchedFiles are the paths a patch changed, a renamed file's old path
// included.
func touchedFiles(p *dss.GitPatch) map[string]bool {
	out := map[string]bool{}
	for _, f := range p.Files {
		out[f.Path] = true
		if f.OldPath != "" {
			out[f.OldPath] = true
		}
	}
	return out
}

// dropTouched forgets the objects living in a touched file. A nil set means
// what changed could not be read, and then nothing cached can be vouched for.
func dropTouched(objects map[string]*objectHistory, touched map[string]bool) {
	for k, o := range objects {
		if touched == nil {
			delete(objects, k)
			continue
		}
		for _, f := range o.files {
			if touched[f] {
				delete(objects, k)
				break
			}
		}
	}
}

func (s *Server) historySnapshot(key, okey string) *historyState {
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	ph := s.hist.project(key)
	return &historyState{head: ph.head, log: ph.log, logErr: ph.logErr, people: ph.people, object: ph.objects[okey]}
}

// keepObject stores an object's history, read at head. A reading the cache
// has since moved past is dropped rather than stored under the newer commit.
func (s *Server) keepObject(key, head, okey string, o *objectHistory) {
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	ph := s.hist.project(key)
	if ph.head == head {
		ph.objects[okey] = o
	}
}

func (s *Server) keepPeople(key string, people map[string]string) {
	if people == nil {
		return
	}
	s.hist.mu.Lock()
	s.hist.project(key).people = people
	s.hist.mu.Unlock()
}

// readObjectHistory reads one object's commits across its renames.
func readObjectHistory(ctx context.Context, client *dss.Client, project, kind, name, recipeType string) (*objectHistory, error) {
	files, _ := dss.ObjectFiles(kind, name, recipeType)
	commits, files, more, err := client.FollowRenames(ctx, project, kind, name, recipeType, files, historyObjectCount)
	if err != nil {
		return nil, err
	}
	return &objectHistory{commits: commits, files: files, more: more}, nil
}

// fillHistory reads, in the background, the history of every object of the
// flow and of every scenario not already in the cache. A project whose
// repository cannot be read leaves the cache empty; the tab then reads on
// demand and says why it cannot.
func (s *Server) fillHistory(key string, client *dss.Client, project string, graph *model.Graph) {
	s.hist.mu.Lock()
	ph := s.hist.project(key)
	if ph.filling {
		s.hist.mu.Unlock()
		return
	}
	ph.filling = true
	prog := newProgress()
	ph.prog = prog
	s.hist.mu.Unlock()

	go func() {
		defer func() {
			prog.finish()
			s.hist.mu.Lock()
			s.hist.project(key).filling = false
			s.hist.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(dss.Background(context.Background()), 5*time.Minute)
		defer cancel()
		s.loadHistory(key, client.Instance().URL)
		snap, err := s.syncHistory(ctx, key, client, project, "")
		if err != nil {
			prog.setNote("dépôt Git du projet illisible : " + err.Error())
			return
		}
		if snap.people == nil {
			if raw, err := client.Timeline(ctx, project, 1); err == nil {
				s.keepPeople(key, dss.TimelinePeople(raw))
			}
		}

		var targets []target
		for _, n := range graph.Nodes {
			if n.Foreign() {
				continue
			}
			switch n.Kind {
			case model.KindRecipe:
				targets = append(targets, target{"recipe", n.Name, n.SubType})
			case model.KindDataset:
				targets = append(targets, target{"dataset", n.Name, ""})
			}
		}
		if scenarios, err := client.ListScenarios(ctx, project); err == nil {
			for _, sc := range scenarios {
				targets = append(targets, target{"scenario", sc.ID, ""})
			}
		} else {
			prog.setNote("scénarios illisibles, leur historique sera lu à l'ouverture : " + err.Error())
		}
		prog.total.Store(int64(len(targets)))

		// What is kept — from earlier in the session, or on disk from an
		// earlier one — is counted at once; only the rest is read.
		var missing []target
		for _, t := range targets {
			if s.historySnapshot(key, objectKey(t.kind, t.name)).object != nil {
				prog.step(true)
				continue
			}
			missing = append(missing, t)
		}
		if len(missing) > 0 {
			s.readHistories(key, client, project, snap.head, missing, prog)
		}
		s.saveHistory(key, client.Instance().URL)
	}()
}

type target struct{ kind, name, recipeType string }

// readHistories reads the objects the cache does not hold, once the
// inspector's metrics are in.
func (s *Server) readHistories(key string, client *dss.Client, project, head string, targets []target, prog *progress) {
	// The metrics first. Both readings share the background lane, and side
	// by side each took twice as long; the metrics are what every click
	// shows, the history what one tab does — and that tab reads its object
	// on demand meanwhile. The wait is the metrics' own: their reading has
	// its budget, and this one's starts after it.
	if job := s.recentDetails(key); job != nil {
		prog.wait(detailsLabel)
		<-job.done
		prog.resume()
	}
	ctx, cancel := context.WithTimeout(dss.Background(context.Background()), 5*time.Minute)
	defer cancel()

	work := make(chan target)
	var wg sync.WaitGroup
	for range dss.DefaultConcurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range work {
				okey := objectKey(t.kind, t.name)
				// The tab may have read it on demand meanwhile.
				if s.historySnapshot(key, okey).object != nil {
					prog.step(true)
					continue
				}
				o, err := readObjectHistory(ctx, client, project, t.kind, t.name, t.recipeType)
				prog.step(err == nil)
				if err == nil {
					s.keepObject(key, head, okey, o)
				}
			}
		}()
	}
	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}
		work <- t
	}
	close(work)
	wg.Wait()
	if ctx.Err() != nil {
		prog.setNote("lecture arrêtée au bout de cinq minutes ; le reste sera lu à l'ouverture de chaque historique")
	}
}
