// What a code field does with the keys an editor is expected to handle:
// brackets and quotes closed as they are opened, typed over when the closing
// one is already there, removed in pairs; a selection wrapped rather than
// replaced; the line's indentation carried to the next; Tab / Maj+Tab
// indenting and dedenting the lines it covers, and Ctrl and an arrow stepping
// over words as a code editor does. Changing the case of a selection is not
// only a code field's: wireCaseKeys gives it to every text field of the page.
//
// Every change goes through insertText, which is what keeps the text area's
// own undo stack: Ctrl+Z undoes a pair as one keystroke, as it was typed.
// The field's input event fires from there too, so its owner repaints and
// saves exactly as it does for typing.

export const PAIRS = { "(": ")", "[": "]", "{": "}", "'": "'", '"': '"' };
export const CLOSERS = new Set([")", "]", "}", "'", '"']);

// A quote is closed only where a string can start: not inside a word — the
// apostrophe of "l'année" in a comment is not the start of a string.
export function opensString(before) {
  return !/[\w'"]$/.test(before);
}

// insertText puts text in place of the field's selection as typing would, and
// says false where the browser has no execCommand: the caller then edits by
// hand. execCommand is deprecated and still the only way to edit a text area
// without wiping its undo history.
//
// WebKit answers one insertText that holds line breaks with an input event per
// line — two hundred for a formatted query — and every owner of the field
// colours the whole text again on each one: a keystroke at twenty carets took
// a third of a second, a Format several. They are held back while the command
// runs, and one goes out once the text is all in, which is what Chromium sends.
let held = null;
window.addEventListener("input", (e) => {
  if (!held) return;
  e.stopImmediatePropagation();
  held.push(e.inputType);
}, true);

export function insertText(field, text) {
  held = [];
  let ok, types;
  try {
    ok = document.execCommand("insertText", false, text);
  } finally {
    types = held;
    held = null;
  }
  if (types.length) field.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: types[0], data: text }));
  return ok;
}

function insert(field, text, selectStart, selectEnd) {
  field.focus();
  // Where execCommand is missing, the edit is made by hand and the history is
  // the price.
  if (!insertText(field, text)) {
    const { selectionStart: s, selectionEnd: e, value } = field;
    field.value = value.slice(0, s) + text + value.slice(e);
    field.selectionStart = field.selectionEnd = s + text.length;
    field.dispatchEvent(new Event("input"));
  }
  if (selectStart !== undefined) {
    field.selectionStart = selectStart;
    field.selectionEnd = selectEnd ?? selectStart;
  }
}

export const INDENT = "    ";

// openAt is where the bracket still open at `pos` is, or -1. Brackets in a
// string or a comment are not counted; the comments are SQL's, and Python's #
// is left out because #temp is a table name in some engines.
function openAt(value, pos) {
  const stack = [];
  for (let i = 0; i < pos; i++) {
    const c = value[i];
    if (c === "'" || c === '"' || c === "`") {
      const close = value.indexOf(c, i + 1);
      if (close < 0 || close >= pos) return stack.length ? stack[stack.length - 1] : -1;
      i = close;
    } else if (c === "-" && value[i + 1] === "-") {
      const nl = value.indexOf("\n", i);
      if (nl < 0 || nl >= pos) break;
      i = nl;
    } else if (c === "/" && value[i + 1] === "*") {
      const close = value.indexOf("*/", i + 2);
      if (close < 0 || close >= pos) break;
      i = close + 1;
    } else if (OPENERS.has(c)) {
      stack.push(i);
    } else if (CLOSERS.has(c) && stack.length && PAIRS[value[stack[stack.length - 1]]] === c) {
      stack.pop();
    }
  }
  return stack.length ? stack[stack.length - 1] : -1;
}

// indentOf is the indentation of the line holding `at`. A leading comma is not
// part of it, as it is not to the formatter: the closing bracket goes back
// under the comma, where the line starts, and what it holds one step in from
// there.
function indentOf(value, at) {
  const start = value.lastIndexOf("\n", at - 1) + 1;
  return /^[ \t]*/.exec(value.slice(start, at))[0].replace(/\t/g, INDENT);
}

// What a word is to Ctrl and an arrow: a name's letters, digits and
// underscores, so that a.col_name is three stops — the engine's own word
// breaking reads it as one word, and skips the column it is meant to land on.
// A run of punctuation is a stop of its own.
const WORD = /[\p{L}\p{N}_]/u;
const kind = (c) => (c === " " || c === "\t" ? " " : c === "\n" ? "\n" : WORD.test(c) ? "w" : "p");

