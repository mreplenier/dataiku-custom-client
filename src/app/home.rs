//! The landing screen, as home.js and app.css's `.home` have it: the mark (a
//! small flow lighting its lineages in turn) over a dotted ground, the
//! greeting and what the instance holds, the search, the invitation to the
//! tour, the projects last opened, and every project in rows.

use std::time::Duration;

use eframe::egui::{self, Align2, Color32, Pos2, Rect, Sense, Stroke, epaint::CubicBezierShape, pos2, vec2};

use super::kit::{self, Icon};
use super::theme::{Palette, mono, sans};
use super::{Go, Task};
use crate::dss::projects::Project;
use crate::ui::Server;
use crate::ui::listing::ProjectsResponse;

pub(crate) struct Home {
    pub instance: String,
    list: Task<Result<ProjectsResponse, String>>,
    search: String,
    /// The row Enter opens, moved by the arrows; none until there is a query.
    cursor: Option<usize>,
    by_modified: bool,
    /// When the screen was shown: the mark's clock.
    shown_at: f64,
    /// The mark's lineage under the pointer, which stops the tour.
    pointed: Option<(usize, usize)>,
}

/// The prefs home.js keeps.
const SORT_PREF: &str = "dku.home.sort";
const TOUR_PREF: &str = "dku.tour";
const MAX_RECENT: usize = 6;
const RECENT_TILES: usize = 3;
const WEEK_MS: i64 = 7 * 24 * 3600 * 1000;

fn recent_pref(instance: &str) -> String {
    format!("dku.recent.{}", if instance.is_empty() { "?" } else { instance })
}

/// The projects last opened on `instance`, most recent first.
fn recents(server: &Server, instance: &str) -> Vec<String> {
    let raw = server.prefs.snapshot().get(&recent_pref(instance)).cloned().unwrap_or_default();
    serde_json::from_str::<Vec<String>>(&raw).unwrap_or_default()
}

/// `remember`: a project opened goes to the front of the recent ones.
pub fn remember(server: &Server, instance: &str, key: &str) {
    if key.is_empty() {
        return;
    }
    let mut next = vec![key.to_string()];
    next.extend(recents(server, instance).into_iter().filter(|k| k != key));
    next.truncate(MAX_RECENT);
    if let Err(e) = server.prefs.set(&recent_pref(instance), Some(serde_json::to_string(&next).unwrap_or_default())) {
        crate::journal!("app: projets récents non retenus : {e:#}");
    }
}

impl Home {
    pub fn new(server: &Server, ctx: &egui::Context, instance: &str) -> Home {
        let instance = match server.client(instance) {
            Ok(c) => c.instance().name.clone(),
            Err(_) => instance.to_string(),
        };
        let by_modified = server.prefs.snapshot().get(SORT_PREF).is_some_and(|s| s == "modified");
        Home {
            list: read(server, ctx, &instance),
            instance,
            search: String::new(),
            cursor: None,
            by_modified,
            shown_at: ctx.input(|i| i.time),
            pointed: None,
        }
    }

    pub fn ui(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette) -> Go {
        let full = ui.max_rect();
        ui.painter().rect_filled(full, 0.0, p.bg);
        let mut go = Go::Stay;
        // `.home`: under the top bar and scrolling beneath it.
        let area = Rect::from_min_max(pos2(full.left(), full.top() + kit::TOPBAR_H), full.max);
        let mut child = ui.new_child(egui::UiBuilder::new().max_rect(area));
        egui::ScrollArea::vertical().auto_shrink(false).show(&mut child, |ui| {
            let top = ui.max_rect().top();
            let width = ui.max_rect().width();
            // `.home-inner`: 944 at most, 32 of padding, 5vh at the top.
            let inner_w = width.min(944.0) - 64.0;
            let left = ui.max_rect().left() + (width - inner_w) / 2.0;
            let home_top = (full.height() * 0.05).clamp(28.0, 80.0);
            let mut y = top + home_top;
            y = self.hero(ui, p, left, inner_w, y, full.width());
            y = self.search_field(ui, p, left, inner_w, y + 32.0);
            if server.prefs.snapshot().get(TOUR_PREF).is_none() {
                y = tour_invite(ui, server, p, left, inner_w, y + 28.0);
            }
            let (ny, open) = self.lists(ui, server, p, left, inner_w, y);
            if let Some(key) = open {
                go = Go::Flow { instance: self.instance.clone(), project: key };
            }
            // The column's bottom padding.
            ui.allocate_rect(Rect::from_min_max(pos2(left, top), pos2(left + inner_w, ny + 56.0)), Sense::hover());
        });
        // Keep the mark moving while it is on screen.
        ui.ctx().request_repaint_after(Duration::from_millis(16));
        go
    }

    fn projects(&mut self) -> Option<&ProjectsResponse> {
        match self.list.ready() {
            Some(Ok(r)) => Some(r),
            _ => None,
        }
    }

