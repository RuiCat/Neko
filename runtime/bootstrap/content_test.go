// 内容层测试：示例内容能导入，导入的角色能跑，重启后不消失。
package bootstrap

import (
	"os"
	"path/filepath"
	"testing"
)

// TestExistingEntityStoresAreReattached 是这次修的核心缺陷：
// 进程重启后必须把已有实体库挂回 router，否则所有角色「消失」——
// 数据还在 entities/*.db 里，但没人知道它们存在。
func TestExistingEntityStoresAreReattached(t *testing.T) {
	dataDir := t.TempDir()
	scriptsDir := filepath.Join("..", "..", "scripts")

	// 第一次启动：建一个角色（会落到它自己的库）。
	first, err := New(Options{DataDir: dataDir, ScriptsDir: scriptsDir, StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("首次启动: %v", err)
	}
	if _, err := first.Store.CreateWithTypes("角色:测试咪", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "测试咪"},
	}, nil); err != nil {
		t.Fatalf("创建角色: %v", err)
	}
	// 往同一个库里再写一个实体（模拟 entity_create 的行为），
	// 且让它的 id 排序在角色之前——正是踩到 break 的那种情况。
	if _, err := first.Store.CreateWithTypes("配角", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "配角"},
	}, nil); err != nil {
		t.Fatalf("创建配角: %v", err)
	}
	if err := first.Store.Save(); err != nil {
		t.Fatalf("保存: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("关闭: %v", err)
	}

	// 库文件应该存在。
	stores, err := os.ReadDir(filepath.Join(dataDir, entityStoreDir))
	if err != nil || len(stores) == 0 {
		t.Fatalf("没有实体库: %v", err)
	}

	// 第二次启动：角色必须还在。
	second, err := New(Options{DataDir: dataDir, ScriptsDir: scriptsDir, StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("重启: %v", err)
	}
	defer func() { _ = second.Close() }()
	if second.Store.Get("角色:测试咪") == nil {
		t.Fatal("重启后角色消失（实体库没被挂回 router）")
	}
	// 同一个库里还有别的实体时，库主人也必须挂回来。
	// entity_create 会往角色库里写新实体，而库内按 id 排序——
	// 早先的 `break` 只挂第一个，导致角色本人反而没挂上。
	if second.Store.Get("配角") == nil {
		t.Fatal("同库里的第二个实体没被挂回（attach 只挂了第一个）")
	}
}

// TestSampleContentApplies 验证 examples/content 能被 apply 消费。
//
// 它不直接调 CLI，而是复刻 apply 的核心：解析 @实例、建实体。
// 这样测试不需要启动子进程，也能覆盖「示例内容与内核模板对得上」这件事。
func TestSampleContentApplies(t *testing.T) {
	contentDir := filepath.Join("..", "..", "examples", "content")
	if _, err := os.Stat(contentDir); err != nil {
		t.Skip("examples/content 不存在")
	}
	runtime, err := New(Options{DataDir: t.TempDir(), ScriptsDir: filepath.Join("..", "..", "scripts"), StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	defer func() { _ = runtime.Close() }()

	instances := collectSampleInstances(t, contentDir)
	if len(instances) == 0 {
		t.Fatal("示例内容里没有 @实例")
	}
	created := 0
	for _, instance := range instances {
		for _, typeName := range instance.types {
			if runtime.Store.GetTemplate(typeName) == nil && len(runtime.Store.Ancestors(typeName)) == 0 {
				t.Fatalf("%s: 类型 %q 没有模板——示例内容与内核对不上", instance.name, typeName)
			}
		}
		if runtime.Store.Get(instance.id) != nil {
			continue
		}
		if _, err := runtime.Store.CreateWithTypes(instance.id, instance.types, instance.data, nil); err != nil {
			t.Fatalf("%s: 创建失败: %v", instance.id, err)
		}
		created++
	}
	if created == 0 {
		t.Fatal("没有创建任何实体")
	}
	if err := runtime.Store.Save(); err != nil {
		t.Fatalf("保存: %v", err)
	}

	// 角色应该能跑 tick 并派生出状态。
	entity := runtime.Store.Get("角色:咪咪")
	if entity == nil {
		t.Fatal("角色:咪咪 没有导入")
	}
	_ = entity.Set("代谢.流逝分钟", 60)
	runtime.Machine.Tick("")
	if got := entity.GetOrNone("角色状态.饱食"); got == nil {
		t.Fatal("tick 后没有派生出 角色状态.饱食")
	}
}
