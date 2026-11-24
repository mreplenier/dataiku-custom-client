//! What a project builds by itself, as scenarios.js and scenario.js show it:
//! the list the top bar's « Scénarios » island turns into (morphPop), and one
//! scenario read in the seat — when it runs, what it does step by step, who
//! runs it, how its last runs went. The list is read once, right after the
//! flow, and shared by the panel, the seat and the palette.

use std::sync::Arc;

use eframe::egui::{self, Align2, Color32, FontId, Pos2, Rect, Sense, Stroke, Ui, pos2, vec2};

use super::inspector::{self, ButtonLook};
use super::kit::{self, Item};
use super::history::History;
use super::scenariodiff::Diff;
use super::scenariomap::{Click, Map};
use super::motion::{self, Look};
use super::theme::{Palette, mono, sans};
use super::Task;
use crate::dss::scenarios::{StepEffect, StepView};
use crate::ui::Server;
use crate::ui::scenarios::{ScenarioListResponse, ScenarioResponse, ScenarioRunResponse};

pub type List = Result<Arc<ScenarioListResponse>, String>;

/// `line-height: 1.45` and `1.5` at `--fs-xs`.
const LINE: f32 = 12.0 * 1.45;
const LINE_15: f32 = 12.0 * 1.5;

/// What lights the flow, for the dock's lens to say (`renderPill`).
pub enum Lit {
    Scenario(String),
    /// An object or a step of the scenario in the seat, by its words.
    Step(String),
    Orphans,
}

/// What a click in the list or in the seat asks of the flow.
pub enum Ask {
    /// Open this scenario in the seat; `light` it too, from the list.
    Open { id: String, light: bool },
    Light(Lit, Vec<String>),
    /// Paint what builds what, or stop.
    Coverage(bool),
    Close,
    /// A scenario this one runs, remembering the way back.
    Follow(String),
    Back,
    OpenInDss,
    /// The map, this scenario picked on it.
    Map(String),
    Toast(String),
}

/// `.diff-panel`: `min(46vw, 460px)`.
fn panel_width(full: f32) -> f32 {
    (full * 0.46).min(460.0)
}

/// The list, under its island.
#[derive(Default)]
pub struct Panel {
    read: Option<Task<List>>,
    pub open: bool,
    /// The island turning into the list (`true`) or back, since when.
    pop: Option<(bool, f64)>,
    /// What the content took last frame, for the box it grows into.
    height: f32,
    scroll: f32,
    /// `#scenarios-coverage` pressed: the flow is painted.
    pub painting: bool,
    /// Carte rather than Liste (`setMapMode`), and the map itself.
    pub map_mode: bool,
    map: Map,
}

impl Panel {
    /// `loadScenarios`: once per project, shared by whoever asks.
    pub fn load(&mut self, server: &Server, ctx: &egui::Context, instance: &str, project: &str) {
        if self.read.is_some() {
            return;
        }
        let (s, i, p) = (server.clone(), instance.to_string(), project.to_string());
        self.read = Some(Task::spawn(ctx, async move {
            let client = s.client(&i).map_err(|e| format!("{e:#}"))?;
            // The map's names are Inter's, the font the native window draws.
            s.scenarios(&client, &p, 1.0).await.map(Arc::new).map_err(|e| format!("{e:#}"))
        }));
    }

    /// The reading, once it is in.
    pub fn list(&mut self) -> Option<&List> {
        self.read.as_mut().and_then(|t| t.ready()).map(|l| &*l)
    }

    pub fn set_open(&mut self, open: bool, now: f64) {
        if open != self.open {
            self.open = open;
            self.pop = Some((open, now));
        }
    }

    /// Whether the bar draws the island itself: not while it is the list,
    /// nor while it turns into it or back (`.pop-open`).
    pub fn island_shown(&self) -> bool {
        !self.open && self.pop.is_none()
    }

    /// The room the island takes in the row: the list's width while open.
    /// The map is not in the row: it is fixed under the bar.
    pub fn slot(&self, island_w: f32, full_w: f32) -> f32 {
        if self.open && !self.map_mode { panel_width(full_w) } else { island_w }
    }

    /// `openScenarioMap`: the panel on the map, with one scenario picked —
    /// the way in from a scenario's dependencies in the seat.
    pub fn open_map(&mut self, id: &str, now: f64) {
        self.map_mode = true;
        self.set_open(true, now);
        self.map.pick(Some(format!("s:{id}")));
        self.scroll = 0.0;
    }

    /// Where the panel stands open: hung from its island, or the map's box
    /// under the bar, leaving the seat its room (`.scen-map-mode`).
    fn target(&self, island: Rect, full: Rect) -> Rect {
        if self.map_mode {
            let w = (full.width() - 430.0).min(1100.0);
            return Rect::from_min_size(pos2(full.left() + 10.0, full.top() + 52.0), vec2(w, self.height.min(full.height() - 72.0)));
        }
        Rect::from_min_size(island.min, vec2(panel_width(full.width()), self.height.min(full.height() * 0.66)))
    }

    /// The island grown into the list, or folding back: the box carries the
    /// shape, the island's picture and the list's trade places inside it
    /// (`::view-transition-*(pop)`). Answers what a click asked, and whether
    /// a press landed outside it (`closeOnOutside`) — the seat, `spare`, not
    /// being outside the map: a box clicked opens its scenario there.
    pub fn ui(&mut self, ui: &mut Ui, p: &Palette, island: Rect, items: &[Item], full: Rect, spare: Option<Rect>) -> (Option<Ask>, bool) {
        let now = ui.input(|i| i.time);
        let d = kit::DUR_MORPH;
        let t = self.pop.map_or(d, |(_, since)| (now - since) as f32);
        if t >= d {
            self.pop = None;
        } else {
            ui.ctx().request_repaint();
        }
        if !self.open && self.pop.is_none() {
            return (None, false);
        }
        let target = self.target(island, full);
        let k = t / d;
        let (boxed, island_a, list_a) = match self.pop {
            Some((true, _)) => (island.lerp_towards(&target, kit::ease_morph(k)), 1.0 - kit::ease(t / (d * 0.15)), kit::ease((t - d * 0.2) / (d * 0.5))),
            Some((false, _)) => (target.lerp_towards(&island, kit::bezier(0.25, 1.0, 0.5, 1.0, k)), kit::ease((t - d * 0.7) / (d * 0.25)), 1.0 - kit::ease(t / (d * 0.45))),
            None => (target, 0.0, 1.0),
        };
        let mut asked = None;
        let shown = egui::Area::new(ui.scope_id().with("scenarios-panel")).order(egui::Order::Foreground).fixed_pos(boxed.min).show(ui.ctx(), |ui| {
            ui.allocate_rect(boxed, Sense::click());
            let painter = ui.painter().clone();
            painter.extend(kit::surface(boxed, kit::RADIUS_LG, p));
            painter.rect_stroke(boxed, kit::RADIUS_LG, Stroke::new(1.0, p.border_strong), egui::StrokeKind::Inside);
            if island_a > 0.0 {
                let pic = motion::begin(ui, Look { opacity: island_a, clip: Some(boxed), ..motion::STILL });
                kit::island(ui, p, island.min, items);
                motion::end(ui, pic);
            }
            let pic = motion::begin(ui, Look { opacity: list_a, clip: Some(boxed.shrink(1.0)), ..motion::STILL });
            asked = self.content(ui, p, target, full.height() - 72.0);
            motion::end(ui, pic);
        });
        // A list being put away hears nothing more.
        if !self.open {
            asked = None;
        }
        let spare = spare.filter(|_| self.map_mode).unwrap_or(Rect::NOTHING);
        let outside = ui.input(|i| i.pointer.any_pressed() && i.pointer.press_origin().is_some_and(|o| !shown.response.rect.contains(o) && !island.contains(o) && !spare.contains(o)));
        (asked, self.open && outside)
    }