    /// `.home-hero`: the mark on its dotted ground, the greeting, and what the
    /// instance holds.
    fn hero(&mut self, ui: &mut egui::Ui, p: &Palette, left: f32, w: f32, y: f32, window_w: f32) -> f32 {
        let painter = ui.painter().clone();
        let cx = left + w / 2.0;
        let mark_w = MARK_W.min(window_w - 96.0);
        let scale = mark_w / MARK_W;
        let mark_h = MARK_H * scale;
        let mark = Rect::from_min_size(pos2(cx - mark_w / 2.0, y + 9.0), vec2(mark_w, mark_h));
        let title_y = mark.bottom() + 9.0 + 10.0;
        let sub_y = title_y + 39.0 + 10.0;
        // `.home-hero::before`: dots every 24 px, fading out from the middle.
        let ground = Rect::from_min_max(pos2(cx - (window_w - 32.0).min(1600.0) / 2.0, y - (y - ui.max_rect().top())), pos2(cx + (window_w - 32.0).min(1600.0) / 2.0, sub_y + 20.0 + 24.0));
        dotted_ground(&painter, p, ground);
        self.mark(ui, p, mark, scale);

        let (title, sub) = match self.projects().cloned() {
            None => ("Projets".to_string(), None),
            Some(r) => {
                // The name DSS shows for the key's owner, as DSS writes it.
                let who = r.me.as_ref().map(|m| if m.name.is_empty() { m.login.clone() } else { m.name.clone() });
                (who.map_or("Projets".into(), |w| format!("Bonjour, {w}")), Some(r.projects))
            }
        };
        let font = sans(34.0, 650);
        let mut job = egui::text::LayoutJob::default();
        job.append(&title, 0.0, egui::TextFormat { font_id: font, color: p.text, extra_letter_spacing: -34.0 * 0.028, ..Default::default() });
        let g = painter.layout_job(job);
        painter.galley(pos2(cx - g.size().x / 2.0, title_y + (39.0 - g.size().y) / 2.0), g, p.text);

        if let Some(projects) = sub {
            self.subtitle(&painter, p, cx, sub_y + 10.0, &projects);
        }
        sub_y + 20.0
    }

    /// `renderHead`'s second line: how many projects, on which instance, and
    /// how many changed this week.
    fn subtitle(&self, painter: &egui::Painter, p: &Palette, cx: f32, mid: f32, projects: &[Project]) {
        let font = sans(14.0, 400);
        let n = projects.len();
        let (before, after) = if n == 0 {
            ("Aucun projet sur ".to_string(), String::new())
        } else {
            let mut after = String::new();
            if projects.iter().any(|pr| pr.modified_on > 0) {
                let since = chrono::Utc::now().timestamp_millis() - WEEK_MS;
                let week = projects.iter().filter(|pr| pr.modified_on > since).count();
                after = format!("{week} modifié{} ces sept derniers jours", if week > 1 { "s" } else { "" });
            }
            (format!("{n} projet{} sur ", if n > 1 { "s" } else { "" }), after)
        };
        let w = |s: &str, f: &egui::FontId| painter.layout_no_wrap(s.to_string(), f.clone(), p.text).size().x;
        let chip_font = mono(12.0, 400);
        let chip_w = w(&self.instance, &chip_font) + 12.0 + 2.0;
        let sep_w = if after.is_empty() { 0.0 } else { 7.0 + w("·", &font) + 7.0 };
        let total = w(&before, &font) + chip_w + sep_w + w(&after, &font);
        let mut x = cx - total / 2.0;
        painter.text(pos2(x, mid), Align2::LEFT_CENTER, &before, font.clone(), p.text_dim);
        x += w(&before, &font);
        // `.home-instance`: the name as a token.
        let chip = Rect::from_min_size(pos2(x, mid - 9.0), vec2(chip_w, 18.0));
        painter.rect(chip, kit::RADIUS_SM, p.bg_elevated, Stroke::new(1.0, p.border), egui::StrokeKind::Inside);
        painter.text(chip.center(), Align2::CENTER_CENTER, &self.instance, chip_font, p.text);
        x += chip_w;
        if !after.is_empty() {
            x += 7.0;
            painter.text(pos2(x, mid), Align2::LEFT_CENTER, "·", font.clone(), p.text_faint);
            x += w("·", &font) + 7.0;
            painter.text(pos2(x, mid), Align2::LEFT_CENTER, &after, font, p.text_dim);
        }
    }

