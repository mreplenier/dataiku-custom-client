// Shared access to the local API. Both the flow shell and the settings panel go
// through here so the session token and the error shape are handled in exactly
// one place.

export class AppError extends Error {
  constructor(message, hint) {
    super(message);
    this.hint = hint;
  }
}

async function request(path, { method = "GET", params = {}, body } = {}) {
  const url = new URL(path, location.origin);
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== "") url.searchParams.set(k, v);
  }

  const headers = { "X-DKU-Token": window.DKU_TOKEN };
  const init = { method, headers };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }

  const resp = await fetch(url, init);
  const text = await resp.text();

  let payload = null;
  try {
    payload = text ? JSON.parse(text) : null;
  } catch {
    // A non-JSON body means something other than our server answered, which is
    // worth reporting verbatim rather than as a parse error.
    throw new AppError(`Réponse inattendue du serveur local (${resp.status})`, text.slice(0, 200));
  }
  if (!resp.ok) throw new AppError(payload?.error || `Erreur ${resp.status}`, payload?.hint);
  return payload;
}

export function api(path, params = {}) {
  return request(path, { params });
}

export function apiPost(path, body) {
  return request(path, { method: "POST", body });
}

export function apiPut(path, body) {
  return request(path, { method: "PUT", body });
}

export function apiDelete(path, body) {
  return request(path, { method: "DELETE", body });
}

// softBreak escapes an identifier and marks where it may be split across lines:
// after each separator, and never inside a word.
//
// A real instance's names are `int_core_i_gesp_i_releves_dossiers` and
// `NUMERO_DOSSIER_ETABLISSEMENT_REFERENT`. With no break opportunity in them a
// browser either overflows or, with `word-break: break-all`, cuts wherever the
// line happens to end — which gave `NUMERO_DOSSIER_ETABLISSEMENT_REFEREN` on one
// line and `T` alone on the next. At the underscores the same name reads.
//
// `<wbr>` is an opportunity, not a character: nothing is added to what a
// copy-paste yields, unlike a soft hyphen. Escaping happens first, and the
// separators looked for appear in no HTML entity, so the markup is untouched.
export function softBreak(s) {
  return escapeHTML(s).replace(/[_.\-/]/g, "$&<wbr>");
}

export function escapeHTML(s) {
  return String(s).replace(/[&<>"']/g, (c) =>
    ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}
