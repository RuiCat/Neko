// ownership_test.go 固定脚本隔离的三条边界：
// 规则只作用于属主、实体脚本不碰别的角色、定义不跨归属重名。
package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/vfs/osfs"
)

// newOwnershipRegistry 建一个带引擎的注册表，用来验证规则真的按属主过滤。
func newOwnershipRegistry(t *testing.T) (*Registry, RegistryStore, *engine.StateMachine) {
	t.Helper()
	dir := t.TempDir()
	store := entity.NewStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	machine := engine.New(store)
	reg, err := New(store, machine, osfs.New(filepath.Join(dir, "scripts.json")), "scripts.json", "scripts")
	if err != nil {
		t.Fatal(err)
	}
	return reg, store, machine
}

// seedRoles 建两个角色实体，模拟「猫猫」和「梦梦」。
func seedRoles(t *testing.T, store RegistryStore) {
	t.Helper()
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "猫猫"},
		// 字段要在数据里存在，规则才能写它——引擎不往未声明的路径写值。
		// 条件用数值：引擎对空串的相等判断不成立，`$.标记 = ""` 不会命中。
		"标记": "",
		"数":  0,
	}, nil); err != nil {
		t.Fatalf("建猫猫失败: %v", err)
	}
	if _, err := store.CreateWithTypes("角色:梦梦", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "梦梦"},
		"标记": "",
		"数":  0,
	}, nil); err != nil {
		t.Fatalf("建梦梦失败: %v", err)
	}
}

// TestEntityRuleOnlyTouchesOwner 是隔离的核心：同一条规则定义在猫猫名下，
// 只能改猫猫，梦梦一个字段都不许动。
func TestEntityRuleOnlyTouchesOwner(t *testing.T) {
	reg, store, machine := newOwnershipRegistry(t)
	seedRoles(t, store)

	result := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫",
		Name:  "cat_rule",
		Text: `@规则[$] {
  id: catMark
  $.数 >= 0 {
    $.标记 = "被猫猫的规则改过"
  }
}`,
	})
	if !result.OK {
		t.Fatalf("apply 失败: %+v", result.Errors)
	}

	machine.Tick("")

	cat := store.Get("角色:猫猫")
	if cat == nil {
		t.Fatal("猫猫不见了")
	}
	if got := cat.Data["标记"]; got != "被猫猫的规则改过" {
		t.Fatalf("猫猫应被改到，实际 %v", got)
	}
	yume := store.Get("角色:梦梦")
	if yume == nil {
		t.Fatal("梦梦不见了")
	}
	if got := yume.Data["标记"]; got == "被猫猫的规则改过" {
		t.Fatal("梦梦不该被猫猫的规则改到")
	}
}

// TestGlobalRuleStillTouchesEveryone 反过来确认全局规则没被这次改动误伤。
func TestGlobalRuleStillTouchesEveryone(t *testing.T) {
	reg, store, machine := newOwnershipRegistry(t)
	seedRoles(t, store)

	result := reg.Apply(ApplyOptions{
		Name: "global_rule",
		Text: `@规则[$[角色基础]] {
  id: globalMark
  $.数 >= 0 {
    $.标记 = "全局"
  }
}`,
	})
	if !result.OK {
		t.Fatalf("apply 失败: %+v", result.Errors)
	}

	machine.Tick("")

	for _, id := range []string{"角色:猫猫", "角色:梦梦"} {
		ent := store.Get(id)
		if ent == nil {
			t.Fatalf("%s 不见了", id)
		}
		if got := ent.Data["标记"]; got != "全局" {
			t.Fatalf("全局规则应改到 %s，实际 %v", id, got)
		}
	}
}

// TestEntityScriptCannotTouchOtherRole 是「角色层的定义约束」：
// 猫猫的脚本写梦梦，编译期就该拒绝，而不是运行到一半才发现。
func TestEntityScriptCannotTouchOtherRole(t *testing.T) {
	reg, store, _ := newOwnershipRegistry(t)
	seedRoles(t, store)

	result := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫",
		Name:  "cat_cross",
		Text: `@规则[角色:梦梦] {
  id: catCross
  $.数 >= 0 {
    $.标记 = "被猫猫改了"
  }
}`,
	})
	if result.OK {
		t.Fatal("猫猫的脚本改梦梦应当被拒绝")
	}
	found := false
	for _, item := range result.Errors {
		if item.Block == "角色边界" && strings.Contains(item.Message, "角色:梦梦") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应报角色边界错误，实际 %+v", result.Errors)
	}
}

