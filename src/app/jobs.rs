//! The builds started from this window, as app.js keeps them: each followed
//! every three seconds until it ends, said in the top bar's pill and its
//! list, and on the cards being written.

use std::collections::HashSet;

use eframe::egui::{self, Align2, Color32, Rect, Sense, Stroke, pos2, vec2};

use super::Task;
use super::inspector::Tone;
use super::kit;
use super::theme::{Palette, sans};
use crate::dss::build::{Activity, BuildMode, Failure};
use crate::ui::Server;
use crate::ui::flow::{BuildResponse, JobResponse};

/// How often a running build is asked about, and how many failed asks in a
/// row give up following it (`JOB_POLL_RETRIES`).
const POLL_S: f64 = 3.0;
const RETRIES: u32 = 4;

pub(crate) struct Job {
    pub id: String,
    pub instance: String,
    pub project: String,
    pub targets: Vec<String>,
    pub done: bool,
    pub failed: bool,
    finished: usize,
    total: usize,
    activities: Vec<Activity>,
    note: String,
    failure: Option<Failure>,
    /// Asks in a row that failed, and the last reason.
    errors: u32,
    error: String,
    /// Followed no more: the build may still be running on the instance.
    lost: bool,
    poll: Option<Task<Result<JobResponse, String>>>,
    next_at: f64,
}

/// A build asked for and not yet started.
struct Starting {
    instance: String,
    project: String,
    object: String,
    task: Task<Result<BuildResponse, String>>,
}

/// What happened since the last frame, for the window to say or act on.
pub(crate) enum Event {
    Toast(String, bool),
    /// The note under the build buttons of `object`.
    Note { object: String, text: String, tone: Tone },
    /// A build of `project` ended well: its states have changed.
    Finished { instance: String, project: String },
}

#[derive(Default)]
pub(crate) struct Jobs {
    pub list: Vec<Job>,
    starting: Vec<Starting>,
    pub open: bool,
}

impl Jobs {
    /// `startBuild`: asks the server for a build, and follows it once it has
    /// started. Several objects are one job, its news told to the first.
    pub fn start(&mut self, server: &Server, ctx: &egui::Context, instance: &str, project: &str, objects: Vec<String>, mode: BuildMode) {
        let object = objects.first().cloned().unwrap_or_default();
        let (s, i, p) = (server.clone(), instance.to_string(), project.to_string());
        let task = Task::spawn(ctx, async move {
            let client = s.client(&i).map_err(|e| format!("{e:#}"))?;
            s.build(&client, &p, &objects, mode).await.map_err(|e| format!("{e:#}"))
        });
        self.starting.push(Starting { instance: instance.into(), project: project.into(), object, task });
    }

    /// The objects the running builds of `project` are writing now, or their
    /// targets while no step says so.
    pub fn building(&self, project: &str) -> HashSet<String> {
        let mut out = HashSet::new();
        for j in self.list.iter().filter(|j| !j.done && !j.lost && j.project == project) {
            let now = writing(j);
            out.extend(if now.is_empty() { j.targets.clone() } else { now });
        }
        out
    }

