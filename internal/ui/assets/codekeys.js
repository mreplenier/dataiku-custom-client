// What a code field does with the keys an editor is expected to handle:
// brackets and quotes closed as they are opened, typed over when the closing
// one is already there, removed in pairs; a selection wrapped rather than
// replaced; the line's indentation carried to the next; and the case of a
// selection changed in place, and Tab / Maj+Tab indenting and dedenting the
// lines it covers.
//
// Every change goes through insertText, which is what keeps the text area's
// own undo stack: Ctrl+Z undoes a pair as one keystroke, as it was typed.
// The field's input event fires from there too, so its owner repaints and
// saves exactly as it does for typing.

const PAIRS = { "(": ")", "[": "]", "{": "}", "'": "'", '"': '"' };
const CLOSERS = new Set([")", "]", "}", "'", '"']);

// A quote is closed only where a string can start: not inside a word — the
// apostrophe of "l'année" in a comment is not the start of a string.
function opensString(before) {
  return !/[\w'"]$/.test(before);
}

function insert(field, text, selectStart, selectEnd) {
  field.focus();
  // execCommand is deprecated and still the only way to edit a text area
  // without wiping its undo history; where it is missing, the edit is made
  // by hand and the history is the price.
  if (!document.execCommand("insertText", false, text)) {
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

const INDENT = "    ";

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

    // The case of the selection, in place. Ctrl+Maj+U and Ctrl+Maj+L, as in
    // the editors people come from; the selection stays selected, so the two
    // can be tried one after the other. Alt+U and Alt+L do the same: on Linux,
    // IBus and GTK take Ctrl+Maj+U for Unicode entry before the page sees it.
    const chord = mod && e.shiftKey && !e.altKey;
    const altChord = alt && !mod && !e.shiftKey;
    if ((chord || altChord) && (e.code === "KeyU" || e.code === "KeyL")) {
      if (s === end) return;
      e.preventDefault();
      const text = value.slice(s, end);
      insert(field, e.code === "KeyU" ? text.toUpperCase() : text.toLowerCase(), s, end);
      return;
    }
    if (mod || alt) return;

    if (e.key === "Tab") {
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

    // Enter keeps the line's indentation, and opens a block between brackets.
    if (e.key === "Enter" && !e.shiftKey) {
      const lineStart = value.lastIndexOf("\n", s - 1) + 1;
      const indent = /^[ \t]*/.exec(value.slice(lineStart, s))[0];
      const between = s === end && OPENERS.has(value[s - 1]) && PAIRS[value[s - 1]] === value[s];
      e.preventDefault();
      if (between) {
        const inner = indent + "    ";
        insert(field, "\n" + inner + "\n" + indent, s + 1 + inner.length);
      } else {
        insert(field, "\n" + indent);
      }
    }
  });
}

const OPENERS = new Set(["(", "[", "{"]);
