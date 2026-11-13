//! Creating datasets and recipes.

use anyhow::{Result, bail};

/// Object names DSS accepts: letters, digits, `_ - .`, at most 255 bytes.
pub fn valid_name(name: &str) -> Result<()> {
    if name.len() > 255 {
        bail!("nom trop long");
    }
    if let Some(c) = name.chars().find(|c| !(c.is_ascii_alphanumeric() || matches!(c, '_' | '-' | '.'))) {
        bail!("caractère interdit dans un nom d'objet : {:?} — lettres, chiffres, _ - et . seulement", c.to_string());
    }
    Ok(())
}

/// The value of one address field, trimmed.
pub fn field_value<'a>(fields: &'a [super::datasets::DatasetField], key: &str) -> &'a str {
    fields.iter().find(|f| f.key == key).map(|f| f.value.trim()).unwrap_or("")
}