    /// Picks up what has come back and asks again what is due.
    pub fn tick(&mut self, server: &Server, ctx: &egui::Context, name: impl Fn(&str, &str) -> String) -> Vec<Event> {
        let now = ctx.input(|i| i.time);
        let mut events = vec![];
        let mut i = 0;
        while i < self.starting.len() {
            let Some(got) = self.starting[i].task.ready() else {
                i += 1;
                continue;
            };
            let got = std::mem::replace(got, Err(String::new()));
            let s = self.starting.remove(i);
            match got {
                Ok(res) => {
                    let named = if res.targets.len() > 4 {
                        format!("{} objets", res.targets.len())
                    } else {
                        res.targets.iter().map(|t| name(&s.project, t)).collect::<Vec<_>>().join(", ")
                    };
                    let mut schema = vec![];
                    if !res.schema_updated.is_empty() {
                        schema.push(format!("schéma mis à jour : {}", res.schema_updated.join(", ")));
                    }
                    if !res.schema_notes.is_empty() {
                        schema.push(res.schema_notes.join(" ; "));
                    }
                    let extra = if schema.is_empty() { String::new() } else { format!(" — {}", schema.join(" — ")) };
                    events.push(Event::Toast(format!("Build lancé : {named}{extra}"), false));
                    events.push(Event::Note { object: s.object.clone(), text: format!("Build de {named} lancé."), tone: Tone::Running });
                    self.list.insert(
                        0,
                        Job {
                            id: res.job_id,
                            instance: s.instance,
                            project: s.project,
                            targets: res.targets,
                            done: false,
                            failed: false,
                            finished: 0,
                            total: 0,
                            activities: vec![],
                            note: String::new(),
                            failure: None,
                            errors: 0,
                            error: String::new(),
                            lost: false,
                            poll: None,
                            next_at: now,
                        },
                    );
                }
                Err(e) => {
                    events.push(Event::Note { object: s.object, text: e.clone(), tone: Tone::Failed });
                    events.push(Event::Toast(e, true));
                }
            }
        }

        for j in self.list.iter_mut().filter(|j| !j.done && !j.lost) {
            if let Some(got) = j.poll.as_mut().and_then(|t| t.ready()) {
                let got = std::mem::replace(got, Err(String::new()));
                j.poll = None;
                j.next_at = now + POLL_S;
                match got {
                    Ok(res) => {
                        j.errors = 0;
                        j.error.clear();
                        j.finished = res.finished;
                        j.total = res.total;
                        j.activities = res.activities;
                        j.note = res.note;
                        if res.done {
                            j.done = true;
                            j.failed = res.failed;
                            j.failure = res.failure;
                            let targets = j.targets.iter().map(|t| name(&j.project, t)).collect::<Vec<_>>().join(", ");
                            let why = failure_line(j);
                            if j.failed {
                                let tail = if why.is_empty() { String::new() } else { format!(" — {why}") };
                                events.push(Event::Toast(format!("Build en échec : {targets}{tail}"), false));
                                for t in &j.targets {
                                    let text = if why.is_empty() { "Le build a échoué.".to_string() } else { format!("Le build a échoué : {why}") };
                                    events.push(Event::Note { object: t.clone(), text, tone: Tone::Failed });
                                }
                            } else {
                                events.push(Event::Toast(format!("Build terminé : {targets}"), false));
                                for t in &j.targets {
                                    events.push(Event::Note { object: t.clone(), text: "Build terminé.".into(), tone: Tone::Plain });
                                }
                                events.push(Event::Finished { instance: j.instance.clone(), project: j.project.clone() });
                            }
                        }
                    }
                    Err(e) => {
                        j.errors += 1;
                        j.error = e.clone();
                        if j.errors >= RETRIES {
                            j.lost = true;
                            events.push(Event::Toast(format!("Suivi du build perdu : {e}"), false));
                        }
                    }
                }
            }
            if j.poll.is_none() && !j.done && !j.lost && now >= j.next_at {
                let (s, i, p, id) = (server.clone(), j.instance.clone(), j.project.clone(), j.id.clone());
                j.poll = Some(Task::spawn(ctx, async move {
                    let client = s.client(&i).map_err(|e| format!("{e:#}"))?;
                    s.job(&client, &p, &id).await.map_err(|e| format!("{e:#}"))
                }));
            }
        }
        if self.list.iter().any(|j| !j.done && !j.lost) || !self.starting.is_empty() {
            ctx.request_repaint_after(std::time::Duration::from_millis(250));
        }
        events
    }

    fn running(&self) -> usize {
        self.list.iter().filter(|j| !j.done && !j.lost).count()
    }

    /// The pill's word and colour (`renderJobs`); `None` before any build.
    pub fn pill(&self, p: &Palette) -> Option<(String, Color32, bool)> {
        let last = self.list.first()?;
        let running = self.running();
        Some(if running > 0 {
            (format!("{running} build{}", if running > 1 { "s" } else { "" }), p.accent, true)
        } else if last.lost {
            ("build : suivi perdu".into(), p.warn, false)
        } else if last.failed {
            ("build en échec".into(), p.danger, false)
        } else {
            ("build réussi".into(), p.ok, false)
        })
    }

    /// The width the pill's island takes.
    pub fn pill_width(&self, ui: &egui::Ui, p: &Palette) -> Option<f32> {
        let (text, _, spin) = self.pill(p)?;
        let w = ui.painter().layout_no_wrap(text, sans(12.0, 500), p.text).size().x;
        Some(4.0 + 1.0 + 9.0 + if spin { 9.0 + 6.0 } else { 0.0 } + w + 7.0 + 1.0 + 4.0)
    }

