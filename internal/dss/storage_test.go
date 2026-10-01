package dss

import (
	"strings"
	"testing"

	"dku/internal/model"
)

func storageGraph() *model.Graph {
	return model.NewGraph("P", []model.Node{
		{ID: "a", Name: "a", Kind: model.KindDataset},
		{ID: "b", Name: "b", Kind: model.KindDataset},
		{ID: "c", Name: "c", Kind: model.KindDataset},
		{ID: "files", Name: "files", Kind: model.KindDataset},
		{ID: "r", Name: "r", Kind: model.KindRecipe},
		{ID: "O.x", Name: "x", Kind: model.KindDataset, ForeignProject: "O"},
	}, nil)
}

func storageDefs() []map[string]any {
	pg := func(name, conn, schema string, managed bool) map[string]any {
		return map[string]any{"name": name, "type": "PostgreSQL", "managed": managed,
			"params": map[string]any{"connection": conn, "schema": schema, "table": name, "mode": "table"}}
	}
	return []map[string]any{
		pg("a", "pg_dev", "sandbox", true),
		pg("b", "pg_dev", "sandbox", false),
		pg("c", "pg_rec", "shared", false),
		{"name": "files", "type": "Filesystem",
			"params": map[string]any{"connection": "fs_local", "path": "/sandbox/files"}},
		{"name": "snow", "type": "Snowflake",
			"params": map[string]any{"connection": "snowflake", "catalog": "A", "schema": "S", "table": "T"}},
	}
}

