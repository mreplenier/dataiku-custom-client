// Several carets in one code field: Alt+click adds one, Alt+Shift and an arrow
// adds one on the line above or below, Alt+Shift and a drag draws a column of
// them, Ctrl+D selects the word and then each next occurrence of it, and the
// find bar's Alt+Enter turns every match into a selection. Typing, deleting,
// pasting and moving then happen at every one; Esc goes back to the one the
// text area holds.
//
// A text area has one selection and that does not change: it keeps the
// primary, and the others are the page's — a list of offsets, drawn on a layer
// of the field laid out like the selection's (gutter.js), the same text in a
// transparent ink with a mark at each caret. So the native caret, the gutter's
// active line, the completion and every owner's handler keep reading the one
// selection they always have.
//
// Every edit at several places is one insertText over the stretch from the
// first to the last (as find.js's "All"), so one Ctrl+Z gives it back. Any
// change that is not one of these — an undo, a completion, a format, a new
// recipe in the field — leaves the offsets pointing at nothing, and they go.

import { wordEdge, PAIRS, CLOSERS, opensString, INDENT, insertText } from "./codekeys.js";

const lo = (r) => Math.min(r.a, r.h);
const hi = (r) => Math.max(r.a, r.h);
const WORD = /[\p{L}\p{N}_]/u;

// col is the column a position is drawn at, tabs counted as tab-size does:
// what keeps a column straight when a caret moves up through a tabbed line.
function col(value, p) {
  let c = 0;
  for (let i = value.lastIndexOf("\n", p - 1) + 1; i < p; i++) c = value[i] === "\t" ? (Math.floor(c / 4) + 1) * 4 : c + 1;
  return c;
}

// posAt is the position on the line starting at `start` drawn at column `goal`,
// or the line's end when it is shorter.
function posAt(value, start, goal) {
  let c = 0, i = start;
  while (i < value.length && value[i] !== "\n") {
    const next = value[i] === "\t" ? (Math.floor(c / 4) + 1) * 4 : c + 1;
    if (next > goal) break;
    c = next;
    i++;
  }
  return i;
}

// lineStep is where a caret lands one line up (dir -1) or down, at its goal
// column; the first line's up is its start and the last line's down its end,
// as a text area does.
function lineStep(value, p, dir, goal) {
  const start = value.lastIndexOf("\n", p - 1) + 1;
  if (dir < 0) {
    if (start === 0) return 0;
    return posAt(value, value.lastIndexOf("\n", start - 2) + 1, goal);
  }
  const end = value.indexOf("\n", p);
  if (end < 0) return value.length;
  return posAt(value, end + 1, goal);
}

// One character, not one UTF-16 unit: a caret never lands inside an emoji.
function charBack(value, p) {
  return p >= 2 && /[\uDC00-\uDFFF]/.test(value[p - 1]) && /[\uD800-\uDBFF]/.test(value[p - 2]) ? p - 2 : Math.max(0, p - 1);
}
function charFwd(value, p) {
  return /[\uD800-\uDBFF]/.test(value[p] || "") && /[\uDC00-\uDFFF]/.test(value[p + 1] || "") ? p + 2 : Math.min(value.length, p + 1);
}

function wordAround(value, p) {
  let s = p, e = p;
  while (s > 0 && WORD.test(value[s - 1])) s--;
  while (e < value.length && WORD.test(value[e])) e++;
  return [s, e];
}

