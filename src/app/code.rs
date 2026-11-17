//! The code field: the editor's text, drawn as the page's `.editor-code`
//! draws it — JetBrains Mono 13 px on 1.55 lines, the gutter's numbers, the
//! tokens' colours — and edited in place. Only the lines in sight are laid
//! out; the font's fixed advance turns a column into a pixel and back.

use std::ops::Range;

use eframe::egui::{self, Align2, Color32, Event, Key, Pos2, Rect, Sense, Stroke, pos2};

use super::highlight::{self, Class, Token};
use super::theme::{Palette, mono};

const SIZE: f32 = 13.0;
const LINE: f32 = SIZE * 1.55;
const PAD_TOP: f32 = 12.0;
const PAD_RIGHT: f32 = 14.0;
const TAB: usize = 4;

pub struct CodeField {
    pub text: String,
    /// The caret and the other end of the selection, as byte offsets.
    caret: usize,
    anchor: usize,
    /// The column the caret goes back to on the lines it crosses.
    want_col: Option<usize>,
    scroll: egui::Vec2,
    undo: Vec<(String, usize, usize)>,
    redo: Vec<(String, usize, usize)>,
    /// When the last typing happened, to group it into one undo step.
    typed_at: f64,
    tokens: Option<(u64, Vec<Token>)>,
    pub read_only: bool,
    /// The caret moved or the text changed: scroll it into sight.
    follow: bool,
    /// Give the field the focus on its next frame, as the editor does on open.
    pub focus: bool,
    /// The lint's remarks on the text as it is.
    pub marks: Vec<Mark>,
    /// Where the text was drawn last: the code's left edge, a column's
    /// width, the field's top.
    geo: (f32, f32, f32),
    /// Where the pointer has rested since when, for the lint's card.
    hover: Option<(Pos2, f64)>,
}

/// A lint remark on some words: byte offsets, its level (0 info, 1 warn,
/// 2 error) and what the card says of it.
#[derive(Clone)]
pub struct Mark {
    pub from: usize,
    pub to: usize,
    pub level: u8,
    /// Trailing blanks: shown as a ground, not underlined.
    pub blank: bool,
    pub rule: String,
    pub message: String,
}

/// UTF-16 units of `text` to a byte offset, as the lint counts them.
pub fn byte_of_utf16(text: &str, units: usize) -> usize {
    let mut n = 0;
    for (i, ch) in text.char_indices() {
        if n >= units {
            return i;
        }
        n += ch.len_utf16();
    }
    text.len()
}

/// What the field did this frame.
#[derive(Default)]
pub struct Outcome {
    pub changed: bool,
    pub focused: bool,
    /// What was typed, when typing is what changed the text.
    pub typed: Option<String>,
    /// A character was deleted backwards.
    pub erased: bool,
    /// The caret was put somewhere by the mouse, or moved by a key.
    pub moved: bool,
}

impl CodeField {
    pub fn new(text: String, read_only: bool) -> CodeField {
        CodeField { text, caret: 0, anchor: 0, want_col: None, scroll: egui::Vec2::ZERO, undo: vec![], redo: vec![], typed_at: 0.0, tokens: None, read_only, follow: false, focus: true, marks: vec![], hover: None, geo: (0.0, 1.0, 0.0) }
    }

    fn line_starts(&self) -> Vec<usize> {
        std::iter::once(0).chain(self.text.match_indices('\n').map(|(i, _)| i + 1)).collect()
    }

    fn selection(&self) -> Range<usize> {
        self.caret.min(self.anchor)..self.caret.max(self.anchor)
    }

    /// The line holding byte `at`, and its start.
    fn line_of(starts: &[usize], at: usize) -> usize {
        starts.partition_point(|&s| s <= at) - 1
    }

    fn line_end(&self, starts: &[usize], line: usize) -> usize {
        starts.get(line + 1).map_or(self.text.len(), |s| s - 1)
    }

    /// The column a byte of a line sits at, tabs expanded.
    fn col_of(line: &str, byte: usize) -> usize {
        line[..byte.min(line.len())].chars().fold(0, |c, ch| if ch == '\t' { (c / TAB + 1) * TAB } else { c + 1 })
    }

