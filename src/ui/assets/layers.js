// What Escape closes: whatever was opened last.
//
// The panels do not know about each other, and most of them open from a place
// that has no business telling a shared list — a click, a key, an answer
// arriving. So nothing is told. Each layer says how to know it is open and how
// to close it, and the order is learned by watching: every change to the page
// (a `hidden` flipping, a pill redrawn) and every gesture is followed by a look
// at which layers are open, and one that was not there before goes on top.
//
// The list only ever holds order. Whether a layer is open is asked again each
// time, so a panel closed by its cross, by a click on the canvas or by another
// panel taking its seat simply drops out, and nothing can be left stranded on
// the list by a close that bypassed it.

let layers = [];
let stack = [];

// defineLayers takes layers in the order Escape used to close them, which is
// now only the tie-break: two layers that appear in the same instant — a
// selection and the lineage it lights — close the one declared first, as they
// always did. Each is { isOpen(), close() }.
export function defineLayers(list) {
  layers = list;
  stack = [];
  sync();
  // The DOM covers nearly everything: panels toggle `hidden`, and what lives in
  // state (a lineage, an isolation, a diff) is announced by a pill that
  // redraws. The gestures are for the rest — a zone picked on the canvas draws
  // nothing a mutation could see.
  new MutationObserver(sync).observe(document.body, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeFilter: ["hidden"],
  });
  for (const type of ["pointerup", "keyup", "click"]) {
    window.addEventListener(type, () => setTimeout(sync, 0), true);
  }
}

function sync() {
  const open = layers.filter((l) => l.isOpen());
  stack = stack.filter((l) => open.includes(l));
  // Declared first closes first, so among the newcomers it is pushed last.
  for (const l of open.filter((l) => !stack.includes(l)).reverse()) stack.push(l);
}

// closeTopLayer closes the layer opened last and says whether there was one.
export function closeTopLayer() {
  sync();
  const top = stack[stack.length - 1];
  if (!top) return false;
  top.close();
  return true;
}
