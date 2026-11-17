//! A project's flow: the canvas under the whole window, the islands of the
//! top bar over it, and the dock along its bottom edge, as the page has them.

use std::collections::{HashMap, HashSet};
use std::sync::Arc;

use eframe::egui::{self, Rect, RichText, Sense, Stroke, pos2, vec2};

use super::canvas::{self, Labels};
use super::inspector;
use super::kit::{self, Icon, TOPBAR_H};
use super::theme::{Palette, sans};
use super::{Go, Task, View};
use crate::ui::Server;
use crate::ui::details::DetailsResponse;
use crate::ui::flow::{ColumnsResponse, FlowResponse};

pub(crate) struct FlowView {
    pub instance: String,
    pub project: String,
    read: Task<Result<Arc<FlowResponse>, String>>,
    flow: Option<Arc<FlowResponse>>,
    labels: (Vec<Labels>, Vec<Labels>),
    view: Option<View>,
    selected: Option<usize>,
    hover: Option<usize>,
    /// The object to land on once the flow is in, as `dku native P/o` says.
    land_on: String,
    /// The palette the labels were cut with: the marks carry its colours.
    labelled_dark: bool,
    /// What the selection depends on and feeds: lit, the rest steps back.
    lineage: Option<HashSet<String>>,
    /// What the inspector says beyond the flow, read once the flow is in.
    details: Option<Task<Result<Option<Arc<DetailsResponse>>, String>>>,
    columns: Option<Task<Result<Arc<ColumnsResponse>, String>>>,
}

/// MIN_SCALE, MAX_SCALE.
const MIN_ZOOM: f32 = 0.02;
const MAX_ZOOM: f32 = 3.0;

impl FlowView {
    pub fn new(server: &Server, ctx: &egui::Context, instance: &str, project: &str, object: &str) -> FlowView {
        let instance = server.client(instance).map(|c| c.instance().name.clone()).unwrap_or_else(|_| instance.to_string());
        FlowView {
            read: read(server, ctx, &instance, project, false),
            instance,
            project: project.to_string(),
            flow: None,
            labels: (vec![], vec![]),
            view: None,
            selected: None,
            hover: None,
            land_on: object.to_string(),
            labelled_dark: false,
            lineage: None,
            details: None,
            columns: None,
        }
    }

    pub fn flow(&self) -> Option<&FlowResponse> {
        self.flow.as_deref()
    }

    /// Asks the flow again of DSS, keeping the one on screen until it comes.
    pub fn reload(&mut self, server: &Server, ctx: &egui::Context) {
        self.read = read(server, ctx, &self.instance, &self.project, true);
    }

    /// Frames the whole flow again.
    pub fn fit(&mut self) {
        self.view = None;
    }

