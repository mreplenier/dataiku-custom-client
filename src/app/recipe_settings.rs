//! The recipe's settings, in the editor's place for the code (editor.js's
//! `showSettings`): the name, which has its own button because a rename is
//! not a save, then the description and the tags, saved together by the
//! footer's "Enregistrer" on the definition as DSS returns it.

use eframe::egui::{self, Align2, Rect, Sense, Stroke, pos2, vec2};

use super::kit;
use super::theme::{Palette, mono, sans};
use crate::ui::recipes::RecipeResponse;

/// `line-height: 1.45` at `--fs-xs`.
const LINE: f32 = 12.0 * 1.45;

pub struct Settings {
    pub name: String,
    pub desc: String,
    pub tags: String,
    /// The description and tags DSS holds.
    held: (String, Vec<String>),
    pub editable: bool,
    /// The description's height, as its grip leaves it.
    desc_h: f32,
}

impl Settings {
    pub fn new(r: &RecipeResponse) -> Settings {
        Settings { name: r.name.clone(), desc: r.short_desc.clone(), tags: r.tags.join(", "), held: (r.short_desc.clone(), r.tags.clone()), editable: r.settings_editable, desc_h: 46.0 }
    }

    /// `readTags`: comma separated, blanks dropped.
    pub fn tags(&self) -> Vec<String> {
        self.tags.split(',').map(str::trim).filter(|t| !t.is_empty()).map(String::from).collect()
    }

    /// `settingsChanged`.
    pub fn changed(&self) -> bool {
        self.desc.trim() != self.held.0 || self.tags() != self.held.1
    }

    /// What DSS holds after a save.
    pub fn saved(&mut self, r: &RecipeResponse) {
        self.held = (r.short_desc.clone(), r.tags.clone());
    }

    /// `rsRename.disabled`, the other way round.
    pub fn can_rename(&self, current: &str) -> bool {
        let n = self.name.trim();
        self.editable && !n.is_empty() && n != current
    }

