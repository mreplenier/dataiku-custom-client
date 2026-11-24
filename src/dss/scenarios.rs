//! Scenarios: what a project runs on its own, and what that touches.
//!
//! A scenario is the only thing in DSS that writes to the flow without anybody
//! asking. Which makes two questions worth answering that a flow alone cannot:
//! what does this scenario build, and — the one nobody can ask today — what does
//! *no* scenario build.
//!
//! A step is only sometimes readable, so the reading is three-valued: a step
//! builds known objects, or is understood and builds nothing, or is not
//! understood at all — and only the last makes a scenario's coverage partial.
//! Folding the third into the second would let this client say "no scenario
//! builds this table" about a table a Python step writes every night.
//!
//! The settings travel as a JSON object for the usual reason: a write is what a
//! read returned with only the changed fields replaced.

use std::collections::{BTreeMap, HashMap, HashSet};

use anyhow::{Result, bail};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};

use super::{Client, Obj, escape, first_string, obj_of, str_of};
use crate::model::{Graph, NodeKind};

/// One entry of the project's scenario listing.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct Scenario {
    pub id: String,
    pub name: String,
    /// "step_based" or "custom_python" on the instances seen so far.
    #[serde(rename = "type")]
    pub r#type: String,
    pub active: bool,
}

// ---- small readers over the untyped payload ----

pub(crate) fn bool_at(m: &Obj, keys: &[&str]) -> bool {
    bool_default(m, false, keys)
}

pub(crate) fn bool_default(m: &Obj, fallback: bool, keys: &[&str]) -> bool {
    keys.iter().find_map(|k| m.get(*k).and_then(Value::as_bool)).unwrap_or(fallback)
}

pub(crate) fn int_at(m: &Obj, keys: &[&str]) -> Option<i64> {
    keys.iter().find_map(|k| m.get(*k).and_then(Value::as_f64)).map(|f| f as i64)
}

/// A list of objects under the first key that holds a list.
pub(crate) fn maps_at<'a>(m: Option<&'a Obj>, keys: &[&str]) -> Vec<&'a Obj> {
    let Some(m) = m else { return Vec::new() };
    for k in keys {
        if let Some(list) = m.get(*k).and_then(Value::as_array) {
            return list.iter().filter_map(Value::as_object).collect();
        }
    }
    Vec::new()
}

pub(crate) fn strings_at(m: &Obj, keys: &[&str]) -> Vec<String> {
    for k in keys {
        if let Some(list) = m.get(*k).and_then(Value::as_array) {
            let out: Vec<String> =
                list.iter().filter_map(Value::as_str).filter(|s| !s.is_empty()).map(String::from).collect();
            if !out.is_empty() {
                return out;
            }
        }
    }
    Vec::new()
}

impl Client {
    /// The project's scenarios.
    pub async fn list_scenarios(&self, project_key: &str) -> Result<Vec<Scenario>> {
        let path = format!("/projects/{}/scenarios/", escape(project_key));
        let raw: Vec<Obj> = self.get(&path, &[]).await?;
        let mut out: Vec<Scenario> = raw
            .iter()
            .map(|s| Scenario {
                id: first_string(s, &["id", "scenarioId"]).into(),
                name: first_string(s, &["name", "id"]).into(),
                r#type: first_string(s, &["type", "scenarioType"]).into(),
                active: bool_at(s, &["active", "enabled"]),
            })
            .collect();
        out.sort_by(|a, b| a.id.cmp(&b.id));
        Ok(out)
    }
}

/// One scenario as DSS holds it: its settings, verbatim, and — for a scenario
/// whose body is a script — that script, from wherever this read found it.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ScenarioDefinition {
    pub settings: Obj,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub payload: String,
    /// The script was found. A script that could not be read and a scenario
    /// with none are the same empty string otherwise, and only one is safe to
    /// save back.
    pub payload_read: bool,
    /// Where the script was read, and so where a save writes it.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub payload_from: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub payload_note: String,
}