    pub fn ui(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette) -> Go {
        let full = ui.max_rect();
        if let Some(got) = self.read.ready() {
            match got {
                Ok(f) => {
                    if self.flow.as_ref().is_none_or(|old| !Arc::ptr_eq(old, f)) {
                        self.labels = canvas::labels(ui.ctx(), f, p);
                        self.labelled_dark = p.dark;
                        self.selected = None;
                        self.lineage = None;
                        self.flow = Some(f.clone());
                        self.details = Some(read_details(server, ui.ctx(), &self.instance, &self.project));
                        self.columns = Some(read_columns(server, ui.ctx(), &self.instance, &self.project));
                    }
                }
                Err(e) if self.flow.is_none() => {
                    let e = e.clone();
                    return self.failed(ui, server, p, &e);
                }
                Err(_) => {}
            }
        }
        if let Some(f) = &self.flow
            && self.labelled_dark != p.dark
        {
            self.labels = canvas::labels(ui.ctx(), f, p);
            self.labelled_dark = p.dark;
        }
        let (reload, esc, fit) = ui.input(|i| {
            (
                i.modifiers.command && i.key_pressed(egui::Key::R) || i.key_pressed(egui::Key::F5),
                i.key_pressed(egui::Key::Escape),
                i.key_pressed(egui::Key::F) && !i.modifiers.any(),
            )
        });
        if reload {
            self.reload(server, ui.ctx());
        }
        if esc {
            if self.selected.is_none() {
                return Go::Home;
            }
            self.select(None);
        }
        if fit {
            self.fit();
        }
        let Some(flow) = self.flow.clone() else {
            ui.painter().rect_filled(full, 0.0, p.bg);
            ui.scope_builder(egui::UiBuilder::new().max_rect(full), |ui| {
                ui.centered_and_justified(|ui| {
                    ui.horizontal_centered(|ui| {
                        ui.spinner();
                        ui.label(RichText::new(format!("Lecture du flow de {}…", self.project)).color(p.text_dim));
                    });
                });
            });
            return Go::Stay;
        };

        let usable = Rect::from_min_max(pos2(full.left(), full.top() + TOPBAR_H), full.max);
        // Landing on an object selects it, lineage and all, in the framing
        // the whole project has: what it is part of is the point.
        if !self.land_on.is_empty() {
            let i = flow.nodes.iter().position(|n| n.id == self.land_on);
            self.land_on.clear();
            self.select(i);
        }
        if self.view.is_none() {
            let mut view = fit_view(&flow, full, usable);
            // An object landed on is brought to the middle of what the
            // inspector leaves, at the scale the whole project was framed at.
            if let Some(i) = self.selected {
                let n = &flow.nodes[i];
                let mut room = usable;
                room.set_right(inspector::rect(full).left() - 10.0);
                let at = view.to_screen(n.x + n.w / 2.0, n.y + n.h / 2.0);
                view.offset += room.center() - at;
            }
            self.view = Some(view);
        }

        // The canvas runs under the islands; the band they float in moves the
        // window, so the canvas answers from under it.
        let resp = ui.interact(usable, ui.scope_id().with("canvas"), Sense::click_and_drag());
        let view = self.view.as_mut().unwrap();
        if resp.dragged() {
            view.offset += resp.drag_delta();
        }
        if let Some(at) = resp.hover_pos() {
            let (scroll, pinch) = ui.input(|i| (i.smooth_scroll_delta.y, i.zoom_delta()));
            let factor = pinch * (scroll * 0.0015).exp();
            if factor != 1.0 {
                zoom_at(view, factor, at);
            }
        }
        let view = *view;
        let at = |pos: egui::Pos2| {
            let (x, y) = view.to_flow(pos);
            flow.nodes.iter().position(|n| x >= n.x && x <= n.x + n.w && y >= n.y && y <= n.y + n.h)
        };
        // On the map, the pointer is over zones rather than objects.
        let zone_mode = flow.zones.len() >= 2 && view.zoom < canvas::ZONE_MAP + 0.04;
        self.hover = resp.hover_pos().and_then(at).filter(|_| !zone_mode);
        if resp.clicked()
            && let Some(pos) = resp.interact_pointer_pos()
        {
            let hit = at(pos).filter(|_| !zone_mode);
            self.select(hit);
        }
        if self.hover.is_some() {
            ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
        }

        let painter = ui.painter_at(full);
        let scene = canvas::Scene {
            flow: &flow,
            labels: &self.labels.0,
            proxy_labels: &self.labels.1,
            view,
            rect: full,
            selected: self.selected,
            hover: self.hover,
            matches: self.lineage.as_ref(),
        };
        canvas::paint(&painter, p, &scene);
        self.dock(ui, p, &flow, full);
        if let Some(i) = self.selected {
            let details = self.details.as_mut().and_then(|t| t.ready());
            let details_error = match &details {
                Some(Err(e)) => Some(e.clone()),
                _ => None,
            };
            let details = match details {
                Some(Ok(Some(d))) => Some(d.clone()),
                _ => None,
            };
            let columns = match self.columns.as_mut().and_then(|t| t.ready()) {
                Some(Ok(c)) => Some(c.clone()),
                _ => None,
            };
            let extra = inspector::Extra { details: details.as_deref(), columns: columns.as_deref(), details_error: details_error.as_deref() };
            if let Some(inspector::Ask::Close) = inspector::ui(ui, p, &flow, &flow.nodes[i], &extra, full) {
                self.select(None);
            }
        }
        Go::Stay
    }

