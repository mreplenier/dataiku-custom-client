//! Name scopes of a query, for the linter and the completion.

/// The last part of a dotted name as it was written: dots inside quotes or
/// inside `${…}` do not cut it.
pub fn last_written(w: &str) -> &str {
    let (mut quoted, mut braces, mut cut) = (false, 0, None);
    for (i, c) in w.bytes().enumerate() {
        match c {
            b'"' => quoted = !quoted,
            b'{' => braces += 1,
            b'}' if braces > 0 => braces -= 1,
            b'.' if !quoted && braces == 0 => cut = Some(i),
            _ => {}
        }
    }
    match cut {
        Some(i) => &w[i + 1..],
        None => w,
    }
}