// Where a script-bodied scenario's script lives: the settings may carry it under
// params.customScript.script, and the payload endpoint may answer with the text
// or with {"script": text}. A save writes back into the place the read found.
pub const SCRIPT_IN_SETTINGS: &str = "settings";
pub const SCRIPT_ENDPOINT_TEXT: &str = "payload";
pub const SCRIPT_ENDPOINT_OBJECT: &str = "payload.script";

/// What DSS's own Python client sends with every payload call: the endpoint
/// serves more than one kind of script.
const SCRIPT_QUERY: &[(&str, &str)] = &[("extension", "py")];

fn scenario_path(project_key: &str, id: &str) -> String {
    format!("/projects/{}/scenarios/{}", escape(project_key), escape(id))
}

impl Client {
    /// One scenario whole. The script is looked for only on the types that have
    /// one, and a failure there costs the script rather than the scenario.
    pub async fn scenario_def(&self, project_key: &str, id: &str) -> Result<ScenarioDefinition> {
        let base = scenario_path(project_key, id);
        let settings: Obj = self.get(&format!("{base}/"), &[]).await?;
        let mut def = ScenarioDefinition { settings, ..Default::default() };
        if !scenario_has_script(&def.settings) {
            return Ok(def);
        }
        if let Some(text) = settings_script(&def.settings) {
            def.payload = text.to_string();
            def.payload_read = true;
            def.payload_from = SCRIPT_IN_SETTINGS.into();
            return Ok(def);
        }
        match self.get::<Value>(&format!("{base}/payload"), SCRIPT_QUERY).await {
            Err(e) => def.payload_note = format!("script illisible : {e:#}"),
            Ok(raw) => {
                (def.payload, def.payload_from, def.payload_note) = read_payload(&raw);
                def.payload_read = !def.payload_from.is_empty();
            }
        }
        Ok(def)
    }

    /// Writes a scenario's settings back: what `scenario_def` returned with only
    /// the intended change applied.
    pub async fn save_scenario(&self, project_key: &str, id: &str, settings: &Obj) -> Result<()> {
        self.put::<Value>(&format!("{}/", scenario_path(project_key, id)), &[], settings).await.map(|_| ())
    }

    /// Writes a script to the payload endpoint, in the shape the read found
    /// there. A script read from the settings is saved with them.
    pub async fn save_scenario_payload(&self, project_key: &str, id: &str, payload: &str, from: &str) -> Result<()> {
        let path = format!("{}/payload", scenario_path(project_key, id));
        match from {
            SCRIPT_ENDPOINT_TEXT => self.put::<Value>(&path, SCRIPT_QUERY, &payload).await.map(|_| ()),
            SCRIPT_ENDPOINT_OBJECT => self.put::<Value>(&path, SCRIPT_QUERY, &json!({"script": payload})).await.map(|_| ()),
            _ => bail!("le script n'a pas été lu sur l'endpoint payload : il ne peut pas y être écrit"),
        }
    }
}

/// The script when the settings carry it themselves.
fn settings_script(settings: &Obj) -> Option<&str> {
    obj_of(settings, "params").and_then(|p| obj_of(p, "customScript")).and_then(|c| c.get("script")).and_then(Value::as_str)
}

/// Replaces the script the settings carry, and only where `settings_script`
/// found it.
pub fn set_settings_script(settings: &mut Obj, text: &str) -> bool {
    if settings_script(settings).is_none() {
        return false;
    }
    settings["params"]["customScript"]["script"] = json!(text);
    true
}

/// What the payload endpoint answered: the text, or an object holding it under
/// "script". Anything else is said, not guessed at.
fn read_payload(raw: &Value) -> (String, String, String) {
    match raw {
        Value::String(s) => (s.clone(), SCRIPT_ENDPOINT_TEXT.into(), String::new()),
        Value::Object(o) => match o.get("script").and_then(Value::as_str) {
            Some(t) => (t.into(), SCRIPT_ENDPOINT_OBJECT.into(), String::new()),
            None => {
                let mut keys: Vec<&String> = o.keys().collect();
                keys.sort();
                let keys: Vec<&str> = keys.into_iter().map(String::as_str).collect();
                (
                    String::new(),
                    String::new(),
                    format!(
                        "script introuvable : l'instance a répondu un objet sans champ script ({})",
                        keys.join(", ")
                    ),
                )
            }
        },
        _ => (String::new(), String::new(), "script illisible : réponse de l'instance dans une forme inconnue".into()),
    }
}