    /// `#jobs-pill` in its island, and the list hanging from it when open;
    /// answers the job whose link was clicked, as instance, project and id.
    pub fn draw_pill(&mut self, ui: &mut egui::Ui, p: &Palette, left: f32, top: f32, name: impl Fn(&str, &str) -> String) -> Option<(String, String, String)> {
        let (text, color, spin) = self.pill(p)?;
        let w = self.pill_width(ui, p)?;
        let island = Rect::from_min_size(pos2(left, top), vec2(w, kit::ISLAND_H));
        ui.painter().extend(kit::surface(island, kit::RADIUS_LG, p));
        let pill = Rect::from_min_size(pos2(island.left() + 4.0, island.center().y - 11.0), vec2(w - 8.0, 22.0));
        let resp = ui.interact(pill, ui.scope_id().with("jobs-pill"), Sense::click());
        let fill = if resp.hovered() { p.accent.gamma_multiply(0.22) } else { p.accent_soft };
        ui.painter().rect_filled(pill, 11.0, fill);
        let mut x = pill.left() + 1.0 + 9.0;
        if spin {
            let c = pos2(x + 4.5, pill.center().y);
            let a0 = ui.input(|i| i.time) as f32 / 0.7 * std::f32::consts::TAU;
            let pts: Vec<_> = (0..=18).map(|k| a0 + k as f32 / 18.0 * std::f32::consts::TAU * 0.75).map(|a| c + vec2(a.cos(), a.sin()) * 3.75).collect();
            ui.painter().add(egui::Shape::line(pts, Stroke::new(1.5, color.gamma_multiply(0.9))));
            x += 9.0 + 6.0;
        }
        ui.painter().text(pos2(x, pill.center().y), Align2::LEFT_CENTER, text, sans(12.0, 500), color);
        if resp.hovered() {
            ui.ctx().set_cursor_icon(egui::CursorIcon::PointingHand);
        }
        if resp.clicked() {
            self.open = !self.open;
        }
        if self.open {
            return self.panel(ui, p, island.right(), island.bottom() + 7.0, &name);
        }
        None
    }

