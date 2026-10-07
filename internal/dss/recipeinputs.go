package dss

import (
	"fmt"
	"strings"
)

// EditRecipeInputs adds and removes inputs on a recipe definition, in place.
//
// It works on the definition DSS returned, as every write here does: the
// inputs block is changed and nothing else, so whatever else the recipe
// carries goes back as it came. A new input goes in the "main" role, which
// every recipe type has, and is shaped like an input already there — the
// fields DSS puts on an item (its partition dependencies) are copied from a
// sibling rather than invented; an empty list of them when there is none.
//
// It refuses rather than writes a recipe that cannot be one: no input left,
// an input that is also an output, or an input it does not know. Removing an
// input that is not there, or adding one that already is, changes nothing and
// is not an error.
func EditRecipeInputs(recipe map[string]any, add, remove []string) (bool, error) {
	if recipe == nil {
		return false, fmt.Errorf("définition de recipe vide")
	}
	outputs := map[string]bool{}
	for _, o := range RecipeOutputs(recipe) {
		outputs[o] = true
	}
	for _, a := range add {
		if outputs[a] {
			return false, fmt.Errorf("%s est une sortie de cette recipe : elle ne peut pas aussi le lire", a)
		}
	}

	blocks, _ := recipe["inputs"].(map[string]any)
	if blocks == nil {
		blocks = map[string]any{}
	}
	drop := map[string]bool{}
	for _, r := range remove {
		drop[strings.TrimSpace(r)] = true
	}
	have := map[string]bool{}
	var template map[string]any
	changed := false
	remaining := 0
	for _, raw := range blocks {
		role, _ := raw.(map[string]any)
		items, _ := role["items"].([]any)
		kept := items[:0:0]
		for _, it := range items {
			m, _ := it.(map[string]any)
			ref := firstString(m, "ref")
			if drop[ref] {
				changed = true
				continue
			}
			if template == nil && m != nil {
				template = m
			}
			have[ref] = true
			kept = append(kept, it)
		}
		if role != nil {
			role["items"] = kept
		}
		remaining += len(kept)
	}

	main, _ := blocks["main"].(map[string]any)
	for _, a := range add {
		a = strings.TrimSpace(a)
		if a == "" || have[a] {
			continue
		}
		if main == nil {
			main = map[string]any{"items": []any{}}
			blocks["main"] = main
		}
		item := map[string]any{"ref": a}
		for k, v := range template {
			if k == "ref" {
				continue
			}
			// The dependencies describe how the sibling's partitions map to
			// the output's, which says nothing about this dataset's: the
			// field is kept, its content is not.
			if _, isList := v.([]any); isList {
				item[k] = []any{}
			} else {
				item[k] = v
			}
		}
		if template == nil {
			item["deps"] = []any{}
		}
		items, _ := main["items"].([]any)
		main["items"] = append(items, item)
		have[a] = true
		remaining++
		changed = true
	}
	if remaining == 0 {
		return false, fmt.Errorf("une recipe garde au moins une entrée : elle se définit par ce qu'elle lit")
	}
	recipe["inputs"] = blocks
	return changed, nil
}
