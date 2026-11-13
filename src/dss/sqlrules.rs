//! What the person can switch off in the SQL editor: each remark of the linter
//! and each thing « Formater » does. The lists live here, next to the code that
//! raises the remarks and does the changes, and the settings panel is drawn
//! from them — a rule added to the linter without an entry here would be one
//! nobody could turn off, so a test reads the two against each other.

use std::collections::HashSet;

use serde::Serialize;

use super::sqlformat::KeywordCase;

/// One remark of the linter, as the person is told about it.
#[derive(Clone, Debug, Serialize)]
pub struct SqlRule {
    pub id: &'static str,
    /// "warn" or "info", as a lint note.
    pub level: &'static str,
    pub title: &'static str,
    /// What the rule reads, in a sentence.
    pub detail: &'static str,
    /// The rule is for the output of a recipe and is not raised in the
    /// console, where a query is read once on screen.
    pub recipe: bool,
}

/// The linter's rules, in the order the settings list them: what looks like an
/// error first.
pub const LINT_RULES: &[SqlRule] = &[
    SqlRule { id: "join-without-on", level: "warn", title: "JOIN sans condition", recipe: false, detail: "Un JOIN sans ON ni USING associe chaque ligne d'un côté à chaque ligne de l'autre." },
    SqlRule { id: "comma-join", level: "warn", title: "FROM a, b sans WHERE", recipe: false, detail: "Une jointure par virgule sans WHERE n'a aucune condition." },
    SqlRule { id: "null-comparison", level: "warn", title: "= NULL", recipe: false, detail: "Une comparaison à NULL n'est jamais vraie : IS NULL / IS NOT NULL." },
    SqlRule { id: "write-without-where", level: "warn", title: "DELETE / UPDATE sans WHERE", recipe: false, detail: "Toutes les lignes de la table sont concernées." },
    SqlRule { id: "missing-comma", level: "warn", title: "Virgule oubliée", recipe: false, detail: "Deux colonnes se suivent dans le SELECT sans virgule, la seconde étant lue comme un alias." },
    SqlRule { id: "trailing-comma", level: "warn", title: "Virgule en trop", recipe: false, detail: "Une virgule reste avant le FROM, ou deux se suivent." },
    SqlRule { id: "double-comma", level: "warn", title: "Deux virgules de suite", recipe: false, detail: "Il manque une colonne entre les deux." },
    SqlRule { id: "unknown-column", level: "warn", title: "Colonne inconnue", recipe: false, detail: "Une colonne que les tables lues n'ont pas, avec « peut-être … ? » à une faute près. Seulement quand le schéma de toutes les tables du FROM est lu." },
    SqlRule { id: "not-in-null", level: "info", title: "NOT IN sur une sous-requête", recipe: false, detail: "Ne rend aucune ligne dès que la sous-requête contient un NULL ; NOT EXISTS n'a pas ce piège." },
    SqlRule { id: "union-distinct", level: "info", title: "UNION sans ALL ni DISTINCT", recipe: false, detail: "UNION retire les doublons, ce qui coûte un tri : à choisir exprès." },
    SqlRule { id: "select-star", level: "info", title: "SELECT * en sortie", recipe: true, detail: "Le schéma de la sortie suit celui des entrées sans qu'on le voie." },
    SqlRule { id: "distinct-join", level: "info", title: "DISTINCT avec JOIN", recipe: true, detail: "Le DISTINCT retire aussi les doublons que la jointure a créés." },
    SqlRule { id: "limit-without-order", level: "info", title: "LIMIT sans ORDER BY", recipe: true, detail: "Les lignes gardées ne sont pas toujours les mêmes d'une exécution à l'autre." },
    SqlRule { id: "order-in-output", level: "info", title: "ORDER BY final sans LIMIT", recipe: true, detail: "Une table n'a pas d'ordre : la base peut ne pas le garder." },
    SqlRule { id: "whitespace", level: "info", title: "Blancs que « Formater » retirerait", recipe: true, detail: "Espaces en fin de ligne et tabulations — seulement ceux que les étapes de « Formater » ci-dessus changeraient." },
];

/// One thing « Formater » does besides the case of the words, which has its
/// own setting.
#[derive(Clone, Debug, Serialize)]
pub struct FormatStep {
    pub id: &'static str,
    pub title: &'static str,
    pub detail: &'static str,
}

/// The formatter's steps, all on unless the person says otherwise.
pub const FORMAT_STEPS: &[FormatStep] = &[
    FormatStep { id: "trailing-space", title: "Retirer les espaces en fin de ligne", detail: "Dans le code comme dans les commentaires." },
    FormatStep { id: "tabs", title: "Remplacer les tabulations par des espaces", detail: "Quatre espaces par tabulation, hors des chaînes." },
    FormatStep { id: "final-newline", title: "Terminer par une seule fin de ligne", detail: "Les lignes vides à la fin disparaissent, et une fin de ligne est ajoutée." },
    FormatStep { id: "lowercase-names", title: "Écrire les noms de colonnes et de tables en minuscules", detail: "Hors guillemets, chemins JSON (col:Cle) et chemins de stage, où la casse compte." },
    FormatStep { id: "wrap-args", title: "Un argument par ligne dans un appel de fonction", detail: "Dès deux arguments, la parenthèse fermante sur sa ligne ; IN, VALUES, OVER et les types ne sont pas touchés." },
    FormatStep { id: "indent", title: "Indenter le contenu des parenthèses", detail: "Ce qu'une parenthèse ouvre en fin de ligne passe quatre espaces sous sa ligne, et la parenthèse fermante revient à son niveau ; le reste garde son indentation." },
    FormatStep { id: "leading-commas", title: "Virgules en début de ligne", detail: "Une virgule en fin de ligne passe devant la ligne suivante, sans rien changer d'autre." },
];

pub fn known_lint_rule(id: &str) -> bool {
    LINT_RULES.iter().any(|r| r.id == id)
}

pub fn known_format_step(id: &str) -> bool {
    FORMAT_STEPS.iter().any(|s| s.id == id)
}

/// How « Formater » is asked to work. The default is every step on, the words
/// left as written.
#[derive(Clone, Debug, Default)]
pub struct FormatOptions {
    pub keywords: KeywordCase,
    /// The steps switched off, by id.
    pub off: HashSet<String>,
}

impl FormatOptions {
    pub fn on(&self, step: &str) -> bool {
        !self.off.contains(step)
    }
}

/// What the linter is asked to read. The default is every rule on.
#[derive(Clone, Debug, Default)]
pub struct LintOptions {
    /// The rules switched off, by id.
    pub off: HashSet<String>,
    /// The "whitespace" rule marks what the formatter would change: a tab it
    /// has been told to keep is not a remark.
    pub format: FormatOptions,
}

impl LintOptions {
    pub fn on(&self, rule: &str) -> bool {
        !self.off.contains(rule)
    }
}