    /// `.home-search`: 46 px, the arrows and Enter as keys on the right.
    fn search_field(&mut self, ui: &mut egui::Ui, p: &Palette, left: f32, w: f32, y: f32) -> f32 {
        let sw = w.min(680.0);
        let r = Rect::from_min_size(pos2(left + (w - sw) / 2.0, y), vec2(sw, 46.0));
        let id = ui.make_persistent_id("home-search");
        let focused = ui.memory(|m| m.has_focus(id));
        let painter = ui.painter().clone();
        let (fill, edge) = if focused { (p.bg_elevated, p.border_strong) } else { (p.bg_panel, p.border) };
        painter.rect(r, kit::RADIUS + 3.0, fill, Stroke::new(1.0, edge), egui::StrokeKind::Inside);
        Icon::Search.paint(ui, pos2(r.left() + 15.0 + 6.5, r.center().y), p.text_faint);
        let field = Rect::from_min_max(pos2(r.left() + 40.0, r.top()), pos2(r.right() - 84.0, r.bottom()));
        let edit = egui::TextEdit::singleline(&mut self.search)
            .id(id)
            .frame(egui::Frame::NONE)
            .font(sans(14.0, 400))
            .text_color(p.text)
            .hint_text(egui::RichText::new("Chercher un projet, un propriétaire…").color(p.text_faint).font(sans(14.0, 400)))
            .align(egui::Align2::LEFT_CENTER)
            .desired_width(field.width());
        let resp = ui.put(field, edit);
        if resp.changed() {
            self.cursor = (!self.search.trim().is_empty()).then_some(0);
        }
        if ui.memory(|m| m.focused().is_none()) {
            resp.request_focus();
        }
        // ↑ ↓ ⏎, 18 px keys 3 apart, 12 from the right.
        let mut kx = r.right() - 12.0;
        for k in ["⏎", "↓", "↑"] {
            let kr = Rect::from_min_size(pos2(kx - 18.0, r.center().y - 9.0), vec2(18.0, 18.0));
            painter.rect(kr, 3.0, p.bg_elevated, Stroke::new(1.0, p.border), egui::StrokeKind::Inside);
            painter.text(kr.center(), Align2::CENTER_CENTER, k, mono(11.0, 400), p.text_faint);
            kx -= 18.0 + 3.0;
        }
        r.bottom()
    }

    /// "Reprendre" and "Tous les projets".
    fn lists(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette, left: f32, w: f32, y: f32) -> (f32, Option<String>) {
        let mut open = None;
        let Some(r) = self.projects().cloned() else {
            return (y, None);
        };
        let me = r.me.as_ref().map(|m| m.login.clone()).unwrap_or_default();
        let painter = ui.painter().clone();
        let mut y = y;

        // `renderRecents`.
        let recent: Vec<&Project> = recents(server, &self.instance).iter().filter_map(|k| r.projects.iter().find(|pr| &pr.key == k)).take(RECENT_TILES).collect();
        if !recent.is_empty() {
            y += 44.0;
            section_head(&painter, p, left, w, y, "Reprendre", None);
            let note = if recent.len() == 1 { "Votre dernier projet ouvert".to_string() } else { format!("Vos {} derniers projets ouverts", recent.len()) };
            painter.text(pos2(left + w, y + 15.0), Align2::RIGHT_CENTER, note, sans(12.0, 400), p.text_faint);
            y += 30.0 + 12.0;
            // `repeat(auto-fill, minmax(260px, 1fr))`.
            let cols = (((w + 12.0) / (260.0 + 12.0)).floor() as usize).max(1);
            let tw = (w - 12.0 * (cols - 1) as f32) / cols as f32;
            for (i, pr) in recent.iter().enumerate() {
                let tr = Rect::from_min_size(pos2(left + (tw + 12.0) * (i % cols) as f32, y + (80.0 + 12.0) * (i / cols) as f32), vec2(tw, 80.0));
                if tile(ui, &painter, p, tr, pr, &me) {
                    open = Some(pr.key.clone());
                }
            }
            y += (80.0 + 12.0) * recent.len().div_ceil(cols) as f32 - 12.0;
        }

        // `renderProjects`.
        y += 44.0;
        let q = self.search.trim().to_lowercase();
        let mut shown: Vec<&Project> = r
            .projects
            .iter()
            .filter(|pr| q.is_empty() || [&pr.key, &pr.name, &pr.owner_login, &pr.owner_name].iter().any(|v| v.to_lowercase().contains(&q)))
            .collect();
        if self.by_modified {
            shown.sort_by_key(|pr| std::cmp::Reverse(pr.modified_on));
        }
        let count = if r.projects.is_empty() {
            String::new()
        } else if q.is_empty() {
            r.projects.len().to_string()
        } else {
            format!("{} / {}", shown.len(), r.projects.len())
        };
        section_head(&painter, p, left, w, y, "Tous les projets", Some(&count));
        if let Some(by_modified) = sort_seg(ui, &painter, p, pos2(left + w, y + 15.0), self.by_modified) {
            self.by_modified = by_modified;
            let _ = server.prefs.set(SORT_PREF, Some(if by_modified { "modified" } else { "name" }.into()));
        }
        y += 30.0 + 12.0;

        // The keys of the search: the arrows move, Enter opens.
        let (down, up, enter) = ui.input(|i| (i.key_pressed(egui::Key::ArrowDown), i.key_pressed(egui::Key::ArrowUp), i.key_pressed(egui::Key::Enter)));
        if !shown.is_empty() {
            let n = shown.len();
            if down {
                self.cursor = Some(self.cursor.map_or(0, |c| (c + 1) % n));
            }
            if up {
                self.cursor = Some(self.cursor.map_or(n - 1, |c| (c + n - 1) % n));
            }
            if enter && let Some(c) = self.cursor.or((!q.is_empty()).then_some(0)) {
                open = Some(shown[c.min(n - 1)].key.clone());
            }
        }

        let empty = if r.projects.is_empty() {
            Some("Aucun projet accessible avec cette clé.".to_string())
        } else if shown.is_empty() {
            Some(format!("Aucun projet ne correspond à « {} »", self.search.trim()))
        } else {
            None
        };
        let rows = shown.len().min(120);
        let list_h = if empty.is_some() { 18.0 * 2.0 + 18.9 } else { 52.0 * rows as f32 + (rows.max(1) - 1) as f32 };
        let list = Rect::from_min_size(pos2(left, y), vec2(w, list_h));
        painter.rect(list, kit::RADIUS + 3.0, p.bg_panel, Stroke::new(1.0, p.border), egui::StrokeKind::Inside);
        if let Some(e) = empty {
            painter.text(pos2(left + 16.0, list.center().y), Align2::LEFT_CENTER, e, sans(13.0, 400), p.text_faint);
            return (list.bottom(), open);
        }
        let clip = painter.with_clip_rect(list.shrink(1.0).intersect(painter.clip_rect()));
        for (i, pr) in shown.iter().take(120).enumerate() {
            let rr = Rect::from_min_size(pos2(left, y + 53.0 * i as f32), vec2(w, 52.0));
            if i > 0 {
                clip.hline(left..=left + w, rr.top() - 0.5, Stroke::new(1.0, p.border));
            }
            if row(ui, &clip, p, rr, pr, &me, &q, self.cursor == Some(i)) {
                open = Some(pr.key.clone());
            }
        }
        (list.bottom(), open)
    }

