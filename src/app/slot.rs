//! slot.js: the width of the right-hand seat, pulled by hand from the left
//! edge of the panels there that carry code — the recipe editor, a
//! dataset's settings, the variables, a scenario showing code. One width for them all, as the page
//! keeps it in `--slot-w`: whoever widens the editor wants the settings wide
//! too. Remembered under `dku.slot`, the page's key; a double click on the
//! edge gives each panel its own width back.

use std::sync::atomic::{AtomicU32, Ordering};

use eframe::egui::{self, Rect};

use super::theme::Palette;
use crate::ui::Server;

const KEY: &str = "dku.slot";
/// The content's floor: below it the line numbers and the code no longer
/// sit side by side.
const MIN: f32 = 360.0;
/// What is left to the flow, and the panels' `max-width: calc(100vw - 360px)`.
const KEEP: f32 = 360.0;
/// The panels sit at `right: 10px`.
const EDGE: f32 = 10.0;

/// The width pulled, in points, as `f32` bits; 0 for none.
static PULLED: AtomicU32 = AtomicU32::new(0);

/// `stored`: what the prefs hold, when it is a width at all.
pub fn load(server: &Server) {
    let w = server.prefs.snapshot().get(KEY).and_then(|v| v.parse::<f32>().ok()).filter(|w| w.is_finite() && *w >= MIN);
    PULLED.store(w.map_or(0, f32::to_bits), Ordering::Relaxed);
}

/// `var(--slot-w, default)`: the width pulled, or the panel's own. The
/// panel bounds it by its `max-width`, as the page leaves it to the
/// stylesheet.
pub fn width(default: f32) -> f32 {
    let pulled = f32::from_bits(PULLED.load(Ordering::Relaxed));
    if pulled > 0.0 { pulled } else { default }
}

/// `.slot-grip` on `panel`'s left edge, inside its border: the run sheet's
/// pill (`.run-grip-v`) over 10 px of hold. Pulled, the seat follows the
/// pointer between its floor and what the flow keeps, and is remembered
/// when let go.
pub fn grip(ui: &mut egui::Ui, p: &Palette, server: &Server, panel: Rect, full: Rect) {
    let resp = super::run::grip(ui, p, panel.shrink(1.0), true, ui.make_persistent_id("slot-grip"));
    let resp = resp.on_hover_text("Tirer pour élargir · double-clic pour revenir au défaut");
    if resp.double_clicked() {
        PULLED.store(0, Ordering::Relaxed);
        let _ = server.prefs.set(KEY, None);
    } else if resp.dragged()
        && let Some(at) = resp.interact_pointer_pos()
    {
        let want = full.right() - at.x - EDGE;
        PULLED.store(want.min(full.width() - KEEP).max(MIN).round().to_bits(), Ordering::Relaxed);
    }
    let pulled = f32::from_bits(PULLED.load(Ordering::Relaxed));
    if resp.drag_stopped() && pulled > 0.0 {
        let _ = server.prefs.set(KEY, Some(format!("{pulled}")));
    }
}
