// The light that follows the pointer over a card or a list row.
//
// Only the position is JavaScript's: it is written on the element as --mx and
// --my, and app.css draws the gradient from them. One listener on the document
// rather than one per row, because the palette and the project grid are
// rebuilt on every keystroke and a listener would have to be put back each time.

const GLOWS = ".home-card, .palette-list li:not(.palette-group), .palette-foot";

document.addEventListener("pointermove", (e) => {
  const el = e.target instanceof Element ? e.target.closest(GLOWS) : null;
  if (!el) return;
  const box = el.getBoundingClientRect();
  el.style.setProperty("--mx", `${e.clientX - box.left}px`);
  el.style.setProperty("--my", `${e.clientY - box.top}px`);
}, { passive: true });