function escapeHTML(s) {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

// wireMultiCaret returns { set, clear, active }. Wire it before the
// completion and the code keys: when there are several carets, the keys are
// its own.
export function wireMultiCaret({ code, hl }) {
  const layer = document.createElement("pre");
  layer.className = "editor-code editor-highlight editor-carets";
  layer.setAttribute("aria-hidden", "true");
  layer.appendChild(document.createElement("code"));
  hl.before(layer);

  // The carets other than the text area's, sorted, apart from one another.
  let extra = [];
  // The text they are offsets into: a value set from code without an input
  // event (a recipe opened in the field) is told apart by this.
  let seen = "";
  // Set while an edit of ours is in the field, whose input event is not the
  // foreign change that drops the carets.
  let applying = false;
  let composing = null;
  // The goal column of the primary, which the text area does not keep for us.
  let primaryGoal;

  const active = () => extra.length > 0 && code.value === seen;

  function primary() {
    const { selectionStart: s, selectionEnd: e, selectionDirection: d } = code;
    return d === "backward" ? { a: e, h: s, p: true, g: primaryGoal } : { a: s, h: e, p: true, g: primaryGoal };
  }

  const all = () => [primary(), ...(active() ? extra : [])];

  // set makes these the carets: sorted, the ones that touch merged, the
  // primary given to the text area. Without a primary, the last one is.
  function set(ranges, { reveal = false } = {}) {
    const rs = ranges.map((r) => ({ ...r })).sort((x, y) => lo(x) - lo(y) || hi(x) - hi(y));
    const out = [];
    for (const r of rs) {
      const last = out[out.length - 1];
      if (last && (lo(r) < hi(last) || lo(r) === lo(last) || (lo(r) === hi(last) && (r.a === r.h || last.a === last.h)))) {
        const a = Math.min(lo(last), lo(r)), b = Math.max(hi(last), hi(r));
        const back = last.h < last.a;
        out[out.length - 1] = { a: back ? b : a, h: back ? a : b, p: last.p || r.p, g: last.g };
        continue;
      }
      out.push(r);
    }
    let main = out.findIndex((r) => r.p);
    if (main < 0) main = out.length - 1;
    const p = out[main];
    extra = out.filter((_, i) => i !== main).map((r) => ({ a: r.a, h: r.h, g: r.g }));
    primaryGoal = p.g;
    code.setSelectionRange(lo(p), hi(p), p.h < p.a ? "backward" : "forward");
    seen = code.value;
    paint();
    if (reveal) revealPrimary();
  }

  function clear() {
    if (!extra.length) return;
    extra = [];
    paint();
  }

  // Where the primary was when the layer was drawn: it is drawn there too.
  let drawnAt = null;

  function paint() {
    const box = layer.firstElementChild;
    const on = active();
    // The text area's own caret is hidden while there are several: it blinks
    // on the toolkit's clock (1.2 s in GTK, 1 s in Chromium) and these on the
    // page's, and side by side the two drift apart within a few seconds. One
    // layer draws them all, so they light and go out together.
    code.classList.toggle("multi-caret", on);
    if (!on) {
      drawnAt = null;
      if (box.innerHTML) box.innerHTML = "";
      return;
    }
    const v = code.value;
    const p = primary();
    drawnAt = { a: p.a, h: p.h };
    // The primary's selection is gutter.js's to draw; only its caret is here.
    const marks = [...extra, { a: p.h, h: p.h, mark: true }].sort((x, y) => lo(x) - lo(y));
    // Only from the first caret's line to the last caret: the lines above are
    // written empty and the ones below not at all, as gutter.js draws the
    // selection, so a keystroke costs the stretch the carets cover and not
    // the whole recipe.
    let at = v.lastIndexOf("\n", lo(marks[0]) - 1) + 1;
    let rows = 0;
    for (let i = 0; i < at; i++) if (v.charCodeAt(i) === 10) rows++;
    let html = "\n".repeat(rows);
    for (const r of marks) {
      const s = lo(r), e = hi(r);
      if (s < at) continue;
      // The primary's mark is what a reveal measures: the text area says
      // nothing of where its caret is drawn.
      const caret = r.mark ? `<span class="mc mc-p"></span>` : `<span class="mc"></span>`;
      html += escapeHTML(v.slice(at, s));
      if (s === e) html += caret;
      else {
        const picked = `<span class="sel">${escapeHTML(v.slice(s, e)).replace(/\n/g, " \n")}</span>`;
        html += r.h < r.a ? caret + picked : picked + caret;
      }
      at = e;
    }
    // Rebuilt rather than patched: a new caret starts its blink over, as the
    // text area's own does on every keystroke.
    box.innerHTML = html;
    move();
  }

  function move() {
    layer.firstElementChild.style.transform = `translate(${-code.scrollLeft}px, ${-code.scrollTop}px)`;
  }

  function revealPrimary() {
    const m = layer.querySelector(".mc-p");
    if (!m) return;
    const pad = 24;
    const top = m.offsetTop, left = m.offsetLeft;
    if (top < code.scrollTop + pad || top + 20 > code.scrollTop + code.clientHeight - pad) {
      code.scrollTop = Math.max(0, top - code.clientHeight / 3);
    }
    if (left < code.scrollLeft + pad || left > code.scrollLeft + code.clientWidth - pad) {
      code.scrollLeft = Math.max(0, left - code.clientWidth / 3);
    }
    move();
  }

  // commit puts the edits in the field — sorted, apart, in the old text's
  // offsets — as one insertText, and makes `ranges` (in the new text's) the
  // carets. The scroll stays where it was: the text area would follow the end
  // of the insert, which is the last caret and not the one being watched.
  function commit(edits, ranges) {
    const live = edits.filter((x) => x.from !== x.to || x.text);
    if (live.length) {
      const v = code.value;
      const first = live[0].from, last = live[live.length - 1].to;
      let rep = "", at = first;
      for (const x of live) {
        rep += v.slice(at, x.from) + x.text;
        at = x.to;
      }
      if (rep !== v.slice(first, last)) {
        const { scrollTop, scrollLeft } = code;
        applying = true;
        code.focus({ preventScroll: true });
        code.setSelectionRange(first, last);
        if (!insertText(code, rep)) {
          code.setRangeText(rep, first, last, "end");
          code.dispatchEvent(new Event("input"));
        }
        applying = false;
        code.scrollTop = scrollTop;
        code.scrollLeft = scrollLeft;
      }
    }
    set(ranges, { reveal: true });
  }

  // each runs `op` at every caret: op returns { from, to, text, a, h } where
  // a and h are offsets into `text` (an insert) or absent (the caret goes to
  // the end of it). Two carets that eat into each other share the stretch.
  function each(op) {
    const v = code.value;
    const rs = all().sort((x, y) => lo(x) - lo(y));
    const edits = [], ranges = [];
    let d = 0, at = 0;
    for (const r of rs) {
      const c = op(r, v);
      const from = Math.max(c.from, at), to = Math.max(c.to, from);
      const base = from + d;
      edits.push({ from, to, text: c.text });
      ranges.push({ a: base + (c.a ?? c.text.length), h: base + (c.h ?? c.a ?? c.text.length), p: r.p });
      d += c.text.length - (to - from);
      at = to;
    }
    commit(edits, ranges);
  }

  // moveAll moves every caret without changing the text; `to` returns the new
  // head, and the goal column when it is a move up or down.
  function moveAll(extend, to) {
    const v = code.value;
    set(all().map((r) => {
      const [h, g] = to(r, v);
      return { a: extend ? r.a : h, h, p: r.p, g };
    }), { reveal: true });
  }

  // shiftLines is Tab and Maj+Tab over selections: every line any of them
  // touches moves once, however many carets are on it.
  function shiftLines(dir) {
    const v = code.value;
    const rs = all();
    const starts = new Set();
    for (const r of rs) {
      const end = hi(r) > lo(r) && v[hi(r) - 1] === "\n" ? hi(r) - 1 : hi(r);
      let s = v.lastIndexOf("\n", lo(r) - 1) + 1;
      for (;;) {
        starts.add(s);
        const nl = v.indexOf("\n", s);
        if (nl < 0 || nl >= end) break;
        s = nl + 1;
      }
    }
    const edits = [];
    for (const s of [...starts].sort((x, y) => x - y)) {
      if (dir > 0) {
        if (v[s] !== "\n" && s < v.length) edits.push({ from: s, to: s, text: INDENT });
      } else {
        const m = /^( {1,4}|\t)/.exec(v.slice(s, s + 4));
        if (m) edits.push({ from: s, to: s + m[0].length, text: "" });
      }
    }
    if (!edits.length) return;
    const map = (p) => {
      let d = 0;
      for (const x of edits) {
        if (x.from > p) break;
        if (x.to <= p) d += x.text.length - (x.to - x.from);
        else return x.from + d;
      }
      return p + d;
    };
    commit(edits, rs.map((r) => ({ a: map(r.a), h: map(r.h), p: r.p })));
  }

  // typed is one character at every caret, with what codekeys.js does for a
  // single one: a pair closed, a closer stepped over, a selection wrapped.
  function typed(ch) {
    each((r, v) => {
      const s = lo(r), e = hi(r);
      const close = PAIRS[ch];
      const quote = ch === "'" || ch === '"';
      if (close !== undefined) {
        if (s !== e) return { from: s, to: e, text: ch + v.slice(s, e) + close, a: 1, h: 1 + e - s };
        if (quote && v[s] === ch) return { from: s, to: s, text: "", a: 1, h: 1 };
        if (!(quote && !opensString(v.slice(s - 1, s))) && !/[\w$]/.test(v[s] || "")) {
          return { from: s, to: s, text: ch + close, a: 1, h: 1 };
        }
      }
      if (CLOSERS.has(ch) && s === e && v[s] === ch) return { from: s, to: s, text: "", a: 1, h: 1 };
      return { from: s, to: e, text: ch };
    });
  }

  function erase(dir, word) {
    each((r, v) => {
      const s = lo(r), e = hi(r);
      if (s !== e) return { from: s, to: e, text: "" };
      if (word) {
        const to = wordEdge(v, s, dir, false);
        return { from: Math.min(s, to), to: Math.max(s, to), text: "" };
      }
      if (dir < 0) {
        if (s > 0 && PAIRS[v[s - 1]] !== undefined && PAIRS[v[s - 1]] === v[s]) return { from: s - 1, to: s + 1, text: "" };
        return { from: charBack(v, s), to: s, text: "" };
      }
      return { from: s, to: charFwd(v, s), text: "" };
    });
  }

  // addNext is Ctrl+D: the word under the caret first, then the next place
  // the same text is, after the last one added, round to the start. A word
  // is looked for as a whole word, so `id` does not land inside `client_id`.
  function addNext() {
    const v = code.value;
    const p = primary();
    if (lo(p) === hi(p)) {
      const rs = all().map((r) => {
        if (lo(r) !== hi(r)) return r;
        const [s, e] = wordAround(v, r.h);
        return { a: s, h: e, p: r.p };
      });
      set(rs);
      return;
    }
    const needle = v.slice(lo(p), hi(p));
    const whole = /^[\p{L}\p{N}_]+$/u.test(needle);
    const taken = all();
    const free = (i) => !taken.some((r) => i < hi(r) && i + needle.length > lo(r))
      && (!whole || (!WORD.test(v[i - 1] || "") && !WORD.test(v[i + needle.length] || "")));
    const next = (from) => {
      for (let i = v.indexOf(needle, from); i >= 0; i = v.indexOf(needle, i + 1)) if (free(i)) return i;
      return -1;
    };
    let i = next(hi(p));
    if (i < 0) i = next(0);
    if (i < 0) return;
    set([...taken.map((r) => ({ ...r, p: false })), { a: i, h: i + needle.length, p: true }], { reveal: true });
  }

  // addLine is Alt+Maj and an arrow: a caret on the line past the furthest
  // one that way, at the column the primary was going for.
  function addLine(dir) {
    const v = code.value;
    const rs = all();
    const edge = dir < 0 ? rs.reduce((m, r) => (r.h < m.h ? r : m)) : rs.reduce((m, r) => (r.h > m.h ? r : m));
    const goal = edge.g ?? col(v, edge.h);
    const at = lineStep(v, edge.h, dir, goal);
    const sameLine = (v.lastIndexOf("\n", at - 1) === v.lastIndexOf("\n", edge.h - 1));
    if (sameLine) return;
    set([...rs.map((r) => ({ ...r, p: false })), { a: at, h: at, p: true, g: goal }], { reveal: true });
  }

  // ---- the pointer ----

  // Where a point of the field is in the text, for the column drag: the field
  // never wraps and its font is monospaced, so a row and a column are a
  // division each.
  let metrics = null;
  function pointAt(x, y) {
    if (!metrics) {
      const cs = getComputedStyle(code);
      const ctx = document.createElement("canvas").getContext("2d");
      ctx.font = `${cs.fontSize} ${cs.fontFamily}`;
      metrics = { lh: parseFloat(cs.lineHeight), cw: ctx.measureText("0".repeat(100)).width / 100, pt: parseFloat(cs.paddingTop), pl: parseFloat(cs.paddingLeft) };
    }
    const box = code.getBoundingClientRect();
    // The rectangle is the transformed one while a panel opens; the scale is
    // read off it so the arithmetic is in the field's own pixels.
    const k = box.width / code.offsetWidth || 1;
    const row = Math.max(0, Math.floor(((y - box.top) / k - metrics.pt + code.scrollTop) / metrics.lh));
    const column = Math.max(0, Math.round(((x - box.left) / k - metrics.pl + code.scrollLeft) / metrics.cw));
    return { row, column };
  }

  function lineStarts(v) {
    const out = [0];
    for (let i = v.indexOf("\n"); i >= 0; i = v.indexOf("\n", i + 1)) out.push(i + 1);
    return out;
  }

  function box(from, to) {
    const v = code.value;
    const starts = lineStarts(v);
    const top = Math.min(from.row, to.row), bottom = Math.min(Math.max(from.row, to.row), starts.length - 1);
    const rs = [];
    for (let row = Math.min(top, starts.length - 1); row <= bottom; row++) {
      const a = posAt(v, starts[row], from.column), h = posAt(v, starts[row], to.column);
      // A line too short to reach the box is left out, as in every editor —
      // unless the box is a column of carets, which goes to each line's end.
      if (from.column !== to.column && a === h && col(v, a) < Math.min(from.column, to.column)) continue;
      rs.push({ a, h, g: to.column, p: row === to.row });
    }
    if (rs.length) set(rs);
  }

  code.addEventListener("mousedown", (e) => {
    if (e.button !== 0) return;
    const altGr = e.getModifierState?.("AltGraph");
    if (!e.altKey || altGr || e.ctrlKey || e.metaKey) {
      clear();
      return;
    }
    if (e.shiftKey) {
      // Measured at each drag: the code's font may have arrived since.
      metrics = null;
      // The column: drawn by the page from the first point to the pointer.
      e.preventDefault();
      code.focus();
      const from = pointAt(e.clientX, e.clientY);
      box(from, from);
      const onMove = (m) => box(from, pointAt(m.clientX, m.clientY));
      const onUp = () => {
        window.removeEventListener("mousemove", onMove);
        window.removeEventListener("mouseup", onUp);
      };
      window.addEventListener("mousemove", onMove);
      window.addEventListener("mouseup", onUp);
      return;
    }
    // Alt+clic: the text area puts its caret where the press is, and the
    // carets there were stay. A press on one of them takes it away instead.
    const before = all().map((r) => ({ ...r, p: false }));
    extra = before;
    seen = code.value;
    paint();
    window.addEventListener("mouseup", () => {
      const now = primary();
      if (now.a === now.h) {
        const hit = before.findIndex((r) => r.a === r.h && r.h === now.h);
        if (hit >= 0 && before.length > 1) {
          before.splice(hit, 1);
          set(before);
          return;
        }
      }
      set([...before, now]);
    }, { once: true });
  });

  // ---- the keys ----

  code.addEventListener("keydown", (e) => {
    if (code.readOnly || e.defaultPrevented || e.isComposing) return;
    const altGr = e.getModifierState?.("AltGraph");
    const mod = (e.ctrlKey || e.metaKey) && !altGr;
    const alt = e.altKey && !altGr;
    const take = () => { e.preventDefault(); e.stopImmediatePropagation(); };
    // The text area's caret moved on its own since: the column it was going
    // for is not ours to remember any more.
    if (!active()) {
      extra = [];
      primaryGoal = undefined;
      if (drawnAt) paint();
    }

    // Alt+Maj and an arrow, as VS Code has it on Linux: GNOME keeps
    // Ctrl+Alt and an arrow for the workspaces and the window never hears
    // it. Ctrl+Alt still works where nothing takes it first.
    const lineKey = (alt && e.shiftKey && !mod) || (mod && alt && !e.shiftKey);
    if (lineKey && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
      take();
      addLine(e.key === "ArrowUp" ? -1 : 1);
      return;
    }
    if (mod && !alt && !e.shiftKey && e.code === "KeyD") {
      take();
      addNext();
      return;
    }
    if (!active()) return;
    if (e.key === "Escape" && !mod && !alt) {
      take();
      e.stopPropagation();
      clear();
      return;
    }
    if (mod && e.code === "KeyA") return clear();
    if (["PageUp", "PageDown"].includes(e.key) || (mod && ["Home", "End"].includes(e.key))) return clear();

    const ctrl = e.ctrlKey && !e.metaKey && !alt;
    if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
      if (alt || (mod && !ctrl)) return;
      take();
      const dir = e.key === "ArrowRight" ? 1 : -1;
      moveAll(e.shiftKey, (r, v) => {
        if (!e.shiftKey && !ctrl && r.a !== r.h) return [dir > 0 ? hi(r) : lo(r)];
        if (ctrl) return [wordEdge(v, r.h, dir)];
        return [dir > 0 ? charFwd(v, r.h) : charBack(v, r.h)];
      });
      return;
    }
    if (e.key === "ArrowUp" || e.key === "ArrowDown") {
      if (mod || alt) return;
      take();
      const dir = e.key === "ArrowDown" ? 1 : -1;
      moveAll(e.shiftKey, (r, v) => {
        const g = r.g ?? col(v, r.h);
        return [lineStep(v, r.h, dir, g), g];
      });
      return;
    }
    if ((e.key === "Home" || e.key === "End") && !mod && !alt) {
      take();
      moveAll(e.shiftKey, (r, v) => {
        const start = v.lastIndexOf("\n", r.h - 1) + 1;
        if (e.key === "End") {
          const end = v.indexOf("\n", r.h);
          return [end < 0 ? v.length : end];
        }
        // To the first character that is not a blank, then to the very start.
        const text = start + /^[ \t]*/.exec(v.slice(start, start + 256))[0].length;
        return [r.h === text ? start : text];
      });
      return;
    }
    if (mod || alt) {
      if (ctrl && !e.shiftKey && (e.key === "Backspace" || e.key === "Delete")) {
        take();
        erase(e.key === "Delete" ? 1 : -1, true);
      }
      return;
    }
    if (e.key === "Backspace" || e.key === "Delete") {
      take();
      erase(e.key === "Delete" ? 1 : -1, false);
    } else if (e.key === "Enter") {
      take();
      each((r, v) => {
        const start = v.lastIndexOf("\n", lo(r) - 1) + 1;
        const own = /^[ \t]*/.exec(v.slice(start, lo(r)))[0];
        return { from: lo(r), to: hi(r), text: "\n" + own };
      });
    } else if (e.code === "Tab") {
      take();
      const rs = all();
      if (!e.shiftKey && rs.every((r) => r.a === r.h)) each((r) => ({ from: r.h, to: r.h, text: INDENT }));
      else shiftLines(e.shiftKey ? -1 : 1);
    } else if ([...e.key].length === 1) {
      take();
      typed(e.key);
    }
  }, { capture: true });

  // A dead key (^ then e, on a French keyboard) is a composition: the text
  // area writes the letter at its caret, and the others get it after.
  code.addEventListener("compositionstart", () => {
    composing = active() ? { value: code.value, ranges: all() } : null;
  });
  code.addEventListener("compositionend", (e) => {
    const was = composing;
    composing = null;
    if (!was || !e.data) return;
    const p = was.ranges.find((r) => r.p);
    const delta = e.data.length - (hi(p) - lo(p));
    const at = (q) => (q >= hi(p) ? q + delta : q);
    const others = was.ranges.filter((r) => !r.p).map((r) => ({ from: at(lo(r)), to: at(hi(r)), text: e.data }));
    const now = primary();
    let d = 0;
    const ranges = [];
    const edits = [];
    const sorted = [...others, { from: now.h, to: now.h, text: "", p: true }].sort((x, y) => x.from - y.from);
    for (const x of sorted) {
      edits.push({ from: x.from, to: x.to, text: x.text });
      const end = x.from + d + x.text.length;
      ranges.push({ a: end, h: end, p: !!x.p });
      d += x.text.length - (x.to - x.from);
    }
    seen = code.value;
    commit(edits, ranges);
  });

  // ---- the clipboard ----

  function selectedTexts() {
    const v = code.value;
    return all().sort((x, y) => lo(x) - lo(y)).map((r) => v.slice(lo(r), hi(r)));
  }

  code.addEventListener("copy", (e) => {
    if (!active() || all().every((r) => r.a === r.h)) return;
    e.preventDefault();
    e.clipboardData.setData("text/plain", selectedTexts().join("\n"));
  });
  code.addEventListener("cut", (e) => {
    if (!active() || code.readOnly || all().every((r) => r.a === r.h)) return;
    e.preventDefault();
    e.clipboardData.setData("text/plain", selectedTexts().join("\n"));
    each((r) => ({ from: lo(r), to: hi(r), text: "" }));
  });
  // As many lines as carets: one line at each, which is how a column copied
  // with them goes back. Otherwise the whole text at every one.
  code.addEventListener("paste", (e) => {
    if (!active() || code.readOnly) return;
    e.preventDefault();
    const text = (e.clipboardData.getData("text/plain") || "").replace(/\r\n?/g, "\n");
    const n = all().length;
    const lines = text.replace(/\n$/, "").split("\n");
    let i = 0;
    each((r) => ({ from: lo(r), to: hi(r), text: lines.length === n ? lines[i++] : text }));
  });

  // ---- what drops them ----

  code.addEventListener("input", (e) => {
    if (applying || composing || e.isComposing) return;
    clear();
  });
  code.addEventListener("scroll", move);
  // The primary is drawn by the layer now, so a move of it that no handler
  // here made — Alt and an arrow, a word jump the text area does itself —
  // has to be drawn again, or the caret shows where it was.
  document.addEventListener("selectionchange", () => {
    if (!drawnAt || document.activeElement !== code) return;
    const p = primary();
    // A text set from code is noticed here too, and the native caret comes back.
    if (!active() || p.a !== drawnAt.a || p.h !== drawnAt.h) paint();
  });

  return {
    // set takes [from, to] pairs, the find bar's matches: the first after the
    // caret becomes the primary.
    set(pairs) {
      if (!pairs.length) return;
      const caret = code.selectionStart;
      let main = pairs.findIndex(([a]) => a >= caret);
      if (main < 0) main = 0;
      code.focus();
      set(pairs.map(([a, b], i) => ({ a, h: b, p: i === main })), { reveal: true });
    },
    clear,
    active,
  };
}
