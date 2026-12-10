// Package fileapi 是「带鉴权的文件直链」：用凭据换实体，再按实体解析工作区路径。
//
// 定位一句话：/mcp 只能调用工具（大模型用的），ws 只能推送；而界面上要显示
// 一张头像/一段音频时，两边都不合适——图片需要的是**一个 GET 就能拿到的字节流**。
// 这个包补的就是那一条：同样的 Bearer 凭据，同样的工作区隔离。
//
// 三条边界（任何一条单独失效都不至于串数据）：
//
//	实体只来自凭据     查询参数里没有 entity，也没有 partition。
//	                    想读别的角色，只能用绑定那个角色的凭据。
//	路径只能落在两类根  shared:/ 与 self:/，其余前缀一律拒绝；
//	                    ".." 由 vfs 的路径校验兜住，不靠字符串检查。
//	写共享区要 admin    共享区是全体可见的，同人不同权。
package fileapi

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/RuiCat/Neko/store/sqlite"
	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/workspace"
)

// 文件大小上限。与 fs_write 的 MAX_FILE_BYTES 是同一个数量级：
// 这个端点服务于「头像、表情、音频片段」，不是大文件传输。
const (
	// MaxReadBytes 是单次 GET 的上限（8 MiB，够一张高清头像与一段短音频）。
	MaxReadBytes = 8 << 20
	// MaxWriteBytes 是单次 PUT 的上限（4 MiB）。
	MaxWriteBytes = 4 << 20
)

// Handler 是 /files 的 HTTP 处理器。
type Handler struct {
	keys  *sqlite.Store
	roots *workspace.Roots
	// now 便于测试注入。
	now func() time.Time
}

// New 建一个处理器。roots 为 nil 时一切请求都返回 503（工作区未启用）。
func New(keys *sqlite.Store, roots *workspace.Roots) *Handler {
	return &Handler{keys: keys, roots: roots, now: time.Now}
}

// ServeHTTP 分发 GET/HEAD/PUT。
//
//	GET  /files?path=self:/avatar.png     读（浏览器 <img> 也能用，靠 query token）
//	HEAD /files?path=...                  只取元信息（ETag/大小）
//	PUT  /files?path=self:/avatar.png     写（二进制安全）
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.keys == nil || h.roots == nil {
		http.Error(w, "文件端点未启用", http.StatusServiceUnavailable)
		return
	}
	principal, ok := h.principal(r)
	if !ok {
		// 不区分「没带凭据」与「凭据错」：两者对外都是 401，
		// 免得变成探测凭据是否存在的工具。
		w.Header().Set("WWW-Authenticate", `Bearer realm="neko"`)
		http.Error(w, "缺少或无效的凭据", http.StatusUnauthorized)
		return
	}

	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if rawPath == "" {
		http.Error(w, "缺少 path（例如 self:/avatar.png）", http.StatusBadRequest)
		return
	}
	scope, _ := splitScope(rawPath)
	if scope == workspace.SCOPE_SHARED && !principal.Admin && r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "写共享文件夹需要管理权", http.StatusForbidden)
		return
	}

	// entity 是**可选的**附加绑定实体选择。
	//
	// 为什么需要它：一把凭据可以绑多个角色（api_key.entities），看板要显示
	// 「每个角色自己的头像」。但 self:/ 的解析基准是实体——不给参数就只能
	// 落到主实体上，结果所有角色都显示主实体那张图（实测两个角色头像一个样）。
	//
	// 安全边界不变：这里仍不接受任意实体，只认 principal.Binds 里那些。
	// 越权请求按 403 拒，不回落主实体——静默回落会让调用方以为拿到了对的图。
	entity := principal.Entity
	if want := strings.TrimSpace(r.URL.Query().Get("entity")); want != "" {
		if !bindsEntity(principal, want) {
			http.Error(w, "无权访问该实体的工作区", http.StatusForbidden)
			return
		}
		entity = want
	}

	target, rel, err := h.roots.Resolve(entity, rawPath)
	if err != nil {
		// 三种失败要分开报：路径非法（含 ".." 逃逸）400、前缀不认 403、
		// 剩下的（如「这个连接没绑实体」）400。全归成 500 会让客户端以为
		// 是服务端故障，反复重试同一个错请求。
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, workspace.ErrBadScope):
			status = http.StatusForbidden
		case errors.Is(err, vfs.ErrInvalidPath):
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		h.read(w, r, target, rel)
	case http.MethodPut:
		h.write(w, r, target, rel)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT")
		http.Error(w, "只支持 GET / HEAD / PUT", http.StatusMethodNotAllowed)
	}
}

