// Line numbers, beside the code.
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
    gutter.firstElementChild.innerHTML = numbers(lines);
    // On the wrapper, because the code layers need it too: the text starts
    // where the gutter ends.
    gutter.parentElement.style.setProperty("--gut-w", String(lines).length + "ch");
  }
  markActive(gutter, code);
  moveGutter(gutter, code);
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
  const line = lineAt(code.value, code.selectionStart);
  const was = gutter.querySelector(".is-active");
  const now = gutter.firstElementChild.children[line - 1];
  if (was === now) return;
  if (was) was.classList.remove("is-active");
  if (now) now.classList.add("is-active");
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
function numbers(lines) {
  const out = new Array(lines);
  for (let i = 0; i < lines; i++) out[i] = `<span>${i + 1}</span>`;
  return out.join("");
}