    /// The byte of a line nearest to a column.
    fn byte_at(line: &str, col: usize) -> usize {
        let mut c = 0;
        for (i, ch) in line.char_indices() {
            let next = if ch == '\t' { (c / TAB + 1) * TAB } else { c + 1 };
            if col < next && col - c < next - col {
                return i;
            }
            if col < next {
                return i + ch.len_utf8();
            }
            c = next;
        }
        line.len()
    }

    fn token_list(&mut self, recipe_type: &str) -> &[Token] {
        use std::hash::{Hash, Hasher};
        let mut h = std::collections::hash_map::DefaultHasher::new();
        self.text.hash(&mut h);
        recipe_type.hash(&mut h);
        let key = h.finish();
        if self.tokens.as_ref().is_none_or(|(k, _)| *k != key) {
            self.tokens = Some((key, highlight::tokens(&self.text, recipe_type)));
        }
        &self.tokens.as_ref().unwrap().1
    }

    fn snapshot(&mut self) {
        self.undo.push((self.text.clone(), self.caret, self.anchor));
        if self.undo.len() > 500 {
            self.undo.remove(0);
        }
        self.redo.clear();
    }

    /// Replaces the selection with `s`. Typing within a second is one undo
    /// step; anything else is its own.
    fn insert(&mut self, s: &str, now: f64, typing: bool) {
        if self.read_only {
            return;
        }
        if !typing || now - self.typed_at > 1.0 || self.undo.is_empty() {
            self.snapshot();
        }
        self.typed_at = if typing { now } else { 0.0 };
        let r = self.selection();
        self.text.replace_range(r.clone(), s);
        self.marks.clear();
        self.caret = r.start + s.len();
        self.anchor = self.caret;
        self.want_col = None;
        self.follow = true;
    }

    pub fn caret(&self) -> usize {
        self.caret
    }

    /// The caret is alone, with no selection.
    pub fn collapsed(&self) -> bool {
        self.caret == self.anchor
    }

    /// Replaces `range` with `text`, as one step undo takes back, the caret
    /// after it.
    pub fn replace(&mut self, range: (usize, usize), text: &str) {
        self.anchor = range.0;
        self.caret = range.1;
        self.insert(text, 0.0, false);
    }

    /// Where byte `at` is drawn: the bottom-left of its line.
    pub fn screen_pos(&self, at: usize) -> Pos2 {
        let (left, cw, top) = self.geo;
        let starts = self.line_starts();
        let line = Self::line_of(&starts, at);
        let end = self.line_end(&starts, line);
        let col = Self::col_of(&self.text[starts[line]..end], at - starts[line]);
        pos2(left + col as f32 * cw - self.scroll.x, top + PAD_TOP + (line + 1) as f32 * LINE - self.scroll.y)
    }

    /// Replaces the whole text, as one step undo takes back.
    pub fn replace_all(&mut self, text: String) {
        self.snapshot();
        self.text = text;
        self.marks.clear();
        self.caret = self.caret.min(self.text.len());
        while !self.text.is_char_boundary(self.caret) {
            self.caret -= 1;
        }
        self.anchor = self.caret;
        self.follow = true;
    }

    fn prev_char(&self, at: usize) -> usize {
        self.text[..at].char_indices().next_back().map_or(0, |(i, _)| i)
    }

    fn next_char(&self, at: usize) -> usize {
        self.text[at..].chars().next().map_or(at, |c| at + c.len_utf8())
    }

    /// Where a word ends or starts, from `at`, as Ctrl+arrow moves.
    fn word_edge(&self, at: usize, forward: bool) -> usize {
        let is_word = |c: char| c.is_alphanumeric() || c == '_';
        if forward {
            let rest = &self.text[at..];
            let mut it = rest.char_indices().peekable();
            while let Some(&(_, c)) = it.peek() {
                if is_word(c) {
                    break;
                }
                it.next();
            }
            for (i, c) in it {
                if !is_word(c) {
                    return at + i;
                }
            }
            self.text.len()
        } else {
            // Back over what is not a word, then over the word.
            let head = &self.text[..at];
            let mut chars = head.char_indices().rev().skip_while(|(_, c)| !is_word(*c)).peekable();
            let mut start = chars.peek().map_or(0, |(i, _)| *i);
            for (i, c) in chars {
                if !is_word(c) {
                    break;
                }
                start = i;
            }
            start
        }
    }