    /// The mark: seven layers of cards joined as a flow, drawn in a layer at
    /// a time, then lighting the lineage of one card after another — or of
    /// the one under the pointer.
    fn mark(&mut self, ui: &mut egui::Ui, p: &Palette, r: Rect, scale: f32) {
        let painter = ui.painter().clone();
        let now = ui.input(|i| i.time) - self.shown_at;
        let at = |x: f32, y: f32| r.min + vec2((x + MARK_PAD) * scale, (y + MARK_PAD) * scale);
        let card_rect = |layer: usize, row: usize| Rect::from_min_size(at(layer as f32 * COL, mark_y(layer, row)), vec2(CARD_W * scale, CARD_H * scale));

        // What the pointer rests on, else the tour's card of the moment.
        let hover = ui.input(|i| i.pointer.hover_pos());
        let pointed = hover.and_then(|h| (0..MARK.len()).flat_map(|l| (0..MARK[l].1.len()).map(move |j| (l, j))).find(|&(l, j)| card_rect(l, j).contains(h)));
        if pointed.is_some() {
            self.pointed = pointed;
        } else if self.pointed.is_some() && hover.is_none_or(|h| !r.contains(h)) {
            self.pointed = None;
            self.shown_at = ui.input(|i| i.time) - FIRST_S + REST_S;
        }
        let (origin, since) = match self.pointed {
            Some(o) => (Some(o), 10.0),
            None => tour_at(now),
        };
        let lit = origin.map(|o| lineage(o));

        // Edges first, drawn in from the left a layer at a time.
        for (i, pairs) in MARK_LINKS.iter().enumerate() {
            let x1 = i as f32 * COL + CARD_W;
            let x2 = (i + 1) as f32 * COL;
            let mx = (x1 + x2) / 2.0;
            let shown = ease(((now - ((i + 1) as f64 * 0.09 - 0.04)) / 0.3).clamp(0.0, 1.0) as f32);
            for &(a, b) in pairs.iter() {
                let y1 = mark_y(i, a) + CARD_H / 2.0;
                let y2 = mark_y(i + 1, b) + CARD_H / 2.0;
                let pts = [at(x1, y1), at(mx, y1), at(mx, y2), at(x2, y2)];
                let on = lit.as_ref().map(|l| l.edge(i, a, b));
                let alpha = if matches!(on, Some(None)) { 0.22 } else { 1.0 };
                let curve = CubicBezierShape::from_points_stroke(pts, false, Color32::TRANSPARENT, Stroke::NONE);
                let full: Vec<Pos2> = curve.flatten(Some(0.2));
                let upto = ((full.len() as f32) * shown) as usize;
                if upto > 1 {
                    painter.add(egui::Shape::line(full[..upto].to_vec(), Stroke::new(1.25 * scale, p.border_strong.gamma_multiply(alpha))));
                }
                if let Some(Some((start, back))) = on {
                    // The lineage draws itself outwards, a hop at a time.
                    let t = ease((((since - start) / DRAW_S).clamp(0.0, 1.0)) as f32);
                    let n = ((full.len() as f32) * t) as usize;
                    if n > 1 {
                        let part = if back { full[full.len() - n..].to_vec() } else { full[..n].to_vec() };
                        painter.add(egui::Shape::line(part, Stroke::new(2.0 * scale, p.accent)));
                    }
                }
            }
        }
        for (i, (kind, names)) in MARK.iter().enumerate() {
            let appear = ((now - i as f64 * 0.09) / 0.3).clamp(0.0, 1.0) as f32;
            if appear <= 0.0 {
                continue;
            }
            let e = ease(appear);
            for (j, name) in names.iter().enumerate() {
                let cr = card_rect(i, j).translate(vec2(0.0, 5.0 * (1.0 - e) * scale));
                let reached = lit.as_ref().map(|l| l.card(i, j));
                let on = matches!(reached, Some(Some(ms)) if since >= ms);
                let dim = matches!(reached, Some(None));
                let a = e * if dim { 0.22 } else { 1.0 };
                let (fill, edge) = if on { (mix(p.bg_panel, p.accent, 0.09), p.accent) } else { (p.bg_panel, p.border_strong) };
                let width = if on && origin == Some((i, j)) { 1.75 } else { 1.0 };
                painter.rect(cr, 7.0 * scale, fill.gamma_multiply(a), Stroke::new(width * scale, edge.gamma_multiply(a)), egui::StrokeKind::Middle);
                let c = if *kind == "recipe" { p.node_recipe } else { p.node_dataset };
                painter.circle_filled(cr.left_center() + vec2(14.0 * scale, 0.0), 4.0 * scale, c.gamma_multiply(a));
                let bar = Rect::from_min_size(cr.left_center() + vec2(26.0 * scale, -3.0 * scale), vec2((name * (CARD_W - 38.0)).round() * scale, 6.0 * scale));
                painter.rect_filled(bar, 3.0 * scale, p.bg_active.gamma_multiply(a));
            }
        }
    }
}

