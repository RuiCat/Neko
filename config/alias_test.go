// 实体别名测试：ASCII 别名 → 中文实体 id。
package config

import "testing"

// TestResolveEntity 固定别名解析与「非别名原样返回」。
func TestResolveEntity(t *testing.T) {
	cfg := Default()
	cfg.EntityAliases = map[string]string{
		"maomao": "角色:猫猫",
		"world":  "世界",
	}
	cases := []struct{ in, want string }{
		{"maomao", "角色:猫猫"},
		{"world", "世界"},
		// 不是别名：原样返回（允许客户端直接发中文，尽管大多数客户端发不了）
		{"角色:梦梦", "角色:梦梦"},
		{"", ""},
		{"  maomao  ", "角色:猫猫"},
	}
	for _, testCase := range cases {
		if got := cfg.ResolveEntity(testCase.in); got != testCase.want {
			t.Fatalf("ResolveEntity(%q) = %q，期望 %q", testCase.in, got, testCase.want)
		}
	}
}

// TestResolveEntityWithoutAliases 固定「不配别名时时行为不变」。
func TestResolveEntityWithoutAliases(t *testing.T) {
	cfg := Default()
	cfg.EntityAliases = nil
	if got := cfg.ResolveEntity("角色:猫猫"); got != "角色:猫猫" {
		t.Fatalf("不该改动: %q", got)
	}
}
