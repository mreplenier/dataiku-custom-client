package dss

// The recipes a column trail has read, kept for the next trail.
//
// A trail reads every recipe it crosses, and asking about a second column of the
// same dataset crosses the same ones: on an instance across a VPN that is the
// whole cost of the click, paid again for nothing. What is kept is what the
// trail needs of a recipe — the parsed query and its text — not the recipe.
//
// The rules are the dataset listing's, for the same reasons (listing.go): a write
// this client makes to a project forgets what was kept of it, an explicit reload
// does too, and a copy that has aged out is read again. Between those a
// colleague's edit is seen late, which is why the copy is short-lived and why the
// page shows its own pill when others have worked in the project.

import (
	"sync"
	"time"
)

// RecipeMemoTTL is how long a recipe read for a trail is reused.
const RecipeMemoTTL = 2 * time.Minute

type memoKey struct{ project, recipe string }

type memoRecipe struct {
	q    *QueryColumns
	code string
	at   time.Time
}

type recipeMemo struct {
	mu   sync.Mutex
	byID map[memoKey]memoRecipe
}

func (m *recipeMemo) get(project, recipe string) (memoRecipe, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got, ok := m.byID[memoKey{project, recipe}]
	if !ok || time.Since(got.at) > RecipeMemoTTL {
		return memoRecipe{}, false
	}
	return got, true
}

func (m *recipeMemo) put(project, recipe string, got memoRecipe) {
	got.at = time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID == nil {
		m.byID = map[memoKey]memoRecipe{}
	}
	m.byID[memoKey{project, recipe}] = got
}

func (m *recipeMemo) forget(project string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.byID {
		if k.project == project {
			delete(m.byID, k)
		}
	}
}