/// Whether this scenario's body is a script, matched on a substring: the type
/// is a string DSS has extended before.
pub fn scenario_has_script(settings: &Obj) -> bool {
    let t = first_string(settings, &["type", "scenarioType"]).to_lowercase();
    t.contains("python") || t.contains("custom")
}

// ---- reading what a scenario does ----

/// How well a step's effect on the flow is understood.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize)]
pub enum StepEffect {
    /// Names objects it writes.
    #[serde(rename = "builds")]
    Builds,
    /// Understood, and writes nothing to the flow.
    #[serde(rename = "no_build")]
    NoBuild,
    /// Not understood: it may write anything, and says so.
    #[default]
    #[serde(rename = "unread")]
    Unread,
}

/// One step, as much of it as could be read.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct StepView {
    pub index: usize,
    pub name: String,
    #[serde(rename = "type")]
    pub r#type: String,
    pub enabled: bool,
    pub effect: StepEffect,
    /// The step in one line of French.
    pub summary: String,
    /// The verb alone — "Construit", "Lance", "Vide": the inspector lays a step
    /// out rather than printing it.
    pub action: String,
    /// The build mode in French, when this client can name it.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub mode: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub builds: Vec<String>,
    /// What this step empties: a write, and not a build.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub clears: Vec<String>,
    /// The scenarios this step runs, which is how chains are read.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub scenarios: Vec<String>,
    /// The step carries an on/off field of its own. Usually not — writing one in
    /// would be a switch that appears to work and does nothing.
    pub toggleable: bool,
    /// Why the effect could not be read; set exactly when unread.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub reason: String,
    /// The body of a step that is code.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub code: Option<StepCode>,
}

/// The query or the script a code step runs: read, never assumed. A step whose
/// code is not where this client looks comes back with no field and a note, and
/// nothing will be written into it.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct StepCode {
    /// "sql" or "python".
    pub language: String,
    /// The key under the step's params that holds the text.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub field: String,
    pub text: String,
    /// Where a SQL step runs, when it says so.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub connection: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub note: String,
}

/// The keys a code step's text is looked for under, per type. Grows only from
/// what a real instance carries.
fn code_fields(ty: &str) -> Option<(&'static str, &'static [&'static str])> {
    match ty {
        "exec_sql" => Some(("sql", &["sql"])),
        "custom_python" | "exec_python" => Some(("python", &["script", "code"])),
        _ => None,
    }
}

/// A step's code, when its body is code. The write path asks it where the text
/// lives: a save goes to the field a read found, and nowhere else.
pub fn read_step_code(raw: &Obj) -> Option<StepCode> {
    let (language, keys) = code_fields(first_string(raw, &["type", "stepType"]))?;
    let mut code = StepCode { language: language.into(), ..Default::default() };
    let params = obj_of(raw, "params");
    for key in keys {
        if let Some(text) = params.and_then(|p| p.get(*key)).and_then(Value::as_str) {
            code.field = key.to_string();
            code.text = text.into();
            break;
        }
    }
    if code.field.is_empty() {
        code.note = "le code de cette étape n'a pas été trouvé dans ses paramètres : il ne peut pas être lu ni modifié d'ici".into();
        return Some(code);
    }
    if language == "sql" {
        code.connection = params.map(|p| str_of(p, "connection")).unwrap_or("").into();
    }
    Some(code)
}

/// One trigger, phrased when it can be and named when it cannot.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct TriggerView {
    #[serde(rename = "type")]
    pub r#type: String,
    pub active: bool,
    pub summary: String,
    /// What a change-triggered scenario watches.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub datasets: Vec<String>,
    /// Why the schedule could not be put into words: named and left without an
    /// hour rather than given one it does not have.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub reason: String,
}