/// home.js's MARK: per layer, the kind and the length of each card's name.
const MARK: [(&str, &[f32]); 7] = [
    ("dataset", &[0.7, 0.5, 0.62]),
    ("recipe", &[0.45, 0.55]),
    ("dataset", &[0.6, 0.72, 0.5, 0.66]),
    ("recipe", &[0.5, 0.42, 0.56]),
    ("dataset", &[0.66, 0.54, 0.7]),
    ("recipe", &[0.48, 0.4]),
    ("dataset", &[0.62, 0.74]),
];
const MARK_LINKS: [&[(usize, usize)]; 6] = [
    &[(0, 0), (1, 0), (1, 1), (2, 1)],
    &[(0, 0), (0, 1), (1, 2), (1, 3)],
    &[(0, 0), (1, 0), (1, 1), (2, 1), (3, 2)],
    &[(0, 0), (1, 1), (2, 1), (2, 2)],
    &[(0, 0), (1, 0), (2, 1)],
    &[(0, 0), (1, 1)],
];
const CARD_W: f32 = 108.0;
const CARD_H: f32 = 30.0;
const COL: f32 = 164.0;
const ROW: f32 = 46.0;
const MARK_PAD: f32 = 6.0;
const MARK_W: f32 = 6.0 * COL + CARD_W + 2.0 * MARK_PAD;
const MARK_H: f32 = 3.0 * ROW + CARD_H + 2.0 * MARK_PAD;
/// The tour's cards, and its pace (home.js), in seconds: flow.js's wave
/// slowed down two and a half times.
const TOUR: [(usize, usize); 14] = [(2, 1), (0, 0), (6, 1), (3, 2), (1, 0), (4, 1), (2, 3), (5, 0), (0, 2), (3, 0), (4, 2), (2, 0), (6, 0), (1, 1)];
const HOLD_S: f64 = 4.2;
const REST_S: f64 = 1.1;
const FIRST_S: f64 = 1.6;
const HOP_S: f64 = 0.16 * 2.5;
const DRAW_S: f64 = 0.4 * 2.5;

fn mark_y(layer: usize, row: usize) -> f32 {
    let tall = 3.0 * ROW + CARD_H;
    (tall - (MARK[layer].1.len() - 1) as f32 * ROW - CARD_H) / 2.0 + row as f32 * ROW
}

/// Which card the tour is lighting at `t` seconds, and for how long.
fn tour_at(t: f64) -> (Option<(usize, usize)>, f64) {
    if t < FIRST_S {
        return (None, 0.0);
    }
    let period = HOLD_S + REST_S;
    let k = ((t - FIRST_S) / period).floor();
    let into = t - FIRST_S - k * period;
    if into >= HOLD_S {
        return (None, 0.0);
    }
    (Some(TOUR[k as usize % TOUR.len()]), into)
}

/// A card's lineage in the mark: the hops to every card downstream and
/// upstream, which say when each edge starts drawing and each card lights.
struct MarkLineage {
    down: std::collections::HashMap<(usize, usize), usize>,
    up: std::collections::HashMap<(usize, usize), usize>,
}

