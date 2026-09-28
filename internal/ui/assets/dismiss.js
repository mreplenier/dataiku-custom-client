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
//     them.
//
// And never on the wheel: these panels have scrollbars of their own, and
// closing on the wheel closes them while they are being read.

// SAFE is what floats above everything else. A press in there is "elsewhere" to
// nobody: the context menu acts on what it covers, and the palette and the
// settings are modal.
const SAFE = "#menu, #palette, #settings";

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

// closeOnCanvas closes when the press lands on the flow itself — a card, a zone
// or empty space. This is the version for working panels: the rest of the
// window, the top bar included, leaves them alone, because one goes there
// precisely to act on what they are showing.
export function closeOnCanvas({ isOpen, close }) {
  const canvas = document.getElementById("canvas");
  if (!canvas) return;
  canvas.addEventListener("pointerdown", () => {
    if (isOpen()) close();
  }, true);
}
