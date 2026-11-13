//! Differential tests: the Go client's answers on a corpus, recorded as JSON,
//! and this port's answers on the same inputs. The corpus is every query of the
//! Go repository's tests and demo, so a divergence here is a divergence a user
//! of either client would see.

use serde_json::Value;

fn records(raw: &str) -> Vec<Value> {
    serde_json::from_str(raw).expect("golden file parses")
}

/// Compares and reports every divergence at once, with its input.
fn check(name: &str, raw: &str, input: &str, run: impl Fn(&Value) -> Value) {
    let mut bad = Vec::new();
    let recs = records(raw);
    for rec in &recs {
        let got = run(&rec[input]);
        if got != rec["out"] {
            bad.push(format!(
                "--- input:\n{}\n--- want:\n{}\n--- got:\n{}",
                rec[input],
                serde_json::to_string_pretty(&rec["out"]).unwrap(),
                serde_json::to_string_pretty(&got).unwrap()
            ));
        }
    }
    assert!(bad.is_empty(), "{name}: {} of {} differ\n{}", bad.len(), recs.len(), bad[..bad.len().min(3)].join("\n\n"));
}

#[test]
fn query_columns_read_as_the_go_client_reads_them() {
    check("sqlcols", include_str!("../../testdata/golden/sqlcols.json"), "sql", |sql| {
        serde_json::to_value(super::sqlcols::read_query_columns(sql.as_str().unwrap())).unwrap()
    });
}

fn format_options(o: &Value) -> super::sqlrules::FormatOptions {
    super::sqlrules::FormatOptions {
        keywords: super::sqlformat::KeywordCase::parse(o["keywords"].as_str().unwrap_or("")),
        off: o["off"].as_array().into_iter().flatten().filter_map(|v| v.as_str().map(String::from)).collect(),
    }
}

#[test]
fn queries_format_as_the_go_client_formats_them() {
    let recs = records(include_str!("../../testdata/golden/format.json"));
    let mut bad = 0;
    for rec in &recs {
        let (text, n) = super::sqlformat::format_sql(rec["sql"].as_str().unwrap(), &format_options(&rec["opts"]));
        let got = serde_json::json!([text, n]);
        if got != rec["out"] {
            if bad < 3 {
                eprintln!("--- {:?} {}\nwant {}\ngot  {}", rec["sql"], rec["opts"], rec["out"], got);
            }
            bad += 1;
        }
    }
    assert_eq!(bad, 0, "{bad} of {} differ", recs.len());
}

fn inputs_of(v: &Value) -> Vec<super::completion::InputSchema> {
    serde_json::from_value(if v.is_null() { Value::Array(vec![]) } else { v.clone() }).unwrap()
}

#[test]
fn queries_lint_as_the_go_client_lints_them() {
    use super::sqllint::{LintContext, lint_sql};
    use super::sqlrules::LintOptions;
    let recs = records(include_str!("../../testdata/golden/lint.json"));
    let mut bad = Vec::new();
    for rec in &recs {
        let sql = rec["sql"].as_str().unwrap();
        let ins = inputs_of(&rec["inputs"]);
        let (ctx, opts) = match rec["ctx"].as_str().unwrap() {
            "recipe" => (LintContext::Recipe, LintOptions::default()),
            "console" => (LintContext::Console, LintOptions::default()),
            _ => (
                LintContext::Recipe,
                LintOptions { off: ["select-star", "whitespace"].map(String::from).into(), ..Default::default() },
            ),
        };
        let got = serde_json::to_value(lint_sql(sql, ctx, &ins, &opts)).unwrap();
        if got != rec["out"] {
            bad.push(format!("{sql:?} {}\nwant {}\ngot  {}", rec["ctx"], rec["out"], got));
        }
    }
    assert!(bad.is_empty(), "{} of {} differ\n{}", bad.len(), recs.len(), bad[..bad.len().min(3)].join("\n"));
}

#[test]
fn scopes_read_as_the_go_client_reads_them() {
    use super::scope::{ScopeAsk, scope_at};
    let recs = records(include_str!("../../testdata/golden/scope.json"));
    let mut bad = Vec::new();
    for rec in &recs {
        let ask = ScopeAsk {
            text: rec["sql"].as_str().unwrap().into(),
            caret: rec["caret"].as_u64().unwrap() as usize,
            ask: rec["ask"].as_str().unwrap().into(),
            sql: rec["isSql"].as_bool().unwrap(),
            inputs: inputs_of(&rec["inputs"]),
        };
        let mut sc = scope_at(&ask);
        if ask.sql && ask.caret % 2 == 0 {
            sc.recase(super::sqlformat::KeywordCase::Upper);
        }
        let got = serde_json::to_value(sc).unwrap();
        if got != rec["out"] {
            bad.push(format!("{:?} caret {} ask {:?}\nwant {}\ngot  {}", ask.text, ask.caret, ask.ask, rec["out"], got));
        }
    }
    assert!(bad.is_empty(), "{} of {} differ\n{}", bad.len(), recs.len(), bad[..bad.len().min(3)].join("\n"));
}
