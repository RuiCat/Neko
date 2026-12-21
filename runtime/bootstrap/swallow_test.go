package bootstrap_test

import "testing"

func TestMouthContentMovesToEsophagus(t *testing.T) {
	f := newMaleLayerFixture(t)
	f.tick(t, 1)
	for path, value := range map[string]any{
		"器官性状.口.内容": []any{map[string]any{
			"物质": "精液", "量": 18, "能量": 6, "水分": 14, "温度": 370,
		}},
		"器官性状.口.内容量":  18,
		"器官性状.食道.内容":  []any{},
		"器官性状.食道.内容量": 0,
	} {
		f.set(t, f.fem, path, value)
	}
	f.tick(t, 1)
	if got := f.intValue(t, f.fem, "器官性状.口.蠕动"); got <= 0 {
		t.Fatalf("mouth peristalsis = %d, want positive", got)
	}
	f.tick(t, 600)
	if got := len(semensIn(t, f.get(t, f.fem, "器官性状.食道.内容"))); got == 0 {
		t.Fatal("mouth content should reach the esophagus")
	}
}
