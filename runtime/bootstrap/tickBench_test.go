// tickBench_test.go 给「单次 tick 很慢」提供可 profile 的入口。
//
// 用法：
//
//	go test ./bootstrap/ -run XXX -bench Tick -benchtime 3x \
//	  -cpuprofile /tmp/tick.prof
//	go tool pprof -top -nodecount=20 /tmp/tick.prof
package bootstrap

import (
	"fmt"
	"testing"
	"time"
)

func timeNow() time.Time                  { return time.Now() }
func timeSince(t time.Time) time.Duration { return time.Since(t) }

// BenchmarkOneTick 跑真实的脚本集与一个完整角色。
//
// 用 benchmark 而不是普通测试：要能重复跑同一场景取 profile，
// 而且 -benchtime 可以控制次数（单次 tick 可能几十秒，跑多了没意义）。
func BenchmarkOneTick(b *testing.B) {
	runtime, err := New(Options{DataDir: b.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		b.Fatalf("bootstrap: %v", err)
	}
	defer runtime.Close()

	if _, err := runtime.Store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "猫猫"},
	}, nil); err != nil {
		b.Fatalf("create character: %v", err)
	}
	if _, err := runtime.Store.Create("世界", "世界", map[string]any{
		"环境": map[string]any{"当前时间": "2026-08-05T08:00:00+08:00", "当前月份": 8},
		"状态": map[string]any{"阶段": "清晨", "每tick分钟": 5},
	}, nil); err != nil {
		b.Fatalf("create world: %v", err)
	}
	// 先跑一次热身：第一次 tick 会撞上各种缓存未命中。
	runtime.Store.Get("角色:猫猫")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result := runtime.Machine.Tick("")
		if i == 0 {
			b.Logf("规则求值 %d 次，转换 %d 个，写入 %d 条",
				result.RulesEvaluated, len(result.Transitions), len(result.Writes))
			if len(result.Errors) > 0 {
				b.Logf("errors: %v", result.Errors[:min(3, len(result.Errors))])
			}
		}
	}
}

// newBenchRuntime 起一个带一个完整角色的运行时。
func newBenchRuntime(tb testing.TB, kind string) *Runtime {
	tb.Helper()
	runtime, err := New(Options{DataDir: tb.TempDir(), ScriptsDir: "../../scripts", StoreKind: kind})
	if err != nil {
		tb.Fatalf("bootstrap %s: %v", kind, err)
	}
	if _, err := runtime.Store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "猫猫"},
	}, nil); err != nil {
		tb.Fatalf("create character: %v", err)
	}
	if _, err := runtime.Store.Create("世界", "世界", map[string]any{
		"环境": map[string]any{"当前时间": "2026-08-05T08:00:00+08:00", "当前月份": 8},
		"状态": map[string]any{"阶段": "清晨", "每tick分钟": 5},
	}, nil); err != nil {
		tb.Fatalf("create world: %v", err)
	}
	return runtime
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// BenchmarkOneTickSQLite 同上，但跑在 sqlite 后端上。
//
// 真实部署用的是 sqlite，而两个后端在热路径上的行为不完全一样
// （模板常驻内存，但实体读写要走表）。所以慢的话必须在**这个**后端上复现。
func BenchmarkOneTickSQLite(b *testing.B) {
	runtime := newBenchRuntime(b, "sqlite")
	defer runtime.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result := runtime.Machine.Tick("")
		if i == 0 {
			b.Logf("规则求值 %d 次，转换 %d 个，写入 %d 条",
				result.RulesEvaluated, len(result.Transitions), len(result.Writes))
		}
	}
}

// TestTickTiming 报告单次 tick 的耗时，不做断言（只用来观察）。
func TestTickTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("skip in -short")
	}
	runtime, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	defer runtime.Close()
	if _, err := runtime.Store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "猫猫"},
	}, nil); err != nil {
		t.Fatalf("create character: %v", err)
	}
	if _, err := runtime.Store.Create("世界", "世界", map[string]any{
		"环境": map[string]any{"当前时间": "2026-08-05T08:00:00+08:00", "当前月份": 8},
		"状态": map[string]any{"阶段": "清晨", "每tick分钟": 5},
	}, nil); err != nil {
		t.Fatalf("create world: %v", err)
	}

	for i := 0; i < 3; i++ {
		start := timeNow()
		result := runtime.Machine.Tick("")
		t.Logf("tick %d: %v（规则 %d 次，转换 %d 个，写入 %d 条）",
			i+1, timeSince(start), result.RulesEvaluated, len(result.Transitions), len(result.Writes))
	}
	fmt.Println()
}