    fn move_to(&mut self, at: usize, extend: bool) {
        self.caret = at;
        if !extend {
            self.anchor = at;
        }
        self.follow = true;
    }

    /// Draws the field in `rect` and takes the keys while it has the focus.
    pub fn ui(&mut self, ui: &mut egui::Ui, p: &Palette, rect: Rect, recipe_type: &str) -> Outcome {
        let id = ui.make_persistent_id("code-field");
        let resp = ui.interact(rect, id, Sense::click_and_drag());
        let focused = ui.memory(|m| m.has_focus(id));
        if resp.clicked() || resp.drag_started() || std::mem::take(&mut self.focus) {
            ui.memory_mut(|m| m.request_focus(id));
        }
        if focused {
            // Tab and the arrows are the field's, not focus moves.
            ui.memory_mut(|m| m.set_focus_lock_filter(id, egui::EventFilter { tab: true, horizontal_arrows: true, vertical_arrows: true, escape: false }));
        }
        let painter = ui.painter_at(rect);
        let font = mono(SIZE, 400);
        let cw = painter.layout_no_wrap("0".into(), font.clone(), p.text).size().x;
        let starts = self.line_starts();
        let digits = starts.len().to_string().len();
        let gut_w = digits as f32 * cw + 20.0;
        let code_left = rect.left() + digits as f32 * cw + 26.0;
        let now = ui.input(|i| i.time);
        self.geo = (code_left, cw, rect.top());
        let mut out = Outcome { focused, ..Default::default() };

        // The mouse: a click puts the caret, a drag selects, a double click
        // takes the word, Shift extends.
        let to_byte = |pos: Pos2, scroll: egui::Vec2, text: &str, starts: &[usize]| {
            let line = (((pos.y - rect.top() - PAD_TOP + scroll.y) / LINE).floor().max(0.0) as usize).min(starts.len() - 1);
            let col = ((pos.x - code_left + scroll.x) / cw).round().max(0.0) as usize;
            let end = starts.get(line + 1).map_or(text.len(), |s| s - 1);
            starts[line] + Self::byte_at(&text[starts[line]..end], col)
        };
        if let Some(pos) = resp.interact_pointer_pos() {
            let shift = ui.input(|i| i.modifiers.shift);
            let at = to_byte(pos, self.scroll, &self.text, &starts);
            if resp.double_clicked() {
                self.anchor = self.word_edge(self.next_char(at).min(self.text.len()), false).min(at);
                self.caret = self.word_edge(at, true);
            } else if resp.drag_started() || resp.clicked() {
                self.move_to(at, shift);
                out.moved = true;
            } else if resp.dragged() {
                self.caret = at;
                self.follow = true;
            }
            self.want_col = None;
        }
        if resp.hovered() {
            ui.ctx().set_cursor_icon(egui::CursorIcon::Text);
            let (dx, dy) = ui.input(|i| (i.smooth_scroll_delta.x, i.smooth_scroll_delta.y));
            self.scroll.x = (self.scroll.x - dx).max(0.0);
            self.scroll.y = (self.scroll.y - dy).max(0.0);
        }

        if focused {
            let caret = self.caret;
            self.keys(ui, now, &mut out);
            out.moved |= !out.changed && self.caret != caret;
        }

        // Within the text's extent, and the caret in sight after a move.
        let starts = self.line_starts();
        let view_h = rect.height() - PAD_TOP;
        let max_y = (starts.len() as f32 * LINE + PAD_TOP * 2.0 - rect.height()).max(0.0);
        if self.follow {
            let line = Self::line_of(&starts, self.caret);
            let y = line as f32 * LINE;
            if y < self.scroll.y {
                self.scroll.y = y;
            } else if y + LINE > self.scroll.y + view_h - PAD_TOP {
                self.scroll.y = y + LINE - view_h + PAD_TOP;
            }
            let end = self.line_end(&starts, line);
            let x = Self::col_of(&self.text[starts[line]..end], self.caret - starts[line]) as f32 * cw;
            let view_w = rect.right() - code_left - PAD_RIGHT;
            if x < self.scroll.x {
                self.scroll.x = (x - view_w / 3.0).max(0.0);
            } else if x > self.scroll.x + view_w {
                self.scroll.x = x - view_w * 2.0 / 3.0;
            }
            self.follow = false;
        }
        self.scroll.y = self.scroll.y.clamp(0.0, max_y);

        // What is in sight, line by line.
        let first = (self.scroll.y / LINE).floor() as usize;
        let shown = (rect.height() / LINE).ceil() as usize + 1;
        let caret_line = Self::line_of(&starts, self.caret);
        let sel = self.selection();
        let tokens = self.token_list(recipe_type).to_vec();
        let code_clip = painter.with_clip_rect(Rect::from_min_max(pos2(code_left, rect.top()), rect.max));
        let mut tk = tokens.partition_point(|t| t.end <= starts.get(first).copied().unwrap_or(0));
        for line in first..(first + shown).min(starts.len()) {
            let (ls, le) = (starts[line], self.line_end(&starts, line));
            let y = rect.top() + PAD_TOP + line as f32 * LINE - self.scroll.y;
            // The gutter: numbers right-aligned 8 px from its edge.
            // `.lint-*`: the line's worst remark colours its number.
            let worst = self.marks.iter().filter(|m| m.from < le.max(ls + 1) && m.to >= ls).map(|m| m.level).max();
            let num_color = match worst {
                Some(2) => p.danger,
                Some(1) => p.warn,
                Some(_) => p.text_dim,
                None if line == caret_line && focused => p.text,
                None => p.text_faint,
            };
            painter.text(pos2(rect.left() + gut_w - 8.0, y + LINE / 2.0), Align2::RIGHT_CENTER, (line + 1).to_string(), font.clone(), num_color);
            let text = &self.text[ls..le];
            // The selection on this line.
            if sel.start < sel.end && sel.start <= le && sel.end >= ls {
                let a = Self::col_of(text, sel.start.max(ls) - ls) as f32;
                let b = Self::col_of(text, sel.end.min(le) - ls) as f32 + if sel.end > le { 0.6 } else { 0.0 };
                let r = Rect::from_min_max(pos2(code_left + a * cw - self.scroll.x, y), pos2(code_left + b * cw - self.scroll.x, y + LINE));
                code_clip.rect_filled(r, 0.0, p.accent.gamma_multiply(if p.dark { 0.34 } else { 0.24 }));
            }
            // The line's tokens, tabs expanded.
            let mut job = egui::text::LayoutJob::default();
            while tk < tokens.len() && tokens[tk].start < le {
                let t = tokens[tk];
                let (a, b) = (t.start.max(ls), t.end.min(le));
                if a < b {
                    let piece = self.text[a..b].replace('\t', &" ".repeat(TAB));
                    append_token(&mut job, &piece, t.class, p);
                }
                if t.end > le {
                    break;
                }
                tk += 1;
            }
            let galley = painter.layout_job(job);
            let base = y + (LINE - galley.size().y) / 2.0;
            // `.editor-lint`: the remarks' words, wavy, 3 px under the text.
            for m in self.marks.iter().filter(|m| m.from < le && m.to > ls) {
                let a = code_left + Self::col_of(text, m.from.max(ls) - ls) as f32 * cw - self.scroll.x;
                let b = code_left + Self::col_of(text, m.to.min(le) - ls) as f32 * cw - self.scroll.x;
                if m.blank {
                    code_clip.rect_filled(Rect::from_min_max(pos2(a, y + 1.0), pos2(b, y + LINE - 1.0)), 0.0, p.text_dim.gamma_multiply(0.22));
                    continue;
                }
                let (color, width) = match m.level {
                    2 => (p.danger, 1.5),
                    1 => (p.warn, 1.0),
                    _ => (p.text_dim, 1.0),
                };
                let uy = base + galley.size().y - 2.0 + 3.0;
                let pts: Vec<Pos2> = (0..=((b - a) / 2.0).ceil() as usize).map(|k| pos2(a + k as f32 * 2.0, uy + if k % 2 == 0 { 0.0 } else { 1.5 })).collect();
                code_clip.add(egui::Shape::line(pts, Stroke::new(width, color)));
            }
            code_clip.galley(pos2(code_left - self.scroll.x, base), galley, p.text);
            // The caret, accent, blinking while the field has the focus.
            if focused && line == caret_line && ((now * 1000.0) as u64 / 530) % 2 == 0 {
                let x = code_left + Self::col_of(text, self.caret - ls) as f32 * cw - self.scroll.x;
                code_clip.vline(x, (y + 2.0)..=(y + LINE - 2.0), Stroke::new(1.5, p.accent));
            }
        }
        self.card(ui, p, rect, code_left, cw, &starts, focused, now);
        if focused {
            ui.ctx().request_repaint_after(std::time::Duration::from_millis(530));
        }
        out
    }