    /// Draws the view over `area`; answers the name to rename to when
    /// "Renommer" or Enter in the name asks for it.
    pub fn ui(&mut self, ui: &mut egui::Ui, p: &Palette, area: Rect, current: &str) -> Option<String> {
        let painter = ui.painter_at(area);
        // `.editor-settings.ds-body`: over the code, 4 px then 14 in.
        painter.rect_filled(area, 0.0, p.bg_panel);
        let x = area.left() + 14.0;
        let w = area.width() - 28.0;
        let mut y = area.top() + 4.0;
        let mut asked = None;
        let legend = |y: f32, text: &str| {
            let mut job = egui::text::LayoutJob::default();
            job.append(&text.to_uppercase(), 0.0, egui::TextFormat { font_id: sans(12.0, 550), color: p.text_dim, extra_letter_spacing: 12.0 * 0.02, ..Default::default() });
            painter.galley(pos2(x, y + (LINE - 12.0 * 1.2) / 2.0), painter.layout_job(job), p.text_dim);
        };
        let label = |y: f32, text: &str| painter.text(pos2(x, y + LINE / 2.0), Align2::LEFT_CENTER, text, sans(12.0, 450), p.text_dim);
        let pad = vec2(10.0, 0.0);

        // `Identité`: the name and its button, and what a rename does.
        y += 13.0;
        legend(y, "Identité");
        y += LINE + 9.0;
        label(y, "Nom");
        y += LINE + 5.0;
        let tiny = painter.layout_no_wrap("Renommer".into(), sans(12.0, 450), p.text).size().x + 16.0;
        let field = Rect::from_min_size(pos2(x, y), vec2(w - 6.0 - tiny, 29.0));
        let id = ui.make_persistent_id("rs-name");
        let resp = kit::input(ui, &painter, p, field, id, &mut self.name, "", mono(12.0, 400), pad, self.editable, None);
        let enter = resp.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter));
        let rename = Rect::from_min_size(pos2(field.right() + 6.0, field.center().y - 10.0), vec2(tiny, 20.0));
        if (button(ui, &painter, p, rename, "Renommer") || enter) && self.can_rename(current) {
            asked = Some(self.name.trim().to_string());
        }
        y = field.bottom() + 5.0 + 6.0;
        let hint = painter.layout("Le code et l'historique suivent le nouveau nom ; un code pas encore enregistré l'est d'abord.".into(), sans(12.0, 400), p.text_faint, w);
        let rows = hint.rows.len() as f32;
        for (k, row) in hint.rows.iter().enumerate() {
            painter.text(pos2(x, y + LINE * (k as f32 + 0.5)), Align2::LEFT_CENTER, row.text(), sans(12.0, 400), p.text_faint);
        }
        y += LINE * rows + 13.0;
        painter.hline(x..=x + w, y, Stroke::new(1.0, p.border));
        y += 1.0;

        // `Description`: two lines of it, then the tags and their chips.
        y += 13.0;
        legend(y, "Description");
        y += LINE + 9.0;
        // As the page lays it out: `.input`, later in app.css than
        // `.ds-textarea`, takes back its padding (0 9 px) and, by its `font:
        // inherit`, the line height (1.45), so the field is its 46 px
        // `min-height` with the words against its top.
        let desc = Rect::from_min_size(pos2(x, y), vec2(w, self.desc_h));
        kit::input(ui, &painter, p, desc, ui.make_persistent_id("rs-desc"), &mut self.desc, "À quoi sert cette recipe ?", sans(13.0, 400), vec2(10.0, 1.0), self.editable, Some(13.0 * 1.45));
        // `resize: vertical`: the engine's grip in the corner, two strokes
        // and their light edge, as Chrome draws them in either scheme.
        let (dark, light) = if p.dark { (egui::Color32::from_gray(0x0a), egui::Color32::from_gray(0xa3)) } else { (egui::Color32::from_gray(0x66), egui::Color32::WHITE) };
        // Pixel by pixel, in a mesh: a feathered 1 px rectangle draws nothing.
        let mut mesh = egui::Mesh::default();
        let corner = pos2(desc.right().round(), (desc.bottom() - 0.5).round());
        for (len, from) in [(7, 9.0), (3, 5.0)] {
            for k in 0..len {
                let at = corner + vec2(-4.0 - k as f32, k as f32 - from);
                mesh.add_colored_rect(Rect::from_min_size(at, vec2(1.0, 1.0)), dark);
                if k > 0 {
                    mesh.add_colored_rect(Rect::from_min_size(at + vec2(1.0, 0.0), vec2(1.0, 1.0)), light);
                }
            }
        }
        painter.add(mesh);
        let grip = ui.interact(Rect::from_min_max(desc.max - vec2(12.0, 12.0), desc.max), ui.make_persistent_id("rs-desc-grip"), Sense::drag());
        if grip.hovered() || grip.dragged() {
            ui.ctx().set_cursor_icon(egui::CursorIcon::ResizeVertical);
        }
        self.desc_h = (self.desc_h + grip.drag_delta().y).max(46.0);
        y = desc.bottom() + 11.0;
        label(y, "Tags");
        y += LINE + 5.0;
        let tags = Rect::from_min_size(pos2(x, y), vec2(w, 29.0));
        kit::input(ui, &painter, p, tags, ui.make_persistent_id("rs-tags"), &mut self.tags, "séparés par des virgules", sans(13.0, 400), pad, self.editable, None);
        y = tags.bottom() + 5.0;
        // `.ds-chips`: a pill per tag, wrapping.
        let mut cx = x;
        for t in self.tags() {
            let g = painter.layout_no_wrap(t, sans(12.0, 400), p.text_dim);
            let cw = 1.0 + 7.0 + g.size().x + 7.0 + 1.0;
            if cx > x && cx + cw > x + w {
                cx = x;
                y += LINE + 4.0 + 4.0;
            }
            let chip = Rect::from_min_size(pos2(cx, y), vec2(cw, LINE + 4.0));
            painter.rect_stroke(chip, chip.height() / 2.0, Stroke::new(1.0, p.border), egui::StrokeKind::Inside);
            painter.galley(chip.center() - g.size() / 2.0, g, p.text_dim);
            cx += cw + 4.0;
        }
        asked
    }
}

/// `.btn.btn-tiny`: a quiet button whose hover comes in over --dur.
fn button(ui: &mut egui::Ui, painter: &egui::Painter, p: &Palette, r: Rect, text: &str) -> bool {
    let id = ui.make_persistent_id(("rs-btn", text));
    let resp = ui.interact(r, id, Sense::click());
    let hover = kit::fade(ui, id, resp.hovered());
    painter.rect_filled(r, kit::RADIUS_SM, p.bg_hover.gamma_multiply(hover));
    if resp.hovered() {
        ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
    }
    painter.text(r.center(), Align2::CENTER_CENTER, text, sans(12.0, 450), kit::mix(p.text_dim, p.text, hover));
    resp.clicked()
}
