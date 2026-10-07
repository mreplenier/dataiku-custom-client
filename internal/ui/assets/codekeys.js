// What a code field does with the keys an editor is expected to handle:
// brackets and quotes closed as they are opened, typed over when the closing
// one is already there, removed in pairs; a selection wrapped rather than
// replaced; the line's indentation carried to the next; and the case of a
// selection changed in place.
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
    field.dispatchEvent(new Event("input"));
  }
  if (selectStart !== undefined) {
    field.selectionStart = selectStart;
    field.selectionEnd = selectEnd ?? selectStart;
  }
}

// wireCodeKeys adds the behaviours to a text area. It returns nothing and
// takes nothing back: a field that is read-only is left alone by itself.
export function wireCodeKeys(field) {
  field.addEventListener("keydown", (e) => {
    if (field.readOnly || e.defaultPrevented || e.isComposing) return;
    const { selectionStart: s, selectionEnd: end, value } = field;
    const mod = e.ctrlKey || e.metaKey;

    // The case of the selection, in place. Ctrl+Maj+U and Ctrl+Maj+L, as in
    // the editors people come from; the selection stays selected, so the two
    // can be tried one after the other.
    if (mod && e.shiftKey && !e.altKey && (e.code === "KeyU" || e.code === "KeyL")) {
      if (s === end) return;
      e.preventDefault();
      const text = value.slice(s, end);
      insert(field, e.code === "KeyU" ? text.toUpperCase() : text.toLowerCase(), s, end);
      return;
    }
    if (mod || e.altKey) return;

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