fn lineage(origin: (usize, usize)) -> MarkLineage {
    let links: Vec<((usize, usize), (usize, usize))> = MARK_LINKS.iter().enumerate().flat_map(|(i, pairs)| pairs.iter().map(move |&(a, b)| ((i, a), (i + 1, b)))).collect();
    let hops = |forward: bool| {
        let mut seen = std::collections::HashMap::from([(origin, 0)]);
        let mut queue = std::collections::VecDeque::from([origin]);
        while let Some(id) = queue.pop_front() {
            for &(from, to) in &links {
                let (at, next) = if forward { (from, to) } else { (to, from) };
                if at == id && !seen.contains_key(&next) {
                    seen.insert(next, seen[&id] + 1);
                    queue.push_back(next);
                }
            }
        }
        seen
    };
    MarkLineage { down: hops(true), up: hops(false) }
}

impl MarkLineage {
    /// When the edge from layer `i` starts drawing and whether it draws
    /// backwards; `None` for an edge off the lineage.
    fn edge(&self, i: usize, a: usize, b: usize) -> Option<(f64, bool)> {
        let (from, to) = ((i, a), (i + 1, b));
        if self.down.contains_key(&from) && self.down.contains_key(&to) {
            return Some((self.down[&from] as f64 * HOP_S, false));
        }
        if self.up.contains_key(&to) && self.up.contains_key(&from) {
            return Some((self.up[&to] as f64 * HOP_S, true));
        }
        None
    }

    /// When the card lights, `None` for a card off the lineage.
    fn card(&self, l: usize, j: usize) -> Option<f64> {
        let id = (l, j);
        let mut at: Option<f64> = (self.down.get(&id) == Some(&0)).then_some(0.0);
        for (i, pairs) in MARK_LINKS.iter().enumerate() {
            for &(a, b) in pairs.iter() {
                if let Some((start, back)) = self.edge(i, a, b) {
                    let reached = if back { (i, a) } else { (i + 1, b) };
                    if reached == id {
                        let t = start + DRAW_S * 0.6;
                        at = Some(at.map_or(t, |x| x.min(t)));
                    }
                }
            }
        }
        at
    }
}

/// `--hm-ease`, near enough: cubic-bezier(0.3, 0.7, 0.3, 1).
fn ease(t: f32) -> f32 {
    1.0 - (1.0 - t).powi(3)
}

fn mix(a: Color32, b: Color32, t: f32) -> Color32 {
    let m = |x: u8, y: u8| (x as f32 + (y as f32 - x as f32) * t).round() as u8;
    Color32::from_rgb(m(a.r(), b.r()), m(a.g(), b.g()), m(a.b(), b.b()))
}

/// The hero's ground: the flow's dots, 24 px apart, fading towards the edge
/// of an ellipse as `mask-image: radial-gradient(closest-side, #000 40%,
/// transparent)` does.
fn dotted_ground(painter: &egui::Painter, p: &Palette, r: Rect) {
    let c = r.center();
    let (rx, ry) = (r.width() / 2.0, r.height() / 2.0);
    let base = p.text_faint.gamma_multiply(0.52);
    let x0 = c.x - (rx / 24.0).floor() * 24.0;
    let y0 = c.y - (ry / 24.0).floor() * 24.0;
    let mut y = y0;
    while y <= r.bottom() {
        let mut x = x0;
        while x <= r.right() {
            let d = (((x - c.x) / rx).powi(2) + ((y - c.y) / ry).powi(2)).sqrt();
            let a = 1.0 - ((d - 0.4) / 0.6).clamp(0.0, 1.0);
            if a > 0.0 {
                painter.circle_filled(pos2(x, y), 1.0, base.gamma_multiply(a));
            }
            x += 24.0;
        }
        y += 24.0;
    }
}

/// `.home-section-head`: the title, its count in the mono, 30 px high.
fn section_head(painter: &egui::Painter, p: &Palette, left: f32, _w: f32, y: f32, title: &str, count: Option<&str>) {
    let mid = y + 15.0;
    let font = sans(14.0, 600);
    let tw = painter.layout_no_wrap(title.to_string(), font.clone(), p.text).size().x;
    painter.text(pos2(left, mid), Align2::LEFT_CENTER, title, font, p.text);
    if let Some(c) = count.filter(|c| !c.is_empty()) {
        painter.text(pos2(left + tw + 8.0, mid), Align2::LEFT_CENTER, c, mono(12.0, 400), p.text_faint);
    }
}

