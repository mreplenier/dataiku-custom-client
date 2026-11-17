//! `DKU_SNAPSHOT=out.png`: the window photographs itself once it has had a
//! few seconds to load, writes the PNG and closes. For checking what a screen
//! looks like where no screenshot tool may look at the desktop.

use std::io::Write;
use std::time::{Duration, Instant};

use eframe::egui;

pub(crate) struct Snapshot {
    path: std::path::PathBuf,
    at: Instant,
    asked: bool,
}

impl Snapshot {
    pub fn from_env() -> Option<Snapshot> {
        let path = std::env::var_os("DKU_SNAPSHOT")?;
        let wait = std::env::var("DKU_SNAPSHOT_AFTER").ok().and_then(|s| s.parse().ok()).unwrap_or(3);
        Some(Snapshot { path: path.into(), at: Instant::now() + Duration::from_secs(wait), asked: false })
    }

    /// Asks for the picture when it is time; it is written when it comes.
    pub fn frame(&mut self, ctx: &egui::Context) {
        if self.asked {
            return;
        }
        if Instant::now() < self.at {
            ctx.request_repaint_after(Duration::from_millis(100));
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
