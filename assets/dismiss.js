// Closing by clicking elsewhere.
//
// The rule already existed, copied into three files, and this repo has paid once
// for a behaviour copied without its context: "the wheel closes the context
// menu", true of a menu laid over the canvas, closed a panel at the exact
// moment one scrolled its list to read it. So: one implementation, and the
// differences passed as arguments rather than rewritten.
//
// Two kinds of panel, and "elsewhere" does not mean the same thing to them:
//
//   - What is consulted — the top bar's dropdowns — closes on a press anywhere
//     that is neither itself nor what opens it.
//   - What is worked in — the editor, the settings — does not
//     close on the canvas at all: a click there is how one looks for what the
//     panel is about, and the composer, the removal panel and the storage panel
//     of a selection make it their gesture. Those leave by their cross, Escape
//     or another panel.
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
