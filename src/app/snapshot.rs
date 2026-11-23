//! `DKU_SNAPSHOT=out.png`: the window photographs itself once it has had a
//! few seconds to load, writes the PNG and closes. For checking what a screen
//! looks like where no screenshot tool may look at the desktop.
//!
//! `DKU_SNAPSHOT_CLICKS="1.5:820,770;3:820,770"` clicks there, at those
//! seconds, before the picture: what a screen does, and not only how it
//! looks; `r` before the point (`2:r820,770`) right-clicks. `DKU_SNAPSHOT_TYPE="2.5:contr;3:o"` types, the same way, and
//! `DKU_SNAPSHOT_KEYS="3:Ctrl+S;4:Enter"` presses keys, and
//! `DKU_SNAPSHOT_WHEEL="5:1200,400:-300,0"` turns the wheel there by that
//! many points, -x scrolling right.
//!
//! `DKU_SNAPSHOT_HOLD=0.15`: once the last of those is in, the clock egui
//! reads steps 1/60 s a frame, and the picture is taken that long after it:
//! an animation photographed at a set instant, however long frames take.

use std::io::Write;
use std::time::{Duration, Instant};

use eframe::egui;

pub(crate) struct Snapshot {
    path: std::path::PathBuf,
    at: Instant,
    asked: bool,
    start: Instant,
    /// Clicks still to make, by second, and one being released.
    clicks: Vec<(f32, egui::Pos2, egui::PointerButton)>,
    release: Option<(egui::Pos2, egui::PointerButton)>,
    typing: Vec<(f32, String)>,
    keys: Vec<(f32, egui::Key, egui::Modifiers)>,
    wheel: Vec<(f32, egui::Pos2, egui::Vec2)>,
    hold: Option<f64>,
    /// The clock from the last event on: when it came, and the frames since.
    held: Option<(f64, u32)>,
}

impl Snapshot {
    pub fn from_env() -> Option<Snapshot> {
        let path = std::env::var_os("DKU_SNAPSHOT")?;
        let wait = std::env::var("DKU_SNAPSHOT_AFTER").ok().and_then(|s| s.parse().ok()).unwrap_or(3);
        let clicks = std::env::var("DKU_SNAPSHOT_CLICKS")
            .unwrap_or_default()
            .split(';')
            .filter_map(|c| {
                let (t, xy) = c.split_once(':')?;
                let (button, xy) = match xy.strip_prefix('r') {
                    Some(rest) => (egui::PointerButton::Secondary, rest),
                    None => (egui::PointerButton::Primary, xy),
                };
                let (x, y) = xy.split_once(',')?;
                Some((t.trim().parse().ok()?, egui::pos2(x.trim().parse().ok()?, y.trim().parse().ok()?), button))
            })
            .collect();
        let typing = std::env::var("DKU_SNAPSHOT_TYPE")
            .unwrap_or_default()
            .split(';')
            .filter_map(|t| {
                let (at, text) = t.split_once(':')?;
                Some((at.trim().parse().ok()?, text.to_string()))
            })
            .collect();
        let keys = std::env::var("DKU_SNAPSHOT_KEYS")
            .unwrap_or_default()
            .split(';')
            .filter_map(|k| {
                let (t, combo) = k.split_once(':')?;
                let mut m = egui::Modifiers::NONE;
                let mut key = None;
                for part in combo.split('+') {
                    match part.trim() {
                        "Ctrl" => m.command = true,
                        "Shift" => m.shift = true,
                        "Alt" => m.alt = true,
                        name => key = egui::Key::from_name(name),
                    }
                }
                Some((t.trim().parse().ok()?, key?, m))
            })
            .collect();
        let pair = |xy: &str| {
            let (x, y) = xy.split_once(',')?;
            Some((x.trim().parse().ok()?, y.trim().parse().ok()?))
        };
        let wheel = std::env::var("DKU_SNAPSHOT_WHEEL")
            .unwrap_or_default()
            .split(';')
            .filter_map(|w| {
                let mut parts = w.splitn(3, ':');
                let t = parts.next()?.trim().parse().ok()?;
                let ((x, y), (dx, dy)) = (pair(parts.next()?)?, pair(parts.next()?)?);
                Some((t, egui::pos2(x, y), egui::vec2(dx, dy)))
            })
            .collect();
        let hold = std::env::var("DKU_SNAPSHOT_HOLD").ok().and_then(|s| s.parse().ok());
        Some(Snapshot { path: path.into(), at: Instant::now() + Duration::from_secs(wait), asked: false, start: Instant::now(), clicks, release: None, typing, keys, wheel, hold, held: None })
    }

