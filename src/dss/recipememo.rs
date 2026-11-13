//! The recipes a column trail has read, kept for the next trail.
//!
//! A trail reads every recipe it crosses, and asking about a second column of
//! the same dataset crosses the same ones: across a VPN that is the whole cost
//! of the click, paid again for nothing. What is kept is what the trail needs
//! of a recipe — the parsed query and its text — not the recipe.
//!
//! The rules are the dataset listing's: a write this client makes to a project
//! forgets what was kept of it, an explicit reload does too, and a copy that
//! has aged out is read again.

use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use super::sqlcols::QueryColumns;

/// How long a recipe read for a trail is reused.
pub const RECIPE_MEMO_TTL: Duration = Duration::from_secs(120);

#[derive(Clone)]
pub(crate) struct MemoRecipe {
    pub q: Option<Arc<QueryColumns>>,
    pub code: String,
    at: Instant,
}

impl MemoRecipe {
    pub fn new(q: Option<Arc<QueryColumns>>, code: String) -> Self {
        MemoRecipe { q, code, at: Instant::now() }
    }
}

#[derive(Default)]
pub(crate) struct RecipeMemo {
    by_id: Mutex<HashMap<(String, String), MemoRecipe>>,
}

impl RecipeMemo {
    pub fn get(&self, project: &str, recipe: &str) -> Option<MemoRecipe> {
        let by_id = self.by_id.lock().unwrap();
        by_id
            .get(&(project.to_string(), recipe.to_string()))
            .filter(|m| m.at.elapsed() <= RECIPE_MEMO_TTL)
            .cloned()
    }

    pub fn put(&self, project: &str, recipe: &str, mut got: MemoRecipe) {
        got.at = Instant::now();
        self.by_id.lock().unwrap().insert((project.to_string(), recipe.to_string()), got);
    }

    pub fn forget(&self, project: &str) {
        self.by_id.lock().unwrap().retain(|(p, _), _| p != project);
    }
}
