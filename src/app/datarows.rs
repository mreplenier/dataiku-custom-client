//! A dataset's rows, in the dataset panel's Données view, as datarows.js
//! has them. What is on screen is always the answer to one read, and the
//! read is what the chips above the table describe: the filter, the order,
//! the columns left out. Every change to it is a new read — the server
//! decides where it goes and says which — and this keeps the spec, draws
//! the answer, and offers what can be asked next.

use eframe::egui::{self, Align2, Rect, Sense, Stroke, pos2, vec2};

use super::Task;
use super::kit::{self, Skeleton};
use super::sample::{Offer, Sample, Said, col_name};
use super::theme::{Palette, mono};
use crate::dss::data::{DatasetRead, SampleColumn};
use crate::dss::rowfilter::FilterTerm;
use crate::dss::tablesql::{ReadSpec, SortKey};
use crate::ui::Server;

pub(crate) struct Rows {
    instance: String,
    project: String,
    pub name: String,
    spec: ReadSpec,
    /// A read on its way, the spec it asks and when it left.
    reading: Option<(String, Task<Result<DatasetRead, String>>, f64)>,
    /// The last answer, and the spec it answered: reused only for the very
    /// question it was.
    got: Option<(String, Result<DatasetRead, String>)>,
    /// What the menus offer, from the last read that came back — kept apart
    /// so that a read that failed still leaves a filter to undo.
    all: Vec<SampleColumn>,
    sample: Sample,
    sent_open: bool,
    /// What the footer says, and whether it warns.
    pub note: (String, bool),
}

fn key(spec: &ReadSpec) -> String {
    serde_json::to_string(spec).unwrap_or_default()
}

impl Rows {
    pub fn new(instance: &str, project: &str, name: &str) -> Rows {
        Rows {
            instance: instance.into(),
            project: project.into(),
            name: name.into(),
            spec: ReadSpec::default(),
            reading: None,
            got: None,
            all: vec![],
            sample: Sample::default(),
            sent_open: false,
            note: (String::new(), false),
        }
    }

    /// `showRows`: read unless the answer on hand is to this very spec.
    pub fn show(&mut self, server: &Server, ctx: &egui::Context) {
        let k = key(&self.spec);
        if self.reading.as_ref().is_some_and(|r| r.0 == k) || self.got.as_ref().is_some_and(|g| g.0 == k && g.1.is_ok()) {
            self.say();
            return;
        }
        self.load(server, ctx);
    }

    fn load(&mut self, server: &Server, ctx: &egui::Context) {
        let (s, i, p, n, spec) = (server.clone(), self.instance.clone(), self.project.clone(), self.name.clone(), self.spec.clone());
        let task = Task::spawn(ctx, async move {
            let client = s.client(&i).map_err(|e| format!("{e:#}"))?;
            s.dataset_rows(&client, &p, &n, &spec).await.map_err(|e| e.said())
        });
        self.reading = Some((key(&self.spec), task, ctx.input(|i| i.time)));
        self.note = (String::new(), false);
    }

    /// A change to what is read, read at once.
    fn ask(&mut self, server: &Server, ctx: &egui::Context, said: Said) {
        match said {
            Said::Note(t) => self.note = (t, false),
            Said::Filter(t) => {
                let same = |x: &FilterTerm| x.column == t.column && x.op == t.op && x.value == t.value;
                if !self.spec.filter.iter().any(same) {
                    self.spec.filter.push(t);
                }
                self.load(server, ctx);
            }
            Said::ServerSort(sort) => {
                self.spec.sort = sort.map(|(column, desc)| SortKey { column, desc });
                self.spec.random = false;
                self.load(server, ctx);
            }
            Said::Hide(c) => {
                let shown: Vec<String> = if self.spec.columns.is_empty() { self.all.iter().map(|x| x.name.clone()).collect() } else { self.spec.columns.clone() };
                let next: Vec<String> = shown.into_iter().filter(|x| *x != c).collect();
                if !next.is_empty() {
                    // Every column is no column list at all.
                    self.spec.columns = if next.len() == self.all.len() { vec![] } else { next };
                    self.load(server, ctx);
                }
            }
        }
    }

    /// `render`'s line for the footer: where the rows were read, or why
    /// they could not be.
    fn say(&mut self) {
        let Some((_, got)) = &self.got else { return };
        let asked = !self.spec.filter.is_empty() || self.spec.random || self.spec.sort.is_some();
        self.note = match got {
            Err(_) => (if asked { "Lecture impossible : retirer ou corriger ce qui est demandé." } else { "Lecture impossible." }.into(), true),
            Ok(r) if r.sample.filter.as_ref().is_some_and(|f| f.ignored > 0) => ("Filtre non appliqué par cette instance.".into(), true),
            Ok(r) => {
                let s = &r.source;
                (
                    if s.kind == "sql" {
                        if s.direct.is_empty() { format!("Lecture seule · lu dans la base, sur {}.", s.connection) } else { format!("Lecture seule · lu par {}, à la place de {} dans DSS.", s.direct, s.connection) }
                    } else if s.why.is_empty() {
                        "Lecture seule · lu par DSS.".into()
                    } else {
                        format!("Lecture seule · lu par DSS (pas en direct : {}).", s.why)
                    },
                    false,
                )
            }
        };
    }

