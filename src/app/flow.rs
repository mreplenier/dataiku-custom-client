//! A project's flow, painted from the layout the server computed: zones, the
//! links between them, dependencies, cards and recipe chips. Pan by dragging,
//! zoom with the wheel or a pinch, click to select.

use std::collections::HashMap;
use std::sync::Arc;

use eframe::egui::epaint::CubicBezierShape;
use eframe::egui::{self, Align2, Color32, FontId, Pos2, Rect, RichText, Sense, Shape, Stroke, vec2};

use super::theme::Palette;
use super::{Go, Task, View};
use crate::layout::Point;
use crate::ui::Server;
use crate::ui::flow::FlowResponse;

pub(crate) struct FlowView {
    pub instance: String,
    pub project: String,
    read: Task<Result<Arc<FlowResponse>, String>>,
    flow: Option<Arc<FlowResponse>>,
    /// Node index by id, for proxies and the inspector.
    index: HashMap<String, usize>,
    view: Option<View>,
    selected: Option<usize>,
    /// The object to land on once the flow is in, as `dku native P/o` says.
    land_on: String,
}

const INSPECTOR_W: f32 = 320.0;
const MIN_ZOOM: f32 = 0.02;
const MAX_ZOOM: f32 = 3.0;
/// Below this zoom, cards are plain rectangles and dependencies straight:
/// the detail could not be seen anyway (flow.js's LOD.SIMPLE).
const SIMPLE: f32 = 0.22;
/// Below this zoom, a project with zones is drawn as a map of them: each a
/// card saying what it holds, joined by the links between them
/// (flow.js's LOD.ZONE_MAP).
const ZONE_MAP: f32 = 0.26;
/// A dataset card: an icon of its kind in a tinted square, then its name.
const CARD_RADIUS: f32 = 8.0;
const CARD_ICON: f32 = 26.0;
const CARD_ICON_X: f32 = 10.0;
const CARD_TEXT_X: f32 = 46.0;
/// A recipe: a pill carrying its operation, after a dot of the recipe colour.
const RECIPE_DOT_X: f32 = 15.0;
const RECIPE_TEXT_X: f32 = 25.0;

impl FlowView {
    pub fn new(server: &Server, ctx: &egui::Context, instance: &str, project: &str, object: &str) -> FlowView {
        let instance = server.client(instance).map(|c| c.instance().name.clone()).unwrap_or_else(|_| instance.to_string());
        FlowView {
            read: read(server, ctx, &instance, project, false),
            instance,
            project: project.to_string(),
            flow: None,
            index: HashMap::new(),
            view: None,
            selected: None,
            land_on: object.to_string(),
        }
    }

