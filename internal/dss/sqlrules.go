package dss

// What the person can switch off in the SQL editor: each remark of the linter
// and each thing « Formater » does. The lists live here, next to the code that
// raises the remarks and does the changes, and the settings panel is drawn from
// them — a rule added in sqllint.go without an entry here would be one nobody
// could turn off, so a test reads the two against each other.

// SQLRule is one remark of the linter, as the person is told about it.
type SQLRule struct {
	ID    string `json:"id"`
	Level string `json:"level"` // "warn" or "info", as LintNote
	Title string `json:"title"`
	// Detail is what the rule reads, in a sentence.
	Detail string `json:"detail"`
	// Recipe says the rule is for the output of a recipe and is not raised in
	// the console, where a query is read once on screen.
	Recipe bool `json:"recipe"`
}

// LintRules are the linter's rules, in the order the settings list them: what
// looks like an error first.
var LintRules = []SQLRule{
	{ID: "join-without-on", Level: "warn", Title: "JOIN sans condition",
		Detail: "Un JOIN sans ON ni USING associe chaque ligne d'un côté à chaque ligne de l'autre."},
	{ID: "comma-join", Level: "warn", Title: "FROM a, b sans WHERE",
		Detail: "Une jointure par virgule sans WHERE n'a aucune condition."},
	{ID: "null-comparison", Level: "warn", Title: "= NULL",
		Detail: "Une comparaison à NULL n'est jamais vraie : IS NULL / IS NOT NULL."},
	{ID: "write-without-where", Level: "warn", Title: "DELETE / UPDATE sans WHERE",
		Detail: "Toutes les lignes de la table sont concernées."},
	{ID: "missing-comma", Level: "warn", Title: "Virgule oubliée",
		Detail: "Deux colonnes se suivent dans le SELECT sans virgule, la seconde étant lue comme un alias."},
	{ID: "trailing-comma", Level: "warn", Title: "Virgule en trop",
		Detail: "Une virgule reste avant le FROM, ou deux se suivent."},
	{ID: "double-comma", Level: "warn", Title: "Deux virgules de suite",
		Detail: "Il manque une colonne entre les deux."},
	{ID: "unknown-column", Level: "warn", Title: "Colonne inconnue",
		Detail: "Une colonne que les tables lues n'ont pas, avec « peut-être … ? » à une faute près. Seulement quand le schéma de toutes les tables du FROM est lu."},
	{ID: "not-in-null", Level: "info", Title: "NOT IN sur une sous-requête",
		Detail: "Ne rend aucune ligne dès que la sous-requête contient un NULL ; NOT EXISTS n'a pas ce piège."},
	{ID: "union-distinct", Level: "info", Title: "UNION sans ALL ni DISTINCT",
		Detail: "UNION retire les doublons, ce qui coûte un tri : à choisir exprès."},
	{ID: "select-star", Level: "info", Title: "SELECT * en sortie", Recipe: true,
		Detail: "Le schéma de la sortie suit celui des entrées sans qu'on le voie."},
	{ID: "distinct-join", Level: "info", Title: "DISTINCT avec JOIN", Recipe: true,
		Detail: "Le DISTINCT retire aussi les doublons que la jointure a créés."},
	{ID: "limit-without-order", Level: "info", Title: "LIMIT sans ORDER BY", Recipe: true,
		Detail: "Les lignes gardées ne sont pas toujours les mêmes d'une exécution à l'autre."},
	{ID: "order-in-output", Level: "info", Title: "ORDER BY final sans LIMIT", Recipe: true,
		Detail: "Une table n'a pas d'ordre : la base peut ne pas le garder."},
	{ID: "whitespace", Level: "info", Title: "Blancs que « Formater » retirerait", Recipe: true,
		Detail: "Espaces en fin de ligne et tabulations — seulement ceux que les étapes de « Formater » ci-dessus changeraient."},
}

// FormatStep is one thing « Formater » does besides the case of the words,
// which has its own setting.
type FormatStep struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// FormatSteps are the formatter's steps, all on unless the person says
// otherwise.
var FormatSteps = []FormatStep{
	{ID: "trailing-space", Title: "Retirer les espaces en fin de ligne",
		Detail: "Dans le code comme dans les commentaires."},
	{ID: "tabs", Title: "Remplacer les tabulations par des espaces",
		Detail: "Quatre espaces par tabulation, hors des chaînes."},
	{ID: "final-newline", Title: "Terminer par une seule fin de ligne",
		Detail: "Les lignes vides à la fin disparaissent, et une fin de ligne est ajoutée."},
	{ID: "lowercase-names", Title: "Écrire les noms de colonnes et de tables en minuscules",
		Detail: "Hors guillemets, chemins JSON (col:Cle) et chemins de stage, où la casse compte."},
	{ID: "wrap-args", Title: "Un argument par ligne dans un appel de fonction",
		Detail: "Dès deux arguments, la parenthèse fermante sur sa ligne ; IN, VALUES, OVER et les types ne sont pas touchés."},
	{ID: "indent", Title: "Indenter le contenu des parenthèses",
		Detail: "Ce qu'une parenthèse ouvre en fin de ligne passe quatre espaces sous sa ligne, et la parenthèse fermante revient à son niveau ; le reste garde son indentation."},
	{ID: "leading-commas", Title: "Virgules en début de ligne",
		Detail: "Une virgule en fin de ligne passe devant la ligne suivante, sans rien changer d'autre."},
}

// KnownLintRule and KnownFormatStep say whether an id is one of the lists above.
func KnownLintRule(id string) bool {
	for _, r := range LintRules {
		if r.ID == id {
			return true
		}
	}
	return false
}

func KnownFormatStep(id string) bool {
	for _, s := range FormatSteps {
		if s.ID == id {
			return true
		}
	}
	return false
}

// FormatOptions is how « Formater » is asked to work. The zero value is the
// default: every step on, the words left as written.
type FormatOptions struct {
	Keywords KeywordCase
	// Off are the steps switched off, by id.
	Off map[string]bool
}

func (o FormatOptions) on(step string) bool { return !o.Off[step] }

// LintOptions is what the linter is asked to read. The zero value is the
// default: every rule on.
type LintOptions struct {
	// Off are the rules switched off, by id.
	Off map[string]bool
	// Format is there because the "whitespace" rule marks what the formatter
	// would change: a tab it has been told to keep is not a remark.
	Format FormatOptions
}

func (o LintOptions) on(rule string) bool { return !o.Off[rule] }
