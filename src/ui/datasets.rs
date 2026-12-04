//! A dataset's settings, and the renames of datasets and recipes.

use crate::i18n::tr;
use axum::body::Bytes;
use axum::extract::State;
use axum::http::{Method, StatusCode};
use axum::response::Response;
use serde::{Deserialize, Serialize};

use super::history::{Answer, answer, failed};
use super::{ErrorResponse, Params, Server, bad, body, fail, not_allowed, now_rfc3339, ok, param, project_key, read_only, refuse, within};
use crate::config::Instance;
use crate::dss::build::DatasetMetrics;
use crate::dss::datasets::DatasetSettings;

/// A dataset's settings and what may be done with them.
///
/// Connections come with it rather than from a second request: the panel
/// needs them the moment it opens, and they are the project's own — a dataset
/// being re-pointed is nearly always moving to a connection the project
/// already uses.
#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
pub(crate) struct DatasetResponse {
    pub(crate) project: String,
    pub(crate) settings: DatasetSettings,
    /// What DSS last computed about the dataset: when it was built, how long
    /// that took, how many rows it holds. Fetched alongside the settings
    /// because the one panel that wants it already asks for these.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) metrics: Option<DatasetMetrics>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) connections: Vec<String>,
    pub(crate) editable: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub(crate) reason: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub(crate) saved_at: String,
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct DatasetUpdate {
    instance: String,
    project: String,
    name: String,
    settings: DatasetSettings,
}

/// The body of a rename, which is deliberately its own request: it rewrites
/// every recipe that reads or writes the dataset, and folding it into the save
/// would make a typed-over name field do far more than it looks like.
#[derive(Deserialize, Default)]
#[serde(default, rename_all = "camelCase")]
struct Rename {
    instance: String,
    project: String,
    name: String,
    new_name: String,
}

/// Why a dataset's settings may not be changed, in one place. Same rule as a
/// build and a recipe save.
pub(crate) fn dataset_read_only(inst: &Instance) -> Option<String> {
    (!inst.writable()).then(|| {
        let (name, role) = (&inst.name, inst.role.as_str());
        tr(
            format!("Instance {name} is read-only (role {role}): its objects are changed from the design node."),
            format!("L'instance {name} est en lecture seule (rôle {role}) : ses objets se modifient depuis le nœud de design."),
        )
    })
}

pub(crate) async fn handle_dataset(State(s): State<Server>, method: Method, q: Params, raw: Bytes) -> Response {
    match method {
        Method::GET => read_dataset(s, q).await,
        Method::PUT => write_dataset(s, raw).await,
        _ => not_allowed("GET, PUT"),
    }
}

async fn read_dataset(s: Server, q: Params) -> Response {
    let project = param(&q, "project").trim();
    let name = param(&q, "name").trim();
    if project.is_empty() || name.is_empty() {
        return bad(tr("project and name parameters required", "paramètres project et name requis"));
    }
    let client = match s.client(param(&q, "instance")) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    match s.dataset(&client, project, name).await {
        Ok(r) => ok(&r),
        Err(e) => fail(&e),
    }
}

pub(crate) fn saved_response(project: &str, settings: DatasetSettings) -> DatasetResponse {
    DatasetResponse {
        project: project.to_string(),
        settings,
        metrics: None,
        connections: vec![],
        editable: true,
        reason: String::new(),
        saved_at: now_rfc3339(),
    }
}

async fn write_dataset(s: Server, raw: Bytes) -> Response {
    let req: DatasetUpdate = match body(&raw) {
        Ok(b) => b,
        Err(r) => return r,
    };
    let (project, name) = (req.project.trim(), req.name.trim());
    if project.is_empty() || name.is_empty() {
        return bad(tr("project and name fields required", "champs project et name requis"));
    }
    let client = match s.client(&req.instance) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    answer(s.save_dataset(&client, project, name, &req.settings).await)
}

fn rename_request(raw: &Bytes) -> Result<Rename, Response> {
    let mut req: Rename = body(raw)?;
    req.project = req.project.trim().to_string();
    req.name = req.name.trim().to_string();
    req.new_name = req.new_name.trim().to_string();
    if req.project.is_empty() || req.name.is_empty() || req.new_name.is_empty() {
        return Err(bad(tr("project, name and newName fields required", "champs project, name et newName requis")));
    }
    if req.new_name == req.name {
        return Err(bad(tr("the new name is the current name", "le nouveau nom est le nom actuel")));
    }
    Ok(req)
}

/// Renames a dataset and everything that points at it.
pub(crate) async fn handle_dataset_rename(State(s): State<Server>, method: Method, raw: Bytes) -> Response {
    if method != Method::POST {
        return not_allowed("POST");
    }
    let req = match rename_request(&raw) {
        Ok(r) => r,
        Err(r) => return r,
    };
    let client = match s.client(&req.instance) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    answer(s.rename_dataset(&client, &req.project, &req.name, &req.new_name).await)
}

/// Renames a recipe. The answer is only the name DSS now holds it under: the
/// editor keeps its buffer — a rename does not touch the code, and reading it
/// again would throw away keystrokes not yet saved.
pub(crate) async fn handle_recipe_rename(State(s): State<Server>, method: Method, raw: Bytes) -> Response {
    if method != Method::POST {
        return not_allowed("POST");
    }
    let req = match rename_request(&raw) {
        Ok(r) => r,
        Err(r) => return r,
    };
    let client = match s.client(&req.instance) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    if let Some(reason) = read_only(client.instance()) {
        return refuse(StatusCode::FORBIDDEN, reason);
    }
    if let Err(e) = within(60, s.rename_recipe(&client, &req.project, &req.name, &req.new_name)).await {
        return fail(&e);
    }
    ok(&serde_json::json!({"project": req.project, "name": req.new_name}))
}

impl Server {
    /// A dataset's settings, its metrics and the project's connections.
    pub(crate) async fn dataset(&self, client: &crate::dss::Client, project: &str, name: &str) -> anyhow::Result<DatasetResponse> {
        // Three independent reads, asked together: one after the other, the
        // panel waited three round trips, the last of them a listing of every
        // dataset. A project whose datasets cannot be listed is not a failure
        // of this panel: the settings are on screen, and the suggestions are
        // a convenience.
        let (settings, metrics, connections) = tokio::join!(
            within(30, client.dataset_settings(project, name)),
            client.dataset_metrics(project, name),
            within(30, client.project_connections(project)),
        );
        let reason = dataset_read_only(client.instance());
        Ok(DatasetResponse {
            project: project.to_string(),
            settings: settings?,
            metrics: Some(metrics),
            connections: connections.unwrap_or_default(),
            editable: reason.is_none(),
            reason: reason.unwrap_or_default(),
            saved_at: String::new(),
        })
    }

