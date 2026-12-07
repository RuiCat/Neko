// 工作区测试：目录结构、隔离、四类数据读写。
package workspace_test

import (
	"testing"

	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/vfs/osfs"
	"github.com/RuiCat/Neko/workspace"
)

func newManager(t *testing.T) (*workspace.Manager, vfs.FS) {
	t.Helper()
	base := osfs.New(t.TempDir())
	return workspace.NewManager(base, "workspaces"), base
}

// TestEnsureCreatesLayout 固定目录结构。
func TestEnsureCreatesLayout(t *testing.T) {
	manager, base := newManager(t)
	ws := manager.For("角色:猫猫")
	if err := ws.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	escaped := "workspaces/" + workspace.EscapeID("角色:猫猫")
	for _, dir := range []string{"files", "memory", "tasks", "talk/inbox", "talk/outbox", "logs"} {
		if _, err := base.Stat(escaped + "/" + dir); err != nil {
			t.Fatalf("缺少目录 %s: %v", dir, err)
		}
	}
	if _, err := base.Stat(escaped + "/meta.json"); err != nil {
		t.Fatalf("缺少 meta.json: %v", err)
	}
}

// TestEnsureIsIdempotent 固定重复调用不报错。
func TestEnsureIsIdempotent(t *testing.T) {
	manager, _ := newManager(t)
	ws := manager.For("猫猫")
	for i := 0; i < 3; i++ {
		if err := ws.Ensure(); err != nil {
			t.Fatalf("第 %d 次 Ensure: %v", i+1, err)
		}
	}
}

// TestWorkspacesAreIsolated 是最要紧的一条：两个实体的文件互不可见。
func TestWorkspacesAreIsolated(t *testing.T) {
	manager, base := newManager(t)
	a := manager.For("角色:猫猫")
	b := manager.For("角色:梦梦")
	if err := a.Ensure(); err != nil {
		t.Fatalf("a: %v", err)
	}
	if err := b.Ensure(); err != nil {
		t.Fatalf("b: %v", err)
	}
	if err := a.Files().WriteFile("secret.txt", []byte("猫猫的"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("写 a: %v", err)
	}
	// b 看不到
	if _, err := b.Files().ReadFile("secret.txt"); err == nil {
		t.Fatal("b 不该看到 a 的文件")
	}
	// a 的 files/ 不能跳出自己的工作区
	if _, err := a.Files().ReadFile("../../" + workspace.EscapeID("角色:梦梦") + "/files/secret.txt"); err == nil {
		t.Fatal("越界读取应被拒绝")
	}
	_ = base
}

// TestEscapeID 固定转义规则。
func TestEscapeID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"角色:猫猫", "角色_x003a_猫猫"},
		{"世界", "世界"},
		{"a/b", "a_x002f_b"},
		{"..", "_x002e__x002e_"},
		{"", "_empty_"},
	}
	for _, testCase := range cases {
		if got := workspace.EscapeID(testCase.in); got != testCase.want {
			t.Fatalf("EscapeID(%q) = %q，期望 %q", testCase.in, got, testCase.want)
		}
	}
}

// TestEntitiesListsCreated 固定「只列出真正建过的」。
func TestEntitiesListsCreated(t *testing.T) {
	manager, _ := newManager(t)
	if got, _ := manager.Entities(); len(got) != 0 {
		t.Fatalf("空目录不该有实体: %v", got)
	}
	if err := manager.For("猫猫").Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	got, err := manager.Entities()
	if err != nil {
		t.Fatalf("Entities: %v", err)
	}
	if len(got) != 1 || got[0] != "猫猫" {
		t.Fatalf("Entities = %v", got)
	}
}