// wordEdge is where Ctrl and an arrow land from `at`: past the blanks and the
// line ends, then past one run of the same kind. `lines` false stops at a line
// end, for the deletions: Ctrl+Retour arrière at the start of a line takes the
// line end alone, and in the indentation only the indentation.
export function wordEdge(value, at, dir, lines = true) {
  const next = dir > 0 ? (i) => value[i] : (i) => value[i - 1];
  const step = dir > 0 ? 1 : -1;
  const inside = (i) => (dir > 0 ? i < value.length : i > 0);
  let i = at;
  if (!lines && inside(i) && next(i) === "\n") return i + step;
  while (inside(i) && (kind(next(i)) === " " || (lines && next(i) === "\n"))) i += step;
  if (!inside(i) || next(i) === "\n") return i;
  const k = kind(next(i));
  while (inside(i) && kind(next(i)) === k) i += step;
  return i;
}

// moveWord is Ctrl and an arrow, Maj extending the selection from where it
// was anchored.
function moveWord(field, dir, extend) {
  const { selectionStart: s, selectionEnd: e, selectionDirection: d, value } = field;
  const backward = d === "backward";
  const anchor = backward ? e : s;
  const head = s === e ? s : backward ? s : e;
  const to = wordEdge(value, head, dir);
  if (!extend) {
    field.setSelectionRange(to, to);
    return;
  }
  field.setSelectionRange(Math.min(anchor, to), Math.max(anchor, to), to < anchor ? "backward" : "forward");
}

// shiftIndent is Tab (dir 1) and Maj+Tab (dir -1). A caret alone gets four
// spaces, or loses up to four before it; a selection over several lines moves
// every line it touches. A selection that ends at the very start of a line does
// not touch that line, as everywhere else.
function shiftIndent(field, dir) {
  const { selectionStart: s, selectionEnd: end, value } = field;
  if (dir > 0 && s === end) return insert(field, INDENT);

  const from = value.lastIndexOf("\n", s - 1) + 1;
  const to = end > s && value[end - 1] === "\n" ? end - 1 : end;
  let stop = value.indexOf("\n", to);
  if (stop < 0) stop = value.length;
  const lines = value.slice(from, stop).split("\n");
  const moved = lines.map((l) => (dir > 0 ? (l ? INDENT + l : l) : l.replace(/^( {1,4}|\t)/, "")));
  const text = moved.join("\n");
  if (text === value.slice(from, stop)) return;

  field.selectionStart = from;
  field.selectionEnd = stop;
  // The selection goes back on the same text: its start moves with the first
  // line, its end with the whole block.
  const newStart = s === from ? from : Math.max(from, s + moved[0].length - lines[0].length);
  const newEnd = s === end ? newStart : end + text.length - (stop - from);
  insert(field, text, newStart, newEnd);
}

// The input types whose selection can be read: an email or number field
// throws on selectionStart, and a password is not something to retype.
const TEXTUAL = new Set(["text", "search", "url", "tel"]);

// wireCaseKeys changes the case of the selection in place, in whatever field
// has the focus — the settings' as much as a recipe's code. Ctrl+Maj+U and
// Ctrl+Maj+L, as in the editors people come from; the selection stays
// selected, so the two can be tried one after the other. Alt+U and Alt+L do
// the same: on Linux, IBus and GTK take Ctrl+Maj+U for Unicode entry before
// the page sees it. Installed once, in the capture phase, so it runs before a
// field's own handlers and the panels' shortcuts read the key as taken.
export function wireCaseKeys(root = window) {
  root.addEventListener("keydown", (e) => {
    if (e.defaultPrevented || e.isComposing) return;
    if (e.code !== "KeyU" && e.code !== "KeyL") return;
    const altGr = e.getModifierState?.("AltGraph");
    const mod = (e.ctrlKey || e.metaKey) && !altGr;
    const alt = e.altKey && !altGr;
    const chord = mod && e.shiftKey && !e.altKey;
    const altChord = alt && !mod && !e.shiftKey;
    if (!chord && !altChord) return;
    const field = e.target;
    const editable = field instanceof HTMLTextAreaElement
      || (field instanceof HTMLInputElement && TEXTUAL.has(field.type));
    if (!editable || field.readOnly || field.disabled) return;
    const { selectionStart: s, selectionEnd: end, value } = field;
    if (s === end) return;
    e.preventDefault();
    e.stopPropagation();
    const text = value.slice(s, end);
    insert(field, e.code === "KeyU" ? text.toUpperCase() : text.toLowerCase(), s, end);
  }, { capture: true });
}