/// Everything that can be said about a scenario without guessing. Derived from
/// the settings and never written back.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct ScenarioView {
    pub id: String,
    pub name: String,
    #[serde(rename = "type")]
    pub r#type: String,
    pub active: bool,
    /// Lists, empty rather than absent.
    pub triggers: Vec<TriggerView>,
    pub steps: Vec<StepView>,
    /// Every flow ref the readable steps write, deduplicated and sorted — what
    /// coverage is painted from, by callers that also check `active`.
    pub builds: Vec<String>,
    /// A step's effect could not be read: this scenario may write objects that
    /// are not in `builds`. Every count drawn from it has to carry this.
    pub partial: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub note: String,
}

/// Interprets a scenario's settings. Pure, and apart from the fetch, because the
/// rules that matter are here.
pub fn read_scenario(settings: Option<&Obj>) -> ScenarioView {
    let empty = Obj::new();
    let s = settings.unwrap_or(&empty);
    let mut v = ScenarioView {
        id: first_string(s, &["id", "scenarioId"]).into(),
        name: first_string(s, &["name", "id"]).into(),
        r#type: first_string(s, &["type", "scenarioType"]).into(),
        active: bool_at(s, &["active", "enabled"]),
        ..Default::default()
    };
    if settings.is_none() {
        v.note = "scénario illisible : aucune définition n'a été rendue.".into();
        return v;
    }
    v.triggers = maps_at(Some(s), &["triggers"]).into_iter().enumerate().map(|(i, t)| read_trigger(t, i)).collect();
    let params = obj_of(s, "params");
    if params.is_none() && !scenario_has_script(s) {
        // A script-bodied scenario has no steps, and that is not a gap. One that
        // should have had them and did not is.
        v.note = "aucun paramètre lisible dans ce scénario : ni étapes, ni rapporteurs.".into();
    }
    let mut seen = HashSet::new();
    for (i, raw) in maps_at(params, &["steps"]).into_iter().enumerate() {
        let step = read_step(raw, i);
        if step.effect == StepEffect::Unread && step.enabled {
            v.partial = true;
        }
        // Only an enabled step builds anything.
        if step.enabled {
            for r in &step.builds {
                if seen.insert(r.clone()) {
                    v.builds.push(r.clone());
                }
            }
        }
        v.steps.push(step);
    }
    v.builds.sort();
    if scenario_has_script(s) {
        // A script declares nothing it writes: a fact about the reading.
        v.partial = true;
        if v.note.is_empty() {
            v.note = "scénario écrit en code : ce qu'il construit n'est pas déclaré et ne peut pas être lu d'ici.".into();
        }
    }
    v
}

/// The step types this client understands well enough to say they put nothing
/// new in the flow, spelt as a real instance answers — a key that never matches
/// costs a step its reading forever, silently.
fn known_idle_step(ty: &str) -> Option<&'static str> {
    Some(match ty {
        "send_report" => "Envoie un rapport",
        "compute_metrics" => "Calcule des métriques",
        "check_dataset" => "Exécute des contrôles",
        "check_consistency" => "Vérifie la cohérence du flow",
        "set_project_vars" => "Modifie des variables de projet",
        "define_vars" => "Définit des variables de scénario",
        "kill_scenario" => "Arrête un scénario",
        "create_bundle" => "Crée un bundle",
        "package_api_service" => "Paquette un service d'API",
        _ => return None,
    })
}

/// The steps whose body is code: named, but unread — what a script writes is
/// declared nowhere.
fn code_step(ty: &str) -> Option<&'static str> {
    Some(match ty {
        "custom_python" | "exec_python" => "Exécute du Python",
        "exec_sql" => "Exécute du SQL",
        "custom_step" => "Exécute une étape personnalisée",
        _ => return None,
    })
}