/// `.seg.seg-compact`: Nom | Modifié, right-aligned on `right_mid`.
fn sort_seg(ui: &mut egui::Ui, painter: &egui::Painter, p: &Palette, right_mid: Pos2, by_modified: bool) -> Option<bool> {
    let font = sans(12.0, 500);
    let words = ["Nom", "Modifié"];
    let widths: Vec<f32> = words.iter().map(|t| 9.0 + painter.layout_no_wrap(t.to_string(), font.clone(), p.text_dim).size().x + 9.0).collect();
    let w = 1.0 + 2.0 + widths[0] + 2.0 + widths[1] + 2.0 + 1.0;
    let r = Rect::from_min_size(pos2(right_mid.x - w, right_mid.y - 14.0), vec2(w, 28.0));
    painter.rect(r, kit::RADIUS, p.bg_elevated, Stroke::new(1.0, p.border), egui::StrokeKind::Inside);
    let mut x = r.left() + 3.0;
    let mut picked = None;
    for (k, (t, bw)) in words.iter().zip(&widths).enumerate() {
        let br = Rect::from_min_size(pos2(x, r.center().y - 11.0), vec2(*bw, 22.0));
        let on = (k == 1) == by_modified;
        let resp = ui.interact(br, ui.scope_id().with(("sort", k)), Sense::click());
        let (fill, color) = if on {
            (p.accent_soft, p.accent)
        } else if resp.hovered() {
            (p.bg_hover, p.text)
        } else {
            (Color32::TRANSPARENT, p.text_dim)
        };
        painter.rect_filled(br, kit::RADIUS - 3.0, fill);
        painter.text(br.center(), Align2::CENTER_CENTER, *t, font.clone(), color);
        if resp.clicked() && !on {
            picked = Some(k == 1);
        }
        x += bw + 2.0;
    }
    picked
}

/// `.home-tour`: the invitation, until it is answered.
fn tour_invite(ui: &mut egui::Ui, server: &Server, p: &Palette, left: f32, w: f32, y: f32) -> f32 {
    let painter = ui.painter().clone();
    let r = Rect::from_min_size(pos2(left, y), vec2(w, 73.0));
    painter.rect(r, kit::RADIUS + 3.0, p.bg_panel, Stroke::new(1.0, p.border), egui::StrokeKind::Inside);
    painter.text(pos2(r.left() + 18.0, r.top() + 14.0 + 10.0), Align2::LEFT_CENTER, "Première fois ici ?", sans(14.0, 600), p.text);
    painter.text(
        pos2(r.left() + 18.0, r.top() + 14.0 + 20.0 + 3.0 + 9.5),
        Align2::LEFT_CENTER,
        "Une visite de deux minutes, sur un de vos projets : le flow, le lineage, le code, la recherche.",
        sans(13.0, 400),
        p.text_dim,
    );
    let font = sans(13.0, 450);
    let width = |t: &str| 1.0 + 9.0 + painter.layout_no_wrap(t.to_string(), font.clone(), p.text).size().x + 9.0 + 1.0;
    let go_w = width("Faire la visite");
    let go = Rect::from_min_size(pos2(r.right() - 14.0 - go_w, r.center().y - 13.5), vec2(go_w, 27.0));
    let later_w = width("Plus tard");
    let later = Rect::from_min_size(pos2(go.left() - 8.0 - later_w, go.top()), vec2(later_w, 27.0));
    let lr = ui.interact(later, ui.scope_id().with("tour-later"), Sense::click());
    if lr.hovered() {
        painter.rect_filled(later, kit::RADIUS_SM, p.bg_hover);
    }
    painter.text(later.center(), Align2::CENTER_CENTER, "Plus tard", font.clone(), if lr.hovered() { p.text } else { p.text_dim });
    if lr.clicked() {
        let _ = server.prefs.set(TOUR_PREF, Some("later".into()));
    }
    let gr = ui.interact(go, ui.scope_id().with("tour-go"), Sense::click());
    painter.rect_filled(go, kit::RADIUS_SM, if gr.hovered() { kit::accent_hover(p) } else { p.accent });
    painter.text(go.center(), Align2::CENTER_CENTER, "Faire la visite", sans(13.0, 500), Color32::WHITE);
    r.bottom()
}

/// `avatar`: initials on a tint of one of five colours, picked by the login.
fn avatar(painter: &egui::Painter, p: &Palette, c: Pos2, size: f32, login: &str, name: &str) {
    let mut h: i32 = 0;
    for ch in login.encode_utf16() {
        h = h.wrapping_mul(31).wrapping_add(ch as i32);
    }
    let hues = [p.node_dataset, p.node_folder, p.node_model, p.node_streaming, p.accent];
    let hue = hues[(h.unsigned_abs() as usize) % hues.len()];
    painter.circle_filled(c, size / 2.0, hue.gamma_multiply(0.2));
    let initials: String = name.split(|ch: char| ch.is_whitespace() || "._-".contains(ch)).filter(|w| !w.is_empty()).take(2).filter_map(|w| w.chars().next()).collect::<String>().to_uppercase();
    painter.text(c, Align2::CENTER_CENTER, initials, sans(11.0, 600), hue);
}

/// `owner`: the avatar and the name, "vous" for the key's own projects.
fn owner(painter: &egui::Painter, p: &Palette, left_mid: Pos2, size: f32, font_size: f32, pr: &Project, me: &str, room: f32) {
    let who = if pr.owner_name.is_empty() { &pr.owner_login } else { &pr.owner_name };
    if who.is_empty() {
        return;
    }
    let mine = !me.is_empty() && pr.owner_login == me;
    avatar(painter, p, left_mid + vec2(size / 2.0, 0.0), size, if pr.owner_login.is_empty() { who } else { &pr.owner_login }, who);
    let label = if mine { "vous" } else { who.as_str() };
    let font = sans(font_size, 400);
    let text = super::canvas::truncate(label, room - size - 8.0, |s| painter.layout_no_wrap(s.to_string(), font.clone(), p.text).size().x);
    painter.text(left_mid + vec2(size + 8.0, 0.0), Align2::LEFT_CENTER, text, font, if mine { p.text_faint } else { p.text_dim });
}