// With no edit, the plan is what the set looks like now: each field it carries,
// with its values most frequent first, and what is not a dataset counted aside.
func TestAStorageSurveySaysWhatTheSetCarries(t *testing.T) {
	plan, err := PlanStorage(storageGraph(), storageDefs(), []string{"a", "b", "c", "files", "r"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Datasets != 4 || plan.Others != 1 {
		t.Errorf("datasets=%d others=%d", plan.Datasets, plan.Others)
	}
	var keys []string
	for _, f := range plan.Fields {
		keys = append(keys, f.Key)
	}
	if strings.Join(keys, ",") != "connection,schema,table,path" {
		t.Errorf("fields = %v", keys)
	}
	conn := plan.Fields[0]
	if conn.Carried != 4 || conn.Values[0].Value != "pg_dev" || conn.Values[0].Count != 2 {
		t.Errorf("connection = %+v", conn)
	}
	if schema := plan.Fields[1]; schema.Carried != 3 {
		t.Errorf("schema carried by %d", schema.Carried)
	}
	if len(plan.Changing) != 0 || plan.InstanceConnections {
		t.Errorf("a survey changes nothing: %+v", plan)
	}
}

// A schema set across the set changes the datasets that have one, leaves the
// one already there quiet, and says why the file dataset is left alone.
func TestAStoragePlanSortsWhatChangesFromWhatDoesNot(t *testing.T) {
	plan, err := PlanStorage(storageGraph(), storageDefs(), []string{"a", "b", "c", "files", "O.x", "gone"},
		[]StorageEdit{{Key: "schema", Value: "shared"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var changing []string
	for _, c := range plan.Changing {
		changing = append(changing, c.Name+":"+c.Fields[0].From+">"+c.Fields[0].To)
	}
	if strings.Join(changing, ",") != "a:sandbox>shared,b:sandbox>shared" {
		t.Errorf("changing = %v", changing)
	}
	if len(plan.Unchanged) != 2 || !plan.Unchanged[0].Already || plan.Unchanged[0].Name != "c" ||
		!strings.Contains(plan.Unchanged[1].Reason, "pas de champ « schéma »") {
		t.Errorf("unchanged = %+v", plan.Unchanged)
	}
	if len(plan.Refused) != 2 || !strings.Contains(plan.Refused[0].Reason, "projet O") {
		t.Errorf("refused = %+v", plan.Refused)
	}
	// a is managed: its data stays where it is, and the plan says it.
	if len(plan.Notes) != 1 || !strings.Contains(plan.Notes[0], "1 dataset managé") {
		t.Errorf("notes = %v", plan.Notes)
	}
}

// A connection the project uses with another type is refused, by name and
// type; one the project uses with the same type is taken.
func TestAConnectionOfAnotherTypeIsRefused(t *testing.T) {
	plan, err := PlanStorage(storageGraph(), storageDefs(), []string{"a", "files"},
		[]StorageEdit{{Key: "connection", Value: "pg_rec"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changing) != 1 || plan.Changing[0].Name != "a" {
		t.Errorf("changing = %+v", plan.Changing)
	}
	if len(plan.Refused) != 1 || !strings.Contains(plan.Refused[0].Reason, "pg_rec est une connexion PostgreSQL et ce dataset est Filesystem") {
		t.Errorf("refused = %+v", plan.Refused)
	}
}

// A connection nothing in the project uses is checked against what the
// instance lists — and when the instance did not list anything, it goes
// through with a note rather than being either trusted or refused in silence.
func TestAnUnknownConnectionIsCheckedOrSaidUnverified(t *testing.T) {
	edit := []StorageEdit{{Key: "connection", Value: "pg_prod"}}

	plan, err := PlanStorage(storageGraph(), storageDefs(), []string{"a"}, edit, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changing) != 1 || len(plan.Notes) != 2 || !strings.Contains(plan.Notes[0], "pg_prod : type non vérifié") {
		t.Errorf("unverified: changing=%+v notes=%v", plan.Changing, plan.Notes)
	}

	listed := map[string][]string{"PostgreSQL": {"pg_dev", "pg_rec", "pg_prod"}}
	plan, _ = PlanStorage(storageGraph(), storageDefs(), []string{"a"}, edit, listed)
	if len(plan.Changing) != 1 || strings.Contains(strings.Join(plan.Notes, ""), "non vérifié") {
		t.Errorf("listed: changing=%+v notes=%v", plan.Changing, plan.Notes)
	}
	if !plan.InstanceConnections {
		t.Error("the instance answered, and the plan should say so")
	}
	var names []string
	for _, c := range plan.Connections {
		names = append(names, c.Name)
	}
	if !strings.Contains(strings.Join(names, ","), "pg_prod") {
		t.Errorf("suggestions = %v", names)
	}

	plan, _ = PlanStorage(storageGraph(), storageDefs(), []string{"a"},
		[]StorageEdit{{Key: "connection", Value: "pg_typo"}}, listed)
	if len(plan.Refused) != 1 || !strings.Contains(plan.Refused[0].Reason, "aucune connexion PostgreSQL nommée pg_typo") {
		t.Errorf("typo: refused = %+v", plan.Refused)
	}
}

// A table or a path is each dataset's own: it is changed by replacing a part,
// and a dataset where that part is absent says so.
func TestAnObjectFieldIsReplacedNotSet(t *testing.T) {
	if _, err := PlanStorage(storageGraph(), storageDefs(), []string{"a"},
		[]StorageEdit{{Key: "table", Value: "same_for_all"}}, nil); err == nil {
		t.Error("setting every table to one name should be refused")
	}
	if _, err := PlanStorage(storageGraph(), storageDefs(), []string{"a"},
		[]StorageEdit{{Key: "schema", Find: "s", Value: "x"}}, nil); err == nil {
		t.Error("a schema is set whole")
	}
	plan, err := PlanStorage(storageGraph(), storageDefs(), []string{"a", "files"},
		[]StorageEdit{{Key: "path", Find: "/sandbox/", Value: "/shared/"}, {Key: "table", Find: "zz", Value: "y"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changing) != 1 || plan.Changing[0].Fields[0].To != "/shared/files" {
		t.Errorf("changing = %+v", plan.Changing)
	}
	if len(plan.Unchanged) != 1 || !strings.Contains(plan.Unchanged[0].Reason, "« zz » absent de a") {
		t.Errorf("unchanged = %+v", plan.Unchanged)
	}
}

// The write checks every field still holds what the plan saw before touching
// any: a dataset changed in DSS in between is refused whole.
func TestAStorageWriteRefusesWhatChangedSinceThePlan(t *testing.T) {
	def := map[string]any{"params": map[string]any{"connection": "pg_dev", "schema": "other", "extra": 1}}
	err := applyFields(def, []FieldChange{
		{Key: "connection", From: "pg_dev", To: "pg_rec"},
		{Key: "schema", From: "sandbox", To: "shared"},
	})
	if err == nil || !strings.Contains(err.Error(), "modifié depuis le plan") {
		t.Fatalf("err = %v", err)
	}
	if def["params"].(map[string]any)["connection"] != "pg_dev" {
		t.Error("a refused dataset was half written")
	}

	def["params"].(map[string]any)["schema"] = "sandbox"
	if err := applyFields(def, []FieldChange{{Key: "schema", From: "sandbox", To: "shared"}}); err != nil {
		t.Fatal(err)
	}
	params := def["params"].(map[string]any)
	if params["schema"] != "shared" || params["extra"] != 1 {
		t.Errorf("params = %v", params)
	}
}

// A connection the instance lists under another type than the dataset's is
// refused by that type, even when nothing in the project sits on it — the S3
// case, whose own type the instance spells differently and answers nothing for.
func TestAConnectionListedUnderAnotherTypeIsRefused(t *testing.T) {
	defs := append(storageDefs(), map[string]any{"name": "s3", "type": "S3",
		"params": map[string]any{"connection": "s3_lake", "bucket": "b", "path": "/x"}})
	g := model.NewGraph("P", []model.Node{{ID: "s3", Name: "s3", Kind: model.KindDataset}}, nil)
	listed := map[string][]string{"PostgreSQL": {"pg_new"}}
	plan, err := PlanStorage(g, defs, []string{"s3"}, []StorageEdit{{Key: "connection", Value: "pg_new"}}, listed)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Refused) != 1 || !strings.Contains(plan.Refused[0].Reason, "pg_new est une connexion PostgreSQL et ce dataset est S3") {
		t.Errorf("refused = %+v", plan.Refused)
	}
}