/// The build modes in the words the rest of this window uses for them.
fn build_mode_words(mode: &str) -> &'static str {
    match mode.to_uppercase().as_str() {
        "RECURSIVE_BUILD" | "RECURSIVE_MISSING_ONLY" => "ce qui manque en amont",
        "RECURSIVE_FORCED_BUILD" => "tout l'amont, de force",
        "NON_RECURSIVE_FORCED_BUILD" => "cet objet seul",
        _ => "",
    }
}

fn read_step(raw: &Obj, i: usize) -> StepView {
    let mut step = StepView {
        index: i + 1,
        r#type: first_string(raw, &["type", "stepType"]).into(),
        name: first_string(raw, &["name", "id"]).into(),
        enabled: !bool_at(raw, &["disabled"]) && bool_default(raw, true, &["enabled", "active"]),
        toggleable: raw.contains_key("enabled") || raw.contains_key("disabled"),
        ..Default::default()
    };
    if step.name.is_empty() {
        step.name = step.r#type.clone();
    }
    let params = obj_of(raw, "params");
    let empty = Obj::new();
    let p = params.unwrap_or(&empty);
    let ty = step.r#type.clone();
    if ty == "build_flowitem" || ty == "build" {
        step.effect = StepEffect::Builds;
        step.builds = build_refs(params);
        step.action = "Construit".into();
        // jobType is what a real instance calls it; buildMode costs nothing.
        let mode = first_string(p, &["jobType", "buildMode"]);
        step.mode = build_mode_words(mode).into();
        step.summary = build_summary(&step.builds, mode);
        if step.builds.is_empty() {
            // A build that named nothing resolvable is a gap, not a build of
            // nothing.
            step.effect = StepEffect::Unread;
            step.reason = "étape de construction dont les objets n'ont pas pu être lus".into();
        }
    } else if ty == "run_scenario" {
        step.effect = StepEffect::NoBuild;
        step.action = "Lance".into();
        step.scenarios = scenario_refs(p);
        step.summary =
            if step.scenarios.is_empty() { "Lance un autre scénario".into() } else { format!("Lance {}", step.scenarios.join(", ")) };
    } else if ty == "clear_items" {
        // Emptying is a write, and the opposite of a build: these refs in
        // `builds` would let coverage say a scenario builds a table it empties.
        step.effect = StepEffect::NoBuild;
        step.action = "Vide".into();
        step.clears = build_refs(params);
        step.summary = format!("Vide {}", human_refs(&step.clears));
    } else if let Some(words) = known_idle_step(&ty) {
        step.effect = StepEffect::NoBuild;
        step.action = words.into();
        step.summary = words.into();
    } else if let Some(words) = code_step(&ty) {
        step.effect = StepEffect::Unread;
        step.action = words.into();
        step.summary = words.into();
        step.reason = "ce que ce code écrit n'est déclaré nulle part et ne peut pas être lu d'ici".into();
        step.code = read_step_code(raw);
    } else {
        step.effect = StepEffect::Unread;
        step.action = format!("Étape {ty}");
        step.summary = format!("Étape {ty}");
        step.reason = format!("étape {ty} : ce qu'elle écrit n'est pas déclaré");
    }
    step
}

/// The objects a build step names, in the flow's own spelling: PROJECTKEY.name
/// for another project's.
fn build_refs(params: Option<&Obj>) -> Vec<String> {
    maps_at(params, &["builds", "watches", "items", "objects"])
        .into_iter()
        .filter_map(|item| {
            let name = first_string(item, &["itemId", "id", "name", "datasetName"]);
            if name.is_empty() {
                return None;
            }
            Some(match str_of(item, "projectKey") {
                "" => name.to_string(),
                p => format!("{p}.{name}"),
            })
        })
        .collect()
}

fn scenario_refs(params: &Obj) -> Vec<String> {
    let mut out = Vec::new();
    let id = first_string(params, &["scenarioId", "scenario"]);
    if !id.is_empty() {
        out.push(id.to_string());
    }
    for item in maps_at(Some(params), &["scenarios"]) {
        let id = first_string(item, &["scenarioId", "id", "name"]);
        if !id.is_empty() {
            out.push(id.to_string());
        }
    }
    out
}

