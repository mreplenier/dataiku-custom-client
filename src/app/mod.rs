//! The native window: egui on the server's own state, called in process.
//!
//! The interface holds a `ui::Server` and asks it what the page asks over
//! HTTP, minus the HTTP and the JSON: the flow arrives as the structures the
//! layout produced. Network work runs on the tokio runtime as a `Task`, whose
//! result is picked up on the next frame; dropping the task — leaving the
//! screen that wanted it — stops the work.

mod flow;
mod home;
mod snapshot;
mod theme;

use std::future::Future;

use eframe::egui::{self, Color32, CursorIcon, Pos2, Rect, Sense, Stroke, Vec2, pos2, vec2};
use tokio::sync::oneshot;

use crate::ui::Server;
use theme::Palette;

/// Work for the interface, running on the runtime.
pub(crate) struct Task<T> {
    rx: oneshot::Receiver<T>,
    handle: tokio::task::JoinHandle<()>,
    got: Option<T>,
}

impl<T: Send + 'static> Task<T> {
    /// Starts `fut`; the window repaints when it is done.
    pub fn spawn(ctx: &egui::Context, fut: impl Future<Output = T> + Send + 'static) -> Task<T> {
        let (tx, rx) = oneshot::channel();
        let ctx = ctx.clone();
        let handle = tokio::spawn(async move {
            let _ = tx.send(fut.await);
            ctx.request_repaint();
        });
        Task { rx, handle, got: None }
    }

    /// The result, once there is one.
    pub fn ready(&mut self) -> Option<&mut T> {
        if self.got.is_none() {
            self.got = self.rx.try_recv().ok();
        }
        self.got.as_mut()
    }
}

impl<T> Drop for Task<T> {
    fn drop(&mut self) {
        self.handle.abort();
    }
}

/// Where the window opens.
#[derive(Default)]
pub struct Start {
    pub instance: String,
    pub project: String,
    /// An object of the project to land on.
    pub object: String,
}

enum Screen {
    Home(home::Home),
    Flow(flow::FlowView),
}

struct App {
    server: Server,
    palette: Palette,
    screen: Screen,
    snapshot: Option<snapshot::Snapshot>,
}

/// The key the web page remembers the last chosen theme under, shared so
/// that both interfaces open the same way.
const THEME_PREF: &str = "dku.theme";

const TITLE_H: f32 = 38.0;

/// Opens the window and returns when it is closed. Must be called on the main
/// thread, inside the runtime's context.
pub fn run(server: Server, start: Start) -> anyhow::Result<()> {
    let opts = eframe::NativeOptions {
        viewport: egui::ViewportBuilder::default()
            .with_title("dku")
            .with_app_id("dku")
            .with_inner_size([1400.0, 900.0])
            .with_min_inner_size([640.0, 400.0])
            .with_decorations(false)
            .with_transparent(false),
        ..Default::default()
    };
    eframe::run_native(
        "dku",
        opts,
        Box::new(move |cc| {
            theme::fonts(&cc.egui_ctx);
            let palette = start_palette(&server, &cc.egui_ctx);
            palette.apply(&cc.egui_ctx);
            let screen = if start.project.is_empty() {
                Screen::Home(home::Home::new(&server, &cc.egui_ctx, &start.instance))
            } else {
                Screen::Flow(flow::FlowView::new(&server, &cc.egui_ctx, &start.instance, &start.project, &start.object))
            };
            Ok(Box::new(App { server, palette, screen, snapshot: snapshot::Snapshot::from_env() }))
        }),
    )
    .map_err(|e| anyhow::anyhow!("fenêtre : {e}"))
}

/// The theme the window opens in, as the settings say: light, dark, the
/// system's, or — the default — whichever the toggle last chose.
fn start_palette(server: &Server, ctx: &egui::Context) -> Palette {
    let dark = match server.config().theme.as_str() {
        "dark" => true,
        "light" => false,
        "system" => ctx.system_theme() == Some(egui::Theme::Dark),
        _ => server.prefs.snapshot().get(THEME_PREF).is_some_and(|t| t == "dark"),
    };
    if dark { theme::DARK } else { theme::LIGHT }
}

/// What a screen asks the window to do next.
pub(crate) enum Go {
    Stay,
    Home,
    Flow { instance: String, project: String },
}