// principal 从请求里取凭据并查库。
func (h *Handler) principal(r *http.Request) (sqlite.APIKey, bool) {
	token := tokenFrom(r)
	if token == "" {
		return sqlite.APIKey{}, false
	}
	record, err := h.keys.LookupAPIKey(token)
	if err != nil || !record.Enabled {
		return sqlite.APIKey{}, false
	}
	return record, true
}

// tokenFrom 依次尝试 Bearer、X-Neko-Key、query token。
//
// query token 是给「只能用 URL 的场景」留的（<img src>、音频标签）：
// 它会被写进访问日志，所以只在浏览器类客户端用；App 一律用头。
func tokenFrom(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(auth, "Bearer ") {
		if token := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")); token != "" {
			return token
		}
	}
	if token := strings.TrimSpace(r.Header.Get("X-Neko-Key")); token != "" {
		return token
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

// read 输出一个文件。带 ETag 与 Last-Modified，客户端可以条件请求。
func (h *Handler) read(w http.ResponseWriter, r *http.Request, target vfs.FS, rel string) {
	info, err := target.Stat(rel)
	if err != nil {
		// 路径非法（".." 逃逸、NUL）走 400：这是客户端给错了，不是服务端故障。
		if errors.Is(err, vfs.ErrInvalidPath) {
			http.Error(w, "路径非法", http.StatusBadRequest)
			return
		}
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "文件不存在", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if info.IsDir() {
		http.Error(w, "这是一个目录", http.StatusBadRequest)
		return
	}
	if info.Size > MaxReadBytes {
		http.Error(w, fmt.Sprintf("文件 %d 字节，超过上限 %d", info.Size, MaxReadBytes), http.StatusRequestEntityTooLarge)
		return
	}

	etag := etagOf(info.Size, info.ModTime)
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	// 私有缓存：图片会按路径被反复取，但内容跟凭据走，不能让中间代理缓存。
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	raw, err := target.ReadFile(rel)
	if err != nil {
		if errors.Is(err, vfs.ErrInvalidPath) {
			http.Error(w, "路径非法", http.StatusBadRequest)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// 类型按内容嗅探：工作区里存的是原始字节，扩展名不可信（可能没有扩展名）。
	kind := http.DetectContentType(raw)
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Length", fmt.Sprint(len(raw)))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(raw)
}

// write 写入一个文件（二进制安全，覆盖）。
func (h *Handler) write(w http.ResponseWriter, r *http.Request, target vfs.FS, rel string) {
	body := http.MaxBytesReader(w, r.Body, MaxWriteBytes)
	defer r.Body.Close()

	raw := make([]byte, 0, 1024)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			raw = append(raw, buf[:n]...)
		}
		if err != nil {
			break
		}
	}
	if len(raw) == 0 {
		http.Error(w, "请求体为空", http.StatusBadRequest)
		return
	}
	opts := vfs.WriteOptions{CreateParents: true, Author: "fileapi"}
	if err := target.WriteFile(rel, raw, opts); err != nil {
		if errors.Is(err, vfs.ErrInvalidPath) {
			http.Error(w, "路径非法", http.StatusBadRequest)
			return
		}
		http.Error(w, "写入失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = fmt.Fprintf(w, `{"path":%q,"bytes":%d}`, rel, len(raw))
}

// splitScope 只看前缀，用于「写共享区要 admin」这一条判定。
// 真正的路径解析在 workspace.Roots.Resolve 里，这里不重复做。
func splitScope(raw string) (string, string) {
	if index := strings.Index(raw, ":/"); index > 0 {
		return strings.ToLower(strings.TrimSpace(raw[:index])), raw[index+2:]
	}
	return workspace.SCOPE_SELF, strings.TrimPrefix(raw, "/")
}

// etagOf 用大小与修改时间拼一个强校验值：内容变了 modtime 一定变，
// 不必为了算哈希把整个文件读一遍。
func etagOf(size int64, mod time.Time) string {
	return fmt.Sprintf(`"%x-%x"`, size, mod.UTC().UnixNano())
}

// bindsEntity 判断凭据是否绑定某个实体。
//
// 注意这里是**直接查 APIKey 的两个字段**，不走 mcp.Principal.Binds：
// fileapi 拿到的是 sqlite.APIKey（凭据表的一行），不是 MCP 连接的 Principal。
// 两处判据必须等价——主实体 + 附加实体，去空白。差别在于 APIKey 没有
// 那层「去重/修剪」的封装，所以在这里补一次，免得 " 角色:梦梦" 这种带空格
// 的写法在 MCP 侧能过、在文件端点被拒。
func bindsEntity(key sqlite.APIKey, id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	if strings.TrimSpace(key.Entity) == id {
		return true
	}
	for _, name := range key.Entities {
		if strings.TrimSpace(name) == id {
			return true
		}
	}
	return false
}
