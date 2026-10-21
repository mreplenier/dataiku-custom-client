package main

import "testing"

// A table's columns are the columns of what that table is: a tariff reference
// does not carry an agency code, and the keys that make a join a join are where
// they should be. Every feature that reads this demo inherits its nonsense.
func TestATableCarriesItsOwnColumns(t *testing.T) {
	p := syntheticProject(1)
	p.settleSchemas()

	has := func(ds, col string) bool {
		for _, c := range p.columnsOf(ds) {
			if c.Name == col {
				return true
			}
		}
		return false
	}
	// The case that was reported: a tariff reference with an agency code in it.
	if has("ref_tarifs", "code_agence") {
		t.Error("ref_tarifs porte un code_agence")
	}
	if !has("ref_tarifs", "code_tarif") || !has("ref_agences", "code_agence") {
		t.Error("une table de référence ne porte pas sa propre clé")
	}
	for _, pair := range [][2]string{
		{"src_clients", "client_id"}, {"src_contrats", "contrat_id"},
		{"src_contrats", "client_id"}, {"src_quittances", "contrat_id"},
	} {
		if !has(pair[0], pair[1]) {
			t.Errorf("%s ne porte pas %s", pair[0], pair[1])
		}
	}
}
