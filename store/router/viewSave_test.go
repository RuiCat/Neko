// viewSave_test.go 固定一条会丢数据的缺陷：
// view.Save 只保存自己的库，全局库里被改过的实体不会落盘。
package router

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// TestViewSavePersistsGlobalWrites 是这次修复的主因。
//
// 视图的 Get 会落到全局库，写也直接写全局库里那个实体对象（内存），
// 但原来 Save 只走 primary —— 于是**对全局实体的改动全部在重启后丢失**。
//
// 表现极具迷惑性：`entity_state_set` 返回 ok、立刻读回是新值、
// 数据库里却是旧值。实测给苹果写 `食物.饱腹=20`，重启后变回 0，
// 而「吃苹果不顶饿」的真正原因就是这个。
func TestViewSavePersistsGlobalWrites(t *testing.T) {
	dir := t.TempDir()
	// MemStore 的 Save 假设父目录已存在，先建好（真实装配里由 data-dir 初始化负责）。
	for _, sub := range []string{"world", "own"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	world := entity.NewStore(filepath.Join(dir, "world"))
	if err := world.Load(); err != nil {
		t.Fatal(err)
	}
	world.AddTemplate("物品", map[string]any{
		"名称": "",
		"食物": map[string]any{"饱腹": 0},
	})
	if _, err := world.Create("苹果", "物品", map[string]any{
		"名称": "苹果", "食物": map[string]any{"饱腹": 0},
	}, nil); err != nil {
		t.Fatal(err)
	}

	own := entity.NewStore(filepath.Join(dir, "own"))
	if err := own.Load(); err != nil {
		t.Fatal(err)
	}
	own.AddTemplate("角色", map[string]any{"基础": map[string]any{"名字": ""}})
	if _, err := own.Create("猫猫", "角色", map[string]any{
		"基础": map[string]any{"名字": "猫猫"},
	}, nil); err != nil {
		t.Fatal(err)
	}

	r := New(world)
	r.Attach("猫猫", own)
	view := r.View("猫猫")

	// 通过视图写全局实体（这就是 entity_state_set 走的路）。
	apple := view.Get("苹果")
	if apple == nil {
		t.Fatal("视图看不到全局实体")
	}
	if err := apple.Set("食物.饱腹", 20); err != nil {
		t.Fatal(err)
	}
	if err := view.Save(); err != nil {
		t.Fatal(err)
	}

	// 模拟重启：从磁盘重新加载全局库。
	reloaded := entity.NewStore(filepath.Join(dir, "world"))
	if err := reloaded.Load(); err != nil {
		t.Fatal(err)
	}
	got := reloaded.Get("苹果")
	if got == nil {
		t.Fatal("重载后找不到苹果")
	}
	value, _ := got.Get("食物.饱腹")
	// JSON 往返后数字可能变成 float64。
	if raw, ok := value.(json.Number); ok {
		value = raw.String()
	}
	if asInt, ok := toInt(value); !ok || asInt != 20 {
		t.Fatalf("食物.饱腹 应持久化为 20，实际 %v（view.Save 漏了全局库？）", value)
	}
	// 顺带确认自己的库也确实写了盘。
	if _, err := os.Stat(filepath.Join(dir, "own")); err != nil {
		t.Fatalf("自己的库应存在: %v", err)
	}
}

// toInt 把各种数值形态归一成 int。
func toInt(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case string:
		n := 0
		for _, ch := range v {
			if ch < '0' || ch > '9' {
				return 0, false
			}
			n = n*10 + int(ch-'0')
		}
		return n, true
	}
	return 0, false
}
