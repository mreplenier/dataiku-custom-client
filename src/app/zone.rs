//! A flow zone in the inspector, as zone.js has it: what it holds, its name
//! and its colour, the way to select its objects, and its deletion. It saves
//! on demand — half a name is not a name, and a zone renamed on every
//! keystroke would relayout the flow on every keystroke — and deleting arms
//! before it goes, with the consequence written out: the objects are not
//! deleted, they go back to the default zone.
//!
//! One zone only: several, selected together on the map, are not ported.

use crate::i18n::tr;
use eframe::egui::{self, Align2, Color32, Rect, Sense, Stroke, pos2, vec2};

use super::Task;
use super::canvas::hex;
use super::form::{self, LINE};
use super::inspector::{self, ButtonLook, soft_wrap};
use super::kit;
use super::theme::{Palette, sans};
use crate::ui::Server;
use crate::ui::flow::{FlowNode, FlowResponse};
use crate::ui::remove::ZoneEditResult;

/// `ARM_TIMEOUT`.
const ARM_S: f64 = 6.0;

type Edit = Task<Result<ZoneEditResult, String>>;

pub(crate) struct ZonePanel {
    /// "" for the box of the objects DSS lists in no zone.
    pub id: String,
    /// Which opening of the seat this is: another zone is a crossfade.
    pub serial: u32,
    /// The zone as the flow last had it.
    name: String,
    color: String,
    /// What is typed and picked.
    field: String,
    chosen: String,
    /// The swatches offered: the palette, and the zone's own colour first
    /// when it is not in it — refreshed where zone.js calls `render`.
    offered: Vec<String>,
    picking: bool,
    saving: Option<Edit>,
    deleting: Option<Edit>,
    armed_at: Option<f64>,
    note: Option<(String, inspector::Tone)>,
    del_note: Option<(String, inspector::Tone)>,
    /// The badge and the name are travelling from or to another panel.
    pub hide_head: bool,
}

/// What the panel asks of the flow.
pub(crate) enum Ask {
    Close,
    /// Saved: the name to say when something changed; the flow is read again.
    Saved(Option<String>),
    /// Deleted, under this name — or not, and why.
    Deleted(Result<String, String>),
    Select,
}

/// `zoneMembers`: what the zone holds of this project. The zone is "" for
/// the objects DSS lists in no zone and "default" for an instance that
/// lists it: both are the same box.
pub fn members<'a>(f: &'a FlowResponse, id: &str) -> impl Iterator<Item = &'a FlowNode> {
    let id = id.to_string();
    f.nodes.iter().filter(move |n| n.foreign.is_empty() && (n.zone == id || (id == "default" && n.zone.is_empty())))
}

impl ZonePanel {
    pub fn open(f: &FlowResponse, id: &str, serial: u32) -> Option<ZonePanel> {
        let z = f.zones.iter().find(|z| z.id == id)?;
        let name = if z.name.is_empty() { if z.id.is_empty() { tr("Default zone", "Zone par défaut").into() } else { z.id.clone() } } else { z.name.clone() };
        let mut panel = ZonePanel {
            id: id.into(),
            serial,
            field: name.clone(),
            chosen: z.color.clone(),
            name,
            color: z.color.clone(),
            offered: vec![],
            picking: false,
            saving: None,
            deleting: None,
            armed_at: None,
            note: None,
            del_note: None,
            hide_head: false,
        };
        panel.offer(f);
        Some(panel)
    }

    pub fn name(&self) -> &str {
        &self.name
    }

    /// `render`'s swatches.
    fn offer(&mut self, f: &FlowResponse) {
        let same = |a: &str, b: &str| a.eq_ignore_ascii_case(b);
        self.offered = f.zone_palette.iter().map(|c| c.to_string()).collect();
        if !self.chosen.is_empty() && !self.offered.iter().any(|c| same(c, &self.chosen)) {
            self.offered.insert(0, self.chosen.clone());
        }
    }

