package report_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/AdrianMP-02/proy/internal/report"
)

// Aditividad 1.0 -> 1.1 (ADR-0005 §3). testdata/schema-1.0 es una copia
// CONGELADA de los esquemas y del golden de v0.1.0: no se regenera nunca. Si
// este test falla, el cambio no es aditivo y exige schema/v2/ y un ADR
// (ADR-0002 §1).

func load(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // test
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func required(m map[string]any) []string {
	var out []string
	if rs, ok := m["required"].([]any); ok {
		for _, r := range rs {
			out = append(out, r.(string))
		}
	}
	sort.Strings(out)
	return out
}

func checkObject(t *testing.T, where string, old, cur map[string]any) {
	t.Helper()
	oldProps, _ := old["properties"].(map[string]any)
	curProps, _ := cur["properties"].(map[string]any)
	for name, sub := range oldProps {
		got, ok := curProps[name]
		if !ok {
			t.Errorf("%s: la propiedad %q de 1.0 ya no existe", where, name)
			continue
		}
		if !reflect.DeepEqual(sub, got) {
			t.Errorf("%s.%s: el subesquema cambió respecto a 1.0\n1.0: %v\nactual: %v", where, name, sub, got)
		}
	}
	if !reflect.DeepEqual(required(old), required(cur)) {
		t.Errorf("%s: required cambió: 1.0 %v, actual %v", where, required(old), required(cur))
	}
	for _, k := range []string{"additionalProperties", "type"} {
		if !reflect.DeepEqual(old[k], cur[k]) {
			t.Errorf("%s: %s cambió: %v -> %v", where, k, old[k], cur[k])
		}
	}
}

func TestSchemaIsAdditiveOver10(t *testing.T) {
	for kind, file := range report.SchemaFiles {
		old := load(t, filepath.Join("testdata", "schema-1.0", file))
		cur := load(t, filepath.Join("..", "..", "schema", "v1", file))
		checkObject(t, kind+" (raíz)", old, cur)
		oldDefs, _ := old["$defs"].(map[string]any)
		curDefs, _ := cur["$defs"].(map[string]any)
		for name, d := range oldDefs {
			cd, ok := curDefs[name].(map[string]any)
			if !ok {
				t.Errorf("%s: falta $defs/%s de 1.0", kind, name)
				continue
			}
			checkObject(t, kind+" $defs/"+name, d.(map[string]any), cd)
		}
	}
}

func compile(t *testing.T, kind string) *jsonschema.Schema {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "schema", "v1", report.SchemaFiles[kind])) //nolint:gosec // test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Los documentos 1.0 (sin "excluded") siguen validando contra el esquema 1.1.
func TestGolden10ValidatesAgainstCurrentSchema(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "schema-1.0", "doctor.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := compile(t, report.KindDoctor).Validate(inst); err != nil {
		t.Fatalf("el golden 1.0 no valida contra el esquema actual: %v", err)
	}
	// Y uno de status vacío 1.0.
	st := []byte(`{"schema_version":"1.0","kind":"status","generated_at":"2026-12-06T10:15:00Z","tool":{"name":"proy","version":"0.1.0"},"offline":false,"repos":[]}`)
	inst, _ = jsonschema.UnmarshalJSON(bytes.NewReader(st))
	if err := compile(t, report.KindStatus).Validate(inst); err != nil {
		t.Fatalf("status 1.0: %v", err)
	}
}

func TestExcludedIsNotRequiredButDeclared(t *testing.T) {
	cur := load(t, filepath.Join("..", "..", "schema", "v1", "doctor.schema.json"))
	props := cur["properties"].(map[string]any)
	if _, ok := props["excluded"]; !ok {
		t.Fatal("excluded debe declararse en properties")
	}
	for _, r := range required(cur) {
		if r == "excluded" {
			t.Fatal("excluded no puede ser required en la raíz")
		}
	}
	defs := cur["$defs"].(map[string]any)
	for _, n := range []string{"ExcludedFinding", "Exclusion"} {
		d, ok := defs[n].(map[string]any)
		if !ok {
			t.Fatalf("falta $defs/%s", n)
		}
		if d["additionalProperties"] != false {
			t.Errorf("%s debe ser cerrado", n)
		}
	}
	if got := required(defs["Exclusion"].(map[string]any)); !reflect.DeepEqual(got, []string{"reason", "rule", "until"}) {
		t.Errorf("required de Exclusion = %v", got)
	}
	if min := defs["Exclusion"].(map[string]any)["properties"].(map[string]any)["rule"].(map[string]any)["minimum"]; min != float64(1) {
		t.Errorf("rule.minimum = %v", min)
	}
}

func TestExcludedDocumentValidates(t *testing.T) {
	str := func(s string) *string { return &s }
	dr := report.NewDoctor("0.2.0", "2026-12-06T10:16:00Z", false)
	repo := "~/code/web"
	dr.Excluded = []report.ExcludedFinding{{
		Finding:   report.Finding{ID: "51be8820aa4c", Check: "deps.outdated", Severity: "low", Repo: &repo, Subject: "npm:typescript", Message: "m", Evidence: map[string]any{}},
		Exclusion: report.Exclusion{Rule: 2, Reason: "TS7 aplazado", Until: str("2027-01-09")},
	}, {
		Finding:   report.Finding{ID: "51be8820aa4d", Check: "gh.auth.broad_scopes", Severity: "medium", Subject: "scopes", Message: "m", Evidence: map[string]any{}},
		Exclusion: report.Exclusion{Rule: 1, Reason: "x"},
	}}
	b, _ := json.Marshal(dr)
	inst, _ := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err := compile(t, report.KindDoctor).Validate(inst); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	// rule 0 es inválido.
	dr.Excluded[0].Exclusion.Rule = 0
	b, _ = json.Marshal(dr)
	inst, _ = jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err := compile(t, report.KindDoctor).Validate(inst); err == nil {
		t.Fatal("rule: 0 debe fallar")
	}
	// NewDoctor emite excluded: [].
	e, _ := json.Marshal(report.NewDoctor("v", "t", false))
	if !bytes.Contains(e, []byte(`"excluded":[]`)) {
		t.Errorf("excluded debe ser []: %s", e)
	}
}
