//! What the editor asks about the text in its field: tidied, linted, and what
//! can be completed at the caret. Nothing here reads from or writes to DSS:
//! the answers follow the keystrokes.

use crate::i18n::tr;
use axum::body::Bytes;
use axum::extract::State;
use axum::http::{Method, StatusCode};
use axum::response::Response;
use serde::{Deserialize, Serialize};

use super::{Server, bad, not_allowed, ok, refuse};
use crate::dss::completion::InputSchema;
use crate::dss::scope::{ScopeAsk, scope_at};
use crate::dss::sqlformat::{KeywordCase, format_sql};
use crate::dss::sqllint::{LintContext, LintNote, lint_sql};
use crate::dss::sqlrules::{FormatOptions, LintOptions};

/// Whether a recipe's code is SQL, by the name of its type, as the editor's
/// colouring does.
pub(crate) fn is_sql_type(recipe_type: &str) -> bool {
    let t = recipe_type.to_lowercase();
    t.contains("sql") || t == "hive" || t == "impala"
}

/// A request body of at most `max` bytes.
fn bounded<T: serde::de::DeserializeOwned>(raw: &Bytes, max: usize) -> Result<T, Response> {
    if raw.len() > max {
        return Err(bad(tr("unreadable request body: http: request body too large", "corps de requête illisible: http: request body too large")));
    }
    super::body(raw)
}

impl Server {
    /// The settings as the readers take them. Read at each request, so that a
    /// save is in force for the next keystroke.
    pub(crate) fn format_options(&self) -> FormatOptions {
        let cfg = self.config();
        FormatOptions { keywords: KeywordCase::parse(&cfg.sql_keywords), off: cfg.sql_format_off.into_iter().collect() }
    }

    pub(crate) fn lint_options(&self) -> LintOptions {
        LintOptions { off: self.config().sql_lint_off.into_iter().collect(), format: self.format_options() }
    }
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct FormatRequest {
    r#type: String,
    code: String,
}

/// The code tidied, and how much changed.
#[derive(Serialize)]
struct FormatResponse {
    code: String,
    changes: usize,
}

/// Tidies SQL as the settings say. The editor puts the answer in the field,
/// where it is saved like typing and undone like typing.
pub(crate) async fn handle_format(State(s): State<Server>, method: Method, raw: Bytes) -> Response {
    if method != Method::POST {
        return not_allowed("POST");
    }
    let req: FormatRequest = match bounded(&raw, 8 << 20) {
        Ok(b) => b,
        Err(r) => return r,
    };
    if !is_sql_type(&req.r#type) {
        return refuse(StatusCode::UNPROCESSABLE_ENTITY, tr("Only SQL is formatted here.", "Seul le SQL se formate ici."));
    }
    let (code, changes) = format_sql(&req.code, &s.format_options());
    ok(&FormatResponse { code, changes })
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct LintRequest {
    r#type: String,
    context: String,
    code: String,
    /// The tables the query can read, as the editor holds them: the column
    /// names are checked against them.
    #[serde(deserialize_with = "crate::dss::nullable")]
    inputs: Vec<InputSchema>,
}

/// What a reading of the SQL found worth a look, each remark with the words
/// it is about.
#[derive(Serialize)]
struct LintResponse {
    notes: Vec<LintNote>,
}

/// Reads the text in the field, not the text DSS holds. The console has no
/// recipe type, so it says where the text will run instead.
pub(crate) async fn handle_lint(State(s): State<Server>, method: Method, raw: Bytes) -> Response {
    if method != Method::POST {
        return not_allowed("POST");
    }
    let req: LintRequest = match bounded(&raw, 8 << 20) {
        Ok(b) => b,
        Err(r) => return r,
    };
    let ctx = if req.context == "console" {
        LintContext::Console
    } else if !is_sql_type(&req.r#type) {
        return ok(&LintResponse { notes: vec![] });
    } else {
        LintContext::Recipe
    };
    ok(&LintResponse { notes: lint_sql(&req.code, ctx, &req.inputs, &s.lint_options()) })
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct ScopeRequest {
    r#type: String,
    text: String,
    caret: usize,
    /// "columns" or "tables" when the person said which.
    ask: String,
    #[serde(deserialize_with = "crate::dss::nullable")]
    inputs: Vec<InputSchema>,
}

/// What the editor's completion can offer at the caret. The text is the
/// buffer as typed and the inputs are what the editor was opened with.
pub(crate) async fn handle_scope(State(s): State<Server>, method: Method, raw: Bytes) -> Response {
    if method != Method::POST {
        return not_allowed("POST");
    }
    let req: ScopeRequest = match bounded(&raw, 32 << 20) {
        Ok(b) => b,
        Err(r) => return r,
    };
    let sql = is_sql_type(&req.r#type);
    let mut scope = scope_at(&ScopeAsk { text: req.text, caret: req.caret, ask: req.ask, sql, inputs: req.inputs });
    // Read at each request, like the formatter's: a save is in force for the
    // next keystroke.
    scope.recase(KeywordCase::parse(&s.config().sql_names));
    ok(&scope)
}
