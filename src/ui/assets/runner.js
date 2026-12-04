import { tr } from "./i18n.js";
// A press of Exécuter, and the two questions the server can ask back.
//
// The answer to a run is not always rows. The database may be unable to stop
// at the limit (the whole query would run for a hundred rows), or the text may
// do more than touch its session (an INSERT, a DROP). Neither is a cost a
// click should incur, so the server says so without running anything, the
// button arms for a few seconds under a new name, and the second press is the
// choice. Writes accepted stay accepted across the other question, so that one
// choice is not asked twice.
//
// Shared by the recipe editor and the console: the arming is the same gesture
// in both, and it is the part that must not differ.

const ARM_MS = 6000;

// createRunner owns one button.
//
//   request({unbounded, writes, statement})  sends the run; resolves to the
//                                            server's answer
//   show(result)                             draws a result — see below
//   snapshot()                               the text being run, stamped on the
//                                            result so a later edit can say the
//                                            rows are about older text
//
// `show` receives one of { loading }, { error, place }, { statements, why, variables },
// { willWrite, sql, variables }, { confirm } or { data }, each with `of`.
export function createRunner({ button, request, show, snapshot = () => "" }) {
  let timer = null;
  // What the armed press stands for: "whole" or "writes".
  let kind = "";
  let writesOk = false;

  function disarm() {
    clearTimeout(timer);
    timer = null;
    kind = "";
    button.classList.remove("armed");
    button.textContent = tr("Run", "Exécuter");
  }

  function arm(what, label) {
    button.classList.add("armed");
    button.textContent = label;
    kind = what;
    timer = setTimeout(disarm, ARM_MS);
  }

  // run sends the text. `before` is awaited after the arming is read and
  // before anything is sent — the editor saves there, so that what DSS holds is
  // what runs. A `before` that answers false stops the run: the save was refused
  // and what would run is not the code on screen. `alive` says the thing being run is still on screen: an answer
  // for a recipe that has since been closed is dropped.
  async function run(statement = 0, { before = null, alive = () => true } = {}) {
    const unbounded = kind === "whole";
    writesOk = kind === "writes" || (writesOk && !!timer);
    disarm();
    if (before && (await before()) === false) return;
    if (!alive()) return;

    show({ loading: true, of: snapshot() });
    try {
      const res = await request({ unbounded, writes: writesOk, statement });
      if (!alive()) return;
      if (res.statements) {
        show({ statements: res.statements, why: res.why, variables: res.variables, of: snapshot() });
      } else if (res.willWrite) {
        // A script that changes more than its session is not a read, and what
        // it would do is said before anything is sent: the button arms, the
        // statements are on screen, and the second press is the choice.
        show({ willWrite: res.willWrite, sql: res.pending, variables: res.variables, of: snapshot() });
        arm("writes", tr("Run and write", "Exécuter et écrire"));
      } else if (res.needsConfirm) {
        show({ confirm: res, of: snapshot() });
        arm("whole", tr("Run whole", "Exécuter en entier"));
      } else {
        show({ data: res, of: snapshot() });
      }
    } catch (err) {
      if (!alive()) return;
      // place: where in the text the database's message points (dss/sqlerror.go).
      show({ error: err.hint ? `${err.message} — ${err.hint}` : err.message, place: err.data?.place || null, of: snapshot() });
    }
  }

  // armed says a question was asked and its answer is awaited: what is sent by
  // the next press is what the question was about.
  return { run, disarm, armed: () => timer !== null };
}
