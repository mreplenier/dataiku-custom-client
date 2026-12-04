//! The same dataset's rows on two instances.
//!
//! It cannot read both tables whole, so it reads the same hundred rows on each
//! side — in the same order, by the key, when both databases can be asked — and
//! matches them by a key column. A key read on one side and not the other is not
//! yet a missing row: it is asked about on the other side directly, and only a
//! key that side then says it does not have is reported missing. Until then the
//! row is « unchecked », never « missing ».

use crate::i18n::tr;
use std::collections::{HashMap, HashSet};

use anyhow::{Result, bail};
use serde::Serialize;

use super::Column;
use super::data::{DataSample, numeric_type};
use super::sampleprofile::at;

/// One key's row on both sides.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct RowDiff {
    pub key: String,
    /// "changed", "here" (only on this instance), "there" (only on the other) or
    /// "unknown" (read on one side, not asked of the other).
    pub kind: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub here: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub there: Vec<String>,
    /// Indices into the diff's columns of the cells that differ.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub changed: Vec<usize>,
}

/// The comparison of two reads of a dataset.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct DataDiff {
    pub key: String,
    #[serde(serialize_with = "super::null_empty")]
    pub columns: Vec<String>,
    /// Columns one side has and the other does not: not compared, and said.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub only_here: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub only_there: Vec<String>,
    pub rows: Vec<RowDiff>,
    pub same: usize,
    pub changed: usize,
    pub here_only: usize,
    pub there_only: usize,
    pub unknown: usize,
}

/// The columns that identify the rows read: never empty and never twice the
/// same value. The first one is the default key.
pub fn key_candidates(s: &DataSample) -> Vec<String> {
    s.columns
        .iter()
        .enumerate()
        .filter(|(j, _)| {
            s.profiles.get(*j).is_some_and(|p| p.empty == 0 && !s.rows.is_empty() && p.distinct == s.rows.len())
        })
        .map(|(_, c)| c.name.clone())
        .collect()
}

/// One instance's rows, indexed by key.
struct Side<'a> {
    header: &'a [String],
    rows: HashMap<&'a str, &'a [String]>,
    order: Vec<&'a str>,
}

fn index_rows<'a>(header: &'a [String], rows: &'a [Vec<String>], key: &str) -> Result<Side<'a>> {
    let Some(k) = header.iter().rposition(|h| h == key) else {
        bail!("{}", tr(format!("column {key} was not read"), format!("la colonne {key} n'a pas été lue")));
    };
    let mut s = Side { header, rows: HashMap::new(), order: Vec::new() };
    for row in rows {
        let v = at(row, k);
        if s.rows.insert(v, row).is_some() {
            bail!("{}", tr(format!("key {key} does not identify the rows: « {v} » is in it twice"), format!("la clé {key} n'identifie pas les lignes : « {v} » y est deux fois")));
        }
        s.order.push(v);
    }
    Ok(s)
}

/// The keys read on one side and not on the other, to be asked of the side
/// that did not stream them.
pub fn missing_keys(
    here_header: &[String],
    here: &[Vec<String>],
    there_header: &[String],
    there: &[Vec<String>],
    key: &str,
) -> Result<(Vec<String>, Vec<String>)> {
    let h = index_rows(here_header, here, key)?;
    let t = index_rows(there_header, there, key)?;
    let ask_there = h.order.iter().filter(|k| !t.rows.contains_key(*k)).map(|k| k.to_string()).collect();
    let ask_here = t.order.iter().filter(|k| !h.rows.contains_key(*k)).map(|k| k.to_string()).collect();
    Ok((ask_there, ask_here))
}

fn same_number(a: &str, b: &str) -> bool {
    matches!((a.trim().parse::<f64>(), b.trim().parse::<f64>()), (Ok(x), Ok(y)) if x == y)
}

