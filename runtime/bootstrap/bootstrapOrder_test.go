// bootstrapOrder_test.go 守「引导必须先于重放」。
//
// 反过来的顺序会让「新内核 + 把它加进 @实体 组合」这种最常见的扩展方式
// 在**首次启动**时失败一次：
//
//	重放先跑 → 新模板还没注册 → 组合 '角色基础' 的父模板 '作息内核' 不存在
//	引导后跑 → 模板注册成功
//
// 最终模板都在，只有组合那步失败。而且下次启动就自愈了（模板已存在），
// 所以「第一次失败、第二次正常」——这种 bug 最难查，也最容易被当成偶发。
package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/neko/diagnostics"
)

// TestNewKernelJoinsCompositionOnFirstBoot 验证新增内核能在首次启动时接上组合。
//
// 做法：先起一个只有基础脚本集的环境，再往 scripts 里加一个新内核
// （模型 + 组合），然后用同一个 data 目录重启，模拟「加内核后第一次启动」。
func TestNewKernelJoinsCompositionOnFirstBoot(t *testing.T) {
	dataDir := t.TempDir()
	scriptsDir := t.TempDir()
	copyScripts(t, "../../scripts", scriptsDir)

	// 第一次启动：让注册表和数据库成型。
	first, err := New(Options{DataDir: dataDir, ScriptsDir: scriptsDir, StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("首次启动: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("关闭: %v", err)
	}

	// 加一个新内核：模型声明字段，组合里追加这个名字。
	// 这正是 routineModel + metabolismAttach 的真实形状。
	writeFile(t, filepath.Join(scriptsDir, "kernel", "probe", "probeModel.neko"),
		"@定义 探针内核 {\n  \"探针\": {\"值[int,min:0,max:100]\": 0}\n}\n")
	attach := filepath.Join(scriptsDir, "kernel", "metabolism", "metabolismAttach.neko")
	body, err := os.ReadFile(attach)
	if err != nil {
		t.Fatal(err)
	}
	// 在 `@实体 角色基础 [...]` 的闭合处插一个新名字。
	//
	// 不能全局替换第一个 `] {}` —— 文件头部的注释里就有用这种形状写的
	// 示例（`@实体 角色定义:人族 [角色基础, 人族] {}`），会插到注释里去。
	// 第一版正是这样：替换「成功」了，但组合没变，测试一路红。
	patched := insertIntoComposition(t, string(body), "角色基础", "探针内核")
	writeFile(t, attach, patched)
	// 第二次启动：这就是「加了新内核之后第一次启动」，最容易踩顺序问题。
	second, err := New(Options{DataDir: dataDir, ScriptsDir: scriptsDir, StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("添加新内核后启动失败: %v", err)
	}
	defer second.Close()

	if second.Store.GetTemplate("探针内核") == nil {
		t.Error("新内核的模板没注册")
	}
	// 组合失败才是真正要守的：模板在但角色组合里没它，角色就没有这些字段。
	//
	// 父列表存在独立表里（SetTemplateParents / GetTemplateParents），
	// 不在模板字典里 —— 第一版去模板 map 里找 __parents__，永远找不到。
	parents := second.Store.GetTemplateParents("角色基础")
	if len(parents) == 0 {
		t.Fatal("角色基础 没有父模板列表")
	}
	found := false
	for _, name := range parents {
		if name == "探针内核" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("角色基础 的父列表没有探针内核（实际 %d 个）——引导与重放的顺序又反了", len(parents))
	}

	// 更要紧的一条：**重放必须没有失败记录**。
	//
	// 只看最终状态是不够的：顺序反了也会「自愈」——重放时组合失败，
	// 随后的引导又 apply 一遍，最终父列表照样正确。第一版测试就只查了
	// 父列表，回退修复之后照样绿灯，等于什么都没守。
	//
	// 真正的信号是「重放过程中有没有失败过」。启动时它进诊断
	// （script.replay.failed），这里直接查。
	for _, record := range second.Diagnostics.Snapshot(diagnostics.Filter{}, 1000) {
		if record.Code == "script.replay.failed" {
			t.Errorf("重放失败（%s）：%s\n  这说明引导与重放的顺序又反了",
				record.Script, record.Message)
		}
	}
}

// insertIntoComposition 把 name 追加到 `@实体 <composition> [...]` 的父列表末尾。
func insertIntoComposition(t *testing.T, body, composition, name string) string {
	t.Helper()
	marker := "@实体 " + composition + " ["
	start := strings.Index(body, marker)
	if start < 0 {
		t.Fatalf("找不到组合声明 %q", marker)
	}
	closing := strings.Index(body[start:], "] {}")
	if closing < 0 {
		t.Fatalf("组合 %q 没有闭合的 ] {}", composition)
	}
	at := start + closing
	return body[:at] + ", " + name + body[at:]
}

// copyScripts 递归复制脚本目录。
func copyScripts(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.Walk(from, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("复制脚本: %v", err)
	}
}

// writeFile 写文件并建好父目录。
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