    /// Writes a dataset's settings and answers them as DSS then holds them.
    pub(crate) async fn save_dataset(&self, client: &crate::dss::Client, project: &str, name: &str, settings: &DatasetSettings) -> Answer<DatasetResponse> {
        if let Some(reason) = dataset_read_only(client.instance()) {
            return Err((StatusCode::FORBIDDEN, ErrorResponse { error: reason, hint: String::new() }));
        }
        within(30, client.save_dataset_settings(project, name, settings)).await.map_err(failed)?;
        // A connection change shows in the flow — it is what a dataset's card
        // is coloured and labelled by — so the cached graph no longer
        // describes the project it came from.
        self.forget(&project_key(client, project));
        let settings = within(30, client.dataset_settings(project, name)).await.map_err(failed)?;
        crate::journal!("ui: settings of {project}/{name} saved on {}", client.instance().name);
        Ok(saved_response(project, settings))
    }

    /// Renames a dataset and everything that points at it.
    pub(crate) async fn rename_dataset(&self, client: &crate::dss::Client, project: &str, name: &str, new_name: &str) -> Answer<DatasetResponse> {
        if let Some(reason) = dataset_read_only(client.instance()) {
            return Err((StatusCode::FORBIDDEN, ErrorResponse { error: reason, hint: String::new() }));
        }
        within(60, client.rename_dataset(project, name, new_name)).await.map_err(failed)?;
        // Every recipe around it has just been rewritten, so nothing cached
        // about this project is true any more — neither the graph nor the
        // column index.
        let key = project_key(client, project);
        self.forget(&key);
        self.forget_columns(&key);
        let settings = within(30, client.dataset_settings(project, new_name)).await.map_err(failed)?;
        crate::journal!("ui: {project}/{name} renamed to {new_name} on {}", client.instance().name);
        Ok(saved_response(project, settings))
    }

    /// Renames a recipe: DSS moves its code, files and history with it.
    pub(crate) async fn rename_recipe(&self, client: &crate::dss::Client, project: &str, name: &str, new_name: &str) -> anyhow::Result<()> {
        client.rename_recipe(project, name, new_name).await?;
        // The graph names the recipe by id; the column index does not, and stays.
        self.forget(&project_key(client, project));
        crate::journal!("ui: recipe {project}/{name} renamed to {new_name} on {}", client.instance().name);
        Ok(())
    }
}
