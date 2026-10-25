package dss

import (
	"strings"
	"testing"
)

// The formatter changes the case of SQL's words and the blanks at line ends,
// and nothing inside a string, a quoted name, a comment or a variable.
func TestFormatSQLTouchesOnlyWordsAndBlanks(t *testing.T) {
	in := "select \"Select\", count(*) as n, 'from x'  \t\n" +
		"from ${projectKey}_t -- select from  \n" +
		"\twhere date = 'a''b' and first_value(x) over () is not null\n\n\n"
	got, n := FormatSQL(in, FormatOptions{Keywords: KeywordsUpper})
	want := "SELECT \"Select\", COUNT(*) AS n, 'from x'\n" +
		"FROM ${projectKey}_t -- select from\n" +
		"    WHERE date = 'a''b' AND FIRST_VALUE(x) OVER () IS NOT NULL\n"
	if got != want {
		t.Errorf("formaté :\n%q\nattendu :\n%q", got, want)
	}
	if n == 0 {
		t.Error("aucun changement compté")
	}
	if again, n := FormatSQL(got, FormatOptions{Keywords: KeywordsUpper}); again != got || n != 0 {
		t.Errorf("le formatage n'est pas stable : %d changements", n)
	}
	lower, _ := FormatSQL(got, FormatOptions{Keywords: KeywordsLower})
	if !strings.HasPrefix(lower, "select \"Select\", count(*) as n") {
		t.Errorf("minuscules : %q", lower)
	}
}

// Joined back, the tokens are the text, whatever it holds.
func TestLexSQLIsLossless(t *testing.T) {
	for _, s := range []string{"", "'unterminated", "/* open", "${x", `"a""b" -- c`, "é ü\n\t", "$$ open", "a $$ x $$ b"} {
		var b strings.Builder
		for _, tok := range lexSQL(s) {
			b.WriteString(tok.text)
		}
		if b.String() != s {
			t.Errorf("%q devient %q", s, b.String())
		}
	}
}

// Unquoted names are lower-cased, and what only looks like one is not: a key
// in a path into semi-structured data, a stage path, a quoted name, the text
// of a string, a variable, a type's own spelling.
func TestFormatSQLLowersNamesButNotWhatIsNotAName(t *testing.T) {
	in := "select A.Id, \"Mixed\", payload:Items.Code::VARCHAR as Code, `Tick`, 'Str'\n" +
		"from ${Prj}_Orders O where x = @Stage/Dir/File.csv and Y = :Bind\n"
	got, _ := FormatSQL(in, FormatOptions{Keywords: KeywordsUpper, Off: map[string]bool{"wrap-args": true, "leading-commas": true}})
	want := "SELECT a.id, \"Mixed\", payload:Items.Code::VARCHAR AS code, `Tick`, 'Str'\n" +
		"FROM ${Prj}_orders o WHERE x = @Stage/Dir/File.csv AND y = :Bind\n"
	if got != want {
		t.Errorf("formaté :\n%s\nattendu :\n%s", got, want)
	}
	kept, _ := FormatSQL(in, FormatOptions{Keywords: KeywordsKeep, Off: map[string]bool{"lowercase-names": true, "wrap-args": true, "leading-commas": true}})
	if kept != in {
		t.Errorf("noms laissés tels quels : %q", kept)
	}
}

// A call with two arguments or more has one per line, its closing parenthesis
// on a line of its own; the commas lead their lines; what is not a call (IN,
// OVER, the size of a type, the columns of a CTE) is left alone.
func TestFormatSQLWrapsCallsAndLeadsWithCommas(t *testing.T) {
	in := "with c(a, b) as (select 1, 2)\n" +
		"select coalesce(nullif(x, ''), 'n/a') as n, cast(z as number(38, 0)) as z,\n" +
		"  sum(a) over (partition by p, q) as s\n" +
		"from c where k in (1, 2)\n"
	want := "with c(a, b) as (select 1, 2)\n" +
		"select coalesce(\n" +
		"    nullif(\n" +
		"        x\n" +
		"        , ''\n" +
		"    )\n" +
		"    , 'n/a'\n" +
		") as n, cast(z as number(38, 0)) as z\n" +
		", sum(a) over (partition by p, q) as s\n" +
		"from c where k in (1, 2)\n"
	opts := FormatOptions{Keywords: KeywordsLower}
	got, n := FormatSQL(in, opts)
	if got != want {
		t.Errorf("formaté :\n%s\nattendu :\n%s", got, want)
	}
	if n == 0 {
		t.Error("aucun changement compté")
	}
	if again, n := FormatSQL(got, opts); again != got || n != 0 {
		t.Errorf("le formatage n'est pas stable (%d changements) :\n%s", n, again)
	}
	trailing, _ := FormatSQL(in, FormatOptions{Keywords: KeywordsLower, Off: map[string]bool{"leading-commas": true}})
	if !strings.Contains(trailing, "        x,\n        ''\n    ),\n    'n/a'\n)") {
		t.Errorf("virgules en fin de ligne :\n%s", trailing)
	}
	flat, _ := FormatSQL(in, FormatOptions{Keywords: KeywordsLower, Off: map[string]bool{"wrap-args": true, "leading-commas": true}})
	if flat != in {
		t.Errorf("sans les étapes de mise en page :\n%s", flat)
	}
}

