// 文件端点的鉴权与隔离测试。
//
// 这个端点比 MCP 工具更危险：它是**一条 HTTP GET**，一旦漏鉴权，任何知道
// 地址的人都能拉走工作区里的文件。所以每条边界都单独锁一个测试。
package fileapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/store/sqlite"
	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/vfs/osfs"
	"github.com/RuiCat/Neko/workspace"
)

// newFixture 建一个「两个实体各一个工作区」的测试环境。
func newFixture(t *testing.T) (*Handler, *sqlite.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	data := osfs.New(dir)
	keys, err := sqlite.Open(filepath.Join(dir, "keys.db"))
	if err != nil {
		t.Fatalf("打开凭据库失败: %v", err)
	}
	t.Cleanup(func() { _ = keys.Close() })

	roots := &workspace.Roots{
		Manager: workspace.NewManager(data, "workspaces"),
		Shared:  vfs.Sub(data, "shared"),
	}
	return New(keys, roots), keys, "nk_cat_token", "nk_dog_token"
}

func TestReadOwnFile(t *testing.T) {
	h, keys, catToken, _ := newFixture(t)
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "cat", Entity: "角色:猫猫", Enabled: true}, catToken); err != nil {
		t.Fatal(err)
	}
	// 先写一份（走同一个端点，顺便测写）。
	put := httptest.NewRequest(http.MethodPut, "/files?path=self:/avatar.png", strings.NewReader("PNGDATA"))
	put.Header.Set("Authorization", "Bearer "+catToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, put)
	if rec.Code != http.StatusCreated {
		t.Fatalf("写入应 201，实际 %d: %s", rec.Code, rec.Body.String())
	}

	get := httptest.NewRequest(http.MethodGet, "/files?path=self:/avatar.png", nil)
	get.Header.Set("Authorization", "Bearer "+catToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, get)
	if rec.Code != http.StatusOK {
		t.Fatalf("读取应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "PNGDATA" {
		t.Fatalf("内容不一致: %q", rec.Body.String())
	}
	if rec.Header().Get("ETag") == "" {
		t.Fatal("应带 ETag")
	}
}

// 没凭据一律 401——这是整个端点的底线。
func TestNoTokenRejected(t *testing.T) {
	h, _, _, _ := newFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/files?path=self:/a.png", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无凭据应 401，实际 %d", rec.Code)
	}
}

// 错凭据也是 401，且不泄露「这个 key 存在与否」。
func TestBadTokenRejected(t *testing.T) {
	h, _, _, _ := newFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/files?path=self:/a.png", nil)
	req.Header.Set("Authorization", "Bearer nope")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("错凭据应 401，实际 %d", rec.Code)
	}
}

// 关键隔离断言：猫猫的凭据读不到梦梦的文件。
//
// 两个实体的 self:/ 都叫同一个路径，物理上落在不同目录；这里断言的是
// 「解析用的是凭据绑定的实体」，而不是查询参数。
func TestCannotReadOtherEntityFile(t *testing.T) {
	h, keys, catToken, dogToken := newFixture(t)
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "cat", Entity: "角色:猫猫", Enabled: true}, catToken); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "dog", Entity: "角色:梦梦", Enabled: true}, dogToken); err != nil {
		t.Fatal(err)
	}

	// 梦梦写自己的文件。
	put := httptest.NewRequest(http.MethodPut, "/files?path=self:/secret.txt", strings.NewReader("梦梦的秘密"))
	put.Header.Set("Authorization", "Bearer "+dogToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, put)
	if rec.Code != http.StatusCreated {
		t.Fatalf("梦梦写入失败: %d", rec.Code)
	}

	// 猫猫用同一个路径来读：拿到的是自己工作区里的「不存在」，不是梦梦的内容。
	get := httptest.NewRequest(http.MethodGet, "/files?path=self:/secret.txt", nil)
	get.Header.Set("Authorization", "Bearer "+catToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, get)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("跨实体读取应 404，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "梦梦的秘密") {
		t.Fatal("猫猫读到了梦梦的内容")
	}
}

// 前缀不认识要拒绝，而不是当成相对路径悄悄放行。
func TestBadScopeRejected(t *testing.T) {
	h, keys, catToken, _ := newFixture(t)
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "cat", Entity: "角色:猫猫", Enabled: true}, catToken); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/files?path=/etc/passwd", nil)
	req.Header.Set("Authorization", "Bearer "+catToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("裸路径不该被当成 self:/ 放行到宿主文件系统")
	}
}