    /// `.canvas-dock`: the zoom, the shortcuts, the console, and the key to
    /// the cards' colours, in a row along the bottom.
    fn dock(&mut self, ui: &mut egui::Ui, p: &Palette, flow: &FlowResponse, full: Rect) {
        let mut x = full.left() + 10.0;
        let y = full.bottom() - 10.0 - 30.0;
        let painter = ui.painter_at(full);
        // Every box has a 1 px border on each side around what it holds.
        let mut boxed = |w: f32| {
            let r = Rect::from_min_size(pos2(x, y), vec2(w + 2.0, 30.0));
            kit::dock_box(&painter, r, p);
            x += w + 2.0 + 8.0;
            r
        };

        // `.zoom-ctl`: − 27% +.
        let zoom = boxed(2.0 + 24.0 + 1.0 + 42.0 + 1.0 + 24.0 + 2.0);
        let minus = Rect::from_min_size(pos2(zoom.left() + 1.0 + 2.0, zoom.center().y - 12.0), vec2(24.0, 24.0));
        let level = Rect::from_min_size(pos2(minus.right() + 1.0, zoom.top()), vec2(42.0, 30.0));
        let plus = Rect::from_min_size(pos2(level.right() + 1.0, minus.top()), vec2(24.0, 24.0));
        let center = pos2(full.center().x, full.top() + TOPBAR_H + (full.height() - TOPBAR_H) / 2.0);
        for (r, glyph, factor) in [(minus, "−", 1.0 / 1.2), (plus, "+", 1.2)] {
            let b = ui.interact(r, ui.scope_id().with(glyph), Sense::click());
            if b.hovered() {
                ui.painter().rect_filled(r, kit::RADIUS_SM, p.bg_hover);
                ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
            }
            let c = if b.hovered() { p.text } else { p.text_dim };
            ui.painter().text(r.center(), egui::Align2::CENTER_CENTER, glyph, sans(14.0, 400), c);
            if b.clicked()
                && let Some(v) = self.view.as_mut()
            {
                zoom_at(v, factor, center);
            }
        }
        let pct = format!("{}%", (self.view.map_or(1.0, |v| v.zoom) * 100.0).round());
        ui.painter().text(level.center(), egui::Align2::CENTER_CENTER, pct, sans(12.0, 400), p.text_dim);

        // `?` and `SQL`, `.dock-btn`s.
        let font = sans(12.0, 500);
        let width = |s: &str| ui.painter().layout_no_wrap(s.into(), font.clone(), p.text_dim).size().x;
        let q = boxed(10.0 + width("?") + 10.0);
        let sql = boxed(10.0 + 13.0 + 6.0 + width("SQL") + 10.0);
        let qr = ui.interact(q, ui.scope_id().with("shortcuts"), Sense::click());
        dock_hover(ui, p, q, qr.hovered());
        ui.painter().text(q.center(), egui::Align2::CENTER_CENTER, "?", font.clone(), if qr.hovered() { p.text } else { p.text_dim });
        let sr = ui.interact(sql, ui.scope_id().with("console"), Sense::click());
        dock_hover(ui, p, sql, sr.hovered());
        let c = if sr.hovered() { p.text } else { p.text_dim };
        Icon::Console.paint(ui, pos2(sql.left() + 11.0 + 6.5, sql.center().y), c);
        ui.painter().text(pos2(sql.left() + 11.0 + 13.0 + 6.0, sql.center().y), egui::Align2::LEFT_CENTER, "SQL", font, c);

        // The key: the states the cards carry, and the one this window adds.
        let mut items: Vec<(&str, egui::Color32, bool)> = [
            ("out_of_date", "Périmé", p.warn, false),
            ("failed", "Build en échec", p.danger, false),
            ("empty", "Jamais construit", p.text_faint, true),
        ]
        .into_iter()
        .filter(|(s, ..)| flow.nodes.iter().any(|n| n.state == *s))
        .map(|(_, l, c, h)| (l, c, h))
        .collect();
        if !items.is_empty() {
            items.push(("En construction", p.accent, false));
        }
        let font = sans(12.0, 400);
        if !items.is_empty() {
            let widths: Vec<f32> = items.iter().map(|(l, ..)| 7.0 + 5.0 + ui.painter().layout_no_wrap(l.to_string(), font.clone(), p.text_dim).size().x).collect();
            let legend = boxed(11.0 * 2.0 + widths.iter().sum::<f32>() + 13.0 * (items.len() - 1) as f32);
            let mut lx = legend.left() + 1.0 + 11.0;
            for ((l, c, hollow), w) in items.iter().zip(widths) {
                let dot = pos2(lx + 3.5, legend.center().y);
                if *hollow {
                    painter.circle_stroke(dot, 2.8, Stroke::new(1.4, *c));
                } else {
                    painter.circle_filled(dot, 3.5, *c);
                }
                painter.text(pos2(lx + 12.0, legend.center().y), egui::Align2::LEFT_CENTER, *l, font.clone(), p.text_dim);
                lx += w + 13.0;
            }
        }

        // The lens: what is lit and what can be done with it (`renderPill`).
        // The selection's lineage is said, not offered: nothing to click.
        let Some(i) = self.selected else { return };
        let n = &flow.nodes[i];
        let font = sans(12.0, 500);
        let text = format!("Lineage · {}", if n.name.is_empty() { &n.id } else { &n.name });
        let w = ui.painter().layout_no_wrap(text.clone(), font.clone(), p.accent).size().x;
        let pill = boxed((10.0 + w + 10.0).max(124.0 - 2.0));
        painter.text(pos2(pill.left() + 11.0, pill.center().y), egui::Align2::LEFT_CENTER, text, font.clone(), p.accent);
        let mut segs = vec!["Isoler"];
        if n.kind == "dataset" && n.foreign.is_empty() {
            segs.push("Colonnes");
        }
        for t in segs {
            let w = ui.painter().layout_no_wrap(t.into(), font.clone(), p.text_dim).size().x;
            let r = boxed(10.0 + w + 10.0);
            let resp = ui.interact(r, ui.scope_id().with(t), Sense::click());
            dock_hover(ui, p, r, resp.hovered());
            painter.text(pos2(r.left() + 11.0, r.center().y), egui::Align2::LEFT_CENTER, t, font.clone(), if resp.hovered() { p.text } else { p.text_dim });
        }
    }