    /// `.lint-tip`: what the remarks under the pointer, resting 280 ms, or
    /// under the caret after half a second without typing, say.
    #[allow(clippy::too_many_arguments)]
    fn card(&mut self, ui: &egui::Ui, p: &Palette, rect: Rect, code_left: f32, cw: f32, starts: &[usize], focused: bool, now: f64) {
        if self.marks.is_empty() {
            return;
        }
        let byte_at = |pos: Pos2| {
            let line = ((pos.y - rect.top() - PAD_TOP + self.scroll.y) / LINE).floor();
            if line < 0.0 || line as usize >= starts.len() {
                return None;
            }
            let line = line as usize;
            let end = starts.get(line + 1).map_or(self.text.len(), |s| s - 1);
            let col = ((pos.x - code_left + self.scroll.x) / cw).floor().max(0.0) as usize;
            Some(starts[line] + Self::byte_at(&self.text[starts[line]..end], col))
        };
        let pointer = ui.input(|i| i.pointer.hover_pos()).filter(|p| rect.contains(*p));
        self.hover = match (pointer, self.hover) {
            (Some(at), Some((was, since))) if at.distance(was) < 2.0 => Some((was, since)),
            (Some(at), _) => Some((at, now)),
            (None, _) => None,
        };
        let under_pointer = self.hover.filter(|(_, since)| now - since >= 0.28).and_then(|(at, _)| byte_at(at));
        let at = match under_pointer {
            Some(b) if self.marks.iter().any(|m| m.from <= b && b < m.to) => b,
            _ if focused && self.caret == self.anchor && now - self.typed_at >= 0.5 => self.caret,
            _ => {
                if self.hover.is_some() {
                    ui.ctx().request_repaint_after(std::time::Duration::from_millis(300));
                }
                return;
            }
        };
        let mut on: Vec<&Mark> = self.marks.iter().filter(|m| m.from <= at && at <= m.to).collect();
        if on.is_empty() {
            return;
        }
        on.sort_by_key(|m| std::cmp::Reverse(m.level));
        // Under the marked words, from where they start.
        let from = on.iter().map(|m| m.from).min().unwrap_or(at);
        let line = Self::line_of(starts, from);
        let end = self.line_end(starts, line);
        let x = code_left + Self::col_of(&self.text[starts[line]..end], from - starts[line]) as f32 * cw - self.scroll.x;
        let anchor = pos2(x, rect.top() + PAD_TOP + line as f32 * LINE - self.scroll.y + LINE);
        let layer = egui::LayerId::new(egui::Order::Tooltip, ui.scope_id().with("lint-tip"));
        let painter = ui.ctx().layer_painter(layer);
        let max_w = 420.0f32.min(ui.ctx().content_rect().width() - 16.0) - 8.0 - 14.0;
        let items: Vec<(std::sync::Arc<egui::Galley>, std::sync::Arc<egui::Galley>)> = on
            .iter()
            .map(|m| {
                let rc = match m.level {
                    2 => p.danger,
                    1 => p.warn,
                    _ => p.text_faint,
                };
                (painter.layout(m.rule.clone(), mono(11.0, 400), rc, max_w), painter.layout(m.message.clone(), super::theme::sans(12.0, 400), p.text_dim, max_w))
            })
            .collect();
        let w = items.iter().map(|(r, m)| r.size().x.max(m.size().x)).fold(0.0, f32::max) + 14.0 + 8.0;
        let h: f32 = items.iter().map(|(r, m)| 4.0 + r.size().y + 1.0 + m.size().y + 4.0).sum::<f32>() + 8.0 + (items.len() - 1) as f32;
        let screen = ui.ctx().content_rect();
        let left = anchor.x.clamp(8.0, screen.right() - w - 8.0);
        let top = if anchor.y + 6.0 + h > screen.bottom() - 8.0 { anchor.y - LINE - h - 6.0 } else { anchor.y + 6.0 };
        let card = Rect::from_min_size(pos2(left, top), egui::vec2(w, h));
        painter.extend(super::kit::surface(card, super::kit::RADIUS, p));
        painter.rect_filled(card.shrink(1.0), super::kit::RADIUS - 1.0, p.bg_elevated);
        painter.rect_stroke(card, super::kit::RADIUS, Stroke::new(1.0, p.border_strong), egui::StrokeKind::Inside);
        let mut y = card.top() + 4.0;
        for (k, (rule, msg)) in items.into_iter().enumerate() {
            if k > 0 {
                painter.hline(card.x_range(), y, Stroke::new(1.0, p.border));
                y += 1.0;
            }
            y += 4.0;
            let rh = rule.size().y;
            painter.galley(pos2(card.left() + 4.0 + 7.0, y), rule, p.text_faint);
            y += rh + 1.0;
            let mh = msg.size().y;
            painter.galley(pos2(card.left() + 4.0 + 7.0, y), msg, p.text_dim);
            y += mh + 4.0;
        }
    }