fn build_summary(refs: &[String], mode: &str) -> String {
    let mut out = format!("Construit {}", human_refs(refs));
    let words = build_mode_words(mode);
    if !words.is_empty() {
        out += &format!(" — {words}");
    }
    out
}

/// The first object named and the rest counted: a step that builds forty
/// datasets has a name worth reading and thirty-nine that are not.
fn human_refs(refs: &[String]) -> String {
    match refs.len() {
        0 => "des objets non nommés".into(),
        1 => refs[0].clone(),
        n => format!("{} et {} autre(s)", refs[0], n - 1),
    }
}

fn read_trigger(raw: &Obj, i: usize) -> TriggerView {
    let mut t = TriggerView {
        r#type: first_string(raw, &["type", "triggerType"]).into(),
        active: bool_default(raw, true, &["active", "enabled"]),
        ..Default::default()
    };
    let params = obj_of(raw, "params").unwrap_or(raw);
    match t.r#type.as_str() {
        "temporal" => (t.summary, t.reason) = temporal_words(params),
        "ds_modified" | "dataset_modified" | "dataset_change" => {
            // A real instance spells it ds_modified and puts what it watches
            // under `watches`, with a build step's shape.
            t.datasets = build_refs(Some(params));
            if t.datasets.is_empty() {
                t.datasets = strings_at(params, &["datasetsRefs", "datasets"]);
            }
            if t.datasets.is_empty() {
                t.summary = "Quand un dataset change".into();
                t.reason = "déclencheur sur changement dont les datasets n'ont pas pu être lus".into();
            } else {
                t.summary = format!("Quand {} change", human_refs(&t.datasets));
            }
        }
        "" => {
            t.r#type = format!("déclencheur {}", i + 1);
            t.reason = "déclencheur sans type lisible".into();
        }
        other => {
            // Named, not phrased: no schedule is invented for a type never seen.
            t.summary = format!("Déclencheur {other}");
            t.reason = format!("déclencheur {other} : sa période n'est pas lue ici");
        }
    }
    t
}

/// A time trigger in words, refused when its fields do not add up to one. "Tous
/// les jours à 02:00" is the sort of sentence nobody re-checks, so only the
/// shapes whose fields are all present and unambiguous are phrased.
fn temporal_words(params: &Obj) -> (String, String) {
    let hour = int_at(params, &["hour", "startHour"]);
    let minute = int_at(params, &["minute", "startMinute"]).unwrap_or(0);
    let unit = first_string(params, &["repeatFrequencyUnit", "unit", "frequency"]).to_uppercase();
    let every = int_at(params, &["repeatFrequency", "every"]);
    let at = format!("{:02}h{:02}", hour.unwrap_or(0), minute);
    let s = |a: String, b: &str| (a, b.to_string());
    match unit.as_str() {
        "DAILY" | "DAY" | "DAYS" => {
            if hour.is_none() {
                return s("Tous les jours".into(), "heure du déclencheur quotidien non lue");
            }
            match every {
                Some(e) if e > 1 => s(format!("Tous les {e} jours à {at}"), ""),
                _ => s(format!("Tous les jours à {at}"), ""),
            }
        }
        "HOURLY" | "HOUR" | "HOURS" => match every {
            Some(e) if e > 1 => s(format!("Toutes les {e} heures"), ""),
            _ => s("Toutes les heures".into(), ""),
        },
        "WEEKLY" | "WEEK" | "WEEKS" => {
            let days = strings_at(params, &["daysOfWeek", "days"]);
            if days.is_empty() {
                return s("Toutes les semaines".into(), "jours de la semaine non lus");
            }
            let fr = days_in_french(&days).join(", ");
            if hour.is_none() {
                return s(format!("Le {fr}"), "heure du déclencheur hebdomadaire non lue");
            }
            s(format!("Le {fr} à {at}"), "")
        }
        "MONTHLY" | "MONTH" | "MONTHS" => {
            let when = monthly_words(first_string(params, &["monthlyRunOn"]));
            if when.is_empty() {
                return s("Tous les mois".into(), "jour du mois non lu");
            }
            if hour.is_none() {
                return s(format!("Tous les mois, {when}"), "heure du déclencheur mensuel non lue");
            }
            s(format!("Tous les mois, {when} à {at}"), "")
        }
        _ if hour.is_some() => {
            // An hour and no period: worth showing, and explicitly not a schedule.
            s(format!("À {at}"), "période du déclencheur non lue : seule l'heure a pu être lue")
        }
        _ => s("Déclencheur temporel".into(), "période du déclencheur non lue"),
    }
}