    /// The badge, the zone's colour on its dot, and the name.
    pub fn head(&self, painter: &egui::Painter, p: &Palette, full: Rect) -> kit::Head {
        let inner = inspector::rect(full).shrink(13.0);
        let mid = inner.top() + 12.0;
        let lines = soft_wrap(painter, &self.name, &sans(14.0, 550), inner.width());
        let badge = kit::Badge { text: "zone".into(), ground: p.bg_active, ink: p.text_dim, dot: hex(&self.color).unwrap_or(p.accent) };
        kit::Head { badge: Some((pos2(inner.left(), mid), badge)), name: (pos2(inner.left(), mid + 12.0 + 9.0 + 10.0), lines, 14.0, p.text, 20.0) }
    }

    /// `editable`: a zone the instance knows — the box of the objects in no
    /// zone has nothing to rename or delete.
    fn editable(&self) -> bool {
        !self.id.is_empty()
    }

    fn dirty(&self) -> bool {
        self.editable() && (self.field.trim() != self.name || (!self.chosen.is_empty() && !self.chosen.eq_ignore_ascii_case(&self.color)))
    }

    /// `save`: the name and the colour, on a fresh read of the zone.
    fn save(&mut self, server: &Server, ctx: &egui::Context, instance: &str, project: &str) {
        if !self.dirty() || self.saving.is_some() {
            return;
        }
        let name = self.field.trim().to_string();
        if name.is_empty() {
            self.note = Some((tr("A zone needs a name.", "Une zone a besoin d'un nom.").into(), inspector::Tone::Failed));
            return;
        }
        self.note = Some((tr("Saving…", "Enregistrement…").into(), inspector::Tone::Running));
        let (s, i, p, ids, color) = (server.clone(), instance.to_string(), project.to_string(), vec![self.id.clone()], self.chosen.clone());
        self.saving = Some(Task::spawn(ctx, async move {
            let client = s.client(&i).map_err(|e| format!("{e:#}"))?;
            s.edit_zones(&client, &p, &ids, &name, &color).await.map_err(|(_, e)| e.said())
        }));
    }

    /// `remove`: the first press arms, the second deletes.
    fn remove(&mut self, server: &Server, ctx: &egui::Context, instance: &str, project: &str, held: usize, now: f64) {
        if self.armed_at.is_none() {
            self.armed_at = Some(now);
            let s = if held > 1 { "s" } else { "" };
            self.del_note = Some((
                if held > 0 {
                    tr(format!("The zone goes; its {held} object{s} join the default zone, without being deleted."), format!("La zone disparaît ; leurs {held} objet{s} rejoignent la zone par défaut, sans être supprimé{s}."))
                } else {
                    tr("The zone goes: it is empty, nothing else changes.", "La zone disparaît : elle est vide, rien d'autre ne change.").into()
                },
                inspector::Tone::Failed,
            ));
            return;
        }
        self.armed_at = None;
        self.del_note = Some((tr("Deleting…", "Suppression…").into(), inspector::Tone::Running));
        let (s, i, p, ids) = (server.clone(), instance.to_string(), project.to_string(), vec![self.id.clone()]);
        self.deleting = Some(Task::spawn(ctx, async move {
            let client = s.client(&i).map_err(|e| format!("{e:#}"))?;
            s.delete_zones(&client, &p, &ids).await.map_err(|(_, e)| e.said())
        }));
    }