// wireCodeKeys adds the behaviours to a text area. It returns nothing and
// takes nothing back: a field that is read-only is left alone by itself.
export function wireCodeKeys(field) {
  field.addEventListener("keydown", (e) => {
    if (field.readOnly || e.defaultPrevented || e.isComposing) return;
    const { selectionStart: s, selectionEnd: end, value } = field;
    // AltGr is Ctrl+Alt on Windows, and it is how an AZERTY keyboard types
    // [ { ] } — read as a modifier chord, the brackets would never be closed
    // for exactly the people who type the most of them.
    const altGr = e.getModifierState?.("AltGraph");
    const mod = (e.ctrlKey || e.metaKey) && !altGr;
    const alt = e.altKey && !altGr;

    // Ctrl only: on a Mac, Cmd and an arrow go to the end of the line, and the
    // system's own word moves are Option's.
    const ctrl = e.ctrlKey && !e.metaKey && !alt && !altGr;
    if (ctrl && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
      e.preventDefault();
      moveWord(field, e.key === "ArrowRight" ? 1 : -1, e.shiftKey);
      return;
    }
    if (ctrl && !e.shiftKey && (e.key === "Backspace" || e.key === "Delete") && s === end) {
      const to = wordEdge(value, s, e.key === "Delete" ? 1 : -1, false);
      if (to === s) return;
      e.preventDefault();
      field.selectionStart = Math.min(s, to);
      field.selectionEnd = Math.max(s, to);
      insert(field, "");
      return;
    }
    if (mod || alt) return;

    // By its code, not its key: WebKitGTK reports Maj+Tab as GTK's
    // ISO_Left_Tab, whose key is "Unidentified", and the dedent never ran.
    if (e.code === "Tab") {
      e.preventDefault();
      shiftIndent(field, e.shiftKey ? -1 : 1);
      return;
    }

    if (PAIRS[e.key] !== undefined) {
      const close = PAIRS[e.key];
      // A selection is wrapped, not replaced.
      if (s !== end) {
        e.preventDefault();
        insert(field, e.key + value.slice(s, end) + close, s + 1, end + 1);
        return;
      }
      // A quote typed in front of the same quote steps over it.
      if ((e.key === "'" || e.key === '"') && value[s] === e.key) {
        e.preventDefault();
        field.selectionStart = field.selectionEnd = s + 1;
        return;
      }
      const quote = e.key === "'" || e.key === '"';
      if (quote && !opensString(value.slice(0, s))) return;
      // Only in front of nothing, a space or a closing bracket: in front of a
      // word the pair would land around nothing the person meant.
      if (/[\w$]/.test(value[s] || "")) return;
      e.preventDefault();
      insert(field, e.key + close, s + 1);
      return;
    }

    // A closing bracket typed alone on its line goes back to the line that
    // opened it.
    if (")]}".includes(e.key) && s === end) {
      const lineStart = value.lastIndexOf("\n", s - 1) + 1;
      const open = openAt(value, s);
      if (open >= 0 && open < lineStart && PAIRS[value[open]] === e.key && /^[ \t]*$/.test(value.slice(lineStart, s))) {
        const indent = indentOf(value, open);
        if (value.slice(lineStart, s) !== indent) {
          e.preventDefault();
          const over = value[s] === e.key;
          field.selectionStart = lineStart;
          field.selectionEnd = over ? s + 1 : s;
          insert(field, indent + e.key);
          return;
        }
      }
    }

    // A closing bracket typed where the same one already is steps over it.
    if (CLOSERS.has(e.key) && s === end && value[s] === e.key) {
      e.preventDefault();
      field.selectionStart = field.selectionEnd = s + 1;
      return;
    }

    // Backspace between an empty pair removes both halves.
    if (e.key === "Backspace" && s === end && s > 0 && PAIRS[value[s - 1]] === value[s]) {
      e.preventDefault();
      field.selectionStart = s - 1;
      field.selectionEnd = s + 1;
      insert(field, "");
      return;
    }

    // Enter keeps the line's indentation, and the brackets' depth: after an
    // opening bracket the next line is one step in, and a closing bracket that
    // ends up at the start of a line goes back to the line that opened it.
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      const lineStart = value.lastIndexOf("\n", s - 1) + 1;
      const own = /^[ \t]*/.exec(value.slice(lineStart, s))[0];
      // The blanks on either side of the caret would end one line and start
      // the other.
      let from = s;
      while (from > lineStart && (value[from - 1] === " " || value[from - 1] === "\t")) from--;
      let to = end;
      while (value[to] === " " || value[to] === "\t") to++;
      const open = openAt(value, from);
      const base = open >= 0 ? indentOf(value, open) : own;
      const closes = open >= 0 && value[to] === PAIRS[value[open]];
      field.selectionStart = from === lineStart ? s : from;
      field.selectionEnd = to;
      if (open >= 0 && open === from - 1) {
        const inner = base + INDENT;
        if (closes) insert(field, "\n" + inner + "\n" + base, field.selectionStart + 1 + inner.length);
        else insert(field, "\n" + inner);
      } else if (closes) {
        insert(field, "\n" + base);
      } else {
        insert(field, "\n" + own);
      }
    }
  });
}

const OPENERS = new Set(["(", "[", "{"]);
