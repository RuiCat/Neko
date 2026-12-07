// principals 配置测试：key → 权限的映射与校验。
package config

import (
	"testing"
)

// TestPrincipalByKey 固定查找语义。
func TestPrincipalByKey(t *testing.T) {
	cfg := Default()
	cfg.Principals = []PrincipalRule{
		{Key: "panel-key", Name: "面板", Scopes: []string{"engine"}},
		{Key: "dsh-key", Name: "DSH", Entity: "角色:猫猫"},
	}
	rule, found := cfg.PrincipalByKey("panel-key")
	if !found || rule.Name != "面板" || len(rule.Scopes) != 1 {
		t.Fatalf("panel-key 查错: %+v found=%v", rule, found)
	}
	if _, found := cfg.PrincipalByKey("没配过的"); found {
		t.Fatal("未注册的 key 不该被找到")
	}
	if _, found := cfg.PrincipalByKey(""); found {
		t.Fatal("空 key 不该被找到")
	}
}

// TestValidatePrincipalsRejectsDuplicate 固定「重复 key 要在加载期报错」。
//
// 不拦的话，两把相同 key 谁生效取决于顺序——调权限时会非常难查。
func TestValidatePrincipalsRejectsDuplicate(t *testing.T) {
	cfg := Default()
	cfg.Principals = []PrincipalRule{
		{Key: "same", Name: "A"},
		{Key: "same", Name: "B"},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("重复 key 应报错")
	}
}

// TestValidatePrincipalsRejectsEmptyKey 固定空 key 报错。
func TestValidatePrincipalsRejectsEmptyKey(t *testing.T) {
	cfg := Default()
	cfg.Principals = []PrincipalRule{{Key: "  ", Name: "A"}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("空 key 应报错")
	}
}

// TestValidateAllowsEmptyPrincipals 固定「不配就是不限」。
func TestValidateAllowsEmptyPrincipals(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("空 principals 应该通过: %v", err)
	}
}
