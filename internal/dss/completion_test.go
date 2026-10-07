package dss

import "testing"

func TestInputSchemasOfferTablesAndColumns(t *testing.T) {
	defs := map[string]map[string]any{
		"clients": {
			"type":   "Snowflake",
			"params": map[string]any{"connection": "snow", "catalog": "AN", "schema": "DKU", "table": "CLIENTS"},
			"schema": map[string]any{"columns": []any{map[string]any{"name": "client_id", "type": "bigint"}}},
		},
		"vide": {"type": "Filesystem", "params": map[string]any{"connection": "fs"}},
	}
	got := InputSchemas([]string{"clients", "vide", "perdu"}, defs, VarSources{})
	if len(got) != 3 {
		t.Fatalf("%d entrées", len(got))
	}
	if got[0].Table != `"AN"."DKU"."CLIENTS"` || len(got[0].Columns) != 1 || got[0].Columns[0].Type != "bigint" {
		t.Errorf("clients = %+v", got[0])
	}
	if got[1].Table != "" || got[1].Note == "" || got[2].Note == "" {
		t.Errorf("vide = %+v, perdu = %+v", got[1], got[2])
	}
}