// A comment stays on its line when a comma moves, and a line comment never
// swallows a comma.
func TestFormatSQLKeepsCommentsWhereTheyAre(t *testing.T) {
	in := "select a,\n  -- why\n  b, -- tail\n  f(x -- cx\n  , y)\nfrom t\n"
	want := "select a\n  -- why\n, b -- tail\n, f(\n    x -- cx\n    , y\n)\nfrom t\n"
	opts := FormatOptions{Keywords: KeywordsLower}
	got, _ := FormatSQL(in, opts)
	if got != want {
		t.Errorf("formaté :\n%s\nattendu :\n%s", got, want)
	}
	if again, n := FormatSQL(got, opts); again != got || n != 0 {
		t.Errorf("le formatage n'est pas stable (%d changements) :\n%s", n, again)
	}
}

// Whatever the steps do, the query's tokens are the same, in the same order:
// only case, blanks and the place of a comma differ.
func TestFormatSQLNeverChangesTheTokens(t *testing.T) {
	corpus := []string{
		"SELECT A, B, COALESCE(C, D) FROM T WHERE X IN (1, 2) AND Y = 'a,b' -- c, d\n",
		"select\n  a,\n  b,\n  /* x,\n y */ c,\n  case when a then 1 else 2 end as k, f(\n  g(1, 2), 3) z\nfrom t,\n u\n",
		"with c(a, b) as (select 1 as a, 2 as b), d as (select * from c) select * from d\n",
		"select $1:Key.Sub[0]::int, iff(a, b, c), date_trunc('day', ts) from @st/Dir/f.csv (file_format => 'F')\n",
		"insert into t(a, b) values (1, 2), (3, 4);\nselect sum(x) over (partition by p, q order by r rows between unbounded preceding and current row) from t\n",
		"select a,\nfrom t\n", "select f(a,\n)\n", "select f(,)\n",
	}
	canon := func(s string) string {
		var parts []string
		for _, tok := range lexSQL(s) {
			if isBlank(tok) || tok.kind == "comment" {
				continue
			}
			parts = append(parts, strings.ToLower(tok.text))
		}
		return strings.Join(parts, " ")
	}
	for _, kw := range []KeywordCase{KeywordsUpper, KeywordsLower, KeywordsKeep} {
		for _, in := range corpus {
			out, _ := FormatSQL(in, FormatOptions{Keywords: kw})
			// A comma moved across a comment is the same token order once the
			// comments are set aside.
			if canon(out) != canon(in) {
				t.Errorf("%q devient %q", in, out)
			}
			if again, n := FormatSQL(out, FormatOptions{Keywords: kw}); again != out || n != 0 {
				t.Errorf("pas stable (%d) : %q devient %q", n, out, again)
			}
		}
	}
}

// What a parenthesis opens at the end of a line sits one step in from that
// line, as a block, and its closing parenthesis comes back to it; the lines
// outside any parenthesis, and the indentation inside a block, stay as written.
func TestFormatSQLIndentsWhatParenthesesHold(t *testing.T) {
	in := "with a as (\n" +
		"select x\n" +
		"  from t -- (\n" +
		"        where y = '('\n" +
		"           )\n" +
		"select *\n" +
		"  from (\n" +
		"            select z\n" +
		"            from u\n" +
		"                where exists (\n" +
		"            select 1\n" +
		"        )\n" +
		"     ) b\n"
	want := "with a as (\n" +
		"    select x\n" +
		"      from t -- (\n" +
		"            where y = '('\n" +
		")\n" +
		"select *\n" +
		"  from (\n" +
		"      select z\n" +
		"      from u\n" +
		"          where exists (\n" +
		"              select 1\n" +
		"          )\n" +
		"  ) b\n"
	opts := FormatOptions{Off: map[string]bool{"lowercase-names": true, "wrap-args": true, "leading-commas": true}}
	got, n := FormatSQL(in, opts)
	if got != want {
		t.Errorf("formaté :\n%s\nattendu :\n%s", got, want)
	}
	if n == 0 {
		t.Error("aucun changement compté")
	}
	if again, n := FormatSQL(got, opts); again != got || n != 0 {
		t.Errorf("le formatage n'est pas stable : %d changements\n%s", n, again)
	}
	opts.Off["indent"] = true
	if kept, _ := FormatSQL(in, opts); kept != in {
		t.Errorf("indentation coupée, et pourtant :\n%s", kept)
	}
}

// Arguments lined up under a parenthesis opened mid-line move with their line,
// and only with it.
func TestFormatSQLIndentKeepsAlignedArguments(t *testing.T) {
	in := "select (\n" +
		"  coalesce(a,\n" +
		"           b)\n" +
		")\n"
	want := "select (\n" +
		"    coalesce(a,\n" +
		"             b)\n" +
		")\n"
	got, _ := FormatSQL(in, FormatOptions{Off: map[string]bool{"wrap-args": true, "leading-commas": true}})
	if got != want {
		t.Errorf("formaté :\n%s\nattendu :\n%s", got, want)
	}
}

// Under a leading comma, what a parenthesis opens is indented from the comma,
// and the closing parenthesis comes back under it, where its line starts.
func TestFormatSQLIndentsFromTheLeadingComma(t *testing.T) {
	in := "select a\n    , coalesce(\n            b\n          , c\n            )\n    , (\n  select 1\n      )\nfrom t\n"
	want := "select a\n    , coalesce(\n        b\n        , c\n    )\n    , (\n        select 1\n    )\nfrom t\n"
	opts := FormatOptions{Off: map[string]bool{"lowercase-names": true}}
	got, _ := FormatSQL(in, opts)
	if got != want {
		t.Errorf("formaté :\n%s\nattendu :\n%s", got, want)
	}
	if again, n := FormatSQL(got, opts); again != got || n != 0 {
		t.Errorf("le formatage n'est pas stable : %d changements\n%s", n, again)
	}
}
