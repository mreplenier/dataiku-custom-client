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

export function escapeHTML(s) {
  return String(s).replace(/[&<>"']/g, (c) =>
    ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}
