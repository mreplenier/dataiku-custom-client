// A text area that colours its code: the three layers of the editor — the
// coloured copy behind the text, the line numbers beside it, the selection
// drawn by the page — kept lined up, and the code keys.
//
// The recipe editor, the composer and the scenario's script each carry their
// own copy of this wiring. It is here once for the console, with the reasons
// the layers have to be moved and not scrolled kept where they were written
// (editor.js, gutter.js).

import { highlight, isHighlightable } from "./highlight.js";
import { wireCodeKeys } from "./codekeys.js";
import { syncGutter, moveGutter, markActive } from "./gutter.js";

// wireCodeField returns { paint }, to call after the text is set from code:
// typing repaints by itself.
export function wireCodeField({ code, hl, gutter, type }) {
  // The bracket the caret lights: only the colours are redrawn when it moves,
  // and only when a bracket is near either place it was.
  let lit = null;
  const caretNow = () =>
    document.activeElement === code && code.selectionStart === code.selectionEnd ? code.selectionStart : null;

  function paint() {
    const text = code.value;
    const coloured = isHighlightable(text);
    code.classList.toggle("coloured", coloured);
    lit = caretNow();
    // The trailing newline is not decoration: a text area counts a final
    // newline as a line and a <pre> does not, and without it every glyph past
    // the end of a long text lands on the wrong colour.
    hl.firstElementChild.innerHTML = coloured ? highlight(text, type(), { pairs: true, caret: lit }) + "\n" : "";
    syncGutter(gutter, code);
    syncScroll();
  }

  // The coloured copy is moved by what the text area reports, not scrolled: the
  // two have different client heights (the scrollbar), so a scrolled copy is
  // clamped short of the text at the bottom of a long one.
  function syncScroll() {
    hl.firstElementChild.style.transform = `translate(${-code.scrollLeft}px, ${-code.scrollTop}px)`;
    moveGutter(gutter, code);
  }

  function repaintPairs() {
    const text = code.value;
    if (!isHighlightable(text)) return;
    const near = (at) => at !== null && /[()[\]{}]/.test((text[at - 1] || "") + (text[at] || ""));
    const caret = caretNow();
    if (caret === lit || (!near(caret) && !near(lit))) {
      lit = caret;
      return;
    }
    lit = caret;
    hl.firstElementChild.innerHTML = highlight(text, type(), { pairs: true, caret }) + "\n";
  }

  code.addEventListener("input", paint);
  code.addEventListener("scroll", syncScroll);
  code.addEventListener("click", () => markActive(gutter, code));
  code.addEventListener("blur", repaintPairs);
  // The caret moves for more reasons than typing — a click, an arrow key, a
  // drag — and only the document hears about all of them.
  document.addEventListener("selectionchange", () => {
    if (document.activeElement !== code) return;
    markActive(gutter, code);
    repaintPairs();
  });
  wireCodeKeys(code);
  return { paint };
}
