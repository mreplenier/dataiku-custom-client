//! What the editor can offer to complete about the inputs of a recipe.

use serde::{Deserialize, Serialize};

use super::projects::Column;

/// One input of a recipe: the dataset's name, the table it is read from as the
/// query has to write it, and its declared columns with their types. Computed
/// once per opening of the editor; the page only filters it under the caret.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct InputSchema {
    pub dataset: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub table: String,
    #[serde(default, deserialize_with = "super::nullable")]
    pub columns: Vec<Column>,
    /// The table as the definition names it, variables left in:
    /// `${projectKey}_CLIENTS`. A recipe usually spells it that way too, and the
    /// substituted table no longer reads like it.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub written: String,
    /// Why a part is missing: no schema declared, or a table name that needs a
    /// variable this window cannot resolve.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub note: String,
}