    /// The keys of a focused field. Answers whether the text changed.
    fn keys(&mut self, ui: &mut egui::Ui, now: f64, out: &mut Outcome) {
        let events = ui.input(|i| i.events.clone());
        let mut changed = false;
        for e in events {
            match e {
                Event::Text(t) if !t.is_empty() => {
                    self.insert(&t, now, true);
                    out.typed = Some(t);
                    changed = true;
                }
                Event::Paste(t) => {
                    self.insert(&t.replace("\r\n", "\n"), now, false);
                    changed = true;
                }
                Event::Copy | Event::Cut => {
                    let r = self.selection();
                    if !r.is_empty() {
                        ui.ctx().copy_text(self.text[r].to_string());
                        if matches!(e, Event::Cut) {
                            self.insert("", now, false);
                            changed = true;
                        }
                    }
                }
                Event::Key { key, pressed: true, modifiers: m, .. } => {
                    let c = self.key(key, m, now);
                    if c {
                        out.typed = None;
                        out.erased = key == Key::Backspace;
                    }
                    changed |= c;
                }
                _ => {}
            }
        }
        out.changed |= changed;
    }

    fn key(&mut self, key: Key, m: egui::Modifiers, now: f64) -> bool {
        let starts = self.line_starts();
        let line = Self::line_of(&starts, self.caret);
        let (ls, le) = (starts[line], self.line_end(&starts, line));
        let shift = m.shift;
        let vertical = |s: &mut Self, to: isize| {
            let col = s.want_col.unwrap_or_else(|| Self::col_of(&s.text[ls..le], s.caret - ls));
            let target = (line as isize + to).clamp(0, starts.len() as isize - 1) as usize;
            let end = s.line_end(&starts, target);
            let at = starts[target] + Self::byte_at(&s.text[starts[target]..end], col);
            s.move_to(at, shift);
            s.want_col = Some(col);
        };
        match key {
            Key::ArrowLeft => {
                let sel = self.selection();
                let at = if !shift && !sel.is_empty() {
                    sel.start
                } else if m.command {
                    self.word_edge(self.caret, false)
                } else {
                    self.prev_char(self.caret)
                };
                self.move_to(at, shift);
                self.want_col = None;
            }
            Key::ArrowRight => {
                let sel = self.selection();
                let at = if !shift && !sel.is_empty() {
                    sel.end
                } else if m.command {
                    self.word_edge(self.caret, true)
                } else {
                    self.next_char(self.caret)
                };
                self.move_to(at, shift);
                self.want_col = None;
            }
            Key::ArrowUp => vertical(self, -1),
            Key::ArrowDown => vertical(self, 1),
            Key::PageUp => vertical(self, -30),
            Key::PageDown => vertical(self, 30),
            Key::Home => {
                // To the line's first non-blank, then to its very start.
                let indent = ls + self.text[ls..le].len() - self.text[ls..le].trim_start().len();
                let at = if m.command { 0 } else if self.caret == indent { ls } else { indent };
                self.move_to(at, shift);
                self.want_col = None;
            }
            Key::End => {
                let at = if m.command { self.text.len() } else { le };
                self.move_to(at, shift);
                self.want_col = None;
            }
            Key::A if m.command => {
                self.anchor = 0;
                self.caret = self.text.len();
            }
            Key::Z if m.command && !shift => {
                if let Some((t, c, a)) = self.undo.pop() {
                    self.redo.push((std::mem::replace(&mut self.text, t), self.caret, self.anchor));
                    self.marks.clear();
                    (self.caret, self.anchor) = (c, a);
                    self.follow = true;
                    return true;
                }
            }
            Key::Y | Key::Z if m.command => {
                if let Some((t, c, a)) = self.redo.pop() {
                    self.undo.push((std::mem::replace(&mut self.text, t), self.caret, self.anchor));
                    self.marks.clear();
                    (self.caret, self.anchor) = (c, a);
                    self.follow = true;
                    return true;
                }
            }
            _ if self.read_only => {}
            Key::Backspace => {
                if self.selection().is_empty() {
                    self.anchor = if m.command { self.word_edge(self.caret, false) } else { self.prev_char(self.caret) };
                }
                self.insert("", now, true);
                return true;
            }
            Key::Delete => {
                if self.selection().is_empty() {
                    self.anchor = if m.command { self.word_edge(self.caret, true) } else { self.next_char(self.caret) };
                }
                self.insert("", now, true);
                return true;
            }
            Key::Enter if !m.command => {
                // The new line keeps the indentation of the one it leaves.
                let indent: String = self.text[ls..le].chars().take_while(|c| *c == ' ' || *c == '\t').collect();
                self.insert(&format!("\n{indent}"), now, false);
                return true;
            }
            Key::Tab if !m.command => {
                self.insert(&" ".repeat(TAB - Self::col_of(&self.text[ls..le], self.caret - ls) % TAB), now, false);
                return true;
            }
            _ => {}
        }
        false
    }
}

