package bootstrap_test

import "testing"

func TestWoundHealingAccumulatesSubPercent(t *testing.T) {
	f := newMaleLayerFixture(t)
	f.tick(t, 1)
	for path, value := range map[string]any{
		"器官性状.口.最大直径": 26,
		"器官性状.口.对象直径": 28,
		"器官性状.口.进入深度": 50,
	} {
		f.set(t, f.fem, path, value)
	}
	f.tick(t, 1)
	if got := f.intValue(t, f.fem, "伤害.伤口.伤口数"); got != 1 {
		t.Fatalf("wound count = %d, want 1", got)
	}
	f.set(t, f.fem, "器官性状.口.对象直径", 0)
	f.set(t, f.fem, "器官性状.口.进入深度", 0)
	f.tick(t, 1)
	if got := f.intValue(t, f.fem, "伤害.伤口.愈合进度"); got != 0 {
		t.Fatalf("healing progress after one minute = %d, want 0", got)
	}
	if got := f.intValue(t, f.fem, "伤害.伤口.愈合余数"); got <= 0 {
		t.Fatalf("healing remainder after one minute = %d, want positive", got)
	}
	f.tick(t, 60)
	if got := f.intValue(t, f.fem, "伤害.伤口.愈合进度"); got < 1 {
		t.Fatalf("healing progress after 61 minutes = %d, want at least 1", got)
	}
}
