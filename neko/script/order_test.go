package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"

	"github.com/RuiCat/Neko/vfs/osfs"
)

func TestScriptOrderPreserved(t *testing.T) {
	dir := t.TempDir()
	registryPath := filepath.Join(dir, "scripts.json")
	initial := `{"version":1,"scripts":{"b":{"hash":"h","templates":{},"rules":{}},"a":{"hash":"h","templates":{},"rules":{}}}}`
	if err := os.WriteFile(registryPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	store := entity.NewStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	reg, err := New(store, engine.New(store), osfs.New(dir), "scripts.json", ".")
	if err != nil {
		t.Fatal(err)
	}
	result := reg.ApplyGlobal("c", `@规则[$] {
  动作: 值 = 1
}`, false)
	if !result.OK {
		t.Fatalf("apply: %+v", result.Errors)
	}
	raw, err := os.ReadFile(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	indexB, indexA, indexC := strings.Index(text, `"b"`), strings.Index(text, `"a"`), strings.Index(text, `"c"`)
	if indexB < 0 || indexA < 0 || indexC < 0 || !(indexB < indexA && indexA < indexC) {
		t.Fatalf("order not preserved: b=%d a=%d c=%d\n%s", indexB, indexA, indexC, text)
	}
}
