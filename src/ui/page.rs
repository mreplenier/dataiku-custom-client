//! The page and the files it loads, embedded in the binary.

use std::sync::LazyLock;

use axum::extract::{Path, State};
use axum::http::{HeaderValue, StatusCode, header};
use axum::response::{IntoResponse, Response};
use rust_embed::RustEmbed;
use serde_json::Value;

use super::Server;

#[derive(RustEmbed)]
#[folder = "src/ui/assets"]
struct Assets;

/// Every ES module the page imports, announced in its head. The browser
/// otherwise finds them one level of imports at a time — app.js, then what
/// app.js imports, then what those import — and the page cannot run until the
/// deepest one has arrived.
static MODULES: LazyLock<Vec<String>> = LazyLock::new(|| {
    let mut out: Vec<String> = Assets::iter().filter(|p| p.ends_with(".js") && !p.contains('/')).map(|p| p.into_owned()).collect();
    out.sort();
    out
});

static INDEX: LazyLock<String> =
    LazyLock::new(|| String::from_utf8(Assets::get("index.html").expect("embedded index.html").data.into_owned()).expect("index.html is UTF-8"));

/// What the page is stamped with when it is served.
pub(crate) struct PageData<'a> {
    pub token: &'a str,
    pub theme: &'a str,
    pub names: &'a str,
    pub prefs: Value,
    pub hold: bool,
    pub instances: Value,
}

const MODULE_LOOP: &str = "{{range .Modules}}<link rel=\"modulepreload\" href=\"/static/{{.}}\">\n{{end}}";

/// index.html filled in. The page is the Go client's template, and its few
/// actions are replaced here with the escaping html/template gives each
/// context: an attribute, a JavaScript value, a JavaScript string.
pub(crate) fn render(page: &PageData) -> String {
    let modules: String =
        MODULES.iter().map(|m| format!("<link rel=\"modulepreload\" href=\"/static/{}\">\n", attr(m))).collect();
    INDEX
        .replace(MODULE_LOOP, &modules)
        .replace("{{.Lang}}", crate::i18n::tr("en", "fr"))
        .replace("{{.Theme}}", &attr(page.theme))
        .replace("{{.Prefs}}", &js_value(&page.prefs))
        .replace("{{.Token}}", &js_string(page.token))
        .replace("{{.Hold}}", if page.hold { "true" } else { "false" })
        .replace("{{.Names}}", &js_string(page.names))
        .replace("{{.Instances}}", &js_value(&page.instances))
}

fn attr(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for c in s.chars() {
        match c {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&#34;"),
            '\'' => out.push_str("&#39;"),
            _ => out.push(c),
        }
    }
    out
}

/// JSON that cannot end the script it sits in: no `<`, `>` or `&` to close a
/// tag or open a comment, and no line separator JavaScript reads as a newline.
fn js_value(v: &Value) -> String {
    let raw = serde_json::to_string(v).unwrap_or_else(|_| "null".into());
    let mut out = String::with_capacity(raw.len());
    for c in raw.chars() {
        match c {
            '<' => out.push_str("\\u003c"),
            '>' => out.push_str("\\u003e"),
            '&' => out.push_str("\\u0026"),
            '\u{2028}' => out.push_str("\\u2028"),
            '\u{2029}' => out.push_str("\\u2029"),
            _ => out.push(c),
        }
    }
    out
}

/// The inside of a JavaScript string literal: anything that is not plainly a
/// letter, a digit or one of a few harmless marks is written as an escape.
fn js_string(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for c in s.chars() {
        if c.is_ascii_alphanumeric() || matches!(c, '_' | '-' | '.' | ' ' | ',' | ':' | '/') {
            out.push(c);
        } else {
            let mut buf = [0u16; 2];
            for unit in c.encode_utf16(&mut buf) {
                out.push_str(&format!("\\u{unit:04x}"));
            }
        }
    }
    out
}

pub(crate) async fn handle_index(State(s): State<Server>) -> Response {
    // The theme to open in is stamped on <html> with the page, so the inline
    // script can apply it before the first paint: asked for over the API, it
    // would arrive after the page had already flashed the other one. The case
    // columns are read in is stamped the same way, so that the first schema
    // drawn is already in it; and so is the instance list, which asked for
    // over the API would be a round trip that only starts once every module
    // has been evaluated, with the flow's own request waiting behind it.
    let cfg = s.config();
    let html = render(&PageData {
        token: &s.token,
        theme: &cfg.theme,
        names: &cfg.sql_names,
        prefs: serde_json::to_value(s.prefs.snapshot()).unwrap_or_default(),
        hold: s.presence.holding(),
        instances: serde_json::to_value(s.instance_listing()).unwrap_or_default(),
    });
    let mut resp = html.into_response();
    let h = resp.headers_mut();
    h.insert(header::CONTENT_TYPE, HeaderValue::from_static("text/html; charset=utf-8"));
    // No caching: the token is baked into the page and must not be reused
    // across server restarts.
    h.insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
    resp
}

fn content_type(path: &str) -> &'static str {
    match path.rsplit('.').next().unwrap_or("") {
        "js" => "text/javascript; charset=utf-8",
        "css" => "text/css; charset=utf-8",
        "html" => "text/html; charset=utf-8",
        "svg" => "image/svg+xml",
        "png" => "image/png",
        "woff2" => "font/woff2",
        "json" => "application/json",
        "txt" => "text/plain; charset=utf-8",
        _ => "application/octet-stream",
    }
}

/// An embedded file, for what is served other than as a static file.
pub(crate) fn asset(path: &str) -> Option<Vec<u8>> {
    Assets::get(path).map(|f| f.data.into_owned())
}

pub(crate) async fn handle_static(Path(path): Path<String>) -> Response {
    let Some(file) = Assets::get(&path) else {
        return super::plain(StatusCode::NOT_FOUND, "404 page not found");
    };
    let mut resp = file.data.into_owned().into_response();
    resp.headers_mut().insert(header::CONTENT_TYPE, HeaderValue::from_static(content_type(&path)));
    resp
}