    /// `render`: the head, the counts, what the coverage does not prove, a
    /// row per scenario, and the foot. The whole list scrolls past 66vh.
    fn content(&mut self, ui: &mut Ui, p: &Palette, r: Rect, full_h: f32) -> Option<Ask> {
        let painter = ui.painter_at(r.shrink(1.0));
        let x = r.left() + 1.0 + 8.0;
        let w = r.width() - 2.0 - 16.0;
        let top = r.top() + 1.0 + 8.0;
        let mut y = top - self.scroll;
        let mut asked = None;
        let list = self.read.as_mut().and_then(|t| t.ready()).cloned();
        let loaded = list.as_ref().and_then(|l| l.as_ref().ok()).cloned();

        // `.jobs-head`: the title, then Liste / Carte against Fermer.
        let mid = y + 2.0 + 14.0;
        if let Some(l) = &loaded {
            painter.text(pos2(x + 4.0, mid), Align2::LEFT_CENTER, format!("Scénarios de {}", l.project), sans(12.0, 500), p.text_dim);
        }
        let fw = kit::tiny_width(&painter, p, "Fermer");
        let fr = Rect::from_min_size(pos2(x + w - 4.0 - fw, mid - 10.0), vec2(fw, 20.0));
        if kit::tiny(ui, &painter, p, fr, ui.scope_id().with("scen-close"), "Fermer", false) {
            self.set_open(false, ui.input(|i| i.time));
        }
        let modes = ["Liste", "Carte"];
        let sw = kit::seg_width(&painter, p, &modes);
        // `.scen-map-mode .jobs-head { gap: 8px }`.
        let gap = if self.map_mode { 8.0 } else { 0.0 };
        let (_, mode) = kit::seg(ui, &painter, p, pos2(fr.left() - gap - sw, mid - 14.0), ui.scope_id().with("scen-mode"), &modes, Some(self.map_mode as usize));
        if let Some(m) = mode {
            self.map_mode = m == 1;
            self.scroll = 0.0;
        }
        y += 2.0 + 28.0 + 7.0;

        // `#scenarios-summary`: how many run, and how much they build.
        y += 4.0;
        if let Some(l) = &loaded {
            let active = l.scenarios.iter().filter(|s| s.active).count();
            let line1 = [(active.to_string(), sans(12.0, 550), p.text), (format!(" actif(s) sur {}", l.scenarios.len()), sans(12.0, 400), p.text_dim)];
            y += paint(&painter, pos2(x + 4.0, y), w - 8.0, &line1, LINE) + 2.0;
            let line2 = [(format!("{} objets construits par un scénario", l.coverage.by_object.len()), sans(12.0, 400), p.text_dim)];
            y += paint(&painter, pos2(x + 4.0, y), w - 8.0, &line2, LINE);
        }
        y += 9.0;

        // `renderMap`: the map in the place of the rest, the box scrolling
        // rather than the panel.
        if self.map_mode {
            self.scroll = 0.0;
            if let Some(l) = &loaded {
                let room = full_h - (y - r.top()) - 8.0 - 1.0;
                let (h, click) = self.map.ui(ui, &painter, p, &l.map, x, y, w, room);
                y += h;
                asked = match click {
                    Some(Click::Scenario(id)) => Some(Ask::Open { id, light: false }),
                    Some(Click::Dataset(r)) => Some(Ask::Light(Lit::Scenario(r.clone()), vec![r])),
                    None => asked,
                };
            }
            self.height = y + 8.0 + 1.0 - r.top();
            return asked;
        }

        // `renderGap`: what the coverage does not prove, never folded.
        if let Some(l) = &loaded {
            let cov = &l.coverage;
            let mut bits: Vec<Vec<(String, FontId, Color32)>> = vec![];
            if !cov.unsure.is_empty() {
                bits.push(vec![
                    ("Sous réserve de ".into(), sans(12.0, 400), p.text),
                    (cov.unsure.join(", "), sans(12.0, 700), p.text),
                    (" : une de leurs étapes n'a pas pu être lue, et elle écrit peut-être certains de ces objets.".into(), sans(12.0, 400), p.text),
                ]);
            }
            for lost in &l.lost {
                bits.push(vec![(lost.r#ref.clone(), sans(12.0, 700), p.text), (format!(" — {}", lost.reason), sans(12.0, 400), p.text)]);
            }
            if !cov.orphans.is_empty() || !bits.is_empty() {
                painter.hline(x..=x + w, y, Stroke::new(1.0, p.border));
                y += 1.0 + 8.0;
                let mut first = true;
                if !cov.orphans.is_empty() {
                    // `.scen-orphans`: a button that reads as a link.
                    let text = format!("{} objet(s) qu'aucun scénario actif ne construit", cov.orphans.len());
                    let g = painter.layout_no_wrap(text, sans(11.5, 550), p.warn);
                    let b = Rect::from_min_size(pos2(x + 4.0, y + LINE / 2.0 - g.size().y / 2.0), g.size());
                    let resp = ui.interact(b, ui.scope_id().with("scen-orphans"), Sense::click());
                    if resp.hovered() {
                        ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
                        painter.hline(b.x_range(), b.bottom() - 2.0, Stroke::new(1.0, p.warn));
                    }
                    painter.galley(b.min, g, p.warn);
                    if resp.clicked() {
                        asked = Some(Ask::Light(Lit::Orphans, cov.orphans.clone()));
                    }
                    y += LINE;
                    first = false;
                }
                for parts in &bits {
                    if !first {
                        y += 6.0;
                    }
                    first = false;
                    y += paint(&painter, pos2(x + 4.0, y), w - 8.0, parts, LINE);
                }
                y += 8.0;
                painter.hline(x..=x + w, y, Stroke::new(1.0, p.border));
                y += 1.0;
            }
        }

        // `#scenarios-list`: a row per scenario, or why there is none.
        match &list {
            None => y += paint(&painter, pos2(x, y), w, &[("Lecture des scénarios…".into(), sans(12.0, 400), p.text_faint)], LINE_15),
            Some(Err(e)) => y += paint(&painter, pos2(x, y), w, &[(e.clone(), sans(12.0, 400), p.text_faint)], LINE_15),
            Some(Ok(l)) if l.scenarios.is_empty() => {
                y += paint(&painter, pos2(x, y), w, &[("Ce projet n'a aucun scénario : rien n'y tourne tout seul.".into(), sans(12.0, 400), p.text_faint)], LINE_15);
            }
            Some(Ok(l)) => {
                for (k, s) in l.scenarios.iter().enumerate() {
                    let row_top = y;
                    let trigger = s.triggers.first().map(|t| if t.summary.is_empty() { t.r#type.clone() } else { t.summary.clone() });
                    let n = s.builds.len();
                    let what = if n > 0 {
                        format!("{n} objet(s){}", if s.partial { " + ce qui n'a pas pu être lu" } else { "" })
                    } else if s.partial {
                        "rien de lisible".into()
                    } else {
                        "aucune construction".into()
                    };
                    let reason = format!("{} · {what}", trigger.unwrap_or_else(|| "Sans déclencheur".into()));
                    // `.diff-row`: the dot, the name in mono, the count.
                    let row_mid = y + 7.0 + 13.0 * 1.45 / 2.0;
                    painter.circle_filled(pos2(x + 4.0 + 3.0, row_mid), 3.0, if s.active { p.ok } else { p.text_faint });
                    let count = painter.layout_no_wrap(n.to_string(), sans(13.0, 450), p.text_faint);
                    let cw = count.size().x;
                    painter.galley(pos2(x + w - 4.0 - cw, row_mid - count.size().y / 2.0), count, p.text_faint);
                    let name = if s.name.is_empty() { &s.id } else { &s.name };
                    let font = mono(12.0, 400);
                    let room = w - 8.0 - 6.0 - 7.0 - 7.0 - cw;
                    let name = super::canvas::truncate(name, room, |t| painter.layout_no_wrap(t.into(), font.clone(), p.text).size().x);
                    painter.text(pos2(x + 4.0 + 6.0 + 7.0, row_mid), Align2::LEFT_CENTER, name, font, if s.active { p.text } else { p.text_dim });
                    y += 7.0 + 13.0 * 1.45;
                    y += paint(&painter, pos2(x + 4.0 + 14.0, y), w - 8.0 - 14.0, &[(reason, sans(12.0, 400), p.text_faint)], LINE_15);
                    y += 7.0;
                    let row = Rect::from_min_max(pos2(x, row_top), pos2(x + w, y));
                    let resp = ui.interact(row, ui.scope_id().with(("scen-row", k)), Sense::click());
                    if resp.hovered() {
                        ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
                    }
                    if resp.clicked() {
                        asked = Some(Ask::Open { id: s.id.clone(), light: true });
                    }
                    if k + 1 < l.scenarios.len() {
                        painter.hline(x..=x + w, y, Stroke::new(1.0, p.border));
                        y += 1.0;
                    }
                }
            }
        }

        // `.scenarios-foot`: Nouveau… on the left, the coverage on the right.
        y += 8.0;
        let nw = kit::tiny_width(&painter, p, "Nouveau…");
        if kit::tiny(ui, &painter, p, Rect::from_min_size(pos2(x, y), vec2(nw, 20.0)), ui.scope_id().with("scen-new"), "Nouveau…", false) {
            asked = Some(Ask::Toast("La création d'un scénario n'est pas encore dans la fenêtre native.".into()));
        }
        if loaded.as_ref().is_none_or(|l| !l.scenarios.is_empty()) {
            let word = if self.painting { "Arrêter la couverture" } else { "Peindre la couverture" };
            let cw = kit::tiny_width(&painter, p, word);
            if kit::tiny(ui, &painter, p, Rect::from_min_size(pos2(x + w - cw, y), vec2(cw, 20.0)), ui.scope_id().with("scen-cov"), word, false) && loaded.is_some() {
                self.painting = !self.painting;
                asked = Some(Ask::Coverage(self.painting));
            }
        }
        y += 20.0 + 8.0 + 1.0;

        self.height = y + self.scroll - r.top();
        let room = full_room(r, self.height);
        if ui.rect_contains_pointer(r) {
            self.scroll -= ui.input(|i| i.smooth_scroll_delta.y);
        }
        self.scroll = self.scroll.clamp(0.0, (self.height - room).max(0.0));
        asked
    }
}

/// The height the box shows of `content`: all of it, up to `r`'s own.
fn full_room(r: Rect, content: f32) -> f32 {
    content.min(r.height())
}

/// Words from `at`, wrapping in `w`, `line` apart, with the body's
/// tracking and French punctuation held to its word. Answers the height.
pub(super) fn paint(painter: &egui::Painter, at: Pos2, w: f32, parts: &[(String, FontId, Color32)], line: f32) -> f32 {
    let g = layout(painter, w, parts, line);
    let h = g.size().y;
    painter.galley(at, g, Color32::PLACEHOLDER);
    h
}

pub(super) fn layout(painter: &egui::Painter, w: f32, parts: &[(String, FontId, Color32)], line: f32) -> Arc<egui::Galley> {
    let mut job = egui::text::LayoutJob::default();
    for (t, f, c) in parts {
        let format = egui::TextFormat { font_id: f.clone(), color: *c, line_height: Some(line), extra_letter_spacing: -0.006 * f.size, ..Default::default() };
        job.append(&kit::unbreakable(t), 0.0, format);
    }
    job.wrap.max_width = w;
    painter.layout_job(job)
}

/// One scenario in the seat (`openScenarioId`).
pub struct Scenario {
    pub id: String,
    read: Task<Result<ScenarioResponse, String>>,
    run: Option<Task<Result<ScenarioRunResponse, String>>>,
    /// `#insp-run` said « Lancé »: one press, one run.
    launched: bool,
    /// `#scen-note` as a run left it: its note, or why it failed.
    note: Option<String>,
    pub scroll: f32,
    /// The scenarios walked through to get here — id, name, where the rail
    /// was — for the way back.
    pub trail: Vec<(String, String, f32)>,
    /// The badge and the name are travelling (motion.rs).
    pub hide_head: bool,
    project: String,
    /// Scénario, Historique or Comparer; the one before and since when, for
    /// the box changing width and the two bodies trading places.
    mode: Mode,
    was: Option<(Mode, f64)>,
    /// Read once per scenario opened, kept across the modes.
    history: Option<History>,
    diff: Option<Diff>,
    /// « Comparer ce scénario à », where it opens.
    menu: Option<Pos2>,
}

#[derive(Clone, Copy, PartialEq)]
enum Mode {
    Read,
    History,
    Diff,
}

impl Mode {
    /// `.inspector.inspector-wide`, 386 px; the comparison and the history
    /// carry code and take the code panels' width (`.inspector-code`).
    fn width(self, full: Rect) -> f32 {
        if self == Mode::Read { 386.0 } else { super::editor::Editor::width(full, 0.0) }
    }
}

const PAD: f32 = 13.0;

impl Scenario {
    pub fn open(server: &Server, ctx: &egui::Context, instance: &str, project: &str, id: &str, trail: Vec<(String, String, f32)>, scroll: f32) -> Scenario {
        let (s, i, p, d) = (server.clone(), instance.to_string(), project.to_string(), id.to_string());
        let read = Task::spawn(ctx, async move {
            let client = s.client(&i).map_err(|e| format!("{e:#}"))?;
            s.scenario(&client, &p, &d).await.map_err(|e| format!("{e:#}"))
        });
        Scenario { id: id.into(), read, run: None, launched: false, note: None, scroll, trail, hide_head: false, project: project.into(), mode: Mode::Read, was: None, history: None, diff: None, menu: None }
    }

    /// Where the seat is, its width easing from one mode's to the next's
    /// over the morph's length.
    pub fn rect(&self, full: Rect, now: f64) -> Rect {
        let to = self.mode.width(full);
        let w = match self.was {
            Some((m, since)) => kit::mix_f(m.width(full), to, kit::ease_morph(((now - since) as f32 / kit::DUR_MORPH).min(1.0))),
            None => to,
        };
        Rect::from_min_max(pos2(full.right() - 10.0 - w, full.top() + 57.0), pos2(full.right() - 10.0, full.bottom() - 10.0))
    }

    fn show(&mut self, mode: Mode, now: f64) {
        if mode != self.mode {
            self.was = Some((self.mode, now));
            self.mode = mode;
            self.scroll = 0.0;
        }
    }

    fn compare(&mut self, server: &Server, ctx: &egui::Context, instance: &str, against: &str, now: f64) {
        self.diff = Some(Diff::read(server, ctx, instance, against, &self.project, &self.id));
        self.show(Mode::Diff, now);
    }

    /// The name as read, the id until then.
    pub fn name(&mut self) -> String {
        match self.read.ready() {
            Some(Ok(r)) => r.view.as_ref().map(|v| v.name.clone()).filter(|n| !n.is_empty()).unwrap_or_else(|| self.id.clone()),
            _ => self.id.clone(),
        }
    }

    /// `.insp-back` takes a line under the head when there is a way back.
    fn back_h(&self) -> f32 {
        if self.trail.is_empty() { 0.0 } else { -3.0 + LINE + 5.0 }
    }

    /// The badge and the name, under the head's 28 px row.
    pub fn head(&mut self, painter: &egui::Painter, p: &Palette, full: Rect) -> kit::Head {
        let inner = self.rect(full, painter.ctx().input(|i| i.time)).shrink(PAD);
        let badge = kit::Badge { text: "scénario".into(), ground: p.bg_active, ink: p.text_dim, dot: p.accent };
        let name = self.name();
        let lines = inspector::soft_wrap(painter, &name, &sans(14.0, 550), inner.width());
        let top = inner.top() + 28.0 + 9.0 + self.back_h();
        kit::Head { badge: Some((pos2(inner.left(), inner.top() + 14.0), badge)), name: (pos2(inner.left(), top + 14.0 * 1.45 / 2.0), lines, 14.0, p.text, 14.0 * 1.45) }
    }

    pub fn ui(&mut self, ui: &mut Ui, server: &Server, p: &Palette, full: Rect, list: Option<&List>, instance: &str) -> Option<Ask> {
        let now = ui.input(|i| i.time);
        if self.was.is_some_and(|(_, since)| now - since >= kit::DUR_MORPH as f64) {
            self.was = None;
        }
        if self.was.is_some() {
            ui.ctx().request_repaint();
        }
        let panel = self.rect(full, now);
        let painter = ui.painter_at(full);
        painter.extend(kit::surface(panel, kit::RADIUS_LG, p));
        // `#insp-grip`'s pill, shown with the code width. The slot is not
        // dragged in the native window yet: it is drawn, not pulled.
        if self.mode != Mode::Read {
            let pill = Rect::from_center_size(pos2(panel.left() + 1.0 + 3.0 + 1.5, panel.center().y), vec2(3.0, 32.0));
            painter.rect_filled(pill, 2.0, p.border_strong);
        }
        let _ = ui.interact(panel, ui.scope_id().with("scenario"), Sense::click_and_drag());
        let inner = panel.shrink(PAD);
        let (x, w) = (inner.left(), inner.width());
        let mut asked = None;

        // `.inspector-head`: the badge, Scénario / Historique / Comparer, ×.
        let named = self.head(&painter, p, full);
        if !self.hide_head {
            named.paint(&painter);
        }
        if inspector::close_button(ui, &painter, p, pos2(inner.right() - 24.0, inner.top() + 2.0)) {
            asked = Some(Ask::Close);
        }
        let loaded = matches!(self.read.ready(), Some(Ok(_)));
        if loaded {
            // The history is always offered; the comparison only when there
            // is another instance, and it then says which.
            let targets = server.comparable(instance);
            let against = self.diff.as_ref().map_or("Comparer", |d| d.instance.as_str()).to_string();
            let mut modes = vec!["Scénario", "Historique"];
            if !targets.is_empty() {
                modes.push(&against);
            }
            let sw = kit::seg_width(&painter, p, &modes);
            let pressed = match self.mode {
                Mode::Read => 0,
                Mode::History => 1,
                Mode::Diff => 2,
            };
            let (seg, m) = kit::seg(ui, &painter, p, pos2(inner.right() - 24.0 - 8.0 - sw, inner.top()), ui.scope_id().with("scen-seg"), &modes, Some(pressed));
            match m {
                Some(0) => self.show(Mode::Read, now),
                Some(1) => {
                    if self.history.is_none() {
                        self.history = Some(History::open(server, ui.ctx(), instance, &self.project, "scenario", &self.id, ""));
                    }
                    self.show(Mode::History, now);
                }
                // Already read against the one instance there is: shown
                // again rather than read twice.
                Some(2) if targets.len() == 1 && self.diff.as_ref().is_some_and(|d| d.done()) => self.show(Mode::Diff, now),
                Some(2) if targets.len() == 1 => self.compare(server, ui.ctx(), instance, &targets[0], now),
                Some(2) => {
                    let w = 9.0 + painter.layout_no_wrap(against.clone(), sans(12.0, 500), p.text).size().x + 9.0;
                    self.menu = Some(pos2(seg.right() - 3.0 - w, seg.center().y + 11.0 + 6.0));
                }
                _ => {}
            }
            if let Some(at) = self.menu {
                let entries: Vec<kit::Entry> = std::iter::once(kit::Entry::Head("Comparer ce scénario à".into())).chain(targets.iter().map(kit::Entry::item)).collect();
                if let Some(picked) = kit::menu(ui, p, ui.make_persistent_id("scen-compare-menu"), at, &entries) {
                    self.menu = None;
                    if let Some(i) = picked {
                        self.compare(server, ui.ctx(), instance, &targets[i - 1], now);
                    }
                }
            }
        }

        // `#insp-back`: ← the scenario followed from, and how deep.
        if let Some((_, name, _)) = self.trail.last() {
            let y = inner.top() + 28.0 + 9.0 - 3.0;
            let depth = if self.trail.len() > 1 { format!(" · {} niveaux", self.trail.len()) } else { String::new() };
            let text = format!("←  {name}{depth}");
            let font = sans(12.0, 400);
            let tw = painter.layout_no_wrap(text.clone(), font.clone(), p.text).size().x.min(w);
            let r = Rect::from_min_size(pos2(x, y), vec2(tw, LINE));
            let resp = ui.interact(r, ui.scope_id().with("scen-back"), Sense::click());
            let c = kit::mix(p.text_faint, p.text, kit::fade(ui, ui.scope_id().with("scen-back-hover"), resp.hovered()));
            painter.text(pos2(x, r.center().y), Align2::LEFT_CENTER, text, font, c);
            if resp.hovered() {
                ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
            }
            if resp.clicked() {
                asked = Some(Ask::Back);
            }
        }

        // `.inspector-actions`: Lancer across when it may run, then Ouvrir.
        let editable = matches!(self.read.ready(), Some(Ok(r)) if r.editable);
        let rows = if editable { 29.0 + 6.0 + 29.0 } else { 29.0 };
        let foot = inner.bottom() - rows - 13.0 - 1.0;
        painter.hline(x..=x + w, foot, Stroke::new(1.0, p.border));
        let mut by = foot + 1.0 + 13.0;
        if editable {
            if let Some(got) = self.run.as_mut().and_then(|t| t.ready()) {
                match got {
                    Ok(r) => {
                        self.launched = true;
                        if !r.note.is_empty() {
                            self.note = Some(r.note.clone());
                        }
                    }
                    Err(e) => self.note = Some(e.clone()),
                }
                self.run = None;
            }
            let (word, look) = match (&self.run, self.launched) {
                (Some(_), _) => ("Lancement…", ButtonLook::PrimaryOff),
                (None, true) => ("Lancé", ButtonLook::PrimaryOff),
                _ => ("Lancer", ButtonLook::Primary),
            };
            if inspector::button(ui, &painter, p, Rect::from_min_size(pos2(x, by), vec2(w, 29.0)), word, look, 13.0).clicked() && look == ButtonLook::Primary {
                let (s, i, pr, id) = (server.clone(), instance.to_string(), String::new(), self.id.clone());
                let project = match self.read.ready() {
                    Some(Ok(r)) => r.project.clone(),
                    _ => pr,
                };
                self.note = None;
                self.run = Some(Task::spawn(ui.ctx(), async move {
                    let client = s.client(&i).map_err(|e| format!("{e:#}"))?;
                    s.run_scenario(&client, &project, &id).await.map_err(|(_, e)| e.error)
                }));
            }
            by += 29.0 + 6.0;
        }
        if inspector::button(ui, &painter, p, Rect::from_min_size(pos2(x, by), vec2((w - 6.0) / 2.0, 29.0)), "Ouvrir dans DSS", ButtonLook::Bordered, 13.0).clicked() {
            asked = Some(Ask::OpenInDss);
        }

        // `.insp-scen`: what scrolls, from under the name to over the foot.
        let top = named.name.0.y - 14.0 * 1.45 / 2.0 + 14.0 * 1.45 * named.name.1.len() as f32 + 12.0 + 9.0;
        let body = Rect::from_min_max(pos2(x, top), pos2(x + w, foot - 14.0));
        let note = self.note.clone();
        // A change of mode is the seat's change of shape (`morph`): the
        // body leaving goes in the first 30 %, the one coming arrives from
        // 15 % to 65 %; the head stays still, as for the same panel.
        let d = kit::DUR_MORPH;
        let bodies = match self.was {
            Some((old, since)) => {
                let t = (now - since) as f32;
                vec![(old, 1.0 - kit::ease(t / (d * 0.3))), (self.mode, kit::ease((t - d * 0.15) / (d * 0.5)))]
            }
            None => vec![(self.mode, 1.0)],
        };
        let mut content = 0.0;
        for (mode, alpha) in bodies {
            let current = mode == self.mode;
            if alpha <= 0.0 && !current {
                continue;
            }
            let pic = motion::begin(ui, Look { opacity: alpha, ..motion::STILL });
            // Taken after `begin`: a painter carries the opacity it was made with.
            let clip = ui.painter_at(full).with_clip_rect(body);
            let top = body.top() - self.scroll;
            let mut y = top;
            let mut said = None;
            match self.read.ready() {
                None => {
                    y += paint(&clip, pos2(x, y), w, &[("Lecture…".into(), sans(12.0, 400), p.text_faint)], LINE_15);
                }
                Some(Err(e)) => {
                    y += paint(&clip, pos2(x, y), w, &[(e.clone(), sans(12.0, 400), p.text_faint)], LINE_15);
                }
                Some(Ok(res)) => {
                    y += state_line(&clip, p, res, x, y, w);
                    match mode {
                        Mode::Read => {
                            let (h, a) = read_view(ui, &clip, p, res, list, x, y, w, body, note.as_deref());
                            y += h;
                            said = a;
                        }
                        // `.scen-history`: the rest of the column, under its
                        // border, the patch scrolling inside it.
                        Mode::History => {
                            if let Some(h) = &mut self.history {
                                clip.hline(x..=x + w, y + 0.5, Stroke::new(1.0, p.border));
                                ui.push_id("scen-history", |ui| h.ui(ui, server, p, Rect::from_min_max(pos2(x, y + 1.0), pos2(x + w, body.bottom())), None));
                            }
                        }
                        Mode::Diff => {
                            if let Some(df) = &mut self.diff {
                                y += df.ui(ui, &clip, p, x, y, w, body, &res.id);
                            }
                        }
                    }
                }
            }
            motion::end(ui, pic);
            if current {
                content = y - top;
                asked = said.or(asked);
            }
        }
        if ui.rect_contains_pointer(body) {
            self.scroll -= ui.input(|i| i.smooth_scroll_delta.y);
        }
        self.scroll = self.scroll.clamp(0.0, (content - body.height()).max(0.0));
        asked
    }
}

/// `.scen-head`: Actif or Inactif, and the id DSS knows it by — over every
/// mode. Answers the height.
fn state_line(painter: &egui::Painter, p: &Palette, res: &ScenarioResponse, x: f32, y: f32, w: f32) -> f32 {
    let Some(v) = &res.view else { return 0.0 };
    let mid = y + LINE / 2.0;
    let (word, color) = if v.active { ("Actif", p.ok) } else { ("Inactif", p.text_faint) };
    painter.circle_filled(pos2(x + 3.0, mid), 3.0, color);
    let g = painter.layout_no_wrap(word.into(), sans(12.0, 500), color);
    let ww = g.size().x;
    painter.galley(pos2(x + 6.0 + 5.0, mid - g.size().y / 2.0), g, color);
    let id_x = x + 6.0 + 5.0 + ww + 8.0;
    let font = mono(10.5, 400);
    let id = super::canvas::truncate(&res.id, x + w - id_x, |t| painter.layout_no_wrap(t.into(), font.clone(), p.text).size().x);
    painter.text(pos2(id_x, mid + 0.5), Align2::LEFT_CENTER, id, font, p.text_faint);
    LINE + 13.0
}

/// `render`: Quand, Étapes (or the script), Dépendances, Exécutions, then
/// the note. Answers the height.
#[allow(clippy::too_many_arguments)]
fn read_view(ui: &mut Ui, painter: &egui::Painter, p: &Palette, res: &ScenarioResponse, list: Option<&List>, x: f32, top: f32, w: f32, body: Rect, extra_note: Option<&str>) -> (f32, Option<Ask>) {
    let Some(v) = &res.view else { return (0.0, None) };
    let mut asked = None;
    let mut y = top;

    // `renderWhen`: no trigger is not a broken scenario, and is said so.
    y += sec_head(painter, p, x, y, "Quand", None);
    if v.triggers.is_empty() {
        y += empty(painter, p, x, y, w, "Aucun déclencheur : ce scénario ne part que lancé à la main, ou appelé par un autre.");
    } else {
        for (k, t) in v.triggers.iter().enumerate() {
            if k > 0 {
                y += 4.0;
            }
            let text = if t.summary.is_empty() { &t.r#type } else { &t.summary };
            let g = layout(painter, w, &[(text.clone(), sans(12.0, 400), if t.active { p.text } else { p.text_faint })], LINE);
            let (gw, gh) = (g.size().x, g.size().y);
            painter.galley(pos2(x, y), g, p.text);
            if !t.reason.is_empty() {
                painter.text(pos2(x + gw + 7.0, y + LINE / 2.0 + 0.5), Align2::LEFT_CENTER, "période non lue", sans(11.0, 400), p.warn);
            }
            y += gh;
        }
        if !v.active {
            y += empty(painter, p, x, y, w, "Le scénario est inactif : ces déclencheurs ne partent pas.");
        }
    }
    y += 13.0;

    // `renderSteps`: the numbered rail, or the script of a script-bodied one.
    let script = res.payload_read || v.r#type.to_lowercase().contains("python") || v.r#type.to_lowercase().contains("custom");
    if v.steps.is_empty() && script {
        y += sec_head(painter, p, x, y, "Script", None);
        if !res.payload_read {
            let why = if res.payload_note.is_empty() { String::new() } else { format!(" ({})", res.payload_note) };
            y += why_line(painter, p, x, y, w, &format!("Le script de ce scénario n'a pas pu être lu{why} : il ne peut être ni montré ni modifié d'ici."));
        } else if code_button(ui, painter, p, x, y, "script", "python", lines(&res.payload), res.editable) {
            asked = Some(Ask::Toast(CODE_LATER.into()));
            y += 20.0;
        } else {
            y += 20.0;
        }
    } else {
        y += sec_head(painter, p, x, y, "Étapes", Some(v.steps.len()));
        if v.steps.is_empty() {
            y += empty(painter, p, x, y, w, "Aucune étape lisible : ce scénario est peut-être écrit en code.");
        }
        for (k, s) in v.steps.iter().enumerate() {
            if k > 0 {
                y += 2.0;
            }
            let (h, a) = step(ui, painter, p, s, x, y, w, body, k + 1 == v.steps.len(), res.editable);
            y += h;
            asked = a.or(asked);
        }
    }
    y += 13.0;

    // `renderDeps`: who runs it and what its builds set off, from the map.
    let carte = kit::tiny_width(painter, p, "Carte");
    let head_h = 20.0;
    sec_head(painter, p, x, y + (head_h - 11.0 * 1.45) / 2.0, "Dépendances", None);
    if kit::tiny(ui, painter, p, Rect::from_min_size(pos2(x + w - carte, y), vec2(carte, 20.0)), ui.scope_id().with("scen-map"), "Carte", false) {
        asked = Some(Ask::Map(res.id.clone()));
    }
    y += head_h + 6.0;
    match list {
        None => y += empty(painter, p, x, y, w, "Lecture des autres scénarios…"),
        Some(Err(e)) => y += why_line(painter, p, x, y, w, e),
        Some(Ok(l)) => match l.map.deps.get(&res.id) {
            None => y += empty(painter, p, x, y, w, "Ce scénario n'est pas dans la liste lue du projet."),
            Some(d) => {
                let scen = |dep: &crate::dss::scenariomap::Dep| Chip { text: dep.name.clone(), dashed: true, off: dep.off, warn: false, ask: Some(Ask::Follow(dep.scenario.clone())) };
                let via = |dep: &crate::dss::scenariomap::Dep| vec![Piece::Chip(scen(dep)), Piece::Word("via"), Piece::Chip(Chip::lights(&dep.via))];
                let rows: Vec<(&str, Vec<Vec<Piece>>)> = vec![
                    ("Lancé par", d.called_by.iter().map(|dep| vec![Piece::Chip(scen(dep))]).collect()),
                    ("Déclenché par", d.triggered_by.iter().map(via).collect()),
                    ("Surveille", d.sources.iter().map(|r| vec![Piece::Chip(Chip::lights(r))]).collect()),
                    ("Déclenche", d.triggers.iter().map(via).collect()),
                    ("Introuvable", d.missing.iter().map(|m| vec![Piece::Chip(Chip { text: m.clone(), dashed: true, off: false, warn: true, ask: None })]).collect()),
                ];
                let mut any = false;
                for (label, units) in rows.into_iter().filter(|(_, u)| !u.is_empty()) {
                    any = true;
                    let at = y + 3.0;
                    painter.text(pos2(x, at + 9.0), Align2::LEFT_CENTER, label, sans(12.0, 400), p.text_faint);
                    let (h, a) = chips(ui, painter, p, x + 86.0 + 8.0, at, w - 86.0 - 8.0, units, body, label, 1.0);
                    asked = a.or(asked);
                    y = at + h + 3.0;
                }
                if !any {
                    y += empty(painter, p, x, y, w, "Aucun autre scénario ne le lance ni n'est déclenché par ce qu'il construit.");
                }
                if d.partial {
                    y += why_line(painter, p, x, y, w, "Une étape en code peut lancer d'autres scénarios sans le déclarer : ces liens sont peut-être incomplets.");
                }
            }
        },
    }
    y += 13.0;

    // `renderRuns`: the last six, how they ended, how long they took.
    y += sec_head(painter, p, x, y, "Exécutions", None);
    if res.runs.is_empty() {
        let note = if res.runs_note.is_empty() { "Aucune exécution connue." } else { &res.runs_note };
        y += empty(painter, p, x, y, w, note);
    }
    for (k, r) in res.runs.iter().take(6).enumerate() {
        if k > 0 {
            y += 3.0;
        }
        let (dot, word) = match r.outcome.as_str() {
            "SUCCESS" => (p.ok, "Réussi".to_string()),
            "WARNING" => (p.warn, "Avertissement".into()),
            "FAILED" => (p.danger, "Échec".into()),
            "ABORTED" => (p.danger, "Interrompu".into()),
            "" => (p.text_faint, "issue inconnue".into()),
            other => (p.text_faint, other.to_string()),
        };
        let when = if r.start > 0 { since(r.start) } else { "date inconnue".into() };
        let how = if r.start > 0 && r.end > 0 { human_ms(r.end - r.start) } else if r.start > 0 { "en cours".into() } else { String::new() };
        let mid = y + LINE / 2.0;
        painter.circle_filled(pos2(x + 2.5, mid), 2.5, dot);
        let g = painter.layout_no_wrap(when, mono(11.0, 400), p.text);
        let gw = g.size().x;
        painter.galley(pos2(x + 5.0 + 7.0, mid - g.size().y / 2.0 + 0.5), g, p.text);
        let text = if how.is_empty() { word } else { format!("{word} · {how}") };
        painter.text(pos2(x + 5.0 + 7.0 + gw + 7.0, mid), Align2::LEFT_CENTER, text, sans(12.0, 400), p.text_faint);
        y += LINE;
    }

    // `#scen-note`: why it may not be changed here, or what a run said.
    let note = extra_note.map(str::to_string).or_else(|| (!v.note.is_empty()).then(|| v.note.clone())).or_else(|| (!res.editable && !res.reason.is_empty()).then(|| res.reason.clone()));
    if let Some(n) = note {
        y += 13.0;
        y += paint(painter, pos2(x, y), w, &[(n, sans(12.0, 400), p.warn)], LINE);
    }
    (y - top, asked)
}

const CODE_LATER: &str = "Le code d'une étape ne s'ouvre pas encore dans la fenêtre native.";

/// `.scen-sec-head`: small capitals, and a count when there is one.
pub(super) fn sec_head(painter: &egui::Painter, p: &Palette, x: f32, y: f32, title: &str, count: Option<usize>) -> f32 {
    let mut job = egui::text::LayoutJob::default();
    job.append(&title.to_uppercase(), 0.0, egui::TextFormat { font_id: sans(11.0, 500), color: p.text_dim, extra_letter_spacing: 0.55, ..Default::default() });
    let g = painter.layout_job(job);
    let (gw, gh) = (g.size().x, g.size().y);
    let mid = y + 11.0 * 1.45 / 2.0;
    painter.galley(pos2(x, mid - gh / 2.0), g, p.text_dim);
    if let Some(n) = count {
        let c = painter.layout_no_wrap(n.to_string(), mono(10.0, 500), p.text_dim);
        let r = Rect::from_min_size(pos2(x + gw + 6.0, mid - 10.0 * 1.45 / 2.0), vec2(c.size().x + 10.0, 10.0 * 1.45));
        painter.rect_filled(r, 8.0, p.bg_active);
        painter.galley(r.center() - c.size() / 2.0, c, p.text_dim);
    }
    11.0 * 1.45 + 6.0
}

/// `.scen-empty`.
fn empty(painter: &egui::Painter, p: &Palette, x: f32, y: f32, w: f32, text: &str) -> f32 {
    paint(painter, pos2(x, y), w, &[(text.into(), sans(12.0, 400), p.text_faint)], LINE_15)
}

/// `.scen-why-line`: a reason in the open, in amber.
fn why_line(painter: &egui::Painter, p: &Palette, x: f32, y: f32, w: f32, text: &str) -> f32 {
    paint(painter, pos2(x, y), w, &[(text.into(), sans(12.0, 400), p.warn)], LINE)
}

/// `renderStep`: its number on the rail, what it does, its tags, the
/// objects and scenarios it names, why it could not be read, its code.
#[allow(clippy::too_many_arguments)]
fn step(ui: &mut Ui, painter: &egui::Painter, p: &Palette, s: &StepView, x: f32, y: f32, w: f32, body: Rect, last: bool, editable: bool) -> (f32, Option<Ask>) {
    let bx = x + 19.0 + 10.0;
    let bw = w - 19.0 - 10.0 - 5.0;
    let on_flow: Vec<String> = s.builds.iter().chain(&s.clears).cloned().collect();
    // Laid out before it is painted: the hover's ground goes under it.
    let action = if !s.action.is_empty() { &s.action } else if !s.summary.is_empty() { &s.summary } else { &s.r#type };
    let alpha = if s.enabled { 1.0 } else { 0.55 };
    let mut tags: Vec<(String, bool, Color32)> = vec![];
    if !s.mode.is_empty() {
        tags.push((s.mode.clone(), false, p.text_dim));
    }
    if let Some(c) = s.code.as_ref().filter(|c| !c.connection.is_empty()) {
        tags.push((c.connection.clone(), true, p.text_dim));
    }
    if !s.enabled {
        tags.push(("désactivée".into(), false, p.warn));
    }
    let head = layout(painter, bw, &[(action.clone(), sans(12.0, 500), p.text.gamma_multiply(alpha))], LINE);
    let tag_w = |t: &(String, bool, Color32)| painter.layout_no_wrap(t.0.clone(), if t.1 { mono(11.0, 400) } else { sans(11.0, 400) }, t.2).size().x + 12.0;
    // The tags follow the action on its last line while they fit.
    let last_w = head.rows.last().map_or(0.0, |r| r.rect().width());
    let mut tx = bx + last_w + 6.0;
    let mut ty = y + 5.0 + head.size().y - LINE;
    let mut placed = vec![];
    for t in &tags {
        let tw = tag_w(t);
        if tx + tw > bx + bw {
            tx = bx;
            ty += LINE + 2.0;
        }
        placed.push((tx, ty, tw));
        tx += tw + 6.0;
    }
    // A tag is a hair taller than the line it sits on, and grows it.
    let head_h = ty + if tags.is_empty() { LINE } else { 11.0 * 1.45 + 2.0 } - (y + 5.0);
    let mut inner_h = head_h;
    let mut units: Vec<Vec<Piece>> = vec![];
    for r in &on_flow {
        units.push(vec![Piece::Chip(Chip::lights(r))]);
    }
    for r in &s.scenarios {
        units.push(vec![Piece::Chip(Chip { text: r.clone(), dashed: true, off: false, warn: false, ask: Some(Ask::Follow(r.clone())) })]);
    }
    let chips_h = if units.is_empty() { 0.0 } else { chips_height(painter, p, bw, &units) };
    if chips_h > 0.0 {
        inner_h += 5.0 + chips_h;
    }
    let why = (!s.reason.is_empty()).then(|| layout(painter, bw, &[(s.reason.clone(), sans(12.0, 400), p.warn.gamma_multiply(alpha))], LINE));
    if let Some(g) = &why {
        inner_h += 5.0 + g.size().y;
    }
    let code_note = s.code.as_ref().filter(|c| c.field.is_empty()).map(|c| layout(painter, bw, &[(if c.note.is_empty() { "code introuvable".into() } else { c.note.clone() }, sans(12.0, 400), p.warn.gamma_multiply(alpha))], LINE));
    if let Some(g) = &code_note {
        inner_h += 5.0 + g.size().y;
    } else if s.code.is_some() {
        inner_h += 5.0 + 20.0;
    }
    let h = 5.0 + inner_h.max(19.0) + 5.0;
    let r = Rect::from_min_size(pos2(x, y), vec2(w, h));

    // A click on the step lights what it writes.
    let mut asked = None;
    let resp = ui.interact(r.intersect(body), ui.scope_id().with(("scen-step", s.index)), Sense::click());
    if !on_flow.is_empty() {
        let hover = kit::fade(ui, ui.scope_id().with(("scen-step-hover", s.index)), resp.hovered());
        painter.rect_filled(r, kit::RADIUS_SM, p.bg_hover.gamma_multiply(hover));
        if resp.hovered() {
            ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
        }
    }

    // `.scen-step::before`: the rail down to the next number.
    if !last {
        painter.vline(x + 9.5, (y + 24.0)..=(y + h + 7.0), Stroke::new(1.0, p.border_strong.gamma_multiply(alpha)));
    }
    let ring = match s.effect {
        StepEffect::Builds => p.accent,
        StepEffect::Unread => p.warn,
        StepEffect::NoBuild => p.border_strong,
    };
    let ink = match s.effect {
        StepEffect::NoBuild => p.text_dim,
        _ => ring,
    };
    let c = pos2(x + 9.5, y + 5.0 + 9.5);
    painter.circle_filled(c, 9.5, p.bg_panel);
    painter.circle_stroke(c, 9.0, Stroke::new(1.0, ring.gamma_multiply(alpha)));
    painter.text(c, Align2::CENTER_CENTER, s.index.to_string(), mono(10.0, 500), ink.gamma_multiply(alpha));

    painter.galley(pos2(bx, y + 5.0), head, p.text);
    for (t, (tx, ty, tw)) in tags.iter().zip(placed) {
        let tr = Rect::from_min_size(pos2(tx, ty), vec2(tw, 11.0 * 1.45 + 2.0));
        painter.rect_filled(tr, 9.0, p.bg_active.gamma_multiply(alpha));
        painter.text(tr.center(), Align2::CENTER_CENTER, &t.0, if t.1 { mono(11.0, 400) } else { sans(11.0, 400) }, t.2.gamma_multiply(alpha));
    }
    let mut cy = y + 5.0 + head_h;
    if chips_h > 0.0 {
        let (_, a) = chips(ui, painter, p, bx, cy + 5.0, bw, units, body, &format!("step{}", s.index), alpha);
        asked = a;
        cy += 5.0 + chips_h;
    }
    if let Some(g) = why {
        let gh = g.size().y;
        painter.galley(pos2(bx, cy + 5.0), g, p.warn);
        cy += 5.0 + gh;
    }
    if let Some(g) = code_note {
        painter.galley(pos2(bx, cy + 5.0), g, p.warn);
    } else if let Some(c) = &s.code
        && code_button(ui, painter, p, bx, cy + 5.0, &s.index.to_string(), &c.language, lines(&c.text), editable)
    {
        asked = Some(Ask::Toast(CODE_LATER.into()));
    }
    if asked.is_none() && resp.clicked() && !on_flow.is_empty() {
        asked = Some(Ask::Light(Lit::Step(format!("étape {}", s.index)), on_flow));
    }
    (h, asked)
}

fn lines(text: &str) -> usize {
    text.matches('\n').count() + 1
}

/// `entryHTML`: « Modifier le SQL » or « Voir le script », and its lines.
fn code_button(ui: &mut Ui, painter: &egui::Painter, p: &Palette, x: f32, y: f32, key: &str, lang: &str, n: usize, editable: bool) -> bool {
    let what = if key == "script" {
        "script"
    } else {
        match lang {
            "sql" => "SQL",
            "python" => "Python",
            _ => "code",
        }
    };
    let label = format!("{} le {what}", if editable { "Modifier" } else { "Voir" });
    let count = format!("{n} ligne{}", if n > 1 { "s" } else { "" });
    let font = sans(12.0, 450);
    let lw = painter.layout_no_wrap(label.clone(), font.clone(), p.text).size().x;
    let cw = painter.layout_no_wrap(count.clone(), font.clone(), p.text).size().x;
    let r = Rect::from_min_size(pos2(x, y), vec2(1.0 + 7.0 + lw + 6.0 + cw + 7.0 + 1.0, 20.0));
    let id = ui.scope_id().with(("scen-code", key));
    let resp = ui.interact(r, id, Sense::click());
    let hover = kit::fade(ui, id, resp.hovered());
    painter.rect_filled(r, kit::RADIUS_SM, p.bg_hover.gamma_multiply(hover));
    painter.text(pos2(r.left() + 8.0, r.center().y), Align2::LEFT_CENTER, label, font.clone(), kit::mix(p.text_dim, p.text, hover));
    painter.text(pos2(r.left() + 8.0 + lw + 6.0, r.center().y), Align2::LEFT_CENTER, count, font, p.text_faint);
    if resp.hovered() {
        ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
    }
    resp.clicked()
}

/// `.scen-chip`: an object named, lit on a click — or a scenario, dashed,
/// opened on a click.
struct Chip {
    text: String,
    dashed: bool,
    /// `.off`: a link declared and switched off.
    off: bool,
    /// `.scen-chip-missing`.
    warn: bool,
    ask: Option<Ask>,
}

impl Chip {
    fn lights(r: &str) -> Chip {
        Chip { text: r.into(), dashed: false, off: false, warn: false, ask: Some(Ask::Light(Lit::Step(r.into()), vec![r.into()])) }
    }
}

/// What a group of `.scen-chips` holds: chips, and the « via » between two.
enum Piece {
    Chip(Chip),
    Word(&'static str),
}

const CHIP_H: f32 = 18.0;

fn piece_w(painter: &egui::Painter, p: &Palette, piece: &Piece) -> f32 {
    match piece {
        Piece::Chip(c) => painter.layout_no_wrap(c.text.clone(), mono(10.5, 400), p.text).size().x + 16.0,
        Piece::Word(t) => painter.layout_no_wrap(t.to_string(), sans(11.0, 400), p.text).size().x,
    }
}

/// Where each group goes, wrapping in `w`, 4 px apart both ways.
fn flow_units(painter: &egui::Painter, p: &Palette, w: f32, units: &[Vec<Piece>]) -> (Vec<(f32, f32)>, f32) {
    let (mut cx, mut cy) = (0.0, 0.0);
    let mut at = vec![];
    for u in units {
        let uw = u.iter().map(|piece| piece_w(painter, p, piece)).sum::<f32>() + 4.0 * (u.len() as f32 - 1.0);
        if cx > 0.0 && cx + uw > w {
            cx = 0.0;
            cy += CHIP_H + 4.0;
        }
        at.push((cx, cy));
        cx += uw.min(w) + 4.0;
    }
    (at, cy + CHIP_H)
}

fn chips_height(painter: &egui::Painter, p: &Palette, w: f32, units: &[Vec<Piece>]) -> f32 {
    flow_units(painter, p, w, units).1
}

/// `.scen-chips` from `(x, y)`: answers the height and what a click asked.
#[allow(clippy::too_many_arguments)]
fn chips(ui: &mut Ui, painter: &egui::Painter, p: &Palette, x: f32, y: f32, w: f32, units: Vec<Vec<Piece>>, body: Rect, key: &str, alpha: f32) -> (f32, Option<Ask>) {
    let (at, h) = flow_units(painter, p, w, &units);
    let mut asked = None;
    for (k, (u, (ux, uy))) in units.into_iter().zip(at).enumerate() {
        let mut px = x + ux;
        for (j, piece) in u.into_iter().enumerate() {
            let pw = piece_w(painter, p, &piece).min(w);
            match piece {
                Piece::Word(t) => {
                    painter.text(pos2(px, y + uy + CHIP_H / 2.0 + 0.5), Align2::LEFT_CENTER, t, sans(11.0, 400), p.text_faint);
                }
                Piece::Chip(c) => {
                    let r = Rect::from_min_size(pos2(px, y + uy), vec2(pw, CHIP_H));
                    let id = ui.scope_id().with(("scen-chip", key, k, j));
                    let resp = ui.interact(r.intersect(body), id, Sense::click());
                    let live = c.ask.is_some();
                    let hover = kit::fade(ui, id, live && resp.hovered());
                    let a = alpha * if c.off { 0.55 } else { 1.0 };
                    let (edge, ink) = if c.warn { (p.warn, p.warn) } else { (kit::mix(p.border, p.accent, hover), kit::mix(p.text_dim, p.text, hover)) };
                    painter.rect_filled(r, CHIP_H / 2.0, p.bg_panel);
                    if c.dashed {
                        dashed_pill(painter, r, Stroke::new(1.0, edge.gamma_multiply(a)));
                    } else {
                        painter.rect_stroke(r, CHIP_H / 2.0, Stroke::new(1.0, edge.gamma_multiply(a)), egui::StrokeKind::Inside);
                    }
                    let font = mono(10.5, 400);
                    let text = super::canvas::truncate(&c.text, pw - 16.0, |t| painter.layout_no_wrap(t.into(), font.clone(), ink).size().x);
                    let g = painter.layout_no_wrap(text, font, ink.gamma_multiply(a));
                    let gw = g.size().x;
                    let gy = r.center().y - g.size().y / 2.0;
                    painter.galley(pos2(r.left() + 8.0, gy), g, ink);
                    if c.off {
                        painter.hline((r.left() + 8.0)..=(r.left() + 8.0 + gw), r.center().y + 0.5, Stroke::new(1.0, ink.gamma_multiply(a)));
                    }
                    if live && resp.hovered() {
                        ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
                    }
                    if resp.clicked() && c.ask.is_some() {
                        asked = c.ask;
                    }
                }
            }
            px += pw + 4.0;
        }
    }
    (h, asked)
}

/// A pill's 1 px dashed border, as Chrome dashes it: 3 on, 3 off.
fn dashed_pill(painter: &egui::Painter, r: Rect, stroke: Stroke) {
    let r = r.shrink(0.5);
    let rad = r.height() / 2.0;
    let mut pts = vec![];
    let arc = |c: Pos2, from: f32, pts: &mut Vec<Pos2>| {
        for k in 0..=12 {
            let a = from + std::f32::consts::PI * k as f32 / 12.0;
            pts.push(c + vec2(a.cos(), a.sin()) * rad);
        }
    };
    pts.push(pos2(r.left() + rad, r.top()));
    pts.push(pos2(r.right() - rad, r.top()));
    arc(pos2(r.right() - rad, r.center().y), -std::f32::consts::FRAC_PI_2, &mut pts);
    pts.push(pos2(r.left() + rad, r.bottom()));
    arc(pos2(r.left() + rad, r.center().y), std::f32::consts::FRAC_PI_2, &mut pts);
    painter.extend(egui::Shape::dashed_line(&pts, stroke, 3.0, 3.0));
}

/// `since` (scenario.js): to the day, in a run list's terms.
fn since(ms: i64) -> String {
    let d = chrono::Utc::now().timestamp_millis() - ms;
    if d < 0 {
        return "à venir".into();
    }
    let min = (d as f64 / 60000.0).round();
    if min < 1.0 {
        return "à l'instant".into();
    }
    if min < 60.0 {
        return format!("il y a {min} min");
    }
    let h = (min / 60.0).round();
    if h < 24.0 {
        return format!("il y a {h} h");
    }
    format!("il y a {} j", (h / 24.0).round())
}

/// `humanMS` (scenario.js): a run's length, to the second under a minute.
fn human_ms(ms: i64) -> String {
    if ms <= 0 {
        return String::new();
    }
    if ms < 60_000 {
        return format!("{:.0} s", ms as f64 / 1000.0);
    }
    if ms < 3_600_000 {
        return format!("{} min", ms / 60_000);
    }
    format!("{} h {:02}", ms / 3_600_000, (ms % 3_600_000) / 60_000)
}

/// `scenarioURL`: where DSS shows it.
pub fn dss_url(base: &str, project: &str, id: &str) -> String {
    format!("{}/projects/{project}/scenarios/{}/", base.trim_end_matches('/'), crate::dss::escape(id))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_run_is_said_as_scenario_js_says_it() {
        assert_eq!(human_ms(0), "");
        assert_eq!(human_ms(55_400), "55 s");
        assert_eq!(human_ms(17 * 60_000 + 4_000), "17 min");
        assert_eq!(human_ms(2 * 3_600_000 + 5 * 60_000), "2 h 05");
        let now = chrono::Utc::now().timestamp_millis();
        assert_eq!(since(now + 60_000), "à venir");
        assert_eq!(since(now - 2 * 86_400_000), "il y a 2 j");
        assert_eq!(since(now - 3 * 3_600_000), "il y a 3 h");
    }
}
