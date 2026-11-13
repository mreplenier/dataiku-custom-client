// Line numbers, beside the code — and the selection, behind it.
//
// A third layer over the two that were already there, and it follows the same
// rule as the coloured copy: it is not a second scrolling box kept in step with
// the first, it is a strip that gets *moved* by exactly what the text area
// reports. Anything that scrolls on its own drifts, because a text area with
// scrollbars and a box without them do not have the same client height, and the
// browser clamps the shorter one at the bottom of a long recipe.
//
// It counts lines rather than measuring them, which is only right because the
// field never wraps: `wrap="off"` and `white-space: pre`, so one line of text is
// one row on screen. Wrapping would break the count into a measurement, and
// then this would have to be a measurement of the text area's own layout.

// syncGutter redraws the numbers when there is a different number of them, and
// puts the strip where the text is.
//
// Redrawn only on a change of count: this runs on every keystroke, and a recipe
// of two thousand lines would otherwise rebuild two thousand nodes to answer a
// comma. The width follows the number of digits — three digits and four do not
// take the same room, and a gutter that kept the widest would push the code
// right for nothing.
export function syncGutter(gutter, code) {
  const lines = countLines(code.value);
  if (gutter.dataset.lines !== String(lines)) {
    gutter.dataset.lines = String(lines);
    gutter.firstElementChild.innerHTML = numbers(lines, gutter._marks);
    // On the wrapper, because the code layers need it too: the text starts
    // where the gutter ends.
    gutter.parentElement.style.setProperty("--gut-w", String(lines).length + "ch");
  }
  markActive(gutter, code);
  moveGutter(gutter, code);
}

// markGutter colours the numbers of the lines a remark is about: a Map of line
// to "error", "warn" or "info". Kept on the strip, because the numbers are rebuilt when
// the count of lines changes and the colours have to come with them.
export function markGutter(gutter, levels) {
  const was = gutter._marks;
  gutter._marks = levels;
  const spans = gutter.firstElementChild.children;
  for (const [line] of was || []) if (!levels.has(line)) spans[line - 1]?.classList.remove("lint-error", "lint-warn", "lint-info");
  for (const [line, level] of levels) {
    const s = spans[line - 1];
    if (!s) continue;
    s.classList.toggle("lint-error", level === "error");
    s.classList.toggle("lint-warn", level === "warn");
    s.classList.toggle("lint-info", level === "info");
  }
}

// markActive lights the number of the line the caret is on.
//
// The cue every code editor gives, and the cheapest one there is: the column is
// already there and reading it is already a habit. Nothing else moves — no band
// across the code, which would fight the syntax colours and, behind a
// transparent text area, would have to be drawn on a third layer to stay
// aligned with them.
//
// The newlines are counted rather than the text split, because this runs on
// every keystroke and every arrow key: a split of eighty kilobytes to find out
// that the caret moved one character is eighty kilobytes of garbage per press.
export function markActive(gutter, code) {
  paintSelection(gutter, code);
  const line = lineAt(code.value, code.selectionStart);
  const was = gutter.querySelector(".is-active");
  const now = gutter.firstElementChild.children[line - 1];
  if (was === now) return;
  if (was) was.classList.remove("is-active");
  if (now) now.classList.add("is-active");
}

// paintSelection draws the selection as a code editor does: one block, line
// ends included, blank lines included.
//
// The text area's own selection is made invisible (app.css) and this one is
// drawn instead, on a layer behind the glyphs. Chromium paints a text area's
// selection under glyphs only, so a selection across a blank line read as two
// islands, as if the blank were left out of it; whether it paints line ends
// once ::selection is styled depends on the build — the headless one here did,
// the user's WebView did not. Drawn by the page, it is the same everywhere.
//
// The layer is laid out as the code is — a <pre> of the same metrics, the same
// text in a transparent ink — so it lines up by construction, at whatever size
// the field's font is. Each selected line end gets a space, which is the width
// a blank line shows. Lines before the selection are written empty: they carry
// nothing to paint, and this runs on every move of a drag, so the cost is the
// selection's length, not the recipe's.
function paintSelection(gutter, code) {
  const layer = selectionLayer(gutter);
  const { value, selectionStart: start, selectionEnd: end } = code;
  let html = "";
  if (end > start) {
    const lineStart = value.lastIndexOf("\n", start - 1) + 1;
    const before = lineAt(value, start) - 1;
    const picked = escapeHTML(value.slice(start, end)).replace(/\n/g, " \n");
    html = "\n".repeat(before) + escapeHTML(value.slice(lineStart, start)) +
      `<span class="sel">${picked}</span>`;
  }
  if (layer.dataset.html !== html) {
    layer.dataset.html = html;
    layer.firstElementChild.innerHTML = html;
  }
}

// Made on first use, right after the gutter, so that it sits behind the
// coloured copy and the text area: the selection is under the glyphs.
function selectionLayer(gutter) {
  let layer = gutter.nextElementSibling;
  if (layer?.classList.contains("editor-selection")) return layer;
  layer = document.createElement("pre");
  layer.className = "editor-code editor-highlight editor-selection";
  layer.setAttribute("aria-hidden", "true");
  layer.appendChild(document.createElement("code"));
  gutter.after(layer);
  return layer;
}

function escapeHTML(s) {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function lineAt(text, index) {
  let n = 1;
  for (let i = 0; i < index && i < text.length; i++) {
    if (text.charCodeAt(i) === 10) n++;
  }
  return n;
}

export function moveGutter(gutter, code) {
  gutter.firstElementChild.style.transform = `translateY(${-code.scrollTop}px)`;
  // The selection is in the code's own columns, so it follows it sideways too.
  selectionLayer(gutter).firstElementChild.style.transform =
    `translate(${-code.scrollLeft}px, ${-code.scrollTop}px)`;
}

// An empty field is one line, as it is in every editor: the caret is on line 1,
// not on no line at all.
function countLines(text) {
  let n = 1;
  for (let i = 0; i < text.length; i++) {
    if (text.charCodeAt(i) === 10) n++;
  }
  return n;
}

// One element per number, so that the line the caret is on can be told apart
// without the strip being redrawn. It is more nodes than a single run of text,
// and fewer than the coloured copy in front of it already holds for one screen
// of SQL.
function numbers(lines, marks) {
  const out = new Array(lines);
  for (let i = 0; i < lines; i++) {
    const level = marks?.get(i + 1);
    out[i] = level ? `<span class="lint-${level}">${i + 1}</span>` : `<span>${i + 1}</span>`;
  }
  return out.join("");
}
