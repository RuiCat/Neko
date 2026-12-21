package bootstrap_test

import (
	"testing"
)

func TestFairyTraitUsesCatgirlBase(t *testing.T) {
	f := newMaleLayerFixture(t)
	if _, err := f.rt.Store.CreateWithTypes("角色:测试妖精", []string{"角色定义:妖精"}, map[string]any{
		"基础": map[string]any{"名字": "测试妖精", "性别": "女", "年龄": 20},
	}, nil); err != nil {
		t.Fatalf("create fairy: %v", err)
	}
	f.tick(t, 1)
	if got := f.stringValue(t, "角色:测试妖精", "基础.种族"); got != "妖精" {
		t.Fatalf("race = %q, want 妖精", got)
	}
	if got := f.intValue(t, "角色:测试妖精", "种族参数.体型系数"); got != 850 {
		t.Fatalf("body scale = %d, want 850", got)
	}
	if got := f.get(t, "角色:测试妖精", "猫耳.灵敏"); got == nil {
		t.Fatal("fairy should keep the catgirl base features")
	}
}