// 写共享区要 admin；读不要。
func TestSharedWriteNeedsAdmin(t *testing.T) {
	h, keys, catToken, adminToken := newFixture(t)
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "cat", Entity: "角色:猫猫", Enabled: true}, catToken); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "admin", Entity: "角色:猫猫", Admin: true, Enabled: true}, adminToken); err != nil {
		t.Fatal(err)
	}

	put := httptest.NewRequest(http.MethodPut, "/files?path=shared:/logo.png", strings.NewReader("X"))
	put.Header.Set("Authorization", "Bearer "+catToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, put)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("非 admin 写共享区应 403，实际 %d", rec.Code)
	}

	put = httptest.NewRequest(http.MethodPut, "/files?path=shared:/logo.png", strings.NewReader("X"))
	put.Header.Set("Authorization", "Bearer "+adminToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, put)
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin 写共享区应 201，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 读共享区不需要 admin。
	get := httptest.NewRequest(http.MethodGet, "/files?path=shared:/logo.png", nil)
	get.Header.Set("Authorization", "Bearer "+catToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, get)
	if rec.Code != http.StatusOK {
		t.Fatalf("普通凭据读共享区应 200，实际 %d", rec.Code)
	}
}

// ETag 条件请求：内容没变就 304，不必重传字节。
func TestConditionalGet(t *testing.T) {
	h, keys, catToken, _ := newFixture(t)
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "cat", Entity: "角色:猫猫", Enabled: true}, catToken); err != nil {
		t.Fatal(err)
	}
	put := httptest.NewRequest(http.MethodPut, "/files?path=self:/a.txt", strings.NewReader("hello"))
	put.Header.Set("Authorization", "Bearer "+catToken)
	h.ServeHTTP(httptest.NewRecorder(), put)

	get := httptest.NewRequest(http.MethodGet, "/files?path=self:/a.txt", nil)
	get.Header.Set("Authorization", "Bearer "+catToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, get)
	etag := rec.Header().Get("ETag")

	again := httptest.NewRequest(http.MethodGet, "/files?path=self:/a.txt", nil)
	again.Header.Set("Authorization", "Bearer "+catToken)
	again.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, again)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("内容未变应 304，实际 %d", rec2.Code)
	}
}

// query token 是给 <img src> 用的；没有它浏览器就取不到图。
func TestQueryTokenAccepted(t *testing.T) {
	h, keys, catToken, _ := newFixture(t)
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "cat", Entity: "角色:猫猫", Enabled: true}, catToken); err != nil {
		t.Fatal(err)
	}
	put := httptest.NewRequest(http.MethodPut, "/files?path=self:/a.png", strings.NewReader("X"))
	put.Header.Set("Authorization", "Bearer "+catToken)
	h.ServeHTTP(httptest.NewRecorder(), put)

	get := httptest.NewRequest(http.MethodGet, "/files?path=self:/a.png&token="+catToken, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, get)
	if rec.Code != http.StatusOK {
		t.Fatalf("query token 应能读，实际 %d", rec.Code)
	}
}

// 停用的凭据立即失效。
func TestDisabledKeyRejected(t *testing.T) {
	h, keys, catToken, _ := newFixture(t)
	record, err := keys.AddAPIKey(sqlite.APIKey{Name: "cat", Entity: "角色:猫猫", Enabled: true}, catToken)
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if _, err := keys.UpdateAPIKey(record.ID, sqlite.APIKeyPatch{Enabled: &disabled}); err != nil {
		t.Fatalf("停用失败: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/files?path=self:/a.png", nil)
	req.Header.Set("Authorization", "Bearer "+catToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("停用凭据应 401，实际 %d", rec.Code)
	}
}

// ".." 逃逸必须是 400（客户端给错），不能是 500（服务端故障）：
// 500 会让客户端以为可以重试，实际上重试一万次也一样。
func TestEscapeAttemptIsBadRequest(t *testing.T) {
	h, keys, catToken, _ := newFixture(t)
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "cat", Entity: "角色:猫猫", Enabled: true}, catToken); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"self:/../梦梦/x.png", "self:/a/../../b.png"} {
		req := httptest.NewRequest(http.MethodGet, "/files?path="+path, nil)
		req.Header.Set("Authorization", "Bearer "+catToken)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 应 400，实际 %d", path, rec.Code)
		}
	}
}

// 多实体凭据：entity 参数只认自己绑定的那些。
func TestFileEntityScope(t *testing.T) {
	key := sqlite.APIKey{Entity: "角色:猫猫", Entities: []string{"角色:梦梦"}}
	if !bindsEntity(key, "角色:猫猫") {
		t.Fatal("主实体应可访问")
	}
	if !bindsEntity(key, " 角色:梦梦 ") {
		t.Fatal("附加实体应可访问（且要容忍首尾空白）")
	}
	if bindsEntity(key, "角色:别人") {
		t.Fatal("未绑定的实体必须被拒")
	}
	if bindsEntity(key, "") {
		t.Fatal("空实体必须被拒")
	}
}