    #[allow(clippy::too_many_arguments)]
    pub fn ui(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette, f: &FlowResponse, instance: &str, project: &str, full: Rect) -> Option<Ask> {
        let mut asked = None;
        // The zone as the flow has it now: a reload after a save renames it
        // here too, and a zone gone from the flow closes the panel.
        let Some(z) = f.zones.iter().find(|z| z.id == self.id) else { return Some(Ask::Close) };
        self.name = if z.name.is_empty() { if z.id.is_empty() { tr("Default zone", "Zone par défaut").into() } else { z.id.clone() } } else { z.name.clone() };
        self.color = z.color.clone();
        if let Some(got) = self.saving.as_mut().and_then(|t| t.ready()) {
            match std::mem::replace(got, Err(String::new())) {
                Ok(r) => {
                    self.note = None;
                    asked = Some(Ask::Saved(r.changed.then_some(r.name)));
                }
                Err(e) => self.note = Some((e, inspector::Tone::Failed)),
            }
            self.saving = None;
        }
        if let Some(got) = self.deleting.as_mut().and_then(|t| t.ready()) {
            let got = std::mem::replace(got, Err(String::new()));
            self.deleting = None;
            return Some(Ask::Deleted(got.map(|_| self.name.clone())));
        }
        let now = ui.input(|i| i.time);
        if self.armed_at.is_some_and(|at| now - at > ARM_S) {
            self.armed_at = None;
            self.del_note = None;
        }
        if self.armed_at.is_some() {
            ui.ctx().request_repaint_after(std::time::Duration::from_millis(500));
        }

        let panel = inspector::rect(full);
        let painter = ui.painter_at(full);
        kit::surface(&painter, panel, kit::RADIUS_LG, p);
        let _ = ui.interact(panel, ui.scope_id().with("zone-panel"), Sense::click_and_drag());
        let inner = panel.shrink(13.0);
        let (x, w) = (inner.left(), inner.width());
        let head = self.head(&painter, p, full);
        let name_h = 20.0 * head.name.1.len() as f32;
        if !self.hide_head {
            head.paint(&painter);
        }
        if inspector::close_button(ui, &painter, p, pos2(inner.right() - 24.0, inner.top())) {
            asked = Some(Ask::Close);
        }
        let writable = server.client(instance).map(|c| (c.instance().writable(), c.instance().name.clone()));
        let (can, why) = match writable {
            Ok((false, name)) => (false, tr(format!("Instance {name} is read-only: its zones are changed from the design node."), format!("L'instance {name} est en lecture seule : ses zones se modifient depuis le nœud de design."))),
            _ => (true, String::new()),
        };
        let reachable = can && self.editable();

        // `.inspector-name`'s margin, then `.insp-multi`'s.
        let mut y = inner.top() + 24.0 + 9.0 + name_h + 12.0 + 9.0;

        // `#zn-summary`: what the zone holds, by kind, the most first.
        let held: Vec<&FlowNode> = members(f, &self.id).collect();
        let mut kinds: Vec<(&str, usize)> = vec![];
        for n in &held {
            match kinds.iter_mut().find(|(k, _)| *k == n.kind) {
                Some((_, c)) => *c += 1,
                None => kinds.push((&n.kind, 1)),
            }
        }
        kinds.sort_by(|a, b| b.1.cmp(&a.1));
        let parts: Vec<String> = kinds.iter().map(|(k, n)| format!("{n} {}{}", k.replace('_', " "), if *n > 1 { "s" } else { "" })).collect();
        let mut summary = if held.is_empty() { tr("No object.", "Aucun objet.").to_string() } else { parts.join(" · ") };
        if !self.editable() {
            summary += tr(" — the zone of objects put nowhere: it is neither renamed nor deleted.", " — la zone des objets rangés nulle part : elle ne se renomme ni ne se supprime.");
        }
        let g = super::sample::wrapped(&painter, summary, sans(12.0, 400), p.text_dim, w, LINE);
        let h = g.size().y;
        painter.galley(pos2(x, y), g, p.text_dim);
        y += h;

        // `.zone-box`: the name, the colours, Save.
        y += 14.0;
        painter.hline(x..=x + w, y + 0.5, Stroke::new(1.0, p.border));
        y += 1.0 + 13.0;
        form::label(&painter, p, x, y, tr("Name", "Nom"));
        y += LINE + 5.0;
        let id = ui.make_persistent_id("zn-name");
        let resp = kit::input(ui, &painter, p, Rect::from_min_size(pos2(x, y), vec2(w, 29.0)), id, &mut self.field, "", sans(13.0, 400), vec2(10.0, 0.0), reachable, None);
        let enter = resp.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter));
        y += 29.0 + 11.0;
        form::label(&painter, p, x, y, tr("Colour", "Couleur"));
        y += LINE + 5.0;
        // `.zn-colors`: 22 px swatches 6 apart, wrapping, the free choice last.
        let mut sx = x;
        let mut picked = None;
        let mut custom = Rect::NOTHING;
        for k in 0..=self.offered.len() {
            if sx + 22.0 > x + w + 0.5 {
                sx = x;
                y += 22.0 + 6.0;
            }
            let r = Rect::from_min_size(pos2(sx, y), vec2(22.0, 22.0));
            sx += 22.0 + 6.0;
            let resp = ui.interact(r, ui.scope_id().with(("zn-swatch", k)), Sense::click());
            let fade = if reachable { 1.0 } else { 0.45 };
            match self.offered.get(k) {
                Some(c) => {
                    painter.circle_filled(r.center(), 9.0, hex(c).unwrap_or(p.text_faint).gamma_multiply(fade));
                    if c.eq_ignore_ascii_case(&self.chosen) {
                        painter.circle_stroke(r.center(), 10.0, Stroke::new(1.8, p.text.gamma_multiply(fade)));
                    }
                    if resp.clicked() && reachable {
                        picked = Some(c.clone());
                    }
                }
                None => {
                    conic(&painter, r.center(), 9.0, &[p.danger, p.warn, p.ok, p.node_dataset, p.node_folder, p.danger], fade);
                    custom = r;
                    if resp.clicked() && reachable {
                        self.picking = !self.picking;
                    }
                }
            }
            if resp.hovered() {
                ui.ctx().set_cursor_icon(if reachable { egui::CursorIcon::PointingHand } else { egui::CursorIcon::NotAllowed });
            }
        }
        if let Some(c) = picked {
            self.chosen = c;
            self.picking = false;
            self.offer(f);
        }
        // « Other colour »: the page's colour input, as a picker under it.
        if self.picking {
            let mut c = hex(if self.chosen.is_empty() { "#8a8f98" } else { &self.chosen }).unwrap_or(p.text_faint);
            let area = egui::Area::new(ui.scope_id().with("zn-picker")).fixed_pos(pos2(custom.left(), custom.bottom() + 4.0)).order(egui::Order::Foreground);
            let shown = area.show(ui.ctx(), |ui| {
                egui::Frame::new().fill(p.bg_elevated).stroke(Stroke::new(1.0, p.border_strong)).corner_radius(kit::RADIUS).inner_margin(8.0).show(ui, |ui| {
                    if egui::color_picker::color_picker_color32(ui, &mut c, egui::color_picker::Alpha::Opaque) {
                        self.chosen = format!("#{:02x}{:02x}{:02x}", c.r(), c.g(), c.b());
                    }
                });
            });
            if shown.response.clicked_elsewhere() && !ui.rect_contains_pointer(custom) {
                self.picking = false;
            }
        }
        y += 22.0 + 8.0;
        let save = Rect::from_min_size(pos2(x, y), vec2(w, 26.0));
        let look = if can && self.dirty() && self.saving.is_none() { ButtonLook::Primary } else { ButtonLook::PrimaryOff };
        let clicked = inspector::button(ui, &painter, p, save, tr("Save", "Enregistrer"), look, 12.0).clicked() && look == ButtonLook::Primary;
        if clicked || (enter && reachable) {
            self.save(server, ui.ctx(), instance, project);
        }
        y += 26.0;
        let said = if can { self.note.clone() } else { Some((why, inspector::Tone::Plain)) };
        y += note(&painter, p, x, y, w, said.as_ref());

        // `Contenu`: its objects, as a selection.
        y += 14.0;
        painter.hline(x..=x + w, y + 0.5, Stroke::new(1.0, p.border));
        y += 1.0 + 13.0;
        painter.text(pos2(x, y + LINE / 2.0), Align2::LEFT_CENTER, tr("Content", "Contenu"), sans(12.0, 400), p.text_faint);
        y += LINE + 6.0 + 6.0 + 8.0;
        let n = held.len();
        let s = if n > 1 { "s" } else { "" };
        let label = if n > 0 { tr(format!("Select its {n} object{s}"), format!("Sélectionner ses {n} objet{s}")) } else { tr("No object to select", "Aucun objet à sélectionner").into() };
        // `.btn.multi-go`: no border, its word at the start, its hover in
        // over --dur.
        let select = Rect::from_min_size(pos2(x, y), vec2(w, 26.0));
        let id = ui.scope_id().with("zn-select");
        let resp = ui.interact(select, id, Sense::click());
        let hover = kit::fade(ui, id, n > 0 && resp.hovered());
        painter.rect_filled(select, kit::RADIUS_SM, p.bg_hover.gamma_multiply(hover));
        let ink = if n > 0 { kit::mix(p.text_dim, p.text, hover) } else { p.text_dim.gamma_multiply(0.45) };
        painter.text(pos2(select.left() + 10.0, select.center().y), Align2::LEFT_CENTER, label, sans(12.0, 450), ink);
        if resp.hovered() {
            ui.ctx().set_cursor_icon(if n > 0 { egui::CursorIcon::PointingHand } else { egui::CursorIcon::NotAllowed });
        }
        if resp.clicked() && n > 0 {
            asked = Some(Ask::Select);
        }
        y += 26.0;

        // The deletion, armed first.
        y += 14.0;
        painter.hline(x..=x + w, y + 0.5, Stroke::new(1.0, p.border));
        y += 1.0 + 13.0;
        let del = Rect::from_min_size(pos2(x, y), vec2(w, 29.0));
        let default = self.id == crate::model::DEFAULT_ZONE_ID;
        let open = reachable && !default && self.deleting.is_none();
        let word = if self.armed_at.is_some() { tr("Confirm the deletion", "Confirmer la suppression") } else { tr("Delete the zone…", "Supprimer la zone…") };
        let resp = inspector::button(ui, &painter, p, del, word, if open { ButtonLook::Danger } else { ButtonLook::Disabled }, 13.0);
        if default {
            resp.clone().on_hover_text(tr("The default zone cannot be deleted: its objects would have nowhere to go.", "La zone par défaut ne se supprime pas : ses objets n'auraient nulle part où aller."));
        }
        if resp.clicked() && open {
            self.remove(server, ui.ctx(), instance, project, n, now);
        }
        if self.del_note.is_some() {
            note(&painter, p, x, y + 29.0 + 6.0, w, self.del_note.as_ref());
        }
        asked
    }
}

