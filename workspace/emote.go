// emote.go 是表情库的读写：图片 + 索引 + 向量库状态。
//
// 表情是**共享资产**：全库一份，所有实体共用。所以它不放在任何实体的
// 工作区里，而是放在共享文件夹下。
//
// 目录约定（与 astrbox-emote 一致）：
//
//	emotes/
//	├── emote_index.json   文件名 → {desc, categories, keywords}
//	├── img/               图片本体
//	├── vec_db.npz         向量库（由 emote_rebuild 生成）
//	└── vec_db.json        向量库元信息（names / dim / count）
package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/vfs"
)

// 表情目录内的文件名。
const (
	// FILE_EMOTE_INDEX 是索引文件。
	FILE_EMOTE_INDEX = "emote_index.json"
	// DIR_EMOTE_IMG 是图片目录。
	DIR_EMOTE_IMG = "img"
	// FILE_VEC_DB 是向量库（只用来判断是否过期）。
	FILE_VEC_DB = "vec_db.npz"
	// FILE_VEC_META 是向量库元信息。
	FILE_VEC_META = "vec_db.json"
	// MAX_EMOTE_BYTES 限制单张表情大小（2 MiB）。
	MAX_EMOTE_BYTES = 2 << 20
)

// EmoteEntry 是索引里的一条。
type EmoteEntry struct {
	Desc       string   `json:"desc"`
	Categories []string `json:"categories"`
	Keywords   []string `json:"keywords"`
}

// EmoteInfo 是一条表情的完整信息（索引 + 文件状态）。
type EmoteInfo struct {
	Name string   `json:"name"`
	Desc string   `json:"desc,omitempty"`
	Cats []string `json:"categories,omitempty"`
	Keys []string `json:"keywords,omitempty"`
	// Size 是图片字节数；0 表示文件不存在（索引有但图没了）。
	Size int64 `json:"size"`
	// Indexed 表示索引里有它。
	Indexed bool `json:"indexed"`
	// Vectorized 表示已经进了向量库；false 说明 emote_find 查不到它。
	Vectorized bool `json:"vectorized"`
}

// EmoteLibrary 管一个表情目录。
type EmoteLibrary struct {
	fs vfs.FS
}

// Emotes 返回共享文件夹下的表情库。dir 是相对共享根的路径（空 = "emotes"）。
func (r *Roots) Emotes(dir string) *EmoteLibrary {
	if r.Shared == nil {
		return nil
	}
	dir = strings.Trim(strings.TrimSpace(dir), "/")
	if dir == "" {
		dir = "emotes"
	}
	return &EmoteLibrary{fs: vfs.Sub(r.Shared, dir)}
}

// Dir 报告表情库是否已初始化（有索引文件）。
func (l *EmoteLibrary) Ready() bool {
	if l == nil {
		return false
	}
	_, err := l.fs.Stat(FILE_EMOTE_INDEX)
	return err == nil
}

// loadIndex 读索引。文件不存在时返回空 map（不是错误：新库还没建索引）。
func (l *EmoteLibrary) loadIndex() (map[string]EmoteEntry, error) {
	raw, err := l.fs.ReadFile(FILE_EMOTE_INDEX)
	if err != nil {
		if isNotExist(err) {
			return map[string]EmoteEntry{}, nil
		}
		return nil, err
	}
	index := map[string]EmoteEntry{}
	if err := json.Unmarshal(raw, &index); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", FILE_EMOTE_INDEX, err)
	}
	return index, nil
}

// saveIndex 写索引（原子替换）。
func (l *EmoteLibrary) saveIndex(index map[string]EmoteEntry) error {
	raw, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	return l.fs.WriteFile(FILE_EMOTE_INDEX, raw, vfs.WriteOptions{})
}

