//! A project's flow: the canvas under the whole window, the islands of the
//! top bar over it, and the dock along its bottom edge, as the page has them.

use std::sync::Arc;

use eframe::egui::{self, Rect, RichText, Sense, Stroke, pos2, vec2};

use super::canvas::{self, Labels};
use super::kit::{self, Icon, TOPBAR_H};
use super::theme::{Palette, mono, sans};
use super::{Go, Task, View};
use crate::ui::Server;
use crate::ui::flow::FlowResponse;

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
}

const INSPECTOR_W: f32 = 320.0;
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
                        self.flow = Some(f.clone());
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
        if esc && self.selected.take().is_none() {
            return Go::Home;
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
        if self.view.is_none() {
            self.view = Some(fit_view(&flow, full, usable));
        }
        if !self.land_on.is_empty()
            && let Some(i) = flow.nodes.iter().position(|n| n.id == self.land_on)
        {
            self.land_on.clear();
            let n = &flow.nodes[i];
            self.selected = Some(i);
            let mut room = usable;
            room.set_right(room.right() - INSPECTOR_W);
            let at = vec2((n.x + n.w / 2.0) as f32, (n.y + n.h / 2.0) as f32);
            self.view = Some(View { offset: room.center().to_vec2() - at, zoom: 1.0 });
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
            self.selected = at(pos).filter(|_| !zone_mode);
        }
        if self.hover.is_some() {
            ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
        }

        let painter = ui.painter_at(full);
        let scene = canvas::Scene { flow: &flow, labels: &self.labels.0, proxy_labels: &self.labels.1, view, rect: full, selected: self.selected, hover: self.hover };
        canvas::paint(&painter, p, &scene);
        self.dock(ui, p, &flow, full);
        if let Some(i) = self.selected {
            inspector(ui, p, &flow, i, full);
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
        if items.is_empty() {
            return;
        }
        items.push(("En construction", p.accent, false));
        let font = sans(12.0, 400);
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

/// What the flow says of the selected object, at once.
fn inspector(ui: &mut egui::Ui, p: &Palette, f: &FlowResponse, i: usize, full: Rect) {
    let rect = Rect::from_min_max(pos2(full.right() - INSPECTOR_W, full.top() + TOPBAR_H), full.max);
    ui.painter().rect(rect, 0.0, p.bg_panel, Stroke::new(1.0, p.border), egui::StrokeKind::Inside);
    let _ = ui.interact(rect, ui.scope_id().with("inspector"), Sense::click_and_drag());
    ui.scope_builder(egui::UiBuilder::new().max_rect(rect.shrink(16.0)), |ui| {
        let n = &f.nodes[i];
        ui.label(RichText::new(&n.name).font(mono(15.0, 600)));
        let mut kind = n.kind.clone();
        if !n.sub_type.is_empty() {
            kind = format!("{kind} · {}", n.sub_type);
        }
        if !n.operation.is_empty() {
            kind = format!("{kind} · {}", n.operation);
        }
        ui.label(RichText::new(kind).color(p.kind(&n.kind)));
        if let Some(z) = f.zones.iter().find(|z| z.id == n.zone && !z.id.is_empty()) {
            ui.label(RichText::new(format!("Zone {}", z.name)).color(p.text_dim));
        }
        if !n.foreign.is_empty() {
            ui.label(RichText::new(format!("Partagé depuis {}", n.foreign)).color(p.text_dim));
        }
        // As the page words it; a state the instance did not give is not said.
        let state = match n.state.as_str() {
            "built" => "À jour",
            "out_of_date" => "Périmé",
            "empty" => "Jamais construit",
            "failed" => "Dernier build en échec",
            _ => "",
        };
        let built = (n.last_built > 0).then(|| format!("construit {}", since(chrono::Utc::now().timestamp_millis() - n.last_built)));
        let line = [state.to_string(), built.unwrap_or_default()].into_iter().filter(|s| !s.is_empty()).collect::<Vec<_>>().join(" · ");
        if !line.is_empty() {
            ui.label(RichText::new(line).color(p.text_dim));
        }
        ui.add_space(10.0);
        egui::Grid::new("details").num_columns(2).spacing(vec2(12.0, 6.0)).show(ui, |ui| {
            for d in &n.details {
                ui.label(RichText::new(&d.label).color(p.text_faint));
                ui.add(egui::Label::new(RichText::new(&d.value).color(p.text)).wrap());
                ui.end_row();
            }
        });
    });
}

/// A build time in the terms anyone reads it in.
fn since(ms: i64) -> String {
    let min = ms.max(0) as f64 / 60000.0;
    if min < 1.0 {
        return "à l'instant".into();
    }
    if min < 60.0 {
        return format!("il y a {} min", min.round());
    }
    let h = min / 60.0;
    if h < 24.0 {
        return format!("il y a {} h", h.round());
    }
    let d = (h / 24.0).round();
    if d == 1.0 { "hier".into() } else { format!("il y a {d} jours") }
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