// TestEntityScriptMayTouchWorldEntities 确认隔离没把世界锁死：
// 写共享实体（苹果）必须放行——世界是大家共用的。
func TestEntityScriptMayTouchWorldEntities(t *testing.T) {
	reg, store, _ := newOwnershipRegistry(t)
	seedRoles(t, store)
	if _, err := store.CreateWithTypes("苹果", []string{"食物"}, map[string]any{"数量": 1}, nil); err != nil {
		t.Fatalf("建苹果失败: %v", err)
	}

	result := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫",
		Name:  "cat_eat",
		Text: `@规则[$] {
  id: catEatApple
  苹果.数量 in {1, 0} {
    苹果.数量 = 0
  }
}`,
	})
	if !result.OK {
		t.Fatalf("改共享实体苹果不该被拒绝: %+v", result.Errors)
	}
}

// TestEntityScriptCannotShadowGlobalTemplate 是「不污染全局」的直接验证。
func TestEntityScriptCannotShadowGlobalTemplate(t *testing.T) {
	reg, store, _ := newOwnershipRegistry(t)
	seedRoles(t, store)

	if !applyText(t, reg, "base", `@定义 角色基础 { "体力": 100 }`).OK {
		t.Fatal("全局模板应能应用")
	}

	result := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫",
		Name:  "cat_shadow",
		Text:  `@定义 角色基础 { "体力": 1 }`,
	})
	if result.OK {
		t.Fatal("实体脚本覆盖全局模板应当被拒绝")
	}
	found := false
	for _, item := range result.Errors {
		if item.Block == "归属冲突" && strings.Contains(item.Message, "角色基础") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应报归属冲突，实际 %+v", result.Errors)
	}
}

// TestEntityScriptCannotReuseGlobalRuleID 覆盖规则 id 的跨归属重名。
func TestEntityScriptCannotReuseGlobalRuleID(t *testing.T) {
	reg, store, _ := newOwnershipRegistry(t)
	seedRoles(t, store)

	if !applyText(t, reg, "base", `@规则[$] {
  id: sharedId
  $.数 >= 0 {
    $.标记 = "全局"
  }
}`).OK {
		t.Fatal("全局规则应能应用")
	}

	result := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫",
		Name:  "cat_dup",
		Text: `@规则[$] {
  id: sharedId
  $.数 >= 0 {
    $.标记 = "猫猫"
  }
}`,
	})
	if result.OK {
		t.Fatal("复用全局规则 id 应当被拒绝")
	}
}

// TestEntityScriptsAreIsolatedFromEachOther 两个实体的同名脚本互不覆盖。
func TestEntityScriptsAreIsolatedFromEachOther(t *testing.T) {
	reg, store, machine := newOwnershipRegistry(t)
	seedRoles(t, store)

	body := func(mark string) string {
		return `@规则[$] {
  id: ` + mark + `Rule
  $.数 >= 0 {
    $.标记 = "` + mark + `"
  }
}`
	}
	if r := reg.Apply(ApplyOptions{Owner: "角色:猫猫", Name: "daily", Text: body("cat")}); !r.OK {
		t.Fatalf("猫猫脚本失败: %+v", r.Errors)
	}
	if r := reg.Apply(ApplyOptions{Owner: "角色:梦梦", Name: "daily", Text: body("yume")}); !r.OK {
		t.Fatalf("梦梦脚本失败: %+v", r.Errors)
	}

	machine.Tick("")

	if got := store.Get("角色:猫猫").Data["标记"]; got != "cat" {
		t.Fatalf("猫猫应被自己的脚本改到，实际 %v", got)
	}
	if got := store.Get("角色:梦梦").Data["标记"]; got != "yume" {
		t.Fatalf("梦梦应被自己的脚本改到，实际 %v", got)
	}
}

