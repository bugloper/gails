package ormgen_test

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gails/gails/internal/gen/ormgen"
	"github.com/gails/gails/internal/gen/ormgen/testdata/models"
	"github.com/gails/gails/orm"
)

var update = flag.Bool("update", false, "rewrite the golden file")

func TestGenerateGolden(t *testing.T) {
	dir := filepath.Join("testdata", "models")
	got, err := ormgen.Generate(dir)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join(dir, ormgen.FileName)
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("generated code differs from %s (run go test -update):\n%s", golden, got)
	}
	for _, s := range []string{
		`Title     orm.Col[Post, string]`, `orm.C[Post, string]("headline")`, // db tag rename
		`Meta      orm.Col[Post, orm.JSON[map[string]string]]`, // import alias rewritten
		`DeletedAt orm.Col[Post, *time.Time]`,                  // promoted through a local embedded struct
		`ID        orm.Col[Tag, orm.UUID]`,
		`Tags orm.Assoc[Post]`,
		`var All = []any{Post{}, Tag{}, User{}}`,
	} {
		if !strings.Contains(string(got), s) {
			t.Errorf("missing %q", s)
		}
	}
	for _, s := range []string{"Secret", "internal", "PostFilter", "Base{}", `"user"`} {
		if strings.Contains(string(got), s) {
			t.Errorf("unexpected %q in output", s)
		}
	}
}

// The generated code compiles (this test imports it) and agrees with the
// orm's reflection metadata.
func TestGeneratedMatchesRuntime(t *testing.T) {
	if err := orm.Register(models.All...); err != nil {
		t.Fatal(err)
	}
	if models.PostAssoc.User.Then(models.UserAssoc.Posts).Path() != "User.Posts" {
		t.Error("typed Then")
	}
}

func TestGenerateErrors(t *testing.T) {
	dir := t.TempDir()
	src := "package m\nimport (\"github.com/gails/gails/orm\"; \"other/ext\")\ntype A struct { orm.Model; ext.Mixin }\n"
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ormgen.Generate(dir); err == nil || !strings.Contains(err.Error(), "embedded field ext.Mixin") {
		t.Errorf("embedded foreign struct: %v", err)
	}
	src = "package m\nimport \"github.com/gails/gails/orm\"\ntype A struct { orm.Model; X string `db:\"id\"` }\n"
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte(src), 0o644)
	if _, err := ormgen.Generate(dir); err == nil || !strings.Contains(err.Error(), "both map to column") {
		t.Errorf("duplicate column: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte("package m\ntype A struct{ X int }\n"), 0o644)
	if out, err := ormgen.Generate(dir); err != nil || out != nil {
		t.Errorf("no models: %q %v", out, err)
	}
}