/// A token's colour and weight, as `.tok-*` has them, the `${…}` in a SQL
/// string or name in the accent.
fn append_token(job: &mut egui::text::LayoutJob, text: &str, class: Class, p: &Palette) {
    let fmt = |color: Color32, weight: u16, italics: bool| egui::TextFormat { font_id: mono(SIZE, weight), color, italics, ..Default::default() };
    let f = match class {
        Class::Plain => fmt(p.text, 400, false),
        Class::Comment => fmt(p.syn_comment, 400, true),
        Class::String | Class::Ident => {
            // `VAR_INSIDE`, inside the string.
            let mut rest = text;
            while let Some(a) = rest.find("${") {
                match rest[a..].find('}').filter(|b| !rest[a + 2..a + b].contains(['{', '\n'])) {
                    Some(b) => {
                        job.append(&rest[..a], 0.0, fmt(p.syn_string, 400, false));
                        job.append(&rest[a..a + b + 1], 0.0, fmt(p.accent, 550, false));
                        rest = &rest[a + b + 1..];
                    }
                    None => break,
                }
            }
            job.append(rest, 0.0, fmt(p.syn_string, 400, false));
            return;
        }
        Class::Keyword => fmt(p.syn_keyword, 550, false),
        Class::Number => fmt(p.syn_number, 400, false),
        Class::Func | Class::Decorator => fmt(p.syn_func, 400, false),
        Class::Var => fmt(p.accent, 550, false),
        Class::Bracket(Some(0)) => fmt(p.text_dim, 400, false),
        Class::Bracket(Some(1)) => fmt(p.accent, 400, false),
        Class::Bracket(Some(_)) => fmt(p.syn_func, 400, false),
        Class::Bracket(None) => egui::TextFormat { underline: Stroke::new(1.0, p.danger), ..fmt(p.danger, 400, false) },
    };
    job.append(text, 0.0, f);
}
