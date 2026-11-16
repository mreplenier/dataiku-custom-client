use serde_json::Value;

use super::*;
use crate::layout::{Options, compute};
use crate::model::{Detail, Edge, Zone};

fn kind_of(s: &str) -> NodeKind {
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

fn graph_of(v: &Value) -> Graph {
    let s = |n: &Value, k: &str| n[k].as_str().unwrap_or("").to_string();
    let details = v["details"].as_array().cloned().unwrap_or_default();
    let nodes = v["nodes"]
        .as_array()
        .into_iter()
        .flatten()
        .enumerate()
        .map(|(i, n)| Node {
            id: s(n, "id"),
            name: s(n, "name"),
            kind: kind_of(&s(n, "kind")),
            sub_type: s(n, "subType"),
            zone: s(n, "zone"),
            foreign_project: s(n, "foreign"),
            details: details.get(i).and_then(|d| serde_json::from_value::<Option<Vec<Detail>>>(d.clone()).unwrap()),
            ..Default::default()
        })
        .collect();
    let edges = v["edges"].as_array().into_iter().flatten().map(|e| Edge::new(e[0].as_str().unwrap(), e[1].as_str().unwrap())).collect();
    let mut g = Graph::new(v["key"].as_str().unwrap_or(""), nodes, edges);
    g.zones = v["zones"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|z| Zone { id: s(z, "id"), name: s(z, "name"), color: s(z, "color"), empty: z["empty"].as_bool().unwrap_or(false) })
        .collect();
    g
}

/// The first line two texts differ on, for the report.
fn first_line_diff(a: &str, b: &str) -> String {
    let at = a.bytes().zip(b.bytes()).position(|(x, y)| x != y).unwrap_or(a.len().min(b.len()));
    let from = at.saturating_sub(120);
    let cut = |s: &str| s.get(from..(at + 120).min(s.len())).unwrap_or("").to_string();
    format!("at byte {at} (lens {} / {})\n  rust: {}\n  go:   {}", a.len(), b.len(), cut(a), cut(b))
}

#[test]
fn documents_read_as_the_go_client_wrote_them() {
    let recs: Vec<Value> = serde_json::from_str(&crate::dss::golden::golden_path("doc")).unwrap();
    let read_at = DateTime::parse_from_rfc3339("2026-03-04T09:05:00Z").unwrap();
    let fonts = [Font { family: "Inter".into(), weight: "100 900".into(), range: "U+0000-00FF".into(), woff2: b"abc".to_vec() }];
    let mut bad = Vec::new();
    for (i, rec) in recs.iter().enumerate() {
        let g = graph_of(&rec["graph"]);
        let res = compute(&g, &Options { char_scale: 1.0, ..Default::default() });
        let input = Input {
            project: serde_json::from_value(rec["project"].clone()).unwrap(),
            instance: "dev".into(),
            read_at: Some(read_at),
            graph: &g,
            layout: &res,
            schemas: serde_json::from_value(rec["schemas"].clone()).unwrap(),
            notes: serde_json::from_value::<Option<Vec<String>>>(rec["notes"].clone()).unwrap().unwrap_or_default(),
        };
        let d = build(&input);
        let html = String::from_utf8(d.html(&fonts)).unwrap();
        let want = rec["html"].as_str().unwrap();
        if html != want {
            bad.push(format!("#{i} {} html {}", g.project_key, first_line_diff(&html, want)));
        }
        let md = d.markdown();
        let want: BTreeMap<String, String> = serde_json::from_value(rec["markdown"].clone()).unwrap();
        let got: BTreeMap<String, String> = md.into_iter().map(|(k, v)| (k, String::from_utf8(v).unwrap())).collect();
        if got.keys().ne(want.keys()) {
            bad.push(format!("#{i} markdown files {:?} vs {:?}", got.keys().collect::<Vec<_>>(), want.keys().collect::<Vec<_>>()));
        }
        for (k, w) in &want {
            if let Some(v) = got.get(k).filter(|v| *v != w) {
                bad.push(format!("#{i} {k} {}", first_line_diff(v, w)));
            }
        }
    }
    assert!(bad.is_empty(), "{} differences over {} documents\n{}", bad.len(), recs.len(), bad.join("\n"));
}
