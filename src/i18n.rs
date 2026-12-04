//! The interface language: English, or French when the settings say so.
//!
//! Every text carries both versions where it is written, `tr("Delete",
//! "Supprimer")`, so a sentence reads in place and nothing is looked up by
//! key. Tests run in French: the golden files were recorded from the Go
//! client, which spoke only French.

use std::sync::atomic::{AtomicBool, Ordering::Relaxed};

static FRENCH: AtomicBool = AtomicBool::new(cfg!(test));

/// The values `Config::language` may take: English by default.
pub const LANGUAGES: [&str; 2] = ["", "fr"];

/// Switches the interface to `language`, one of `LANGUAGES`. Tests stay in
/// French whatever configuration they save.
pub fn set(language: &str) {
    if !cfg!(test) {
        FRENCH.store(language == "fr", Relaxed);
    }
}


pub fn french() -> bool {
    FRENCH.load(Relaxed)
}

/// `en` or `fr`, whichever the interface speaks.
pub fn tr<T>(en: T, fr: T) -> T {
    if french() { fr } else { en }
}

/// Serializes a pair in English and in French as the interface speaks.
pub fn said<S: serde::Serializer>(&[en, fr]: &[&'static str; 2], s: S) -> Result<S::Ok, S::Error> {
    s.serialize_str(tr(en, fr))
}
