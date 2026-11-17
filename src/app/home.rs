//! The landing screen: an instance's projects, searchable, one click from
//! their flow.

use eframe::egui::{self, RichText, Sense, vec2};

use super::theme::Palette;
use super::{Go, Task};
use crate::ui::Server;
use crate::ui::listing::ProjectsResponse;

pub(crate) struct Home {
    pub instance: String,
    list: Task<Result<ProjectsResponse, String>>,
    search: String,
}

const ROW_H: f32 = 52.0;

impl Home {
    pub fn new(server: &Server, ctx: &egui::Context, instance: &str) -> Home {
        let instance = match server.client(instance) {
            Ok(c) => c.instance().name.clone(),
            Err(_) => instance.to_string(),
        };
        Home { list: read(server, ctx, &instance), instance, search: String::new() }
    }

    pub fn ui(&mut self, ui: &mut egui::Ui, server: &Server, p: &Palette) -> Go {
        let mut go = Go::Stay;
        // A column in the middle: built as a child of the whole height, so
        // that the list below can take what is left of it.
        let full = ui.available_rect_before_wrap();
        let width = full.width().min(860.0);
        let column = egui::Rect::from_min_size(egui::pos2(full.center().x - width / 2.0, full.top() + 36.0), vec2(width, full.height() - 36.0));
        ui.scope_builder(egui::UiBuilder::new().max_rect(column), |ui| {
            let me = match self.list.ready() {
                Some(Ok(r)) => r.me.as_ref().map(|m| if m.name.is_empty() { m.login.clone() } else { m.name.clone() }),
                _ => None,
            };
            // The name DSS shows for the key's owner, as DSS writes it: not
            // cut down to a guessed first name.
            let title = me.map_or("Projets".to_string(), |who| format!("Bonjour, {who}"));
            ui.label(RichText::new(title).size(24.0).strong());
            ui.add_space(14.0);
            if let Some(next) = self.instances(ui, server, p) {
                self.instance = next;
                self.list = read(server, ui.ctx(), &self.instance);
            }
            ui.add_space(10.0);
            let field = ui.add(
                egui::TextEdit::singleline(&mut self.search)
                    .hint_text("Chercher un projet, un propriétaire…")
                    .desired_width(f32::INFINITY)
                    .margin(vec2(10.0, 8.0)),
            );
            if !field.has_focus() && ui.memory(|m| m.focused().is_none()) {
                field.request_focus();
            }
            ui.add_space(10.0);
            go = self.projects(ui, p, field.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter)));
        });
        go
    }

    /// One button per configured instance, when there is more than one.
    fn instances(&self, ui: &mut egui::Ui, server: &Server, p: &Palette) -> Option<String> {
        let cfg = server.config();
        if cfg.instances.len() < 2 {
            return None;
        }
        let mut picked = None;
        ui.horizontal(|ui| {
            for inst in &cfg.instances {
                let on = inst.name == self.instance;
                let text = RichText::new(&inst.name).color(if on { p.text } else { p.text_dim });
                if ui.add(egui::Button::selectable(on, text)).clicked() && !on {
                    picked = Some(inst.name.clone());
                }
            }
        });
        picked
    }

    fn projects(&mut self, ui: &mut egui::Ui, p: &Palette, enter: bool) -> Go {
        let list = match self.list.ready() {
            None => {
                ui.horizontal(|ui| {
                    ui.spinner();
                    ui.label(RichText::new(format!("Lecture des projets de {}…", self.instance)).color(p.text_dim));
                });
                return Go::Stay;
            }
            Some(Err(e)) => {
                ui.label(RichText::new(e.as_str()).color(p.danger));
                return Go::Stay;
            }
            Some(Ok(r)) => r,
        };
        if list.projects.is_empty() {
            ui.label(RichText::new("Aucun projet accessible avec cette clé.").color(p.text_dim));
            return Go::Stay;
        }
        let q = self.search.trim().to_lowercase();
        // Only what the row shows: a project found by a hidden description
        // would sit in the results with nothing on it saying why.
        let shown: Vec<_> = list
            .projects
            .iter()
            .filter(|pr| q.is_empty() || [&pr.key, &pr.name, &pr.owner_login, &pr.owner_name].iter().any(|v| v.to_lowercase().contains(&q)))
            .collect();
        if shown.is_empty() {
            ui.label(RichText::new(format!("Aucun projet ne correspond à « {} »", self.search.trim())).color(p.text_dim));
            return Go::Stay;
        }
        // With a query, the first result is what Enter opens.
        if enter && !q.is_empty() {
            return Go::Flow { instance: self.instance.clone(), project: shown[0].key.clone() };
        }
        let mut go = Go::Stay;
        let now = chrono::Utc::now().timestamp_millis();
        egui::ScrollArea::vertical().auto_shrink(false).show_rows(ui, ROW_H, shown.len(), |ui, range| {
            for pr in &shown[range] {
                let (rect, resp) = ui.allocate_exact_size(vec2(ui.available_width(), ROW_H), Sense::click());
                let painter = ui.painter();
                if resp.hovered() {
                    painter.rect_filled(rect, 7.0, p.bg_hover);
                }
                let left = rect.left() + 12.0;
                let name = if pr.name.is_empty() { &pr.key } else { &pr.name };
                painter.text(egui::pos2(left, rect.top() + 16.0), egui::Align2::LEFT_CENTER, name, egui::FontId::proportional(14.0), p.text);
                let mut sub = pr.key.clone();
                let owner = if pr.owner_name.is_empty() { &pr.owner_login } else { &pr.owner_name };
                if !owner.is_empty() {
                    sub.push_str(" · ");
                    sub.push_str(owner);
                }
                painter.text(egui::pos2(left, rect.top() + 35.0), egui::Align2::LEFT_CENTER, sub, egui::FontId::proportional(12.0), p.text_faint);
                if pr.modified_on > 0 {
                    let right = egui::pos2(rect.right() - 12.0, rect.center().y);
                    painter.text(right, egui::Align2::RIGHT_CENTER, ago(now - pr.modified_on), egui::FontId::proportional(12.0), p.text_dim);
                }
                if resp.on_hover_cursor(egui::CursorIcon::PointingHand).clicked() {
                    go = Go::Flow { instance: self.instance.clone(), project: pr.key.clone() };
                }
            }
        });
        go
    }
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