    fn pending(&self) -> bool {
        !self.clicks.is_empty() || self.release.is_some() || !self.typing.is_empty() || !self.keys.is_empty() || !self.wheel.is_empty()
    }

    /// Puts the due clicks into the window's input, as a press then a release.
    pub fn input(&mut self, raw: &mut egui::RawInput) {
        use egui::Event;
        if let Some((t0, n)) = &mut self.held {
            *n += 1;
            raw.time = Some(*t0 + *n as f64 / 60.0);
        }
        if let Some((pos, button)) = self.release.take() {
            raw.events.push(Event::PointerButton { pos, button, pressed: false, modifiers: Default::default() });
        }
        let now = self.start.elapsed().as_secs_f32();
        if let Some(i) = self.typing.iter().position(|(t, _)| *t <= now) {
            let (_, text) = self.typing.remove(i);
            raw.events.push(Event::Text(text));
        }
        if let Some(i) = self.keys.iter().position(|(t, ..)| *t <= now) {
            let (_, key, modifiers) = self.keys.remove(i);
            let modifiers = egui::Modifiers { ctrl: modifiers.command, ..modifiers };
            raw.events.push(Event::Key { key, physical_key: None, pressed: true, repeat: false, modifiers });
        }
        if let Some(i) = self.wheel.iter().position(|(t, ..)| *t <= now) {
            let (_, pos, delta) = self.wheel.remove(i);
            raw.events.push(Event::PointerMoved(pos));
            raw.events.push(Event::MouseWheel { unit: egui::MouseWheelUnit::Point, delta, phase: egui::TouchPhase::Move, source: egui::MouseWheelSource::Unknown, modifiers: Default::default() });
        }
        if let Some(i) = self.clicks.iter().position(|(t, ..)| *t <= now) {
            let (_, pos, button) = self.clicks.remove(i);
            raw.events.push(Event::PointerMoved(pos));
            raw.events.push(Event::PointerButton { pos, button, pressed: true, modifiers: Default::default() });
            self.release = Some((pos, button));
        }
        if self.hold.is_some() && self.held.is_none() && !self.pending() {
            self.held = Some((raw.time.unwrap_or(0.0), 0));
        }
    }

    /// Asks for the picture when it is time; it is written when it comes.
    pub fn frame(&mut self, ctx: &egui::Context) {
        if self.asked {
            return;
        }
        if let Some(hold) = self.hold {
            if !self.held.is_some_and(|(_, n)| n as f64 / 60.0 >= hold) {
                ctx.request_repaint_after(Duration::from_millis(if self.held.is_some() { 0 } else { 50 }));
                return;
            }
        } else if Instant::now() < self.at || self.pending() {
            ctx.request_repaint_after(Duration::from_millis(50));
            return;
        }
        self.asked = true;
        let (path, done) = (self.path.clone(), ctx.clone());
        ctx.request_screenshot(move |img| {
            if let Err(e) = write_png(&path, img.width(), img.height(), img.as_raw()) {
                eprintln!("dku: capture non écrite : {e:#}");
            }
            done.send_viewport_cmd(egui::ViewportCommand::Close);
            done.request_repaint();
        });
    }
}

/// An RGBA image as the smallest valid PNG: one IDAT, no filtering.
fn write_png(path: &std::path::Path, w: usize, h: usize, rgba: &[u8]) -> anyhow::Result<()> {
    let mut raw = Vec::with_capacity((w * 4 + 1) * h);
    for row in rgba.chunks(w * 4) {
        raw.push(0);
        raw.extend_from_slice(row);
    }
    let mut z = flate2::write::ZlibEncoder::new(Vec::new(), flate2::Compression::fast());
    z.write_all(&raw)?;
    let mut ihdr = Vec::new();
    ihdr.extend_from_slice(&(w as u32).to_be_bytes());
    ihdr.extend_from_slice(&(h as u32).to_be_bytes());
    ihdr.extend_from_slice(&[8, 6, 0, 0, 0]);
    let mut out = b"\x89PNG\r\n\x1a\n".to_vec();
    for (kind, data) in [(b"IHDR", ihdr), (b"IDAT", z.finish()?), (b"IEND", vec![])] {
        out.extend_from_slice(&(data.len() as u32).to_be_bytes());
        let mut crc = flate2::Crc::new();
        crc.update(kind);
        crc.update(&data);
        out.extend_from_slice(kind);
        out.extend_from_slice(&data);
        out.extend_from_slice(&crc.sum().to_be_bytes());
    }
    std::fs::write(path, out)?;
    Ok(())
}
