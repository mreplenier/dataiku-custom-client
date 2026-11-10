// Closing by clicking elsewhere.
//
// The rule already existed, copied into three files, and this repo has paid once
// for a behaviour copied without its context: "the wheel closes the context
// menu", true of a menu laid over the canvas, closed a panel at the exact
// moment one scrolled its list to read it. So: one implementation, and the
// differences passed as arguments rather than rewritten.
//
// Two kinds, and "elsewhere" does not mean the same thing to them:
//
//   - What is consulted — the top bar's dropdowns — closes on a press anywhere
//     that is neither itself nor what opens it.
//   - What is worked in — the editor, the settings — closes only on a press *on
//     the canvas*, because that is the one click that means "I am looking at the
//     flow now". The composer and the removal panel are not in this: their
//     gesture *is* a click on the canvas, and closing them on it would break
//     them. The storage panel of a selection is the same: shift-click changes
//     its set.
//
// And never on the wheel: these panels have scrollbars of their own, and
// closing on the wheel closes them while they are being read.

// SAFE is what floats above everything else. A press in there is "elsewhere" to
// nobody: the context menu acts on what it covers, the palette and the
// settings are modal, and the tour's card is about what is open beside it.
const SAFE = "#menu, #palette, #shortcuts, #settings, #tour";

// closeOnOutside calls close() when a press lands outside `inside`.
//
// isOpen is asked for rather than worked out: depending on the panel, being
// open reads off a `hidden`, a class or a piece of state, and guessing here
// would get it wrong.
export function closeOnOutside({ isOpen, inside, close }) {
  window.addEventListener("pointerdown", (e) => {
    if (!isOpen()) return;
    if (!(e.target instanceof Element)) return;
    if (e.target.closest(`${inside}, ${SAFE}`)) return;
    close();
  }, true);
}

// closeOnCanvas closes when a click lands on the flow itself — a card, a zone
// or empty space. This is the version for working panels: the rest of the
// window, the top bar included, leaves them alone, because one goes there
// precisely to act on what they are showing.
//
// A click, not a press: dragging the flow is how one looks for what the open
// panel is about — the table a query reads, the dataset a column comes from —
// and closing the panel at the start of the drag took it away at the moment it
// was being used. So the decision waits for the release, and a pointer that
// travelled is a pan. The slack is the flow's own, which is what tells a click
// with a shaky hand from a drag there.
const CLICK_SLACK = 3;

export function closeOnCanvas({ isOpen, close }) {
  const canvas = document.getElementById("canvas");
  if (!canvas) return;
  const down = new Map();
  canvas.addEventListener("pointerdown", (e) => {
    // The right button opens the card's menu: it is not "I am looking at the
    // flow now", and closing the editor on it took away the recipe that the
    // menu's « Ouvrir à côté » is meant to be compared with.
    if (e.button !== 0) return;
    down.set(e.pointerId, { x: e.clientX, y: e.clientY, open: isOpen() });
  }, true);
  canvas.addEventListener("pointercancel", (e) => down.delete(e.pointerId), true);
  canvas.addEventListener("pointerup", (e) => {
    const d = down.get(e.pointerId);
    down.delete(e.pointerId);
    if (!d || !d.open || !isOpen()) return;
    if (Math.abs(e.clientX - d.x) + Math.abs(e.clientY - d.y) > CLICK_SLACK) return;
    close();
  }, true);
}
