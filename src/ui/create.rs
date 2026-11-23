//! Creating an object, from the flow it is going to be part of.
//!
//! Two endpoints, and the split between them is the whole idea: one proposes
//! and one commits. The proposal is computed from what the project already
//! looks like — where it computes, how it spells its tables, what columns its
//! inputs declare — so that the page never asks a second question to fill a
//! field. The commit takes back whatever came of that proposal, edited or not,
//! and writes it.
//!
//! Both a new dataset and a new recipe change the shape of the flow, so what is
//! cached about the project is dropped and the next view fetches it: a graph
//! with a hole where an object was just created would be a worse answer than a
//! slower one.

use axum::body::Bytes;
use axum::extract::State;
use axum::http::{Method, StatusCode};
use axum::response::Response;
use serde::{Deserialize, Serialize};

use super::changes::split_list;
use super::datasets::{DatasetResponse, dataset_read_only, saved_response};
use super::history::{Answer, answer, failed};
use super::flow::unique_non_empty;
use super::{ErrorResponse, Params, Server, bad, body, dss_message, fail, not_allowed, ok, param, project_key, refuse, within};
use crate::dss::create::{NewDataset, NewDerivation};
use crate::dss::datasets::DatasetField;
use crate::dss::draft::Draft;
use crate::dss::schema::{SCHEMA_MOVED, SchemaRefresh};
use crate::dss::variables::VarSources;
use crate::dss::zones::ZoneRef;
use crate::dss::{Client, Column};

/// A creation proposed, with what the panel needs around it.
#[derive(Serialize)]
struct DraftResponse {
    project: String,
    draft: Draft,
    /// What this project already reads and writes, most used first: the
    /// suggestions behind the connection field.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    connections: Vec<String>,
    editable: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    reason: String,
}

/// A creation as the panel sends it back: a draft that has been looked at.
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct CreateRequest {
    #[serde(default)]
    instance: String,
    #[serde(default)]
    project: String,
    #[serde(default)]
    kind: String,
    #[serde(default)]
    name: String,
    #[serde(rename = "type", default)]
    r#type: String,
    #[serde(default, deserialize_with = "crate::dss::nullable")]
    storage: Vec<DatasetField>,
    #[serde(default, deserialize_with = "crate::dss::nullable")]
    inputs: Vec<String>,
    #[serde(default)]
    recipe_name: String,
    #[serde(default)]
    recipe_type: String,
    #[serde(default)]
    payload: String,
    /// The named output already exists and is to be written by this recipe
    /// rather than created.
    #[serde(default)]
    reuse_output: bool,
    /// Where the new objects belong: the zone the inputs are in, when they
    /// agree on one. The window draws them there before they exist, a picture
    /// it then has to make true.
    #[serde(default)]
    zone: String,
}

/// What now exists.
#[derive(Serialize, Default)]
#[serde(rename_all = "camelCase")]
struct CreateResponse {
    project: String,
    kind: String,
    name: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    recipe: String,
    /// The output was written into rather than created, so what is reported
    /// names the one thing that came into being.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    reused: bool,
    /// The zone the new objects were filed into, and what stopped that when
    /// something did. A creation whose filing failed is still a creation.
    #[serde(skip_serializing_if = "String::is_empty")]
    zone: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    zone_note: String,
    /// How many columns were read from the new table and declared as its
    /// schema, and what stopped that: the dataset exists either way.
    #[serde(skip_serializing_if = "is_zero")]
    columns: usize,
    #[serde(skip_serializing_if = "String::is_empty")]
    schema_note: String,
}

fn is_zero(n: &usize) -> bool {
    *n == 0
}

/// What this would look like.
pub(crate) async fn handle_draft(State(s): State<Server>, method: Method, q: Params) -> Response {
    if method != Method::GET {
        return not_allowed("GET");
    }
    let project = param(&q, "project").trim();
    if project.is_empty() {
        return bad("paramètre project requis");
    }
    let client = match s.client(param(&q, "instance")) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    let work = async {
        let draft = if param(&q, "kind") == "dataset" {
            client.draft_dataset(project, param(&q, "connection").trim()).await?
        } else {
            client.draft_derivation(project, &split_list(param(&q, "inputs"))).await?
        };
        let connections = client.project_connections(project).await.unwrap_or_default();
        anyhow::Ok((draft, connections))
    };
    let (draft, mut connections) = match within(30, work).await {
        Ok(r) => r,
        Err(e) => return fail(&e),
    };
    // A project with no dataset has no connection of its own to offer; the
    // draft found the instance's.
    if connections.is_empty() {
        connections = draft.connections.clone();
    }
    let reason = dataset_read_only(client.instance()).unwrap_or_default();
    ok(&DraftResponse { project: project.into(), draft, connections, editable: reason.is_empty(), reason })
}

