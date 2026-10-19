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
// Measured in a canvas at `500 12px "Inter var"`, which is what flow.js draws
// a card's name with.
var advance = map[rune]float64{
	'a': 6.786, 'b': 7.362, 'c': 5.814, 'd': 7.362, 'e': 6.810, 'f': 4.206,
	'g': 7.362, 'h': 7.446, 'i': 3.162, 'j': 3.162, 'k': 6.630, 'l': 3.162,
	'm': 11.286, 'n': 7.446, 'o': 7.254, 'p': 7.362, 'q': 7.362, 'r': 4.998,
	's': 5.754, 't': 4.518, 'u': 7.446, 'v': 6.246, 'w': 9.606, 'x': 6.438,
	'y': 6.258, 'z': 5.646,

	'A': 7.782, 'B': 7.770, 'C': 7.542, 'D': 8.694, 'E': 6.606, 'F': 6.258,
	'G': 8.646, 'H': 8.898, 'I': 4.170, 'J': 3.402, 'K': 7.506, 'L': 6.330,
	'M': 10.938, 'N': 9.234, 'O': 9.330, 'P': 7.242, 'Q': 9.330, 'R': 7.506,
	'S': 6.522, 'T': 6.666, 'U': 8.778, 'V': 7.302, 'W': 11.214, 'X': 7.254,
	'Y': 6.930, 'Z': 6.810,

	'0': 6.786, '1': 6.786, '2': 6.786, '3': 6.786, '4': 6.786, '5': 6.786,
	'6': 6.786, '7': 6.786, '8': 6.786, '9': 6.786,

	'_': 5.130, '-': 3.774, '.': 3.186, ' ': 3.042, '/': 4.542,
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
// at these sizes; flow.js writes them at the same ones.
const (
	labelFont  = 12.0
	recipeFont = 11.0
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

// RecipeLabel is what a recipe's pill says: its operation, spelled the way you
// would say it — sql_query is a SQL recipe — or its name when the instance did
// not say which operation it is. recipeLabel in flow.js is the same rule.
func RecipeLabel(n model.Node) string {
	if n.SubType == "" {
		if n.Name != "" {
			return n.Name
		}
		return n.ID
	}
	return strings.ReplaceAll(strings.TrimSuffix(n.SubType, "_query"), "_", " ")
}
