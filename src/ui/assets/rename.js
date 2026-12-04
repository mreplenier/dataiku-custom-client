import { tr } from "./i18n.js";
// The name at the top of a panel, renamed where it is written.
//
// One module because the gesture is the same wherever an object's name heads a
// panel — the inspector, the recipe editor, a dataset's settings — and three
// copies would drift on the one thing that matters here: a rename is a commit
// in the project's history and rewrites what points at the object, so it is
// made by Enter and by nothing else. A click elsewhere gives up, as Escape does.
//
// The field is a sibling of the title rather than the title made editable: the
// title is what the panel morphs (motion.js), and it has to stay the same box.

export function wireInlineRename(title, { allowed, name, commit, label = tr("New name", "Nouveau nom") }) {
  const input = document.createElement("input");
  input.className = "input mono inline-rename";
  input.spellcheck = false;
  input.autocomplete = "off";
  input.setAttribute("aria-label", label);
  input.hidden = true;
  title.after(input);

  const start = () => {
    if (!allowed() || !input.hidden) return;
    input.value = name();
    title.hidden = true;
    input.hidden = false;
    input.focus();
    input.select();
  };
  const end = () => {
    if (input.hidden) return;
    input.hidden = true;
    title.hidden = false;
  };

  title.addEventListener("click", start);
  // Asked again under the pointer: a panel can change what its title names —
  // the inspector shows a scenario under the same heading — without telling.
  title.addEventListener("pointerenter", () => api.refresh());
  input.addEventListener("keydown", (e) => {
    // The shell's shortcuts and the panel's own keys are not this field's.
    e.stopPropagation();
    if (e.key === "Enter") {
      e.preventDefault();
      const next = input.value.trim();
      const was = name();
      end();
      if (next && next !== was) commit(next);
    } else if (e.key === "Escape") {
      e.preventDefault();
      end();
    }
  });
  input.addEventListener("blur", end);

  const api = {
    start,
    end,
    // Whether the title offers itself, said under the pointer and nowhere else.
    refresh() {
      const on = !!allowed();
      title.classList.toggle("renamable", on);
      if (on) title.title = tr("Click to rename (F2)", "Cliquer pour renommer (F2)");
      else title.removeAttribute("title");
      if (!on) end();
    },
  };
  return api;
}