/// `.build-note` from `y`, wrapping; answers its height.
pub fn note(painter: &egui::Painter, p: &Palette, x: f32, y: f32, w: f32, note: Option<&(String, inspector::Tone)>) -> f32 {
    let Some((text, tone)) = note.filter(|(t, _)| !t.is_empty()) else { return 0.0 };
    let color = match tone {
        inspector::Tone::Running => p.accent,
        inspector::Tone::Failed => p.danger,
        inspector::Tone::Plain => p.text_dim,
    };
    let g = super::sample::wrapped(painter, text.clone(), sans(12.0, 400), color, w, LINE);
    let h = g.size().y;
    painter.galley(pos2(x, y), g, color);
    h
}

/// `.zn-custom`'s `conic-gradient`: the colours around a disc from the top,
/// clockwise.
fn conic(painter: &egui::Painter, c: egui::Pos2, r: f32, stops: &[Color32], fade: f32) {
    let steps = 48;
    let mut mesh = egui::Mesh::default();
    let at = |t: f32| {
        let s = t * (stops.len() - 1) as f32;
        let k = (s as usize).min(stops.len() - 2);
        kit::mix(stops[k], stops[k + 1], s - k as f32).gamma_multiply(fade)
    };
    for i in 0..steps {
        let (a, b) = (i as f32 / steps as f32, (i + 1) as f32 / steps as f32);
        let point = |t: f32| {
            let angle = t * std::f32::consts::TAU;
            c + vec2(angle.sin(), -angle.cos()) * r
        };
        let color = at((a + b) / 2.0);
        let base = mesh.vertices.len() as u32;
        mesh.colored_vertex(c, color);
        mesh.colored_vertex(point(a), color);
        mesh.colored_vertex(point(b), color);
        mesh.add_triangle(base, base + 1, base + 2);
    }
    painter.add(mesh);
}