/// Which part of the month, in the spellings a real instance answers with.
fn monthly_words(v: &str) -> &'static str {
    match v.to_uppercase().as_str() {
        "FIRST_WEEK" => "la première semaine",
        "SECOND_WEEK" => "la deuxième semaine",
        "THIRD_WEEK" => "la troisième semaine",
        "FOURTH_WEEK" => "la quatrième semaine",
        "LAST_WEEK" => "la dernière semaine",
        "LAST_DAY" => "le dernier jour",
        "ON_THE_DAY" => "le jour dit",
        _ => "",
    }
}

fn days_in_french(days: &[String]) -> Vec<String> {
    days.iter()
        .map(|d| {
            match d.to_uppercase().as_str() {
                "MONDAY" => "lundi",
                "TUESDAY" => "mardi",
                "WEDNESDAY" => "mercredi",
                "THURSDAY" => "jeudi",
                "FRIDAY" => "vendredi",
                "SATURDAY" => "samedi",
                "SUNDAY" => "dimanche",
                _ => d.as_str(),
            }
            .to_string()
        })
        .collect()
}

// ---- history ----

/// One past execution.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct ScenarioRun {
    pub id: String,
    /// SUCCESS, FAILED, WARNING or ABORTED as DSS spells them, empty when the
    /// instance did not say — a run left unmarked is honest.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub outcome: String,
    /// Epoch milliseconds, zero when unknown. A run still going has an end of
    /// zero, which is not a duration of zero.
    #[serde(skip_serializing_if = "is_zero")]
    pub start: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub end: i64,
    /// What set it off: a schedule and a hand explain the same run differently.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub trigger: String,
}

fn is_zero(n: &i64) -> bool {
    *n == 0
}

impl ScenarioRun {
    pub fn running(&self) -> bool {
        self.end == 0 && self.start != 0
    }
}

impl Client {
    /// A scenario's recent executions, newest first. Client-only endpoint, read
    /// defensively and treated as decoration over the settings.
    pub async fn scenario_runs(&self, project_key: &str, id: &str, limit: usize) -> Result<Vec<ScenarioRun>> {
        let limit = if limit == 0 { 10 } else { limit }.to_string();
        let path = format!("{}/get-last-runs/", scenario_path(project_key, id));
        let raw: Vec<Obj> = self.get(&path, &[("limit", &limit)]).await?;
        Ok(raw
            .iter()
            .map(|r| {
                // The outcome sits under `result` on the instances seen so far; a
                // run reporting neither comes back unmarked, not as a success.
                let result = obj_of(r, "result");
                let mut run = ScenarioRun {
                    id: first_string(r, &["runId", "id"]).into(),
                    outcome: first_string(r, &["outcome", "status"]).to_uppercase(),
                    trigger: first_string(r, &["triggerType", "trigger"]).into(),
                    start: int_at(r, &["start", "startTime", "started"]).unwrap_or(0),
                    end: int_at(r, &["end", "endTime", "ended"]).unwrap_or(0),
                };
                if let Some(res) = result {
                    if run.outcome.is_empty() {
                        run.outcome = first_string(res, &["outcome", "status"]).to_uppercase();
                    }
                    if run.start == 0 {
                        run.start = int_at(res, &["start", "startTime"]).unwrap_or(0);
                    }
                    if run.end == 0 {
                        run.end = int_at(res, &["end", "endTime"]).unwrap_or(0);
                    }
                }
                run
            })
            .collect())
    }