// TestEntityScriptWritesToOwnDirectory 固定实体脚本的落盘位置。
func TestEntityScriptWritesToOwnDirectory(t *testing.T) {
	reg, store, _ := newOwnershipRegistry(t)
	seedRoles(t, store)

	if r := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫",
		Name:  "daily",
		Text: `@规则[$] {
  id: catDaily
  $.数 >= 0 {
    $.标记 = "1"
  }
}`,
	}); !r.OK {
		t.Fatalf("apply 失败: %+v", r.Errors)
	}

	path, err := reg.safeSourcePath("角色:猫猫", "daily")
	if err != nil {
		t.Fatalf("路径解析失败: %v", err)
	}
	if want := "scripts/entities/角色_x003a_猫猫/daily.neko"; path != want {
		t.Fatalf("落盘路径 got %q, want %q", path, want)
	}
	if _, err := reg.ReadScript("角色:猫猫", "daily"); err != nil {
		t.Fatalf("应能读回实体脚本: %v", err)
	}
	// 全局脚本不该被这条影响
	if _, err := reg.ReadScript("", "daily"); err == nil {
		t.Fatal("实体脚本不该出现在全局命名空间")
	}
}

// TestEntityScriptCannotTargetMissingEntity 固定一条容易漏的边界：
// 目标实体还不存在时也必须拒绝。
//
// 否则这条规则会静静躺在注册表里，等目标一建出来就开始对它生效——那时候
// 已经没人记得它是谁写的了。
func TestEntityScriptCannotTargetMissingEntity(t *testing.T) {
	reg, store, _ := newOwnershipRegistry(t)
	seedRoles(t, store)

	result := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫",
		Name:  "cat_ghost",
		Text: `@规则[角色:还没建的家伙] {
  id: catGhost
  $.数 >= 0 {
    $.标记 = "x"
  }
}`,
	})
	if result.OK {
		t.Fatal("指向不存在实体的规则主体也应当被拒绝")
	}
	found := false
	for _, item := range result.Errors {
		if item.Block == "角色边界" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应报角色边界错误，实际 %+v", result.Errors)
	}
}

// TestReplayFindsEntityScriptSource 固定一条曾经静默失效的路径：
// 实体脚本注册了，但重放时用错文件系统，读不到源文件就跳过——
// 规则看着在注册表里，实际一条都没加载。
func TestReplayFindsEntityScriptSource(t *testing.T) {
	dir := t.TempDir()
	store := entity.NewStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	machine := engine.New(store)
	reg, err := New(store, machine, osfs.New(filepath.Join(dir, "registry")), "scripts.json", "/scripts")
	if err != nil {
		t.Fatal(err)
	}
	// 实体脚本根与 scriptsDir 完全分开，模拟真实装配（dataDir vs scriptsDir）。
	reg.SetEntityScriptsScope(osfs.New(dir), "entities")
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{"数": 0}, nil); err != nil {
		t.Fatal(err)
	}

	if r := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫", Name: "daily",
		Text: `@规则[$] {
  id: catReplayMark
  $.数 >= 0 {
    $.数 = 1
  }
}`,
	}); !r.OK {
		t.Fatalf("apply 失败: %+v", r.Errors)
	}

	// 换一个新的 Registry（不带内存条目），只靠注册表 + 源文件重放。
	replayed, err := New(store, machine, osfs.New(filepath.Join(dir, "registry")), "scripts.json", "/scripts")
	if err != nil {
		t.Fatal(err)
	}
	replayed.SetEntityScriptsScope(osfs.New(dir), "entities")
	result := replayed.ReplayAll()
	if len(result.Skipped) > 0 {
		t.Fatalf("实体脚本不该被跳过（源文件找不到？）: %v", result.Skipped)
	}
	if len(result.Replayed) != 1 {
		t.Fatalf("应重放 1 个脚本，实际 replayed=%v failed=%v", result.Replayed, result.Failed)
	}

	machine.Tick("")
	// 规则里写的是字符串 "1"，序列化后可能回到 string 或数字，按字面量比。
	if got := fmt.Sprintf("%v", store.Get("角色:猫猫").Data["数"]); got != "1" {
		t.Fatalf("重放后规则应生效（数=1），实际 %v", got)
	}
}

