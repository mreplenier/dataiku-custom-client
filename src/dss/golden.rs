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
