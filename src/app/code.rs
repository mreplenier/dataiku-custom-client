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
}

/// What the field did this frame.
#[derive(Default)]
pub struct Outcome {
    pub changed: bool,
    pub focused: bool,
}

impl CodeField {
    pub fn new(text: String, read_only: bool) -> CodeField {
        CodeField { text, caret: 0, anchor: 0, want_col: None, scroll: egui::Vec2::ZERO, undo: vec![], redo: vec![], typed_at: 0.0, tokens: None, read_only, follow: false, focus: true }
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
        self.caret = r.start + s.len();
        self.anchor = self.caret;
        self.want_col = None;
        self.follow = true;
    }

    /// Replaces the whole text, as one step undo takes back.
    pub fn replace_all(&mut self, text: String) {
        self.snapshot();
        self.text = text;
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
            out.changed |= self.keys(ui, now);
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
            let num_color = if line == caret_line && focused { p.text } else { p.text_faint };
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
            code_clip.galley(pos2(code_left - self.scroll.x, y + (LINE - galley.size().y) / 2.0), galley, p.text);
            // The caret, accent, blinking while the field has the focus.
            if focused && line == caret_line && ((now * 1000.0) as u64 / 530) % 2 == 0 {
                let x = code_left + Self::col_of(text, self.caret - ls) as f32 * cw - self.scroll.x;
                code_clip.vline(x, (y + 2.0)..=(y + LINE - 2.0), Stroke::new(1.5, p.accent));
            }
        }
        if focused {
            ui.ctx().request_repaint_after(std::time::Duration::from_millis(530));
        }
        out
    }

    /// The keys of a focused field. Answers whether the text changed.
    fn keys(&mut self, ui: &mut egui::Ui, now: f64) -> bool {
        let events = ui.input(|i| i.events.clone());
        let mut changed = false;
        for e in events {
            match e {
                Event::Text(t) if !t.is_empty() => {
                    self.insert(&t, now, true);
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
                Event::Key { key, pressed: true, modifiers: m, .. } => changed |= self.key(key, m, now),
                _ => {}
            }
        }
        changed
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
                    (self.caret, self.anchor) = (c, a);
                    self.follow = true;
                    return true;
                }
            }
            Key::Y | Key::Z if m.command => {
                if let Some((t, c, a)) = self.redo.pop() {
                    self.undo.push((std::mem::replace(&mut self.text, t), self.caret, self.anchor));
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