// TestReplayChangedOnlyReloadsModified 是 neko_script_reload 的核心契约：
// 内容没变的脚本必须跳过（否则每次重载都在重建全部规则），
// 改过的必须真的重放进去。
func TestReplayChangedOnlyReloadsModified(t *testing.T) {
	dir := t.TempDir()
	store := entity.NewStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	machine := engine.New(store)
	reg, err := New(store, machine, osfs.New(filepath.Join(dir, "registry")), "scripts.json", "/scripts")
	if err != nil {
		t.Fatal(err)
	}
	reg.SetEntityScriptsScope(osfs.New(dir), "entities")
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{"数": 0}, nil); err != nil {
		t.Fatal(err)
	}

	// 两个脚本，只有一个之后会被改。
	apply := func(name, text string) {
		if r := reg.ApplyGlobal(name, text, false); !r.OK {
			t.Fatalf("apply %s 失败: %+v", name, r.Errors)
		}
	}
	apply("甲", `@规则[$] {
  id: changedRule
  $.数 >= 0 {
    $.数 = 10
  }
}`)
	apply("乙", `@规则[$] {
  id: unchangedRule
  $.数 >= 0 {
    $.数 = 20
  }
}`)

	// 第一次：全部内容未变，一个都不该重放。
	first := reg.ReplayChanged("")
	if len(first.Replayed) != 0 {
		t.Fatalf("内容都没变，不该重放任何脚本，实际 %v", first.Replayed)
	}
	if len(first.Skipped) != 2 {
		t.Fatalf("应跳过 2 个，实际 %v", first.Skipped)
	}

	// 只改「甲」的源文件（模拟外部编辑器 / rsync）。
	changed := `@规则[$] {
  id: changedRule
  $.数 >= 0 {
    $.数 = 99
  }
}`
	// 走注册表同一条写入路径改写源文件，模拟「外部编辑了磁盘上的脚本」。
	if err := reg.writeSourceLocked("", "甲", changed); err != nil {
		t.Fatalf("改写源文件失败: %v", err)
	}

	second := reg.ReplayChanged("")
	if len(second.Replayed) != 1 || second.Replayed[0] != "甲" {
		t.Fatalf("应只重放被改的「甲」，实际 %v（failed=%v）", second.Replayed, second.Failed)
	}
	if len(second.Failed) > 0 {
		t.Fatalf("不该有失败: %v %v", second.Failed, second.Details)
	}

	// 规则内容确实换成了新值。
	machine.Tick("")
	if got := fmt.Sprintf("%v", store.Get("角色:猫猫").Data["数"]); got != "99" {
		t.Fatalf("重载后应生效新规则（数=99），实际 %v", got)
	}
}

// TestReplayChangedScopedToOwner 确认 owner 过滤：重载猫猫的脚本不会动全局。
func TestReplayChangedScopedToOwner(t *testing.T) {
	reg, store, _ := newOwnershipRegistry(t)
	seedRoles(t, store)

	if r := reg.ApplyGlobal("全局脚本", `@规则[$] {
  id: globalOnly
  $.数 >= 0 {
    $.标记 = "全局"
  }
}`, false); !r.OK {
		t.Fatalf("全局脚本失败: %+v", r.Errors)
	}
	if r := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫", Name: "猫猫脚本",
		Text: `@规则[$] {
  id: catOnly
  $.数 >= 0 {
    $.标记 = "猫猫"
  }
}`,
	}); !r.OK {
		t.Fatalf("实体脚本失败: %+v", r.Errors)
	}

	// 只重载猫猫那一层：全局脚本不该出现在这次的范围里。
	result := reg.ReplayChanged("角色:猫猫")
	for _, key := range append(result.Replayed, result.Skipped...) {
		if !strings.HasPrefix(key, "角色:猫猫/") {
			t.Fatalf("范围外脚本被处理了: %s", key)
		}
	}
}

