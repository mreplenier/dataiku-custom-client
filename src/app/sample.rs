//! Rows on screen, as sample.js draws them: what they are and how many, a
//! table whose header and row numbers stay put while it scrolls both ways,
//! each column's shape on the rows read under its name, then the notes.
//! One table for a query's result and, later, a dataset's first lines.

use eframe::egui::{self, Align2, Color32, Rect, Stroke, Vec2, pos2, vec2};

use super::theme::{Palette, mono, sans};
use crate::dss::data::DataSample;
use crate::dss::sampleprofile::ColumnProfile;

/// `.smp td`: 4 px, a 12 px line 1.45 apart, 4 px and its border.
const LINE: f32 = 12.0 * 1.45;
/// `.smp-type` and `.smp-fig`: 11 px, 1.45 apart.
const SMALL: f32 = 11.0 * 1.45;
/// `max-width` of a cell's content.
const CELL_MAX: f32 = 360.0;

#[derive(Default)]
pub struct Sample {
    scroll: Vec2,
}

/// `colName`: a name in the case the settings ask, unless it is quoted.
pub fn col_name(name: &str, case: &str) -> String {
    if name.contains(['"', '`', '[']) {
        return name.into();
    }
    match case {
        "upper" => name.to_uppercase(),
        "lower" => name.to_lowercase(),
        _ => name.into(),
    }
}

impl Sample {
    /// `sampleHTML` over `area`: `head` is where the rows came from.
    pub fn ui(&mut self, ui: &mut egui::Ui, painter: &egui::Painter, p: &Palette, area: Rect, s: &DataSample, head: &str, case: &str) {
        let (left, w) = (area.left(), area.width());
        let n = s.rows.len();
        let count = match n {
            0 => "Aucune ligne".to_string(),
            _ => format!("{n} ligne{}{}", if n > 1 { "s" } else { "" }, if s.more { ", et d'autres après" } else { "" }),
        };
        let top = [head, &count].iter().filter(|t| !t.is_empty()).copied().collect::<Vec<_>>().join(" · ");

        // `.smp-head`: at least 34 px, its words wrapping.
        let g = wrapped(painter, top, sans(12.0, 400), p.text_dim, w - 28.0, LINE);
        let head_h = (8.0 + g.size().y).max(34.0);
        painter.galley(pos2(left + 14.0, area.top() + (head_h - g.size().y) / 2.0), g, p.text_dim);
        painter.hline(area.x_range(), area.top() + head_h + 0.5, Stroke::new(1.0, p.border));
        let y = area.top() + head_h + 1.0;

        // `.smp-notes`, at the bottom: the table takes what is left between.
        let notes: Vec<_> = s.notes.iter().map(|t| wrapped(painter, t.clone(), sans(12.0, 400), p.text_faint, w - 42.0, LINE)).collect();
        let notes_h = if notes.is_empty() { 0.0 } else { 1.0 + 8.0 + notes.iter().map(|g| g.size().y).sum::<f32>() + 10.0 };
        if !notes.is_empty() {
            let mut ny = area.bottom() - notes_h;
            painter.hline(area.x_range(), ny + 0.5, Stroke::new(1.0, p.border));
            ny += 1.0 + 8.0;
            for g in notes {
                painter.text(pos2(left + 21.0, ny + LINE / 2.0), Align2::CENTER_CENTER, "•", sans(12.0, 400), p.text_faint);
                let gh = g.size().y;
                painter.galley(pos2(left + 28.0, ny), g, p.text_faint);
                ny += gh;
            }
        }
        if s.columns.is_empty() {
            return;
        }
        let table = Rect::from_min_max(pos2(left, y), pos2(area.right(), area.bottom() - notes_h));
        self.table(ui, painter, p, table, s, case);
    }

