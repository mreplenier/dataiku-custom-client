package layout

import (
	"strings"
	"unicode/utf8"

	"dku/internal/model"
)

// How wide a card's label is, so that the card can be made to fit it.
//
// A card used to be 210 units wide whatever it held, and the renderer cut the
// name to what was left. That is the one defect zooming cannot fix: the card and
// the text scale together, so the ratio between them never changes and a name
// truncated at 100 % is truncated at 300 %.
//
// Measuring text needs the font, which lives in the browser, and the layout runs
// here. Two things make that workable.
//
// The table below is **measured, not guessed**: the advance of each character of
// Inter at the card's own size and weight, read out of a canvas context. And it
// is **calibrated at request time** — the page measures one reference string
// with the font that actually loaded and sends its width, so a machine where
// Inter is missing and a fallback is drawn gets cards sized for the fallback.
// Without that, this would be the palette's mistake again: a number tuned on one
// machine's metrics that cuts every label on another's.

// CalibrationString is what the page measures and what CalibrationWidth is the
// width of. Both sides must use this exact string.
const CalibrationString = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-. /"

// advance is the width of one character of the label font, in flow units.
// Measured in a canvas at `500 12px Inter` (Inter 4.1, the face embedded in
// assets/fonts), which is what flow.js draws a zone's title with.
var advance = map[rune]float64{
	'a': 6.814, 'b': 7.418, 'c': 6.926, 'd': 7.418, 'e': 7.049, 'f': 4.553,
	'g': 7.436, 'h': 7.219, 'i': 3.023, 'j': 3.023, 'k': 6.709, 'l': 3.023,
	'm': 10.658, 'n': 7.219, 'o': 7.248, 'p': 7.418, 'q': 7.418, 'r': 4.641,
	's': 6.463, 't': 4.084, 'u': 7.219, 'v': 6.896, 'w': 9.949, 'x': 6.686,
	'y': 6.902, 'z': 6.709,

	'A': 8.508, 'B': 7.881, 'C': 8.801, 'D': 8.660, 'E': 7.236, 'F': 7.072,
	'G': 8.971, 'H': 8.936, 'I': 3.270, 'J': 6.902, 'K': 8.250, 'L': 6.785,
	'M': 10.951, 'N': 9.076, 'O': 9.199, 'P': 7.699, 'Q': 9.223, 'R': 7.775,
	'S': 7.752, 'T': 7.834, 'U': 8.883, 'V': 8.508, 'W': 12.035, 'X': 8.408,
	'Y': 8.355, 'Z': 7.688,

	'0': 7.746, '1': 4.980, '2': 7.395, '3': 7.523, '4': 7.875, '5': 7.236,
	'6': 7.559, '7': 6.855, '8': 7.553, '9': 7.559,

	'_': 5.555, '-': 5.549, '.': 3.639, ' ': 3.199, '/': 4.436,
}

// unknownAdvance is what a character outside the table costs. Taken high on
// purpose: a card a few units too wide costs nothing, and one too narrow brings
// back the ellipsis this whole file exists to remove.
const unknownAdvance = 9.0

// CalibrationWidth is the table's own width for CalibrationString, which is what
// a browser's measurement is compared against.
var CalibrationWidth = textWidth(CalibrationString)

func textWidth(s string) float64 {
	w := 0.0
	for _, r := range s {
		if a, ok := advance[r]; ok {
			w += a
			continue
		}
		w += unknownAdvance
	}
	return w
}

// LabelWidth is how much room a name needs, once corrected for the font the page
// actually has. A scale of zero or less means nothing was measured, and the
// table stands as it is.
func LabelWidth(s string, scale float64) float64 {
	if scale <= 0 {
		scale = 1
	}
	return textWidth(s) * scale
}

// The names on the flow's cards are written in the mono (--mono in app.css),
// and a recipe's operation in the interface's face, at these sizes; flow.js
// writes them at the same ones.
const (
	labelFont  = 12.0
	recipeFont = 12.0
	// recipePad is what a recipe's pill keeps around its operation: the left
	// inset, the dot and its gap, the right inset.
	recipePad = 40.0
)

// MonoWidth is how wide a name is in the mono at a given size. A monospace font
// needs no table and no calibration: every glyph has the same advance, which is
// 0.6 em in JetBrains Mono and within a few percent of it in the fallbacks —
// rounded up, since a card a little too wide costs nothing.
func MonoWidth(s string, size float64) float64 {
	return float64(utf8.RuneCountInString(s)) * size * 0.61
}

// recipeNames are the operations as DSS's own interface names them, for the
// types whose identifier says it differently: a "shaker" is a Prepare recipe to
// anyone who has used DSS, and "sql" in lower case reads as a token rather than
// as a word.
var recipeNames = map[string]string{
	"sql":                   "SQL",
	"sql_script":            "SQL script",
	"sparksql":              "Spark SQL",
	"hive":                  "Hive",
	"impala":                "Impala",
	"python":                "Python",
	"pyspark":               "PySpark",
	"spark_scala":           "Spark Scala",
	"r":                     "R",
	"sparkr":                "SparkR",
	"shell":                 "Shell",
	"shaker":                "Prepare",
	"grouping":              "Group",
	"vstack":                "Stack",
	"topn":                  "Top N",
	"sampling":              "Sample",
	"fuzzyjoin":             "Fuzzy join",
	"geojoin":               "Geo join",
	"prediction_scoring":    "Score",
	"clustering_scoring":    "Score",
	"evaluation":            "Evaluate",
	"standalone_evaluation": "Evaluate",
	"generate_features":     "Generate features",
	"merge_folder":          "Merge folder",
	"csync":                 "Sync",
}

// RecipeLabel is what a recipe's pill says: its operation, spelled the way you
// would say it — sql_query is a SQL recipe, shaker is Prepare — or its name when
// the instance did not say which operation it is. recipeLabel in flow.js is the
// same rule and the same table.
func RecipeLabel(n model.Node) string {
	if n.SubType == "" {
		if n.Name != "" {
			return n.Name
		}
		return n.ID
	}
	t := strings.TrimSuffix(n.SubType, "_query")
	if name, ok := recipeNames[t]; ok {
		return name
	}
	t = strings.ReplaceAll(t, "_", " ")
	if t == "" {
		return n.SubType
	}
	r, size := utf8.DecodeRuneInString(t)
	return strings.ToUpper(string(r)) + t[size:]
}