impl eframe::App for App {
    fn ui(&mut self, ui: &mut egui::Ui, _frame: &mut eframe::Frame) {
        let ctx = ui.ctx().clone();
        if let Some(s) = &mut self.snapshot {
            s.frame(&ctx);
        }
        resize_edges(&ctx);
        let crumb = match &self.screen {
            Screen::Home(_) => None,
            Screen::Flow(f) => Some(f.project.clone()),
        };
        let mut go = Go::Stay;
        egui::Panel::top("title").exact_size(TITLE_H).frame(egui::Frame::NONE.fill(self.palette.bg_panel)).show(ui, |ui| {
            if self.title_bar(ui, crumb.as_deref()) {
                go = Go::Home;
            }
        });
        let p = self.palette;
        egui::CentralPanel::default().frame(egui::Frame::NONE.fill(p.bg)).show(ui, |ui| {
            let next = match &mut self.screen {
                Screen::Home(h) => h.ui(ui, &self.server, &p),
                Screen::Flow(f) => f.ui(ui, &self.server, &p),
            };
            if !matches!(next, Go::Stay) {
                go = next;
            }
        });
        match go {
            Go::Stay => {}
            Go::Home => {
                let instance = match &self.screen {
                    Screen::Flow(f) => f.instance.clone(),
                    Screen::Home(_) => return,
                };
                self.screen = Screen::Home(home::Home::new(&self.server, &ctx, &instance));
            }
            Go::Flow { instance, project } => {
                self.screen = Screen::Flow(flow::FlowView::new(&self.server, &ctx, &instance, &project, ""));
            }
        }
    }
}

impl App {
    /// The bar the system's title bar would be: moves the window, double click
    /// maximises, and carries the theme and window buttons. Answers whether
    /// the way home was clicked.
    fn title_bar(&mut self, ui: &mut egui::Ui, crumb: Option<&str>) -> bool {
        let p = self.palette;
        let rect = ui.max_rect();
        let bar = ui.interact(rect, ui.scope_id().with("drag"), Sense::click_and_drag());
        let maximized = ui.ctx().input(|i| i.viewport().maximized.unwrap_or(false));
        if bar.double_clicked() {
            ui.ctx().send_viewport_cmd(egui::ViewportCommand::Maximized(!maximized));
        } else if bar.drag_started_by(egui::PointerButton::Primary) {
            ui.ctx().send_viewport_cmd(egui::ViewportCommand::StartDrag);
        }
        let painter = ui.painter();
        painter.line_segment([rect.left_bottom(), rect.right_bottom()], Stroke::new(1.0, p.border));

        let mut home = false;
        ui.scope_builder(egui::UiBuilder::new().max_rect(rect.shrink2(vec2(12.0, 0.0))), |ui| {
            ui.horizontal_centered(|ui| {
                let name = ui.add(egui::Label::new(egui::RichText::new("dku").strong().color(p.text)).sense(Sense::click()));
                home = name.clicked();
                if let Some(c) = crumb {
                    ui.label(egui::RichText::new("/").color(p.text_faint));
                    ui.label(egui::RichText::new(c).color(p.text_dim));
                }
                ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                    ui.spacing_mut().item_spacing.x = 2.0;
                    if icon_button(ui, &p, Icon::Close).clicked() {
                        ui.ctx().send_viewport_cmd(egui::ViewportCommand::Close);
                    }
                    if icon_button(ui, &p, if maximized { Icon::Restore } else { Icon::Maximize }).clicked() {
                        ui.ctx().send_viewport_cmd(egui::ViewportCommand::Maximized(!maximized));
                    }
                    if icon_button(ui, &p, Icon::Minimize).clicked() {
                        ui.ctx().send_viewport_cmd(egui::ViewportCommand::Minimized(true));
                    }
                    ui.add_space(8.0);
                    let theme = icon_button(ui, &p, if p.dark { Icon::Sun } else { Icon::Moon }).on_hover_text("Thème clair / sombre");
                    if theme.clicked() {
                        self.toggle_theme(ui.ctx());
                    }
                });
            });
        });
        home
    }

    /// Switches to the other theme, remembered as the last chosen.
    fn toggle_theme(&mut self, ctx: &egui::Context) {
        self.palette = if self.palette.dark { theme::LIGHT } else { theme::DARK };
        self.palette.apply(ctx);
        let name = if self.palette.dark { "dark" } else { "light" };
        if let Err(e) = self.server.prefs.set(THEME_PREF, Some(name.into())) {
            crate::journal!("app: thème non retenu : {e:#}");
        }
    }
}

#[derive(Clone, Copy)]
enum Icon {
    Close,
    Maximize,
    Restore,
    Minimize,
    Sun,
    Moon,
}