    /// `#jobs-panel`: 310 px, under the pill, a row per build.
    fn panel(&mut self, ui: &mut egui::Ui, p: &Palette, right: f32, top: f32, name: &impl Fn(&str, &str) -> String) -> Option<(String, String, String)> {
        let mut clear = false;
        let mut open: Option<(String, String, String)> = None;
        let area = egui::Area::new(ui.scope_id().with("jobs-panel")).fixed_pos(pos2(right - 310.0, top)).order(egui::Order::Foreground);
        let shown = area.show(ui.ctx(), |ui| {
            let painter = ui.painter().clone();
            let rows = self.list.len().max(1) as f32;
            let row_h = 7.0 + 17.0 + 2.0 + 17.0 + 6.0 + 3.0 + 5.0 + 17.0 + 7.0;
            let h = 8.0 + 2.0 + 17.0 + 7.0 + row_h * rows + 8.0;
            let r = Rect::from_min_size(pos2(right - 310.0, top), vec2(310.0, h));
            painter.extend(kit::surface(r, kit::RADIUS_LG, p));
            // `--border-strong` where the islands have `--border`.
            painter.rect_stroke(r, kit::RADIUS_LG, Stroke::new(1.0, p.border_strong), egui::StrokeKind::Inside);
            ui.allocate_rect(r, Sense::click());
            let inner = r.shrink(8.0);
            let head_mid = inner.top() + 2.0 + 8.7;
            painter.text(pos2(inner.left() + 4.0, head_mid), Align2::LEFT_CENTER, "Builds", sans(12.0, 500), p.text_dim);
            let cw = painter.layout_no_wrap("Effacer".into(), sans(12.0, 450), p.text_dim).size().x + 16.0;
            let cr = Rect::from_min_size(pos2(inner.right() - 4.0 - cw, head_mid - 10.0), vec2(cw, 20.0));
            let c = ui.interact(cr, ui.scope_id().with("jobs-clear"), Sense::click());
            if c.hovered() {
                painter.rect_filled(cr, kit::RADIUS_SM, p.bg_hover);
            }
            painter.text(cr.center(), Align2::CENTER_CENTER, "Effacer", sans(12.0, 450), if c.hovered() { p.text } else { p.text_dim });
            clear = c.clicked();
            let mut y = inner.top() + 2.0 + 17.0 + 7.0;
            for j in &self.list {
                let row = Rect::from_min_size(pos2(inner.left(), y), vec2(inner.width(), row_h));
                painter.hline(row.x_range(), row.top(), Stroke::new(1.0, p.border));
                let x = row.left() + 5.0;
                let (state_text, state_color, bar_color) = if j.lost {
                    ("suivi perdu".to_string(), p.text_dim, p.accent)
                } else if j.done && j.failed {
                    ("en échec".into(), p.danger, p.danger)
                } else if j.done {
                    ("réussi".into(), p.ok, p.ok)
                } else if j.total > 0 {
                    (format!("{}/{}", j.finished, j.total), p.accent, p.accent)
                } else {
                    ("en cours".into(), p.accent, p.accent)
                };
                let mid = row.top() + 7.0 + 8.7;
                let sw = painter.layout_no_wrap(state_text.clone(), sans(12.0, 400), state_color).size().x;
                painter.text(pos2(row.right() - 5.0, mid), Align2::RIGHT_CENTER, state_text, sans(12.0, 400), state_color);
                let targets = j.targets.iter().map(|t| name(&j.project, t)).collect::<Vec<_>>().join(", ");
                let font = sans(12.0, 400);
                let room = row.width() - 10.0 - sw - 8.0;
                let targets = super::canvas::truncate(&targets, room, |s| painter.layout_no_wrap(s.into(), font.clone(), p.text).size().x);
                painter.text(pos2(x, mid), Align2::LEFT_CENTER, targets, font.clone(), p.text);
                let now = writing(j);
                let line = if j.lost {
                    format!("Ce build tourne toujours sur l'instance : {}", j.error)
                } else if j.done {
                    let why = failure_line(j);
                    if j.failed { if why.is_empty() { "En échec".into() } else { format!("En échec : {why}") } } else { "Réussi".into() }
                } else if !now.is_empty() {
                    format!("En cours : {}", now.iter().map(|t| name(&j.project, t)).collect::<Vec<_>>().join(", "))
                } else if !j.note.is_empty() {
                    "Étapes non détaillées par l'instance".into()
                } else {
                    "Démarrage…".into()
                };
                let line = super::canvas::truncate(&line, row.width() - 10.0, |s| painter.layout_no_wrap(s.into(), font.clone(), p.text_dim).size().x);
                let now_mid = mid + 8.7 + 2.0 + 8.7;
                painter.text(pos2(x, now_mid), Align2::LEFT_CENTER, line, font.clone(), p.text_dim);
                let bar = Rect::from_min_size(pos2(x, now_mid + 8.7 + 6.0), vec2(row.width() - 10.0, 3.0));
                painter.rect_filled(bar, 2.0, p.border);
                let pct = if j.total > 0 { j.finished as f32 / j.total as f32 } else if j.done { 1.0 } else { 0.0 };
                painter.rect_filled(Rect::from_min_size(bar.min, vec2(bar.width() * pct, 3.0)), 2.0, bar_color);
                // `.jobs-link`: the job in DSS.
                let lw = painter.layout_no_wrap("Ouvrir dans DSS".into(), font.clone(), p.text_dim).size().x;
                let link = Rect::from_min_size(pos2(x, bar.bottom() + 5.0), vec2(lw, 17.4));
                let lr = ui.interact(link, ui.scope_id().with(("job-link", &j.id)), Sense::click());
                painter.text(pos2(x, link.center().y), Align2::LEFT_CENTER, "Ouvrir dans DSS", font, if lr.hovered() { p.accent } else { p.text_dim });
                if lr.clicked() {
                    open = Some((j.instance.clone(), j.project.clone(), j.id.clone()));
                }
                y += row_h;
            }
            if self.list.is_empty() {
                painter.text(pos2(inner.left() + 5.0, y + 15.0), Align2::LEFT_CENTER, "Aucun build lancé depuis cette fenêtre.", sans(12.0, 400), p.text_faint);
            }
        });
        if clear {
            self.list.retain(|j| !j.done && !j.lost);
            if self.list.is_empty() {
                self.open = false;
            }
        } else if shown.response.clicked_elsewhere() {
            self.open = false;
        }
        open
    }
}

/// `writing`: the steps running now.
fn writing(j: &Job) -> Vec<String> {
    j.activities.iter().filter(|a| !a.done && a.state == "RUNNING" && !a.target.is_empty()).map(|a| a.target.clone()).collect()
}

/// `failureLine`: DSS's message on one line.
fn failure_line(j: &Job) -> String {
    let msg = j.failure.as_ref().map_or("", |f| f.message.as_str());
    msg.lines().map(str::trim).filter(|l| !l.is_empty()).collect::<Vec<_>>().join(" — ")
}