// vectorNames 读向量库里的文件名集合。没建过向量库时返回空集。
func (l *EmoteLibrary) vectorNames() map[string]bool {
	out := map[string]bool{}
	raw, err := l.fs.ReadFile(FILE_VEC_META)
	if err != nil {
		return out
	}
	var meta struct {
		Names []string `json:"names"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return out
	}
	for _, name := range meta.Names {
		out[name] = true
	}
	return out
}

// List 列出表情。category 非空时只留带该分类的；query 在 desc/keywords 里搜。
func (l *EmoteLibrary) List(category, query string, limit int) ([]EmoteInfo, error) {
	index, err := l.loadIndex()
	if err != nil {
		return nil, err
	}
	images, err := l.listImages()
	if err != nil {
		return nil, err
	}
	vectorized := l.vectorNames()

	// 索引与图片目录取并集：索引有但图没了要能看到（那是坏数据），
	// 图在但没索引也要能看到（那是没描述的表情）。
	names := map[string]bool{}
	for name := range index {
		names[name] = true
	}
	for name := range images {
		names[name] = true
	}

	category = strings.ToLower(strings.TrimSpace(category))
	query = strings.ToLower(strings.TrimSpace(query))

	out := make([]EmoteInfo, 0, len(names))
	for name := range names {
		entry := index[name]
		if category != "" && !containsFold(entry.Categories, category) {
			continue
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(entry.Desc), query) &&
			!containsFold(entry.Keywords, query) &&
			!strings.Contains(strings.ToLower(name), query) {
			continue
		}
		info := EmoteInfo{
			Name: name, Desc: entry.Desc, Cats: entry.Categories, Keys: entry.Keywords,
			Size: images[name], Indexed: entry.Desc != "" || len(entry.Categories) > 0,
			Vectorized: vectorized[name],
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Get 取单条。
func (l *EmoteLibrary) Get(name string) (EmoteInfo, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return EmoteInfo{}, fmt.Errorf("缺少 name")
	}
	index, err := l.loadIndex()
	if err != nil {
		return EmoteInfo{}, err
	}
	entry, indexed := index[name]
	var size int64
	if info, statErr := l.fs.Stat(DIR_EMOTE_IMG + "/" + name); statErr == nil {
		size = info.Size
	}
	if !indexed && size == 0 {
		return EmoteInfo{}, fmt.Errorf("没有名为 %s 的表情", name)
	}
	return EmoteInfo{
		Name: name, Desc: entry.Desc, Cats: entry.Categories, Keys: entry.Keywords,
		Size: size, Indexed: indexed, Vectorized: l.vectorNames()[name],
	}, nil
}

// Add 加一张表情：写图片 + 写索引条目。
//
// **不在这里算向量**：算向量要调 embedding 模型，慢且依赖外部服务。
// 加了之后向量库变旧，由 emote_rebuild 统一补——加表情是毫秒级的。
func (l *EmoteLibrary) Add(name string, data []byte, entry EmoteEntry) (EmoteInfo, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return EmoteInfo{}, fmt.Errorf("缺少 name")
	}
	if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return EmoteInfo{}, fmt.Errorf("文件名不能包含路径分隔符")
	}
	if len(data) == 0 {
		return EmoteInfo{}, fmt.Errorf("图片内容为空")
	}
	if len(data) > MAX_EMOTE_BYTES {
		return EmoteInfo{}, fmt.Errorf("图片 %d 字节，超过上限 %d", len(data), MAX_EMOTE_BYTES)
	}
	if strings.TrimSpace(entry.Desc) == "" {
		// 没描述的图片 emote_find 检索不到，等于加了个摆设。
		return EmoteInfo{}, fmt.Errorf("缺少 desc：没有描述的表情无法被语义检索到")
	}
	if err := l.fs.WriteFile(DIR_EMOTE_IMG+"/"+name, data, vfs.WriteOptions{}); err != nil {
		return EmoteInfo{}, fmt.Errorf("写图片失败: %w", err)
	}
	index, err := l.loadIndex()
	if err != nil {
		return EmoteInfo{}, err
	}
	index[name] = entry
	if err := l.saveIndex(index); err != nil {
		return EmoteInfo{}, fmt.Errorf("写索引失败: %w", err)
	}
	return EmoteInfo{
		Name: name, Desc: entry.Desc, Cats: entry.Categories, Keys: entry.Keywords,
		Size: int64(len(data)), Indexed: true, Vectorized: false,
	}, nil
}

// Remove 删一张表情：图片 + 索引条目。
func (l *EmoteLibrary) Remove(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("缺少 name")
	}
	index, err := l.loadIndex()
	if err != nil {
		return err
	}
	_, indexed := index[name]
	_, statErr := l.fs.Stat(DIR_EMOTE_IMG + "/" + name)
	if !indexed && statErr != nil {
		return fmt.Errorf("没有名为 %s 的表情", name)
	}
	delete(index, name)
	if err := l.saveIndex(index); err != nil {
		return fmt.Errorf("写索引失败: %w", err)
	}
	// 图片删失败不算致命：索引没了它就检索不到，留个孤儿文件只是占空间。
	_ = l.fs.Remove(DIR_EMOTE_IMG + "/" + name)
	return nil
}

// Stats 报告库的规模与同步状态。
func (l *EmoteLibrary) Stats() (map[string]any, error) {
	index, err := l.loadIndex()
	if err != nil {
		return nil, err
	}
	images, err := l.listImages()
	if err != nil {
		return nil, err
	}
	vectorized := l.vectorNames()

	cats := map[string]int{}
	for _, entry := range index {
		for _, cat := range entry.Categories {
			cats[cat]++
		}
	}
	missingImage := []string{}
	for name := range index {
		if _, ok := images[name]; !ok {
			missingImage = append(missingImage, name)
		}
	}
	sort.Strings(missingImage)
	unindexed := []string{}
	for name := range images {
		if _, ok := index[name]; !ok {
			unindexed = append(unindexed, name)
		}
	}
	sort.Strings(unindexed)

	return map[string]any{
		"ready":         l.Ready(),
		"images":        len(images),
		"indexed":       len(index),
		"vectorized":    len(vectorized),
		"categories":    cats,
		"missing_image": missingImage,
		"unindexed":     unindexed,
		"needs_rebuild": len(vectorized) != len(index) || !sameSet(vectorized, index),
	}, nil
}

// ImagePath 返回图片在工作区相对的路径（给客户端取图或交给发送工具用）。
func (l *EmoteLibrary) ImagePath(name string) string {
	return DIR_EMOTE_IMG + "/" + name
}

// ReadImage 读图片字节。
func (l *EmoteLibrary) ReadImage(name string) ([]byte, error) {
	return l.fs.ReadFile(DIR_EMOTE_IMG + "/" + strings.TrimSpace(name))
}

// listImages 列出 img/ 下的文件名与大小。
func (l *EmoteLibrary) listImages() (map[string]int64, error) {
	infos, err := l.fs.List(DIR_EMOTE_IMG)
	if err != nil {
		if isNotExist(err) {
			return map[string]int64{}, nil
		}
		return nil, err
	}
	out := make(map[string]int64, len(infos))
	for _, info := range infos {
		if info.IsDir() {
			continue
		}
		out[info.Name] = info.Size
	}
	return out, nil
}

// containsFold 判断列表里是否含某个值（不区分大小写）。
func containsFold(list []string, value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, item := range list {
		if strings.ToLower(strings.TrimSpace(item)) == value {
			return true
		}
	}
	return false
}

// sameSet 判断两个集合的键是否一致。
func sameSet(set map[string]bool, compare map[string]EmoteEntry) bool {
	for name := range compare {
		if !set[name] {
			return false
		}
	}
	return true
}

// fingerprint 是对库内容做的一个稳定摘要，用于判断「是否需要重建」。
//
// 不直接比对 mtime：容器里文件时间不可靠，而内容摘要不会骗人。
func (l *EmoteLibrary) fingerprint() string {
	raw, err := l.fs.ReadFile(FILE_EMOTE_INDEX)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}
