//! Changing where several datasets live. The plan and the write are split the
//! way the deletion and the zone move are, for the same reason: what forty
//! datasets are about to become is read before anything is written, and the
//! write then does exactly what the plan named.

use crate::i18n::tr;
use std::collections::HashSet;

use axum::body::Bytes;
use axum::extract::State;
use axum::http::{Method, StatusCode};
use axum::response::Response;
use serde::{Deserialize, Serialize};

use super::changes::split_list;
use super::datasets::dataset_read_only;
use super::history::{Answer, answer, failed};
use super::{ErrorResponse, Params, Server, bad, body, not_allowed, param, project_key, within};
use crate::dss::Client;
use crate::dss::storage::{self, StorageEdit, StoragePlan, StorageResult, StorageWrite};
use crate::model::NodeKind;

/// A plan, with whether this instance takes it.
#[derive(Serialize)]
pub(crate) struct StoragePlanResponse {
    #[serde(flatten)]
    pub plan: StoragePlan,
    pub editable: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub reason: String,
}

/// A plan that has been looked at.
#[derive(Deserialize)]
struct StorageRequest {
    #[serde(default)]
    instance: String,
    #[serde(default)]
    project: String,
    #[serde(default, deserialize_with = "crate::dss::nullable")]
    writes: Vec<StorageWrite>,
}

/// Dataset by dataset, how the write went.
#[derive(Serialize)]
pub(crate) struct StorageResultResponse {
    pub project: String,
    pub results: Vec<StorageResult>,
    pub done: usize,
}

/// What these edits would do to these datasets, writing nothing. Without
/// edits it is the survey the panel opens on.
pub(crate) async fn handle_storage_plan(State(s): State<Server>, method: Method, q: Params) -> Response {
    if method != Method::GET {
        return not_allowed("GET");
    }
    let project = param(&q, "project").trim();
    let objects = split_list(param(&q, "objects"));
    if project.is_empty() || objects.is_empty() {
        return bad(tr("project and objects parameters required", "paramètres project et objects requis"));
    }
    let mut edits: Vec<StorageEdit> = vec![];
    let raw = param(&q, "edits");
    if !raw.is_empty() {
        match serde_json::from_str::<Option<Vec<StorageEdit>>>(raw) {
            Ok(e) => edits = e.unwrap_or_default(),
            Err(e) => return bad(tr(format!("unreadable changes: {e}"), format!("modifications illisibles : {e}"))),
        }
    }
    let client = match s.client(param(&q, "instance")) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    answer(s.storage_plan(&client, project, &objects, &edits).await)
}

/// Writes what a plan named.
pub(crate) async fn handle_storage(State(s): State<Server>, method: Method, raw: Bytes) -> Response {
    if method != Method::POST {
        return not_allowed("POST");
    }
    let mut req: StorageRequest = match body(&raw) {
        Ok(r) => r,
        Err(r) => return r,
    };
    req.project = req.project.trim().to_string();
    if req.project.is_empty() || req.writes.is_empty() {
        return bad(tr("project and writes fields required", "champs project et writes requis"));
    }
    let client = match s.client(&req.instance) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    answer(s.apply_storage(&client, &req.project, &req.writes).await)
}

fn said<T>(status: StatusCode, error: String) -> Answer<T> {
    Err((status, ErrorResponse { error, hint: String::new() }))
}

impl Server {
    /// What `edits` would do to `objects`, read off the project's graph and
    /// definitions, with whether this instance takes it.
    pub(crate) async fn storage_plan(&self, client: &Client, project: &str, objects: &[String], edits: &[StorageEdit]) -> Answer<StoragePlanResponse> {
        let read = within(60, async {
            let (graph, defs) = tokio::try_join!(self.graph_for(client, project), client.list_datasets(project))?;
            // What the instance says of its connections is a check, not the
            // plan: an account refused the listing still gets a plan, with
            // the checks it could not make said in it.
            let instance = client.instance_connections(&storage::dataset_types(&graph, &defs, objects)).await;
            Ok((graph, defs, instance))
        });
        let (graph, defs, instance) = read.await.map_err(failed)?;
        let plan = match storage::plan_storage(&graph, &defs, objects, edits, &instance) {
            Ok(p) => p,
            Err(e) => return said(StatusCode::BAD_REQUEST, format!("{e:#}")),
        };
        let reason = dataset_read_only(client.instance()).unwrap_or_default();
        Ok(StoragePlanResponse { plan, editable: reason.is_empty(), reason })
    }

    /// Writes what a plan named, each name checked against the flow.
    pub(crate) async fn apply_storage(&self, client: &Client, project: &str, writes: &[StorageWrite]) -> Answer<StorageResultResponse> {
        if let Some(reason) = dataset_read_only(client.instance()) {
            return said(StatusCode::FORBIDDEN, reason);
        }
        let graph = within(300, self.graph_for(client, project)).await.map_err(failed)?;
        // What is written is one of this project's own datasets, whatever
        // the body says.
        let own: HashSet<&str> =
            graph.nodes.iter().filter(|n| n.kind == NodeKind::Dataset && n.foreign_project.is_empty()).map(|n| n.name.as_str()).collect();
        let mut seen = HashSet::new();
        for w in writes {
            if !own.contains(w.name.as_str()) {
                return said(StatusCode::BAD_REQUEST, tr(format!("{} is not a dataset of this project", w.name), format!("{} n'est pas un dataset de ce projet", w.name)));
            }
            if !seen.insert(&w.name) || w.fields.is_empty() {
                return said(StatusCode::BAD_REQUEST, tr(format!("{}: empty or duplicate write", w.name), format!("{} : écriture vide ou en double", w.name)));
            }
        }

        // No deadline over the batch: each request has the client's own, and
        // a batch cut short could not say which of its writes went through.
        let results = client.apply_storage(project, writes).await;
        let done: Vec<&str> = results.iter().filter(|r| r.error.is_empty()).map(|r| r.name.as_str()).collect();
        // A connection shows on a card and in the inspector's lines, so
        // whatever went through leaves the cached flow describing a project
        // that is gone.
        if !done.is_empty() {
            self.forget(&project_key(client, project));
            crate::journal!("ui: storage changed on {}/{}: {}", client.instance().name, project, done.join(", "));
        }
        let done = done.len();
        Ok(StorageResultResponse { project: project.to_string(), results, done })
    }
}