    fn table(&mut self, ui: &mut egui::Ui, painter: &egui::Painter, p: &Palette, view: Rect, s: &DataSample, case: &str) {
        let n = s.rows.len();
        let cw = painter.layout_no_wrap("0".into(), mono(12.0, 400), p.text).size().x;
        let names: Vec<String> = s.columns.iter().map(|c| col_name(&c.name, case)).collect();
        let figs: Vec<Option<String>> = (0..s.columns.len()).map(|j| s.profiles.get(j).filter(|_| n > 0).map(|pr| figure(pr, n))).collect();
        let lines_of = |v: &str| v.split('\n').count().max(1);

        // Each column as wide as its widest content, the header's included,
        // at least 72 and a cell at most 360, with 10 px either side.
        let widths: Vec<f32> = s
            .columns
            .iter()
            .enumerate()
            .map(|(j, c)| {
                let text_w = |t: &str, f: egui::FontId| painter.layout_no_wrap(t.into(), f, p.text).size().x;
                let mut cw_max = text_w(&names[j], sans(12.0, 550)).max(72.0);
                if !c.r#type.is_empty() {
                    cw_max = cw_max.max(text_w(&c.r#type, sans(11.0, 450)));
                }
                if let Some(f) = &figs[j] {
                    // `tabular-nums`: every digit as wide as the widest.
                    cw_max = cw_max.max(text_w(&f.replace(|c: char| c.is_ascii_digit(), "0"), sans(11.0, 450)));
                }
                let widest = s.rows.iter().map(|r| r.get(j).map_or(0, |v| v.split('\n').map(|l| l.chars().count()).max().unwrap_or(0))).max().unwrap_or(0);
                cw_max.max((widest as f32 * cw).min(CELL_MAX)) + 20.0
            })
            .collect();
        let num_w = painter.layout_no_wrap(n.max(1).to_string(), sans(11.0, 400), p.text).size().x + 20.0;
        let header_h = 4.0 + LINE + if s.columns.iter().any(|c| !c.r#type.is_empty()) { SMALL } else { 0.0 } + if figs.iter().any(Option::is_some) { 4.0 + 14.0 + 2.0 + SMALL } else { 0.0 } + 4.0 + 1.0;
        let heights: Vec<f32> = s.rows.iter().map(|r| 8.0 + LINE * r.iter().map(|v| lines_of(v)).max().unwrap_or(1) as f32 + 1.0).collect();
        let content = vec2(num_w + widths.iter().sum::<f32>(), header_h + heights.iter().sum::<f32>());

        if ui.rect_contains_pointer(view) {
            self.scroll -= ui.input(|i| i.smooth_scroll_delta);
        }
        self.scroll.x = self.scroll.x.clamp(0.0, (content.x - view.width()).max(0.0));
        self.scroll.y = self.scroll.y.clamp(0.0, (content.y - view.height()).max(0.0));
        let (sx, sy) = (self.scroll.x, self.scroll.y);
        let hover = ui.input(|i| i.pointer.hover_pos()).filter(|at| view.contains(*at));

        let body = Rect::from_min_max(pos2(view.left() + num_w, view.top() + header_h), view.max);
        let cells = painter.with_clip_rect(body.intersect(painter.clip_rect()));
        let nums = painter.with_clip_rect(Rect::from_min_max(pos2(view.left(), body.top()), pos2(view.left() + num_w, view.bottom())).intersect(painter.clip_rect()));
        let heads = painter.with_clip_rect(Rect::from_min_max(pos2(body.left(), view.top()), pos2(view.right(), body.top())).intersect(painter.clip_rect()));
        let cut: std::collections::HashSet<[usize; 2]> = s.cut.iter().copied().collect();

        // The rows, then the numbers over their left, then the header over
        // their top: each stays while the rest passes under it.
        nums.rect_filled(nums.clip_rect(), 0.0, p.bg_panel);
        let mut y = body.top() - sy;
        for (i, (r, h)) in s.rows.iter().zip(&heights).enumerate() {
            let row = Rect::from_min_size(pos2(view.left(), y), vec2(content.x.max(view.width()), *h));
            y += h;
            if row.bottom() < body.top() || row.top() > body.bottom() {
                continue;
            }
            let mut x = body.left() - sx;
            for (j, c) in s.columns.iter().enumerate() {
                let cell = Rect::from_min_size(pos2(x, row.top()), vec2(widths[j], *h));
                x += widths[j];
                if cell.right() < body.left() || cell.left() > body.right() {
                    continue;
                }
                let v = r.get(j).map_or("", String::as_str);
                if hover.is_some_and(|at| cell.contains(at) && body.contains(at)) {
                    cells.rect_filled(cell, 0.0, p.bg_hover);
                } else if v.is_empty() {
                    cells.rect_filled(cell, 0.0, p.text_faint.gamma_multiply(0.07));
                }
                cells.hline(cell.x_range(), cell.bottom() - 0.5, Stroke::new(1.0, p.border));
                let ink = if cut.contains(&[i, j]) { p.text_dim } else { p.text };
                for (k, line) in v.split('\n').enumerate() {
                    let line = clip_chars(line, (CELL_MAX / cw) as usize);
                    let ly = cell.top() + 4.0 + k as f32 * LINE + LINE / 2.0;
                    if c.numeric {
                        cells.text(pos2(cell.right() - 10.0, ly), Align2::RIGHT_CENTER, line, mono(12.0, 400), ink);
                    } else {
                        cells.text(pos2(cell.left() + 10.0, ly), Align2::LEFT_CENTER, line, mono(12.0, 400), ink);
                    }
                }
            }
            let nr = Rect::from_min_size(row.min, vec2(num_w, *h));
            nums.hline(nr.x_range(), nr.bottom() - 0.5, Stroke::new(1.0, p.border));
            nums.text(pos2(nr.right() - 10.0, nr.top() + 4.0 + SMALL / 2.0), Align2::RIGHT_CENTER, (i + 1).to_string(), sans(11.0, 400), p.text_faint);
        }

        let header = Rect::from_min_size(view.min, vec2(view.width(), header_h));
        heads.rect_filled(header, 0.0, p.bg_elevated);
        let mut x = body.left() - sx;
        for (j, c) in s.columns.iter().enumerate() {
            let th = Rect::from_min_size(pos2(x, view.top()), vec2(widths[j], header_h));
            x += widths[j];
            if th.right() < body.left() || th.left() > view.right() {
                continue;
            }
            if hover.is_some_and(|at| th.contains(at) && at.x >= body.left()) {
                heads.rect_filled(th, 0.0, p.bg_hover);
            }
            heads.hline(th.x_range(), th.bottom() - 0.5, Stroke::new(1.0, p.border));
            let (ax, align) = if c.numeric { (th.right() - 10.0, Align2::RIGHT_CENTER) } else { (th.left() + 10.0, Align2::LEFT_CENTER) };
            let mut ty = th.top() + 4.0;
            heads.text(pos2(ax, ty + LINE / 2.0), align, &names[j], sans(12.0, 550), p.text);
            ty += LINE;
            if !c.r#type.is_empty() {
                heads.text(pos2(ax, ty + SMALL / 2.0), align, &c.r#type, sans(11.0, 450), p.text_faint);
                ty += SMALL;
            }
            if let (Some(fig), Some(pr)) = (&figs[j], s.profiles.get(j)) {
                ty += 4.0;
                let gx = if c.numeric { ax - 48.0 } else { ax };
                if pr.empty < n {
                    graph(&heads, p, pos2(gx, ty), pr, n);
                }
                ty += 14.0 + 2.0;
                heads.text(pos2(ax, ty + SMALL / 2.0), align, fig, sans(11.0, 450), p.text_faint);
            }
        }
        let corner = Rect::from_min_size(view.min, vec2(num_w, header_h));
        painter.rect_filled(corner, 0.0, p.bg_elevated);
        painter.hline(corner.x_range(), corner.bottom() - 0.5, Stroke::new(1.0, p.border));
    }
}

/// `profileHTML`'s figure: the one that matters most about the column.
fn figure(pr: &ColumnProfile, n: usize) -> String {
    let plural = |k: usize| if k > 1 { "s" } else { "" };
    let mut fig = if pr.empty == n {
        "toujours vide".to_string()
    } else if !pr.bins.is_empty() {
        format!("{} … {}", pr.min, pr.max)
    } else if pr.unique {
        "toutes différentes".into()
    } else {
        format!("{} valeur{}", pr.distinct, plural(pr.distinct))
    };
    if pr.empty > 0 && pr.empty < n {
        fig += &format!(" · {} vide{}", pr.empty, plural(pr.empty));
    }
    fig
}

/// `.smp-hist` for a number, 48 by 14; `.smp-bar` otherwise, the share of
/// the most frequent values then of the empty ones, in a 5 px pill.
fn graph(painter: &egui::Painter, p: &Palette, at: egui::Pos2, pr: &ColumnProfile, n: usize) {
    if !pr.bins.is_empty() {
        let peak = pr.bins.iter().copied().max().unwrap_or(1).max(1) as f32;
        let k = pr.bins.len() as f32;
        let bw = (48.0 - (k - 1.0)) / k;
        for (i, b) in pr.bins.iter().enumerate() {
            if *b == 0 {
                continue;
            }
            let h = 14.0 * (((*b as f32 / peak) * 100.0).round().max(8.0) / 100.0);
            let r = Rect::from_min_max(pos2(at.x + i as f32 * (bw + 1.0), at.y + 14.0 - h), pos2(at.x + i as f32 * (bw + 1.0) + bw, at.y + 14.0));
            painter.rect_filled(r, egui::CornerRadius { nw: 1, ne: 1, sw: 0, se: 0 }, p.accent.gamma_multiply(0.7));
        }
        return;
    }
    let bar = Rect::from_min_size(at + vec2(0.0, 5.0), vec2(48.0, 5.0));
    painter.rect_filled(bar, 2.5, p.bg_active);
    let shades = [1.0, 0.65, 0.4];
    let mut x = bar.left();
    let mut parts: Vec<(f32, f32, Color32)> = vec![];
    for (k, t) in pr.top.iter().enumerate() {
        let w = 48.0 * t.count as f32 / n as f32;
        parts.push((x, w, p.accent.gamma_multiply(shades[k.min(2)])));
        x += w;
    }
    if pr.empty > 0 {
        let w = 48.0 * pr.empty as f32 / n as f32;
        parts.push((bar.right() - w, w, p.text_faint));
    }
    for (x, w, c) in parts {
        let r = Rect::from_min_size(pos2(x, bar.top()), vec2(w, 5.0));
        // The pill's rounding, where a part reaches its ends.
        painter.rect_filled(r, rounding(r, bar), c);
    }
}

fn rounding(r: Rect, bar: Rect) -> egui::CornerRadius {
    let (l, rt) = ((r.left() - bar.left()).abs() < 0.5, (r.right() - bar.right()).abs() < 0.5);
    let c = |on: bool| if on { 3 } else { 0 };
    egui::CornerRadius { nw: c(l), sw: c(l), ne: c(rt), se: c(rt) }
}

/// A cell's text cut where its 360 px end, as `text-overflow: ellipsis`.
fn clip_chars(t: &str, max: usize) -> String {
    if t.chars().count() <= max {
        return t.into();
    }
    t.chars().take(max.saturating_sub(1)).chain(['…']).collect()
}

pub fn wrapped(painter: &egui::Painter, text: String, font: egui::FontId, color: Color32, w: f32, line: f32) -> std::sync::Arc<egui::Galley> {
    let mut job = egui::text::LayoutJob::single_section(text, egui::TextFormat { font_id: font, color, line_height: Some(line), ..Default::default() });
    job.wrap.max_width = w;
    painter.layout_job(job)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn names_take_the_case_unless_quoted() {
        assert_eq!(col_name("code_Tarif", "upper"), "CODE_TARIF");
        assert_eq!(col_name("\"Code\"", "lower"), "\"Code\"");
        assert_eq!(col_name("Code", ""), "Code");
    }
}
