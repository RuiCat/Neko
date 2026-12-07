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

const baseScript = `@定义 角色基础 {
  "身体": {"体力": 75}
}
`

func newScriptFileRegistry(t *testing.T) (*Registry, string, string) {
	t.Helper()
	dataDir := t.TempDir()
	scriptsDir := t.TempDir()
	store := entity.NewStore(dataDir)
	if err := store.Load(); err != nil {
		t.Fatalf("load store: %v", err)
	}
	reg, err := New(store, engine.New(store), osfs.New(dataDir), "scripts.json", ".")
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	return reg, dataDir, scriptsDir
}

func TestReadAndListScript(t *testing.T) {
	reg, _, _ := newScriptFileRegistry(t)
	if result := reg.ApplyGlobal("base", baseScript, false); !result.OK {
		t.Fatalf("apply: %+v", result.Errors)
	}
	view, err := reg.ReadScript("", "base")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if view.Source != baseScript {
		t.Fatalf("source mismatch")
	}
	if view.Hash != textHash(baseScript) || view.ActualHash != view.Hash {
		t.Fatalf("hash = %q actual = %q", view.Hash, view.ActualHash)
	}
	items := reg.ListScripts()
	if len(items) != 1 || items[0].Name != "base" || items[0].Templates != 1 {
		t.Fatalf("items = %+v", items)
	}
	if _, err := reg.ReadScript("", "../escape"); err == nil {
		t.Fatal("path traversal was accepted")
	}
}

func TestReadRejectsSymlink(t *testing.T) {
	reg, dataDir, scriptsDir := newScriptFileRegistry(t)
	outside := filepath.Join(dataDir, "outside.neko")
	if err := os.WriteFile(outside, []byte(baseScript), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(scriptsDir, "evil.neko")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := reg.ReadScript("", "evil"); err == nil {
		t.Fatal("symlink was accepted")
	}
}

func TestValidateDoesNotMutate(t *testing.T) {
	reg, _, _ := newScriptFileRegistry(t)
	if result := reg.ApplyGlobal("base", baseScript, false); !result.OK {
		t.Fatalf("apply: %+v", result.Errors)
	}
	before := len(reg.engine.Rules())
	validated := reg.ValidateScript("", "preview", strings.Replace(baseScript, "75", "80", 1))
	if !validated.OK {
		t.Fatalf("validate: %+v", validated.Errors)
	}
	if len(reg.engine.Rules()) != before {
		t.Fatal("validate registered rules")
	}
	if _, err := reg.ReadScript("", "preview"); err == nil {
		t.Fatal("validate wrote a source file")
	}
}

func TestWriteScriptCAS(t *testing.T) {
	reg, _, _ := newScriptFileRegistry(t)
	if result := reg.ApplyGlobal("base", baseScript, false); !result.OK {
		t.Fatalf("apply: %+v", result.Errors)
	}
	oldHash := reg.Get("base").Hash
	changed := strings.Replace(baseScript, "75", "80", 1)

	if result := reg.WriteScript("", "base", changed, ""); result.OK {
		t.Fatal("write without hash succeeded")
	}
	if result := reg.WriteScript("", "base", changed, "wrong"); result.OK {
		t.Fatal("write with wrong hash succeeded")
	}
	if result := reg.WriteScript("", "base", changed, oldHash); !result.OK {
		t.Fatalf("write: %+v", result.Errors)
	}
	view, err := reg.ReadScript("", "base")
	if err != nil {
		t.Fatal(err)
	}
	if view.Source != changed || view.Hash != textHash(changed) {
		t.Fatalf("source/hash not updated: %q %q", view.Source, view.Hash)
	}
	if result := reg.WriteScript("", "base", changed, oldHash); result.OK {
		t.Fatal("stale hash was accepted after a successful write")
	}
	if result := reg.WriteScript("", "fresh", baseScript, ""); !result.OK {
		t.Fatalf("new script write: %+v", result.Errors)
	}
}

func TestWriteScriptInvalidName(t *testing.T) {
	reg, _, _ := newScriptFileRegistry(t)
	result := reg.WriteScript("", "../bad", baseScript, "")
	if result.OK {
		t.Fatal("invalid name was accepted")
	}
	if len(reg.List()) != 0 {
		t.Fatal("invalid write mutated the registry")
	}
}

func TestWriteScriptRejectsEscapingName(t *testing.T) {
	// 虚拟树没有符号链接，所以历史上「拒绝写 symlink」那条用例没有意义了。
	// 现在真正要防的是名字越界：写成 ../x 会被 vfs 的 ErrInvalidPath 拒绝，
	// 或者被 safeSourcePath 的目录前缀校验拦住。
	reg, dataDir, _ := newScriptFileRegistry(t)
	outside := filepath.Join(dataDir, "target.neko")
	if err := os.WriteFile(outside, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../target", "..", "a/../../target"} {
		if result := reg.WriteScript("", name, baseScript, ""); result.OK {
			t.Fatalf("越界名字 %q 不该写入成功", name)
		}
	}
	raw, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "original" {
		t.Fatalf("越界写入改动了外部文件: %q", raw)
	}
}