    /// Asks DSS to run one now, and returns whatever handle this version uses.
    pub async fn run_scenario(&self, project_key: &str, id: &str) -> Result<String> {
        let out: Obj = self.post(&format!("{}/run", scenario_path(project_key, id)), &[], Some(&json!({}))).await?;
        Ok(first_string(&out, &["runId", "id", "triggerId"]).into())
    }
}

// ---- coverage ----

/// What builds what, and what nothing builds.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Coverage {
    /// A flow ref to the active scenarios that build it, in id order. One that is
    /// switched off declares what it would build and builds nothing.
    pub by_object: BTreeMap<String, Vec<String>>,
    /// Objects a recipe produces — so something is meant to build them — and
    /// that no active scenario does. A source table nobody builds is not one.
    pub orphans: Vec<String>,
    /// The scenarios that write something unread: the reason `orphans` is a list
    /// of candidates and not a proof.
    pub unsure: Vec<String>,
}

/// What the scenarios say they build, crossed with what the flow says is built
/// at all.
pub fn coverage_of(g: Option<&Graph>, scenarios: &[ScenarioView]) -> Coverage {
    let mut cov = Coverage::default();
    for s in scenarios {
        if s.partial {
            cov.unsure.push(s.id.clone());
        }
        if !s.active {
            continue;
        }
        for r in &s.builds {
            cov.by_object.entry(r.clone()).or_default().push(s.id.clone());
        }
    }
    for list in cov.by_object.values_mut() {
        list.sort();
    }
    cov.unsure.sort();
    let Some(g) = g else { return cov };
    // Produced by a recipe is what makes an object one somebody meant to build.
    let kind: HashMap<&str, NodeKind> = g.nodes.iter().map(|n| (n.id.as_str(), n.kind)).collect();
    let produced: HashSet<&str> =
        g.edges.iter().filter(|e| kind.get(e.from.as_str()) == Some(&NodeKind::Recipe)).map(|e| e.to.as_str()).collect();
    cov.orphans = g
        .nodes
        .iter()
        .filter(|n| n.kind != NodeKind::Recipe && produced.contains(n.id.as_str()) && !cov.by_object.contains_key(&n.id))
        .map(|n| n.id.clone())
        .collect();
    cov.orphans.sort();
    cov
}

// ---- creating ----

impl Client {
    /// A scenario built from one that already works here: a *copy* with the
    /// identity and the history removed, never a literal. With nothing to copy
    /// it refuses and says why — that is the answer, not a gap.
    pub async fn new_scenario(&self, project_key: &str, from: &str, id: &str, name: &str) -> Result<Obj> {
        if from.is_empty() {
            bail!("aucun scénario à copier : le premier scénario d'un projet se crée dans DSS, les suivants s'en inspireront");
        }
        // The read's own error stays underneath: a model that is not there is
        // a 404, with its hint, not a gateway failure.
        let source = self.scenario_def(project_key, from).await.map_err(|e| {
            let said = format!("modèle {from} illisible : {e:#}");
            e.context(said)
        })?;
        let def = clean_scenario(&source.settings, id, name);
        self.post(&format!("/projects/{}/scenarios/", escape(project_key)), &[], Some(&def)).await
    }
}

/// Strips from a copy what identifies the original and what is its past. The new
/// scenario comes back **inactive**: something that starts writing to the flow
/// on a schedule nobody has read yet is not a default anyone should undo.
pub fn clean_scenario(def: &Obj, id: &str, name: &str) -> Obj {
    let mut out = def.clone();
    for key in ["versionTag", "creationTag", "checklists", "customFields", "lastRun", "nextRun", "lastRunOn", "lastSuccessfulRun"] {
        out.remove(key);
    }
    out.insert("id".into(), json!(id));
    out.insert("name".into(), json!(name));
    out.insert("active".into(), json!(false));
    out
}