    /// `loadingText`.
    fn loading_text(&self) -> String {
        let name = &self.name;
        if self.spec.random {
            format!("Tirage de lignes de {name} au hasard…")
        } else if !self.spec.filter.is_empty() {
            format!("Lecture des premières lignes de {name} qui passent le filtre…")
        } else if let Some(s) = &self.spec.sort {
            format!("Lecture de {name} trié par {}…", s.column)
        } else {
            format!("Lecture des premières lignes de {name}…")
        }
    }

    /// `termLabel`: a term as the operators the read offered name it.
    fn term_label(&self, t: &FilterTerm, ops: &DatasetRead, case: &str) -> String {
        if t.op == "search" {
            return format!("« {} » dans le texte", t.value);
        }
        let numeric = self.all.iter().find(|c| c.name == t.column).is_some_and(|c| c.numeric);
        let op = ops.sample.operators.as_ref().and_then(|o| o.get(if numeric { "num" } else { "text" })).and_then(|list| list.iter().find(|o| o.op == t.op));
        let value = if op.is_some_and(|o| o.no_value) { String::new() } else { format!(" {}", t.value) };
        format!("{} {}{value}", col_name(&t.column, case), op.map_or(t.op.as_str(), |o| o.label))
    }

    /// The view over `area`.
    pub fn ui(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette, area: Rect, case: &str) {
        let ctx = ui.ctx().clone();
        if let Some((k, task, _)) = &mut self.reading
            && let Some(got) = task.ready()
        {
            let (k, got) = (k.clone(), std::mem::replace(got, Err(String::new())));
            self.reading = None;
            if let Ok(r) = &got {
                self.all = if r.all_columns.is_empty() { r.sample.columns.clone() } else { r.all_columns.clone() };
                self.sample = Sample::default();
            }
            self.got = Some((k, got));
            self.say();
        }
        let painter = ui.painter_at(area);
        painter.rect_filled(area, 0.0, p.bg_panel);
        let (left, w) = (area.left(), area.width());
        let mut y = area.top();

        // `.smp-filter`: the chips of what was asked, each with its cross.
        let mut chips: Vec<(String, Unset)> = vec![];
        if let Some((_, Ok(r))) = &self.got {
            chips.extend(self.spec.filter.iter().enumerate().map(|(i, t)| (self.term_label(t, r, case), Unset::Filter(i))));
        }
        if let Some(s) = &self.spec.sort {
            chips.push((format!("trié par {} {}", col_name(&s.column, case), if s.desc { "↓" } else { "↑" }), Unset::Sort));
        }
        if self.spec.random {
            chips.push(("au hasard".into(), Unset::Random));
        }
        if !self.spec.columns.is_empty() {
            let hidden = self.all.len().saturating_sub(self.spec.columns.len());
            let s = if hidden > 1 { "s" } else { "" };
            chips.push((format!("{hidden} colonne{s} masquée{s}"), Unset::Columns));
        }
        let mut unset = None;
        if !chips.is_empty() {
            let (bar, u) = chip_bar(ui, &painter, p, left, y, w, &chips);
            y = bar;
            unset = u;
        }

        let reading = self.reading.as_ref().map(|r| r.2);
        if let Some(since) = reading {
            let ny = kit::note(&painter, p, left, y, w, &self.loading_text(), false);
            Skeleton::Table.paint(ui, &painter, p, left, ny, w, since);
        } else if let Some((_, got)) = &self.got {
            match got {
                Err(e) => {
                    kit::note(&painter, p, left, y, w, e, true);
                }
                Ok(r) => {
                    // A filter not applied, or a read that could not go where
                    // it should have, is said above the rows: these rows are
                    // not the ones the chips describe.
                    let ignored = r.sample.filter.as_ref().is_some_and(|f| f.ignored > 0);
                    let asked = !self.spec.filter.is_empty() || self.spec.sort.is_some() || self.spec.random;
                    if ignored && let Some(first) = r.sample.notes.first() {
                        y = kit::note(&painter, p, left, y, w, first, true);
                    }
                    if !r.source.fallback.is_empty() && asked {
                        y = kit::note(&painter, p, left, y, w, &format!("Lu par DSS plutôt que dans la base : {}.", r.source.fallback), true);
                    }
                    let mut shown = r.sample.clone();
                    if ignored && !shown.notes.is_empty() {
                        shown.notes.remove(0);
                    }
                    let head = if r.random {
                        "Au hasard"
                    } else if let Some(f) = &r.sample.filter {
                        if f.ignored > 0 {
                            "Non filtrées"
                        } else if r.source.kind == "sql" {
                            "Filtrées par la base"
                        } else {
                            "Filtrées par DSS"
                        }
                    } else {
                        ""
                    };
                    // `sentHTML`: what went to the source, folded under the rows.
                    let (summary, pre) = if r.source.kind == "sql" {
                        let to = if r.source.direct.is_empty() { format!("{} ({})", r.source.connection, r.source.r#type) } else { r.source.direct.clone() };
                        (format!("Requête envoyée à {to}"), r.source.sql.clone())
                    } else {
                        let mut parts = vec![];
                        if !r.source.formula.is_empty() {
                            parts.push(format!("filter = {}", r.source.formula));
                        }
                        if !r.source.sampling.is_empty() {
                            parts.push(format!("sampling = {}", r.source.sampling));
                        }
                        ("Paramètres envoyés à DSS".into(), parts.join("\n"))
                    };
                    let sent_h = super::run::details_height(self.sent_open, &pre, &[]);
                    self.sample.offer = Offer { filter: true, server_sort: r.queryable, hide: true };
                    self.sample.server_sort = r.sorted.as_ref().and_then(|s| r.sample.columns.iter().position(|c| c.name == s.column).map(|j| (j, !s.desc)));
                    let rows = Rect::from_min_max(pos2(left, y), pos2(area.right(), (area.bottom() - sent_h).max(y)));
                    let said = self.sample.ui(ui, &painter, p, rows, &shown, head, case);
                    super::run::details(ui, &painter, p, &mut self.sent_open, left, rows.bottom(), w, &summary, &pre, &[]);
                    if let Some(said) = said {
                        self.ask(server, &ctx, said);
                    }
                }
            }
        }
        if let Some(u) = unset {
            match u {
                Unset::All => self.spec = ReadSpec::default(),
                Unset::Filter(i) => {
                    self.spec.filter.remove(i);
                }
                Unset::Sort => self.spec.sort = None,
                Unset::Random => self.spec.random = false,
                Unset::Columns => self.spec.columns.clear(),
            }
            self.load(server, &ctx);
        }
    }
}

/// What a chip's cross takes back.
#[derive(Clone, Copy)]
enum Unset {
    All,
    Filter(usize),
    Sort,
    Random,
    Columns,
}

/// `.smp-filter`'s chips, wrapping, "Tout retirer" after more than one;
/// answers where the bar ends and which cross was pressed.
fn chip_bar(ui: &mut egui::Ui, painter: &egui::Painter, p: &Palette, left: f32, top: f32, w: f32, chips: &[(String, Unset)]) -> (f32, Option<Unset>) {
    let (x0, right) = (left + 14.0, left + w - 14.0);
    let (mut x, mut y) = (x0, top + 8.0);
    let mut pressed = None;
    let font = mono(12.0, 400);
    let mut place = |cw: f32| {
        if x > x0 && x + cw > right {
            x = x0;
            y += 20.0 + 4.0;
        }
        let at = pos2(x, y);
        x += cw + 4.0;
        at
    };
    for (k, (label, what)) in chips.iter().enumerate() {
        let text = super::canvas::truncate(label, 280.0, |t| painter.layout_no_wrap(t.into(), font.clone(), p.text).size().x);
        let tw = painter.layout_no_wrap(text.clone(), font.clone(), p.text).size().x;
        let cw = 1.0 + 8.0 + tw + 2.0 + 16.0 + 2.0 + 1.0;
        let r = Rect::from_min_size(place(cw), vec2(cw, 20.0));
        painter.rect(r, 10.0, p.accent_soft, Stroke::new(1.0, p.accent.gamma_multiply(0.45)), egui::StrokeKind::Inside);
        painter.text(pos2(r.left() + 9.0, r.center().y), Align2::LEFT_CENTER, text, font.clone(), p.text);
        let xr = Rect::from_center_size(pos2(r.right() - 3.0 - 8.0, r.center().y), vec2(16.0, 16.0));
        let id = ui.make_persistent_id(("smp-chip", k));
        let resp = ui.interact(xr, id, Sense::click());
        if resp.hovered() {
            painter.rect_filled(xr, 8.0, p.bg_hover);
            ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
        }
        painter.text(xr.center(), Align2::CENTER_CENTER, "×", mono(12.0, 400), if resp.hovered() { p.text } else { p.text_dim });
        if resp.clicked() {
            pressed = Some(*what);
        }
    }
    if chips.len() > 1 {
        let label = "Tout retirer";
        let bw = kit::tiny_width(painter, p, label);
        let r = Rect::from_min_size(place(bw), vec2(bw, 20.0));
        if kit::tiny(ui, painter, p, r, ui.make_persistent_id("smp-unset-all"), label, false) {
            pressed = Some(Unset::All);
        }
    }
    let bottom = y + 20.0 + 8.0;
    painter.hline((left)..=(left + w), bottom + 0.5, Stroke::new(1.0, p.border));
    (bottom + 1.0, pressed)
}