/// Writes it.
pub(crate) async fn handle_create(State(s): State<Server>, method: Method, raw: Bytes) -> Response {
    if method != Method::POST {
        return not_allowed("POST");
    }
    let req: CreateRequest = match body(&raw) {
        Ok(r) => r,
        Err(r) => return r,
    };
    let (project, name) = (req.project.trim(), req.name.trim());
    if project.is_empty() || name.is_empty() {
        return bad("champs project et name requis");
    }
    let client = match s.client(&req.instance) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    // Checked here as well as in the panel, because a request can arrive
    // without one.
    if let Some(reason) = dataset_read_only(client.instance()) {
        return refuse(StatusCode::FORBIDDEN, reason);
    }
    let key = project_key(&client, project);
    let output = NewDataset { name: name.into(), r#type: req.r#type.clone(), storage: req.storage.clone(), managed: false };
    let mut resp = CreateResponse { project: project.into(), kind: req.kind.clone(), name: name.into(), ..Default::default() };
    match req.kind.as_str() {
        "dataset" => {
            let settings = match within(90, client.create_dataset(project, &output)).await {
                Ok(s) => s,
                Err(e) => return fail(&e),
            };
            resp.name = settings.name;
            // A dataset imported from a table has no recipe upstream to
            // compute its columns, and without them the next recipe is drafted
            // blind and the editor has nothing to complete.
            match within(60, s.read_table_schema(&client, project, &resp.name)).await {
                Ok(cols) => resp.columns = cols.len(),
                Err(e) => {
                    resp.schema_note = format!("créé, mais sans schéma : {}", dss_message(&e));
                    crate::journal!("ui: schéma de {project}/{} non lu depuis sa table: {e:#}", resp.name);
                }
            }
        }
        "recipe" | "" => {
            resp.kind = "recipe".into();
            let inputs = unique_non_empty(&req.inputs);
            if inputs.is_empty() {
                return bad("aucune entrée : une recipe se crée à partir de ce qu'elle lit");
            }
            let derivation = NewDerivation {
                inputs,
                output,
                recipe_name: req.recipe_name.trim().into(),
                recipe_type: req.recipe_type.clone(),
                payload: req.payload.clone(),
                reuse_output: req.reuse_output,
            };
            // Two calls, not one: the output can exist while the recipe failed,
            // and saying which half happened is the difference between a flow
            // someone can finish by hand and one they have to inspect.
            let (out, recipe, res) = client.create_derivation(project, &derivation).await;
            if !out.is_empty() {
                resp.name = out;
                if !req.reuse_output {
                    s.invalidate(&key);
                }
            }
            if let Err(e) = res {
                return fail(&e);
            }
            resp.recipe = recipe;
            resp.reused = req.reuse_output;
        }
        _ => return bad("kind doit être dataset ou recipe"),
    }

    // Into the zone its inputs are in. Best effort, and after the fact: a
    // zone is where an object is filed, not what it is.
    let zone = req.zone.trim();
    if !zone.is_empty() {
        let mut refs = vec![];
        let zone_ref = |id: &str, ty: &str| ZoneRef { project_key: project.into(), object_id: id.into(), object_type: ty.into() };
        if !resp.name.is_empty() && !resp.reused {
            refs.push(zone_ref(&resp.name, "DATASET"));
        }
        if !resp.recipe.is_empty() {
            refs.push(zone_ref(&resp.recipe, "RECIPE"));
        }
        if !refs.is_empty() {
            match client.move_to_zone(project, zone, &refs).await.1 {
                Ok(()) => resp.zone = zone.into(),
                Err(e) => resp.zone_note = format!("créé, mais pas rangé dans la zone : {e:#}"),
            }
        }
    }

    s.invalidate(&key);
    if !resp.recipe.is_empty() && req.reuse_output {
        crate::journal!("ui: recipe {} créée sur {key}, écrivant {} qui existait déjà", resp.recipe, resp.name);
    } else {
        crate::journal!("ui: {} {} créé sur {key}", resp.kind, resp.name);
    }
    ok(&resp)
}

impl Server {
    /// Declares a dataset's columns from its table, with the variables its
    /// address may use.
    async fn read_table_schema(&self, client: &Client, project: &str, name: &str) -> anyhow::Result<Vec<Column>> {
        client.infer_schema(project, name, &self.table_vars(client, project).await).await
    }

    /// The variables a table's address may use. A table name with ${…} in it
    /// says so when they cannot be read, and one without still reads.
    async fn table_vars(&self, client: &Client, project: &str) -> VarSources {
        match self.variable_sources(client, project, false).await {
            Ok(v) => v.src,
            Err(_) => VarSources { project: project.into(), ..Default::default() },
        }
    }
}

#[derive(Deserialize)]
struct SchemaRequest {
    #[serde(default)]
    instance: String,
    #[serde(default)]
    project: String,
    #[serde(default)]
    name: String,
    #[serde(default)]
    preview: bool,
    #[serde(default)]
    token: String,
}

/// Reads a dataset's columns from its table. Three asks on one route, because
/// they are one act at three stages: with neither preview nor token it
/// declares the columns of a dataset that has none, as on creation; with
/// preview it compares a declared schema with the table and writes nothing;
/// with the token that comparison answered, it replaces the schema, provided
/// the comparison still holds.
pub(crate) async fn handle_dataset_schema(State(s): State<Server>, method: Method, raw: Bytes) -> Response {
    if method != Method::POST {
        return not_allowed("POST");
    }
    let req: SchemaRequest = match body(&raw) {
        Ok(r) => r,
        Err(r) => return r,
    };
    let (project, name) = (req.project.trim(), req.name.trim());
    if project.is_empty() || name.is_empty() {
        return bad("champs project et name requis");
    }
    let client = match s.client(&req.instance) {
        Ok(c) => c,
        Err(e) => return bad(format!("{e:#}")),
    };
    if req.preview {
        return answer(s.preview_dataset_schema(&client, project, name).await);
    }
    answer(s.write_dataset_schema(&client, project, name, &req.token).await)
}

impl Server {
    /// A dataset's declared schema read against its table, nothing written.
    pub(crate) async fn preview_dataset_schema(&self, client: &Client, project: &str, name: &str) -> Answer<SchemaRefresh> {
        if let Some(reason) = dataset_read_only(client.instance()) {
            return Err((StatusCode::FORBIDDEN, ErrorResponse { error: reason, hint: String::new() }));
        }
        let vars = self.table_vars(client, project).await;
        within(60, client.preview_schema(project, name, &vars)).await.map_err(unreadable)
    }

    /// The table's columns written as the dataset's schema: declared when it
    /// has none (`token` empty), replaced when the comparison `token` names
    /// still holds. Answers the settings as DSS then holds them.
    pub(crate) async fn write_dataset_schema(&self, client: &Client, project: &str, name: &str, token: &str) -> Answer<DatasetResponse> {
        if let Some(reason) = dataset_read_only(client.instance()) {
            return Err((StatusCode::FORBIDDEN, ErrorResponse { error: reason, hint: String::new() }));
        }
        let key = project_key(client, project);
        if !token.is_empty() {
            let vars = self.table_vars(client, project).await;
            match within(60, client.replace_schema(project, name, &vars, token)).await {
                Ok(r) if !r.identical => self.invalidate(&key),
                Ok(_) => {}
                Err(e) if e.to_string() == SCHEMA_MOVED => return Err((StatusCode::CONFLICT, ErrorResponse { error: SCHEMA_MOVED.into(), hint: String::new() })),
                Err(e) => return Err(unreadable(e)),
            }
        } else {
            within(60, self.read_table_schema(client, project, name)).await.map_err(unreadable)?;
            // The column index is built from declared schemas.
            self.invalidate(&key);
        }
        let settings = within(60, client.dataset_settings(project, name)).await.map_err(failed)?;
        crate::journal!("ui: schéma de {project}/{name} lu depuis sa table sur {}", client.instance().name);
        Ok(saved_response(project, settings))
    }
}

/// A table that could not be read, in DSS's words.
fn unreadable(e: anyhow::Error) -> (StatusCode, ErrorResponse) {
    (StatusCode::UNPROCESSABLE_ENTITY, ErrorResponse { error: dss_message(&e), hint: String::new() })
}
