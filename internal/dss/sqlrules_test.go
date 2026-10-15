package dss

import (
	"strings"
	"testing"
)

// One query that raises every rule. The list a person switches rules off from
// is LintRules: a rule the linter raises that is not in it could not be turned
// off, and an entry the linter never raises is a switch connected to nothing.
const everyRule = "SELECT DISTINCT *, a b c,, FROM clients JOIN orders\n" +
	"LEFT JOIN u, v\n" +
	"WHERE x = NULL AND y NOT IN (SELECT z FROM w) \t\n" +
	"UNION SELECT 1\n" +
	"ORDER BY a;\n" +
	"SELECT a FROM t LIMIT 1;\n" +
	"SELECT a FROM t1, t2;\n" +
	"SELECT nme FROM clients;\n" +
	"DELETE FROM t"

func TestEveryRuleTheLinterRaisesCanBeSwitchedOff(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range LintSQL(everyRule, LintRecipe, lintInputs(), LintOptions{}) {
		seen[n.Rule] = true
		if !KnownLintRule(n.Rule) {
			t.Errorf("la règle %q n'est pas dans LintRules", n.Rule)
		}
	}
	for _, r := range LintRules {
		if !seen[r.ID] {
			t.Errorf("la règle %q de LintRules n'est levée par rien dans %q", r.ID, everyRule)
		}
	}
}

func TestASwitchedOffRuleIsNotRaised(t *testing.T) {
	for _, r := range LintRules {
		got := LintSQL(everyRule, LintRecipe, lintInputs(), LintOptions{Off: map[string]bool{r.ID: true}})
		for _, n := range got {
			if n.Rule == r.ID {
				t.Errorf("%s coupée, et pourtant levée : %+v", r.ID, n)
			}
		}
		if all := LintSQL(everyRule, LintRecipe, lintInputs(), LintOptions{}); len(got) >= len(all) {
			t.Errorf("%s coupée : %d remarques, autant qu'avec toutes (%d)", r.ID, len(got), len(all))
		}
	}
}

func TestOnlyTheRulesOfTheConsoleAreRaisedThere(t *testing.T) {
	recipeOnly := map[string]bool{}
	for _, r := range LintRules {
		recipeOnly[r.ID] = r.Recipe
	}
	for _, n := range LintSQL(everyRule, LintConsole, lintInputs(), LintOptions{}) {
		if recipeOnly[n.Rule] {
			t.Errorf("%s est une règle de recette, levée dans la console", n.Rule)
		}
	}
}

func TestFormatStepsAreSwitchedOffOneByOne(t *testing.T) {
	in := "select a  \n\tfrom t -- c  \n\n\n"
	off := func(steps ...string) FormatOptions {
		o := FormatOptions{Off: map[string]bool{}}
		for _, s := range steps {
			o.Off[s] = true
		}
		return o
	}
	cases := []struct {
		opts FormatOptions
		want string
	}{
		{FormatOptions{}, "select a\n    from t -- c\n"},
		{off("trailing-space"), "select a  \n    from t -- c  \n"},
		{off("tabs"), "select a\n\tfrom t -- c\n"},
		{off("final-newline"), "select a\n    from t -- c\n\n\n"},
		{off("trailing-space", "tabs", "final-newline"), in},
	}
	for _, c := range cases {
		if got, _ := FormatSQL(in, c.opts); got != c.want {
			t.Errorf("sans %v : %q, attendu %q", c.opts.Off, got, c.want)
		}
	}
	for _, s := range FormatSteps {
		if !KnownFormatStep(s.ID) {
			t.Errorf("%s inconnue", s.ID)
		}
	}
	// Nothing to keep, nothing to add: an empty text stays empty either way.
	if got, n := FormatSQL("  \n", FormatOptions{}); got != "" || n == 0 {
		t.Errorf("texte vide : %q (%d)", got, n)
	}
}

// What « Formater » would not change is not a remark: a person who keeps their
// tabs is not told, on every indent, that the formatter would replace them.
func TestTheBlanksRuleFollowsTheFormatter(t *testing.T) {
	sql := "SELECT a  \nFROM t\n\tWHERE b = 1\n"
	count := func(f FormatOptions) (n int) {
		for _, note := range LintSQL(sql, LintRecipe, nil, LintOptions{Format: f}) {
			if note.Rule == "whitespace" {
				n++
			}
		}
		return n
	}
	if got := count(FormatOptions{}); got != 2 {
		t.Fatalf("par défaut : %d remarques, attendu 2", got)
	}
	if got := count(FormatOptions{Off: map[string]bool{"tabs": true}}); got != 1 {
		t.Errorf("tabulations gardées : %d, attendu 1", got)
	}
	if got := count(FormatOptions{Off: map[string]bool{"tabs": true, "trailing-space": true}}); got != 0 {
		t.Errorf("tout gardé : %d, attendu 0", got)
	}
	if !strings.Contains(everyRule, "\t") {
		t.Fatal("le texte de référence n'a plus de tabulation")
	}
}
