//! Final coordinates for a flow: the layered pipeline, the zones' boxes, the
//! lanes by colour, and the column lineage's tables.

pub mod columns;
pub mod gorand;
pub mod lanes;
pub mod layered;
pub mod text;
pub mod zoned;

pub use lanes::Lane;
pub use layered::*;
pub use text::*;

#[cfg(test)]
mod golden {
    use serde_json::Value;

    use super::*;
    use crate::model::{Edge as GEdge, Graph, Node as GNode, NodeKind, Zone};

    /// Numbers compared as numbers: Go writes 12 where serde writes 12.0.
    pub(crate) fn same(a: &Value, b: &Value) -> bool {
        match (a, b) {
            (Value::Number(x), Value::Number(y)) => x.as_f64() == y.as_f64(),
            (Value::Array(x), Value::Array(y)) => x.len() == y.len() && x.iter().zip(y).all(|(a, b)| same(a, b)),
            (Value::Object(x), Value::Object(y)) => {
                x.len() == y.len() && x.iter().all(|(k, v)| y.get(k).is_some_and(|w| same(v, w)))
            }
            (Value::Null, Value::Array(y)) | (Value::Array(y), Value::Null) => y.is_empty(),
            _ => a == b,
        }
    }

    /// The first place two values differ, for the report.
    pub(crate) fn first_diff(a: &Value, b: &Value, path: &str) -> Option<String> {
        match (a, b) {
            (Value::Array(x), Value::Array(y)) => {
                if x.len() != y.len() {
                    return Some(format!("{path}: len {} vs {}", x.len(), y.len()));
                }
                x.iter().zip(y).enumerate().find_map(|(i, (a, b))| first_diff(a, b, &format!("{path}[{i}]")))
            }
            (Value::Object(x), Value::Object(y)) => {
                for (k, v) in x {
                    match y.get(k) {
                        None => return Some(format!("{path}.{k} missing")),
                        Some(w) => {
                            if let Some(d) = first_diff(v, w, &format!("{path}.{k}")) {
                                return Some(d);
                            }
                        }
                    }
                }
                y.keys().find(|k| !x.contains_key(*k)).map(|k| format!("{path}.{k} extra"))
            }
            _ if same(a, b) => None,
            _ => Some(format!("{path}: {a} vs {b}")),
        }
    }

    pub(crate) fn kind_of(s: &str) -> NodeKind {
        match s {
            "dataset" => NodeKind::Dataset,
            "recipe" => NodeKind::Recipe,
            "managed_folder" => NodeKind::ManagedFolder,
            "saved_model" => NodeKind::SavedModel,
            "streaming_endpoint" => NodeKind::StreamingEndpoint,
            "model_evaluation_store" => NodeKind::ModelEvaluationStore,
            _ => NodeKind::Unknown,
        }
    }

    pub(crate) fn graph_of(v: &Value) -> Graph {
        let s = |n: &Value, k: &str| n[k].as_str().unwrap_or("").to_string();
        let nodes = v["nodes"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|n| GNode {
                id: s(n, "id"),
                name: s(n, "name"),
                kind: kind_of(&s(n, "kind")),
                sub_type: s(n, "subType"),
                zone: s(n, "zone"),
                foreign_project: s(n, "foreign"),
                ..Default::default()
            })
            .collect();
        let edges = v["edges"].as_array().into_iter().flatten().map(|e| GEdge::new(e[0].as_str().unwrap(), e[1].as_str().unwrap())).collect();
        let mut g = Graph::new(v["key"].as_str().unwrap_or(""), nodes, edges);
        g.zones = v["zones"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|z| Zone { id: s(z, "id"), name: s(z, "name"), color: s(z, "color"), empty: z["empty"].as_bool().unwrap_or(false) })
            .collect();
        g
    }

    #[test]
    fn flows_lay_out_where_the_go_client_put_them() {
        let raw = crate::dss::golden::golden_path("layout");
        let recs: Vec<Value> = serde_json::from_str(&raw).unwrap();
        let mut bad = Vec::new();
        for rec in &recs {
            let g = graph_of(&rec["graph"]);
            let mut o = Options { char_scale: rec["opts"]["charScale"].as_f64().unwrap_or(0.0), ..Default::default() };
            if let Some(m) = rec["opts"]["laneNames"].as_object() {
                o.lane_names = m.iter().map(|(k, v)| (k.clone(), v.as_str().unwrap().to_string())).collect();
            }
            if let Some(f) = rec["opts"].get("laneFrame") {
                o.lane_frame = serde_json::from_value(f.clone()).unwrap();
            }
            let got = serde_json::to_value(compute(&g, &o)).unwrap();
            if !same(&got, &rec["out"]) {
                bad.push(format!("#{} {} ({} nodes, {} zones) got vs want: {}", recs.iter().position(|r| std::ptr::eq(r, rec)).unwrap(), g.project_key, g.nodes.len(), g.zones.len(),
                    first_diff(&got, &rec["out"], "").unwrap_or_default()));
            }
        }
        assert!(bad.is_empty(), "{} of {} differ\n{}", bad.len(), recs.len(), bad.join("\n\n"));
    }
}

#[cfg(test)]
mod golden_columns {
    use serde_json::Value;

    use super::columns::*;

    #[test]
    fn column_lineages_lay_out_as_the_go_client_lays_them() {
        let recs: Vec<Value> = serde_json::from_str(&crate::dss::golden::golden_path("columns")).unwrap();
        let s = |v: &Value, k: &str| v[k].as_str().unwrap_or("").to_string();
        let mut bad = Vec::new();
        for (i, rec) in recs.iter().enumerate() {
            let boxes: Vec<ColBox> = rec["boxes"]
                .as_array()
                .into_iter()
                .flatten()
                .map(|b| ColBox {
                    id: s(b, "ID"),
                    title: s(b, "Title"),
                    sub: s(b, "Sub"),
                    columns: b["Columns"].as_array().into_iter().flatten().map(|c| ColCell { name: s(c, "Name"), r#type: s(c, "Type") }).collect(),
                    others: b["Others"].as_u64().unwrap_or(0) as usize,
                    focus: b["Focus"].as_bool().unwrap_or(false),
                    lane: b["Lane"].as_u64().unwrap_or(0) as usize,
                })
                .collect();
            let wires: Vec<ColWire> = rec["wires"]
                .as_array()
                .into_iter()
                .flatten()
                .map(|w| ColWire { from: s(w, "From"), from_col: s(w, "FromCol"), to: s(w, "To"), to_col: s(w, "ToCol") })
                .collect();
            let got = serde_json::to_value(layout_columns(&boxes, &wires, 0.0)).unwrap();
            if let Some(d) = super::golden::first_diff(&got, &rec["out"], "") {
                bad.push(format!("#{i}: {d}"));
            }
        }
        assert!(bad.is_empty(), "{} of {} differ\n{}", bad.len(), recs.len(), bad.join("\n"));
    }
}