    /// Selecting an object asks what it depends on and what depends on it,
    /// both ways, for as long as it stays selected.
    fn select(&mut self, i: Option<usize>) {
        self.selected = i;
        self.lineage = match (i, &self.flow) {
            (Some(i), Some(f)) => Some(lineage(f, &f.nodes[i].id)),
            _ => None,
        };
    }

    fn failed(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette, e: &str) -> Go {
        let mut go = Go::Stay;
        let full = ui.max_rect();
        ui.painter().rect_filled(full, 0.0, p.bg);
        ui.scope_builder(egui::UiBuilder::new().max_rect(full.shrink2(vec2(0.0, 80.0))), |ui| {
            ui.vertical_centered(|ui| {
                ui.label(RichText::new(format!("Flow de {} illisible", self.project)).font(sans(16.0, 600)));
                ui.add_space(6.0);
                ui.label(RichText::new(e).color(p.danger));
                ui.add_space(12.0);
                ui.horizontal(|ui| {
                    if ui.button("Réessayer").clicked() {
                        self.reload(server, ui.ctx());
                    }
                    if ui.button("Projets").clicked() {
                        go = Go::Home;
                    }
                });
            });
        });
        go
    }
}

fn dock_hover(ui: &egui::Ui, p: &Palette, r: Rect, on: bool) {
    if on {
        ui.painter().rect_filled(r.shrink(1.0), kit::RADIUS - 1.0, p.bg_hover);
        ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
    }
}

/// `zoomAt`: the point under `at` stays where it is.
fn zoom_at(view: &mut View, factor: f32, at: egui::Pos2) {
    let z = (view.zoom * factor).clamp(MIN_ZOOM, MAX_ZOOM);
    view.offset = at.to_vec2() - (at.to_vec2() - view.offset) * (z / view.zoom);
    view.zoom = z;
}