/// `.home-tile`: a project last opened.
fn tile(ui: &mut egui::Ui, painter: &egui::Painter, p: &Palette, r: Rect, pr: &Project, me: &str) -> bool {
    let resp = ui.interact(r, ui.scope_id().with(("tile", &pr.key)), Sense::click());
    let (fill, edge) = if resp.hovered() { (p.bg_hover, p.border_strong) } else { (p.bg_panel, p.border) };
    painter.rect(r, kit::RADIUS + 3.0, fill, Stroke::new(1.0, edge), egui::StrokeKind::Inside);
    let inner = r.shrink2(vec2(17.0, 15.0));
    let name = if pr.name.is_empty() { &pr.key } else { &pr.name };
    painter.text(pos2(inner.left(), inner.top() + 10.0), Align2::LEFT_CENTER, name, sans(14.0, 600), p.text);
    let foot = inner.top() + 20.0 + 8.0 + 11.0;
    let when = (pr.modified_on > 0).then(|| ago(chrono::Utc::now().timestamp_millis() - pr.modified_on)).unwrap_or_default();
    let ww = painter.layout_no_wrap(when.clone(), sans(12.0, 400), p.text_faint).size().x;
    owner(painter, p, pos2(inner.left(), foot), 22.0, 12.0, pr, me, inner.width() - ww - 8.0);
    painter.text(pos2(inner.right(), foot), Align2::RIGHT_CENTER, when, sans(12.0, 400), p.text_faint);
    if resp.hovered() {
        ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
    }
    resp.clicked()
}

/// `.home-row`: name, owner, when, in a grid of 1fr 200 84.
#[allow(clippy::too_many_arguments)]
fn row(ui: &mut egui::Ui, painter: &egui::Painter, p: &Palette, r: Rect, pr: &Project, me: &str, q: &str, active: bool) -> bool {
    let resp = ui.interact(r, ui.scope_id().with(("row", &pr.key)), Sense::click());
    if active {
        painter.rect_filled(r, 0.0, p.accent_soft);
        painter.rect_filled(Rect::from_min_size(r.min, vec2(2.0, r.height())), 0.0, p.accent);
    } else if resp.hovered() {
        painter.rect_filled(r, 0.0, p.bg_hover);
    }
    let inner = r.shrink2(vec2(20.0, 10.0));
    let when_x = inner.right() - 84.0;
    let owner_x = when_x - 20.0 - 200.0;
    let name = if pr.name.is_empty() { &pr.key } else { &pr.name };
    let font = sans(14.0, 500);
    let room = owner_x - 20.0 - inner.left();
    let shown = super::canvas::truncate(name, room, |s| painter.layout_no_wrap(s.to_string(), font.clone(), p.text).size().x);
    // `highlight`: the query marked in the name.
    if !q.is_empty()
        && let Some(i) = shown.to_lowercase().find(q)
        && shown.is_char_boundary(i)
        && shown.is_char_boundary(i + q.len())
    {
        let before = painter.layout_no_wrap(shown[..i].to_string(), font.clone(), p.text).size().x;
        let hit = painter.layout_no_wrap(shown[i..i + q.len()].to_string(), font.clone(), p.text).size().x;
        painter.rect_filled(Rect::from_min_size(pos2(inner.left() + before, r.center().y - 9.0), vec2(hit, 18.0)), 2.0, p.accent_soft);
    }
    painter.text(pos2(inner.left(), r.center().y), Align2::LEFT_CENTER, shown, font, p.text);
    owner(painter, p, pos2(owner_x, r.center().y), 24.0, 13.0, pr, me, 200.0);
    if pr.modified_on > 0 {
        painter.text(pos2(inner.right(), r.center().y), Align2::RIGHT_CENTER, ago(chrono::Utc::now().timestamp_millis() - pr.modified_on), sans(12.0, 400), p.text_faint);
    }
    if resp.hovered() {
        ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
    }
    resp.clicked()
}

fn read(server: &Server, ctx: &egui::Context, instance: &str) -> Task<Result<ProjectsResponse, String>> {
    let (server, instance) = (server.clone(), instance.to_string());
    Task::spawn(ctx, async move { server.projects(&instance).await.map_err(|e| format!("{e:#}")) })
}

/// How long ago, as the landing page says it.
fn ago(ms: i64) -> String {
    let min = (ms.max(0) as f64) / 60000.0;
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
    if d == 1.0 {
        return "hier".into();
    }
    if d < 31.0 {
        return format!("il y a {d} j");
    }
    if d < 365.0 {
        return format!("il y a {} mois", (d / 30.0).round());
    }
    format!("il y a {} an{}", (d / 365.0).round(), if d >= 730.0 { "s" } else { "" })
}