    pub fn ui(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette) -> Go {
        if let Some(got) = self.read.ready() {
            match got {
                Ok(f) => {
                    if self.flow.as_ref().is_none_or(|old| !Arc::ptr_eq(old, f)) {
                        self.index = f.nodes.iter().enumerate().map(|(i, n)| (n.id.clone(), i)).collect();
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
        let (ctrl_r, esc, fit) = ui.input(|i| (i.modifiers.command && i.key_pressed(egui::Key::R) || i.key_pressed(egui::Key::F5), i.key_pressed(egui::Key::Escape), i.key_pressed(egui::Key::F)));
        if ctrl_r {
            // Someone saying the project may have changed: read again, the
            // flow on screen kept until the new one is in.
            self.read = read(server, ui.ctx(), &self.instance, &self.project, true);
        }
        if esc {
            if self.selected.take().is_none() {
                return Go::Home;
            }
        }
        let Some(flow) = self.flow.clone() else {
            ui.centered_and_justified(|ui| {
                ui.horizontal_centered(|ui| {
                    ui.spinner();
                    ui.label(RichText::new(format!("Lecture du flow de {}…", self.project)).color(p.text_dim));
                });
            });
            return Go::Stay;
        };

        if !self.land_on.is_empty()
            && let Some(&i) = self.index.get(&std::mem::take(&mut self.land_on))
        {
            // Centred in what the flow keeps once the inspector has opened.
            let n = &flow.nodes[i];
            self.selected = Some(i);
            let mut room = ui.available_rect_before_wrap();
            room.set_right(room.right() - INSPECTOR_W);
            let at = vec2((n.x + n.w / 2.0) as f32, (n.y + n.h / 2.0) as f32);
            self.view = Some(View { offset: room.center().to_vec2() - at, zoom: 1.0 });
        }
        if let Some(i) = self.selected {
            egui::Panel::right("inspector").resizable(false).exact_size(INSPECTOR_W).frame(egui::Frame::NONE.fill(p.bg_panel).inner_margin(16.0)).show(ui, |ui| {
                inspector(ui, p, &flow, i);
            });
        }
        let (rect, resp) = ui.allocate_exact_size(ui.available_size(), Sense::click_and_drag());
        if fit || self.view.is_none() {
            self.view = Some(fit_view(&flow, rect));
        }
        let view = self.view.as_mut().unwrap();
        if resp.dragged() {
            view.offset += resp.drag_delta();
        }
        if let Some(at) = resp.hover_pos() {
            let (scroll, pinch) = ui.input(|i| (i.smooth_scroll_delta.y, i.zoom_delta()));
            let factor = pinch * (scroll * 0.0025).exp();
            if factor != 1.0 {
                let z = (view.zoom * factor).clamp(MIN_ZOOM, MAX_ZOOM);
                // The point under the cursor stays where it is.
                view.offset = at.to_vec2() - (at.to_vec2() - view.offset) * (z / view.zoom);
                view.zoom = z;
            }
        }
        let view = *view;
        if resp.clicked()
            && let Some(at) = resp.interact_pointer_pos()
        {
            let (x, y) = view.to_flow(at);
            self.selected = flow.nodes.iter().position(|n| x >= n.x && x <= n.x + n.w && y >= n.y && y <= n.y + n.h);
        }
        let painter = ui.painter_at(rect);
        paint(&painter, p, &flow, &self.index, view, rect, self.selected);
        stats(&painter, p, &flow, rect);
        Go::Stay
    }

    fn failed(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette, e: &str) -> Go {
        let mut go = Go::Stay;
        ui.vertical_centered(|ui| {
            ui.add_space(80.0);
            ui.label(RichText::new(format!("Flow de {} illisible", self.project)).size(16.0).strong());
            ui.add_space(6.0);
            ui.label(RichText::new(e).color(p.danger));
            ui.add_space(12.0);
            ui.horizontal(|ui| {
                if ui.button("Réessayer").clicked() {
                    self.read = read(server, ui.ctx(), &self.instance, &self.project, true);
                }
                if ui.button("Projets").clicked() {
                    go = Go::Home;
                }
            });
        });
        go
    }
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

/// The whole flow in sight, never closer than full size.
fn fit_view(f: &FlowResponse, rect: Rect) -> View {
    let pad = 48.0;
    let (w, h) = (f.width.max(1.0) as f32, f.height.max(1.0) as f32);
    let zoom = ((rect.width() - 2.0 * pad) / w).min((rect.height() - 2.0 * pad) / h).clamp(MIN_ZOOM, 1.0);
    let offset = rect.center().to_vec2() - vec2(w, h) * zoom / 2.0;
    View { offset, zoom }
}

fn paint(painter: &egui::Painter, p: &Palette, f: &FlowResponse, index: &HashMap<String, usize>, view: View, rect: Rect, selected: Option<usize>) {
    let z = view.zoom;
    let screen = |x: f64, y: f64, w: f64, h: f64| Rect::from_min_size(view.to_screen(x, y), vec2(w as f32 * z, h as f32 * z));
    let simple = z < SIMPLE;
    let map = z < ZONE_MAP && !f.zones.is_empty();

    for zone in f.zones.iter().filter(|_| !map) {
        let r = screen(zone.x, zone.y, zone.w, zone.h);
        if !r.intersects(rect) {
            continue;
        }
        let c = zone_color(p, &zone.color);
        let name = zone_name(zone);
        painter.rect(r, 10.0 * z, c.gamma_multiply(0.05), Stroke::new(1.0, c.gamma_multiply(0.55)), egui::StrokeKind::Inside);
        // In flow units, welded to its box in the band the layout left for
        // it. Below a size it would be a smudge: then it sits on the box
        // rather than over its first card.
        let size = 15.0 * z;
        if size >= 11.0 {
            painter.text(r.min + vec2(14.0 * z, 12.0 * z), Align2::LEFT_TOP, name, FontId::proportional(size), c);
        } else if r.width() > 40.0 {
            painter.text(r.min + vec2(2.0, -3.0), Align2::LEFT_BOTTOM, name, FontId::proportional(11.0), c);
        }
    }

    let link = Stroke::new(1.5, p.text_faint.gamma_multiply(0.7));
    for l in &f.zone_links {
        stroke_route(painter, &l.points, view, rect, link, simple && !map, true);
    }
    if map {
        // Over the links, which run between the cards' edges.
        for zone in &f.zones {
            let r = screen(zone.x, zone.y, zone.w, zone.h);
            if r.intersects(rect) {
                zone_card(painter, p, zone, zone_name(zone), r, zone_color(p, &zone.color));
            }
        }
        return;
    }

    let edge = Stroke::new((1.0f32).max(0.6), p.text_faint.gamma_multiply(0.8));
    let lit = Stroke::new(1.6, p.accent);
    let sel_id = selected.map(|i| f.nodes[i].id.as_str());
    let proxy_edges = f.proxies.iter().flat_map(|x| x.edges.iter());
    for e in f.edges.iter().filter(|e| !e.cross).chain(proxy_edges) {
        let on = sel_id.is_some_and(|s| s == e.from || s == e.to);
        stroke_route(painter, &e.points, view, rect, if on { lit } else { edge }, simple, false);
    }

    for proxy in &f.proxies {
        let r = screen(proxy.x, proxy.y, proxy.w, proxy.h);
        if !r.intersects(rect) {
            continue;
        }
        let Some(&i) = index.get(&proxy.of) else { continue };
        let n = &f.nodes[i];
        // The outline of a card, not a card: the zone's ground shows through.
        let dash = Shape::dashed_line(&rounded_outline(r), Stroke::new(1.0, p.border_strong), 1.5 * z.max(1.0), 3.0 * z.max(1.0));
        painter.extend(dash);
        if !simple {
            label(painter, p, n, r, z, p.text_dim);
        }
    }

    for (i, n) in f.nodes.iter().enumerate() {
        let r = screen(n.x, n.y, n.w, n.h);
        if !r.intersects(rect) {
            continue;
        }
        let color = p.kind(&n.kind);
        let chip = n.kind == "recipe";
        let radius = if chip { r.height() / 2.0 } else { CARD_RADIUS * z };
        let border = if selected == Some(i) {
            Stroke::new(2.0, p.accent)
        } else {
            Stroke::new(1.0, if chip { p.border_strong } else { p.card_edge })
        };
        if simple {
            painter.rect_filled(r, radius, color.gamma_multiply(0.5));
            continue;
        }
        painter.rect(r, radius, p.bg_elevated, border, egui::StrokeKind::Inside);
        if chip {
            painter.circle_filled(r.left_center() + vec2(RECIPE_DOT_X * z, 0.0), 3.2 * z, color);
        } else {
            let icon = Rect::from_min_size(r.min + vec2(CARD_ICON_X, (n.h as f32 - CARD_ICON) / 2.0) * z, vec2(CARD_ICON, CARD_ICON) * z);
            painter.rect_filled(icon, 6.0 * z, color.gamma_multiply(0.18));
            painter.circle_filled(icon.center(), 4.0 * z, color);
        }
        label(painter, p, n, r, z, p.text);
    }
}

/// A card's name, or a chip's operation, in flow units: under five pixels it
/// is not text any more and is not drawn.
fn label(painter: &egui::Painter, p: &Palette, n: &crate::ui::flow::FlowNode, r: Rect, z: f32, color: Color32) {
    if n.kind == "recipe" {
        let size = 12.0 * z;
        if size >= 5.0 {
            let text = if n.operation.is_empty() { &n.name } else { &n.operation };
            painter.text(r.left_center() + vec2(RECIPE_TEXT_X * z, 0.0), Align2::LEFT_CENTER, text, FontId::proportional(size), color);
        }
        return;
    }
    let size = 12.0 * z;
    if size < 5.0 {
        return;
    }
    let x = r.left() + CARD_TEXT_X * z;
    let room = r.right() - x - 8.0 * z;
    let name = fit(painter, &n.name, FontId::monospace(size), room);
    if n.sub_type.is_empty() {
        painter.text(egui::pos2(x, r.center().y), Align2::LEFT_CENTER, name, FontId::monospace(size), color);
    } else {
        painter.text(egui::pos2(x, r.center().y - 7.0 * z), Align2::LEFT_CENTER, name, FontId::monospace(size), color);
        painter.text(egui::pos2(x, r.center().y + 8.0 * z), Align2::LEFT_CENTER, &n.sub_type, FontId::proportional(11.0 * z), p.text_faint);
    }
}

/// `s` cut with an ellipsis to fit `room` pixels.
fn fit(painter: &egui::Painter, s: &str, font: FontId, room: f32) -> String {
    let width = |t: &str| painter.layout_no_wrap(t.to_string(), font.clone(), Color32::WHITE).size().x;
    if width(s) <= room {
        return s.to_string();
    }
    let mut cut: Vec<char> = s.chars().collect();
    while !cut.is_empty() {
        cut.pop();
        let t: String = cut.iter().collect::<String>() + "…";
        if width(&t) <= room {
            return t;
        }
    }
    String::new()
}

/// A dependency or a zone link through its points: one S-curve per run, each
/// leaving and arriving along the same axis, straight segments when zoomed
/// out. An arrowhead says which way it goes.
fn stroke_route(painter: &egui::Painter, pts: &[Point], view: View, rect: Rect, stroke: Stroke, simple: bool, vertical_aware: bool) {
    if pts.len() < 2 {
        return;
    }
    let s: Vec<Pos2> = pts.iter().map(|q| view.to_screen(q.x, q.y)).collect();
    let bb = Rect::from_points(&s).expand(8.0);
    if !bb.intersects(rect) {
        return;
    }
    if simple {
        painter.add(Shape::line(s, stroke));
        return;
    }
    // Two zones of one column are joined top to bottom, so vertically.
    let vertical = vertical_aware && (s[s.len() - 1].x - s[0].x).abs() < 1.0;
    for w in s.windows(2) {
        let (a, b) = (w[0], w[1]);
        let (c1, c2) = if vertical {
            let my = (a.y + b.y) / 2.0;
            (egui::pos2(a.x, my), egui::pos2(b.x, my))
        } else {
            let mx = (a.x + b.x) / 2.0;
            (egui::pos2(mx, a.y), egui::pos2(mx, b.y))
        };
        painter.add(CubicBezierShape::from_points_stroke([a, c1, c2, b], false, Color32::TRANSPARENT, stroke));
    }
    let tip = s[s.len() - 1];
    let dir = if vertical { vec2(0.0, (tip.y - s[s.len() - 2].y).signum()) } else { vec2(1.0, 0.0) };
    let size = (5.0 * view.zoom).clamp(3.0, 7.0);
    let side = vec2(-dir.y, dir.x);
    painter.add(Shape::convex_polygon(vec![tip, tip - dir * size * 1.6 + side * size, tip - dir * size * 1.6 - side * size], stroke.color, Stroke::NONE));
}

/// The outline of a card as points, for a dashed stroke.
fn rounded_outline(r: Rect) -> Vec<Pos2> {
    vec![r.left_top(), r.right_top(), r.right_bottom(), r.left_bottom(), r.left_top()]
}

fn zone_name(zone: &crate::layout::ZoneBox) -> &str {
    if !zone.name.is_empty() {
        &zone.name
    } else if !zone.id.is_empty() {
        &zone.id
    } else {
        "Zone par défaut"
    }
}

/// A zone on the project map: its name and what it holds, in screen pixels
/// that do not shrink with the box.
fn zone_card(painter: &egui::Painter, p: &Palette, zone: &crate::layout::ZoneBox, name: &str, r: Rect, c: Color32) {
    painter.rect(r, 8.0, p.bg_elevated, Stroke::new(1.5, c), egui::StrokeKind::Inside);
    let room = r.width() - 12.0;
    if room < 12.0 || r.height() < 14.0 {
        return;
    }
    let title = fit(painter, name, FontId::proportional(12.0), room);
    let two = r.height() >= 34.0;
    let y = if two { r.center().y - 8.0 } else { r.center().y };
    painter.text(egui::pos2(r.center().x, y), Align2::CENTER_CENTER, title, FontId::proportional(12.0), c);
    if !two {
        return;
    }
    // Zeroes are left out rather than written as "0 recipe", which is a fact
    // about nothing; a card too narrow for the words gets abbreviations,
    // which keep every count where an ellipsis would drop one.
    let parts = |short: bool| -> String {
        if zone.empty {
            return "zone vide".into();
        }
        let mut out = vec![];
        for (n, word, abbr) in [(zone.datasets, "dataset", "ds"), (zone.recipes, "recipe", "rec"), (zone.others, "objet", "obj")] {
            if n > 0 {
                let w = if short { abbr.to_string() } else if n > 1 { format!("{word}s") } else { word.to_string() };
                out.push(format!("{n} {w}"));
            }
        }
        out.join(" · ")
    };
    let font = FontId::proportional(11.0);
    let mut holds = parts(false);
    if painter.layout_no_wrap(holds.clone(), font.clone(), p.text_dim).size().x > room {
        holds = fit(painter, &parts(true), font.clone(), room);
    }
    painter.text(egui::pos2(r.center().x, r.center().y + 8.0), Align2::CENTER_CENTER, holds, font, p.text_dim);
}

/// A zone's own colour, or the faint text colour for the objects in none.
fn zone_color(p: &Palette, hex: &str) -> Color32 {
    u32::from_str_radix(hex.trim_start_matches('#'), 16)
        .ok()
        .filter(|_| hex.len() == 7)
        .map_or(p.text_faint, |v| Color32::from_rgb((v >> 16) as u8, (v >> 8) as u8, v as u8))
}

/// The flow's size in a corner: it makes the tool's speed legible.
fn stats(painter: &egui::Painter, p: &Palette, f: &FlowResponse, rect: Rect) {
    let s = &f.stats;
    let mut line = format!("{} objets · {} zones · layout {} ms", s.node_count, s.zone_count, s.layout_ms);
    if !s.cached {
        line.push_str(&format!(" · lecture {} ms", s.fetch_ms));
    }
    painter.text(rect.left_bottom() + vec2(12.0, -10.0), Align2::LEFT_BOTTOM, line, FontId::proportional(12.0), p.text_faint);
}

/// What the flow says of the selected object, at once.
fn inspector(ui: &mut egui::Ui, p: &Palette, f: &FlowResponse, i: usize) {
    let n = &f.nodes[i];
    ui.label(RichText::new(&n.name).monospace().size(15.0).strong());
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