/// What the inspector says beyond the flow: read with it, in the background.
fn read_details(server: &Server, ctx: &egui::Context, instance: &str, project: &str) -> Task<Result<Option<Arc<DetailsResponse>>, String>> {
    let (server, instance, project) = (server.clone(), instance.to_string(), project.to_string());
    Task::spawn(ctx, async move {
        let client = server.client(&instance).map_err(|e| format!("{e:#}"))?;
        server.details(&client, &project, "").await.map_err(|e| format!("{e:#}"))
    })
}

/// The project's columns, kept by the server since the flow was read.
fn read_columns(server: &Server, ctx: &egui::Context, instance: &str, project: &str) -> Task<Result<Arc<ColumnsResponse>, String>> {
    let (server, instance, project) = (server.clone(), instance.to_string(), project.to_string());
    Task::spawn(ctx, async move {
        let client = server.client(&instance).map_err(|e| format!("{e:#}"))?;
        server.columns(&client, &project, false).await.map_err(|e| format!("{e:#}"))
    })
}

fn read(server: &Server, ctx: &egui::Context, instance: &str, project: &str, refresh: bool) -> Task<Result<Arc<FlowResponse>, String>> {
    let (server, instance, project) = (server.clone(), instance.to_string(), project.to_string());
    Task::spawn(ctx, async move {
        let client = server.client(&instance).map_err(|e| format!("{e:#}"))?;
        // The layout's metrics are Inter's, which is the font the cards are
        // drawn in here too.
        server.flow(&client, &project, 1.0, refresh).await.map_err(|e| format!("{e:#}"))
    })
}

/// `fit`: the whole flow framed in what the top bar leaves, 48 px of margin,
/// never closer than full size.
fn fit_view(f: &FlowResponse, full: Rect, usable: Rect) -> View {
    let pad = 48.0;
    let (w, h) = (f.width.max(1.0) as f32, f.height.max(1.0) as f32);
    let zoom = ((usable.width() - pad * 2.0) / w).min((usable.height() - pad * 2.0) / h).clamp(MIN_ZOOM, 1.0);
    let x = full.left() + (usable.width() - w * zoom) / 2.0;
    let y = usable.top() + (usable.height() - h * zoom) / 2.0;
    View { offset: vec2(x, y), zoom }
}

/// The counts the bar shows, as `renderStats` writes them, dropped by width
/// as app.css drops them: the minor ones first, then the timing, then all.
pub fn stats(f: &FlowResponse, width: f32) -> Vec<(String, &'static str)> {
    if width <= 1360.0 {
        return vec![];
    }
    let s = &f.stats;
    let mut out = vec![(s.node_count.to_string(), "objets"), (s.edge_count.to_string(), "liens")];
    if width > 1750.0 {
        out.push((s.layer_count.to_string(), "niveaux"));
        if s.zone_count > 0 {
            out.push((s.zone_count.to_string(), "zones"));
        }
    }
    if width > 1500.0 {
        out.push(if s.cached { (String::new(), "cache") } else { (format!("{} ms", s.fetch_ms + s.layout_ms), "") });
    }
    out
}

/// `walkLineage`: every object upstream and downstream of `start`, itself
/// included, by every dependency, across zones too.
fn lineage(f: &FlowResponse, start: &str) -> HashSet<String> {
    let mut up: HashMap<&str, Vec<&str>> = HashMap::new();
    let mut down: HashMap<&str, Vec<&str>> = HashMap::new();
    for e in &f.edges {
        down.entry(&e.from).or_default().push(&e.to);
        up.entry(&e.to).or_default().push(&e.from);
    }
    let mut seen: HashSet<String> = HashSet::from([start.to_string()]);
    for adj in [&up, &down] {
        let mut queue = vec![start];
        while let Some(at) = queue.pop() {
            for &next in adj.get(at).into_iter().flatten() {
                if seen.insert(next.to_string()) {
                    queue.push(next);
                }
            }
        }
    }
    seen
}