// TestEntityScriptsSurviveRegistryLoss 固定一条静默丢失：
// scripts.json 是**派生索引**，删掉它之后实体脚本必须能从磁盘重新发现。
//
// 只扫 scriptsDir 时它们永远回不来——源文件明明在 entities/<id>/scripts/，
// 注册表里没条目，重放只走注册表，于是那些规则再也不加载。
func TestEntityScriptsSurviveRegistryLoss(t *testing.T) {
	dir := t.TempDir()
	store := entity.NewStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	machine := engine.New(store)
	reg, err := New(store, machine, osfs.New(filepath.Join(dir, "registry")), "scripts.json", "/scripts")
	if err != nil {
		t.Fatal(err)
	}
	reg.SetEntityScriptsScope(osfs.New(dir), "entities")
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{"数": 0}, nil); err != nil {
		t.Fatal(err)
	}
	if r := reg.Apply(ApplyOptions{
		Owner: "角色:猫猫", Name: "猫猫规则",
		Text: `@规则[$] {
  id: catSurvive
  $.数 >= 0 {
    $.数 = 7
  }
}`,
	}); !r.OK {
		t.Fatalf("apply 失败: %+v", r.Errors)
	}
	// 源文件确实落在实体目录下。
	path, err := reg.safeSourcePath("角色:猫猫", "猫猫规则")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, "entities/") {
		t.Fatalf("实体脚本应落在 entities/ 下，实际 %q", path)
	}

	// 模拟索引丢失：删掉 scripts.json，建一个全新的 registry。
	registryFile := filepath.Join(dir, "registry", "scripts.json")
	if err := os.Remove(registryFile); err != nil && !os.IsNotExist(err) {
		t.Fatalf("删除注册表失败: %v", err)
	}
	replayed, err := New(store, machine, osfs.New(filepath.Join(dir, "registry")), "scripts.json", "/scripts")
	if err != nil {
		t.Fatal(err)
	}
	replayed.SetEntityScriptsScope(osfs.New(dir), "entities")
	result, err := replayed.BootstrapFromSources()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, key := range result.Replayed {
		if strings.Contains(key, "猫猫规则") {
			found = true
		}
	}
	if !found {
		t.Fatalf("实体脚本没能从磁盘重新发现；replayed=%v failed=%v details=%v",
			result.Replayed, result.Failed, result.Details)
	}
	t.Logf("replayed=%v failed=%v", result.Replayed, result.Failed)
	// 规则真的生效了。
	machine.Tick("")
	if got := fmt.Sprintf("%v", store.Get("角色:猫猫").Data["数"]); got != "7" {
		t.Fatalf("恢复后规则应生效（数=7），实际 %v", got)
	}
}

// TestHasUnregisteredSourcesDetectsNewKernelFiles 固定一条静默缺口：
// 注册表非空时新加的源文件永远不会被加载（重放只走注册表，引导只在
// 注册表为空时触发）。
func TestHasUnregisteredSourcesDetectsNewKernelFiles(t *testing.T) {
	dir := t.TempDir()
	store := entity.NewStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	scriptsDir := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 先放一个源文件并注册。
	if err := os.WriteFile(filepath.Join(scriptsDir, "a.neko"),
		[]byte(`@定义 甲 { "x": 1 }`), 0o644); err != nil {
		t.Fatal(err)
	}
	// scriptsDir 传 "/"：源文件系统的根就是 scriptsDir 那个目录，
	// 索引按 r.scriptsDir 遍历，两者必须对上（真实装配里也是 "/"）。
	reg, err := New(store, engine.New(store), osfs.New(dir), "scripts.json", "/")
	if err != nil {
		t.Fatal(err)
	}
	reg.SetScriptsFS(osfs.New(scriptsDir))
	if _, err := reg.BootstrapFromSources(); err != nil {
		t.Fatal(err)
	}
	if reg.HasUnregisteredSources() {
		t.Fatal("刚引导完不该有未注册源")
	}

	// 再加一个内核文件（模拟「内核补了一对模型 + 规则」）。
	if err := os.WriteFile(filepath.Join(scriptsDir, "b.neko"),
		[]byte(`@定义 乙 { "y": 2 }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !reg.HasUnregisteredSources() {
		t.Fatal("新增源文件后应当报告「有未注册源」，否则它永远加载不了")
	}
}