/// Matches the rows of two reads by key. `asked_*` says each side's direct
/// lookups went through: a key one side did not return then is a row that side
/// does not have. Rows in this side's order, then the other's.
#[allow(clippy::too_many_arguments)]
pub fn compare_rows(
    here_header: &[String],
    here: &[Vec<String>],
    there_header: &[String],
    there: &[Vec<String>],
    key: &str,
    schema: &[Column],
    asked_here: bool,
    asked_there: bool,
) -> Result<DataDiff> {
    let h = index_rows(here_header, here, key)?;
    let t = index_rows(there_header, there, key)?;
    let numeric: HashMap<&str, bool> = schema.iter().map(|c| (c.name.as_str(), numeric_type(&c.r#type))).collect();
    let mut d = DataDiff { key: key.into(), ..Default::default() };
    let theirs: HashMap<&str, usize> = t.header.iter().enumerate().map(|(i, n)| (n.as_str(), i)).collect();
    let mine: HashSet<&str> = h.header.iter().map(String::as_str).collect();
    let (mut hi, mut ti) = (Vec::new(), Vec::new());
    for (i, name) in h.header.iter().enumerate() {
        match theirs.get(name.as_str()) {
            Some(&j) => {
                d.columns.push(name.clone());
                hi.push(i);
                ti.push(j);
            }
            None => d.only_here.push(name.clone()),
        }
    }
    d.only_there = t.header.iter().filter(|n| !mine.contains(n.as_str())).cloned().collect();
    let align = |row: &[String], idx: &[usize]| -> Vec<String> { idx.iter().map(|&i| at(row, i).to_string()).collect() };
    for k in &h.order {
        let mine_row = align(h.rows[k], &hi);
        let Some(their_row) = t.rows.get(k) else {
            let kind = if asked_there {
                d.here_only += 1;
                "here"
            } else {
                d.unknown += 1;
                "unknown"
            };
            d.rows.push(RowDiff { key: k.to_string(), kind: kind.into(), here: mine_row, ..Default::default() });
            continue;
        };
        let other = align(their_row, &ti);
        let changed: Vec<usize> = (0..mine_row.len())
            .filter(|&j| {
                let (a, b) = (&mine_row[j], &other[j]);
                !(a == b || (numeric.get(d.columns[j].as_str()).copied().unwrap_or(false) && same_number(a, b)))
            })
            .collect();
        if changed.is_empty() {
            d.same += 1;
            continue;
        }
        d.changed += 1;
        d.rows.push(RowDiff { key: k.to_string(), kind: "changed".into(), here: mine_row, there: other, changed });
    }
    for k in &t.order {
        if h.rows.contains_key(k) {
            continue;
        }
        let kind = if asked_here {
            d.there_only += 1;
            "there"
        } else {
            d.unknown += 1;
            "unknown"
        };
        d.rows.push(RowDiff { key: k.to_string(), kind: kind.into(), there: align(t.rows[k], &ti), ..Default::default() });
    }
    Ok(d)
}

impl DataDiff {
    /// The comparison in one line.
    pub fn summary(&self, here: &str, there: &str) -> String {
        let mut parts = Vec::new();
        let mut add = |n: usize, one: &str, many: &str| {
            if n > 0 {
                parts.push(format!("{n} {}", if n > 1 { many } else { one }));
            }
        };
        add(self.same, tr("identical", "identique"), tr("identical", "identiques"));
        add(self.changed, tr("changed", "modifiée"), tr("changed", "modifiées"));
        let (h, t) = (tr(format!("only on {here}"), format!("seulement sur {here}")), tr(format!("only on {there}"), format!("seulement sur {there}")));
        add(self.here_only, &h, &h);
        add(self.there_only, &t, &t);
        add(self.unknown, tr("unchecked", "non vérifiée"), tr("unchecked", "non vérifiées"));
        if parts.is_empty() {
            return tr("No row read on either side", "Aucune ligne lue d'un côté comme de l'autre").into();
        }
        parts.join(" · ")
    }
}