/// A square button with a drawn icon: the fonts have no glyphs for these,
/// and lines look the same on every system.
fn icon_button(ui: &mut egui::Ui, p: &Palette, icon: Icon) -> egui::Response {
    let (rect, resp) = ui.allocate_exact_size(vec2(32.0, 28.0), Sense::click());
    let painter = ui.painter();
    if resp.hovered() {
        let fill = if matches!(icon, Icon::Close) { p.danger } else { p.bg_hover };
        painter.rect_filled(rect, 5.0, fill);
    }
    let c = rect.center();
    let col = if resp.hovered() && matches!(icon, Icon::Close) { Color32::WHITE } else { p.text_dim };
    let s = Stroke::new(1.2, col);
    let d = 5.0;
    match icon {
        Icon::Close => {
            painter.line_segment([c + vec2(-d, -d), c + vec2(d, d)], s);
            painter.line_segment([c + vec2(-d, d), c + vec2(d, -d)], s);
        }
        Icon::Maximize => {
            painter.rect_stroke(Rect::from_center_size(c, Vec2::splat(2.0 * d)), 1.0, s, egui::StrokeKind::Middle);
        }
        Icon::Restore => {
            painter.rect_stroke(Rect::from_center_size(c + vec2(-1.5, 1.5), Vec2::splat(1.6 * d)), 1.0, s, egui::StrokeKind::Middle);
            painter.line_segment([c + vec2(-d + 3.0, -d), c + vec2(d, -d)], s);
            painter.line_segment([c + vec2(d, -d), c + vec2(d, d - 3.0)], s);
        }
        Icon::Minimize => {
            painter.line_segment([c + vec2(-d, 0.0), c + vec2(d, 0.0)], s);
        }
        Icon::Sun => {
            painter.circle_stroke(c, 3.5, s);
            for i in 0..8 {
                let a = i as f32 * std::f32::consts::FRAC_PI_4;
                let u = vec2(a.cos(), a.sin());
                painter.line_segment([c + u * 5.5, c + u * 7.0], s);
            }
        }
        Icon::Moon => {
            painter.circle_filled(c, 6.0, col);
            painter.circle_filled(c + vec2(3.0, -2.5), 5.0, p.bg_panel);
        }
    }
    resp
}

/// Without the system's frame, the window's edges are ours to make resizable.
fn resize_edges(ctx: &egui::Context) {
    use egui::ResizeDirection as D;
    let (maximized, screen, pos, pressed) = ctx.input(|i| {
        (i.viewport().maximized.unwrap_or(false), i.content_rect(), i.pointer.hover_pos(), i.pointer.primary_pressed())
    });
    let Some(pos) = pos else { return };
    if maximized {
        return;
    }
    const EDGE: f32 = 5.0;
    let near = |a: f32, b: f32| (a - b).abs() <= EDGE;
    let (l, r, t, b) = (near(pos.x, screen.left()), near(pos.x, screen.right()), near(pos.y, screen.top()), near(pos.y, screen.bottom()));
    let dir = match (l, r, t, b) {
        (true, _, true, _) => D::NorthWest,
        (_, true, true, _) => D::NorthEast,
        (true, _, _, true) => D::SouthWest,
        (_, true, _, true) => D::SouthEast,
        (true, ..) => D::West,
        (_, true, ..) => D::East,
        (_, _, true, _) => D::North,
        (.., true) => D::South,
        _ => return,
    };
    ctx.set_cursor_icon(match dir {
        D::North | D::South => CursorIcon::ResizeVertical,
        D::East | D::West => CursorIcon::ResizeHorizontal,
        D::NorthWest | D::SouthEast => CursorIcon::ResizeNwSe,
        D::NorthEast | D::SouthWest => CursorIcon::ResizeNeSw,
    });
    if pressed {
        ctx.send_viewport_cmd(egui::ViewportCommand::BeginResize(dir));
    }
}

/// A point in flow space seen through a pan and a zoom.
#[derive(Clone, Copy)]
pub(crate) struct View {
    pub offset: Vec2,
    pub zoom: f32,
}

impl View {
    pub fn to_screen(&self, x: f64, y: f64) -> Pos2 {
        pos2(x as f32 * self.zoom + self.offset.x, y as f32 * self.zoom + self.offset.y)
    }

    pub fn to_flow(&self, p: Pos2) -> (f64, f64) {
        (((p.x - self.offset.x) / self.zoom) as f64, ((p.y - self.offset.y) / self.zoom) as f64)
    }
}
