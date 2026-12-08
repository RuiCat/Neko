// dumpTools.go 是「大响应落盘之后怎么读」的那一半。
//
// 配套 mcp/spill.go：超过 64 KiB 的工具响应会写进 <数据目录>/dumps/，
// 原调用返回该路径。这里给两个按需取数的工具：
//
//	dump_search  按关键词/正则在 dump 里找，只回匹配行——不占上下文
//	dump_read    分块读（offset + maxBytes），自己控制每次取多少
//
// 为什么不是一个「读整个 dump」的工具：那等于把撑爆上下文的原始问题
// 重新做一遍。检索优先、分块次之，才是这类数据的正确用法。
package mcpserver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DUMP_DIR 是落盘响应所在目录（相对数据目录）。
const DUMP_DIR = "dumps"

// MAX_DUMP_READ_BYTES 限制单次分块读取量（32 KiB）。
//
// 比整体上限小一半：分块读取的意义就是「每次少拿一点」，一次就取满上限
// 等于绕过了落盘机制。
const MAX_DUMP_READ_BYTES = 32 * 1024

// MAX_SEARCH_HITS 限制单次检索返回的匹配数。
const MAX_SEARCH_HITS = 50

type dumpReadArgs struct {
	File     string `json:"file" jsonschema:"dump 文件路径（大响应提示里的 file 字段）"`
	Offset   int    `json:"offset,omitempty" jsonschema:"从第几个字节开始读；首次填 0"`
	MaxBytes int    `json:"max_bytes,omitempty" jsonschema:"这次读多少字节；留空默认 8 KiB，上限 32 KiB"`
}

type dumpSearchArgs struct {
	File    string `json:"file" jsonschema:"dump 文件路径"`
	Pattern string `json:"pattern" jsonschema:"要找的关键词或正则（RE2 语法）"`
	Limit   int    `json:"limit,omitempty" jsonschema:"最多返回多少条匹配；默认 20，上限 50"`
	Context int    `json:"context,omitempty" jsonschema:"每条匹配附带的上下文字节数；默认 80"`
}

// dumpListArgs 是 dump_list 的参数。
type dumpListArgs struct {
	Limit int `json:"limit,omitempty" jsonschema:"最多列出多少份；默认 20，上限 50"`
}

// addDumpTools registers dump_read / dump_search / dump_list.
func (s *Server) addDumpTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "dump_list",
		Description: "列出最近的 dump 文件（新的在前）。" +
			"丢了「刚才那个大响应的路径」时用它找回来；只保留最近 50 份。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args dumpListArgs) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(s.dataDir) == "" {
			return fail("数据目录未知，无法定位 dump")
		}
		dir := filepath.Join(s.dataDir, DUMP_DIR)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return jsonResult(map[string]any{"count": 0, "files": []any{},
					"提示": "还没有产生过 dump（只有超过 64 KiB 的响应才会落盘）"})
			}
			return fail("列不出 dump: %s", err)
		}
		type item struct {
			File    string    `json:"file"`
			Bytes   int64     `json:"bytes"`
			ModTime time.Time `json:"modified"`
		}
		items := make([]item, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			items = append(items, item{
				File: DUMP_DIR + "/" + entry.Name(), Bytes: info.Size(), ModTime: info.ModTime(),
			})
		}
		// 新的在前：调用方最常找的是刚生成的那份。
		sort.Slice(items, func(i, j int) bool { return items[i].ModTime.After(items[j].ModTime) })
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > MAX_DUMP_FILES {
			limit = MAX_DUMP_FILES
		}
		if len(items) > limit {
			items = items[:limit]
		}
		return jsonResult(map[string]any{
			"count": len(items), "files": items,
			"hint": "把 file 传给 dump_search（先搜）或 dump_read（分块读）",
		})
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "dump_read",
		Description: fmt.Sprintf("分块读取一个 dump 文件（单次上限 %d 字节）。"+
			"用于工具返回过大时落盘的那份数据：先 dump_search 定位，再按 offset 取需要的片段。",
			MAX_DUMP_READ_BYTES),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args dumpReadArgs) (*mcp.CallToolResult, any, error) {
		path, err := s.resolveDumpPath(args.File)
		if err != nil {
			return fail("%s", err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return fail("%s", dumpReadError(args.File, err))
		}
		offset := args.Offset
		if offset < 0 {
			offset = 0
		}
		if offset > len(raw) {
			offset = len(raw)
		}
		size := args.MaxBytes
		if size <= 0 {
			size = 8 * 1024
		}
		if size > MAX_DUMP_READ_BYTES {
			size = MAX_DUMP_READ_BYTES
		}
		end := offset + size
		if end > len(raw) {
			end = len(raw)
		}
		return jsonResult(map[string]any{
			"file":    args.File,
			"size":    len(raw),
			"offset":  offset,
			"read":    end - offset,
			"eof":     end >= len(raw),
			"content": string(raw[offset:end]),
			"hint":    fmt.Sprintf("下次 offset=%d", end),
		})
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "dump_search",
		Description: fmt.Sprintf("在一个 dump 文件里按关键词或正则在行内检索，返回匹配行与偏移。"+
			"大响应先搜再读，避免整份数据进上下文（最多 %d 条匹配）。", MAX_SEARCH_HITS),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args dumpSearchArgs) (*mcp.CallToolResult, any, error) {
		path, err := s.resolveDumpPath(args.File)
		if err != nil {
			return fail("%s", err)
		}
		pattern := strings.TrimSpace(args.Pattern)
		if pattern == "" {
			return fail("缺少 pattern")
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			// 正则写错是常见情况（比如忘了转义方括号），当成普通关键词再试一次。
			re = regexp.MustCompile(regexp.QuoteMeta(pattern))
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return fail("%s", dumpReadError(args.File, err))
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > MAX_SEARCH_HITS {
			limit = MAX_SEARCH_HITS
		}
		contextBytes := args.Context
		if contextBytes <= 0 {
			contextBytes = 80
		}

		// 按**字节**定位，不按行。
		//
		// JSON 序列化出来是单行：按行检索时整个 127 KB 文件只有一行，
		// 每个命中都"命中第 1 行"，截断后既看不出是哪一段，也算不出有用的偏移。
		// 改成找每个匹配的字节偏移，取它前后 contextBytes 作为片段——
		// 这样片段本身可读，offset 也能直接喂给 dump_read。
		type hit struct {
			Offset int    `json:"offset"`
			Text   string `json:"text"`
		}
		hits := make([]hit, 0, limit)
		total := 0
		for _, loc := range re.FindAllIndex(raw, -1) {
			total++
			if len(hits) >= limit {
				continue
			}
			start := loc[0] - contextBytes
			if start < 0 {
				start = 0
			}
			end := loc[1] + contextBytes
			if end > len(raw) {
				end = len(raw)
			}
			// 对齐到 UTF-8 字符边界：context 是字节数，直接切会把中文
			// 劈成两半，片段里出现一堆 � —— 模型据此判断内容会出错。
			start = alignRuneStart(raw, start)
			end = alignRuneEnd(raw, end)
			text := string(raw[start:end])
			if start > 0 {
				text = "…" + text
			}
			if end < len(raw) {
				text += "…"
			}
			hits = append(hits, hit{Offset: start, Text: text})
		}
		return jsonResult(map[string]any{
			"file":  args.File,
			"size":  len(raw),
			"total": total,
			"shown": len(hits),
			"hits":  hits,
			"hint":  "offset 是片段起点，可直接传给 dump_read；片段两端有 … 表示被裁过",
		})
	})
}

// resolveDumpPath 把一个 dump 引用解析成磁盘路径，并挡住越界。
//
// 接受三种写法（都是同一个位置）：裸文件名、dumps/xxx、<数据目录>/dumps/xxx。
// 最终必须落在 <数据目录>/dumps 之内——这是「只读自己产生的 dump」的边界。
func (s *Server) resolveDumpPath(file string) (string, error) {
	trimmed := strings.TrimSpace(file)
	if trimmed == "" {
		return "", fmt.Errorf("缺少 file")
	}
	if strings.TrimSpace(s.dataDir) == "" {
		return "", fmt.Errorf("数据目录未知，无法定位 dump")
	}
	root := filepath.Join(s.dataDir, DUMP_DIR)
	// 只接受两种写法：裸文件名，或 dumps/<文件名>。
	//
	// 不用 filepath.Base 静默取末段：`../../etc/passwd` 会被归一化成
	// `passwd`，虽然结果仍落在 dumps 内，但那已经是「替调用方改写了输入」——
	// 静默改写比报错更难查（同样的判断见 emoteDirOnDisk 对绝对路径的处理）。
	name := trimmed
	if strings.HasPrefix(name, DUMP_DIR+"/") {
		name = strings.TrimPrefix(name, DUMP_DIR+"/")
	}
	if name == "" || name == "." || name == ".." ||
		strings.ContainsRune(name, '/') || strings.ContainsRune(name, os.PathSeparator) {
		return "", fmt.Errorf("file %q 不合法：只接受 dumps/<文件名> 或裸文件名", file)
	}
	path := filepath.Join(root, name)
	resolved, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if resolved != rootAbs && !strings.HasPrefix(resolved, rootAbs+string(filepath.Separator)) {
		return "", fmt.Errorf("dump 路径 %q 越界", file)
	}
	return resolved, nil
}

// MAX_DUMP_FILES 是 dumps/ 里保留的文件数上限。
//
// 一份超限响应动辄上百 KB，不清理会一直涨。50 份足以覆盖「刚才那次调用
// 返回太大，我还没来得及读」的场景，再旧的边界已经没有意义——真需要
// 长期留存的应该是显式写进工作区的数据，不是临时 dump。
const MAX_DUMP_FILES = 50

// WriteSpill 把一份过大的响应落盘，返回可直接回给调用方的路径。
//
// 路径用 dumps/<文件名> 的形式（相对数据目录）：调用方把它原样传给
// dump_read / dump_search 即可，不需要知道数据目录在哪。
func WriteSpill(dataDir string, name string, payload []byte) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("数据目录未知")
	}
	dir := filepath.Join(dataDir, DUMP_DIR)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, name), payload, 0o644); err != nil {
		return "", err
	}
	// 落盘成功后再清理：清理失败不该让这次调用失败（数据已经拿到了）。
	pruneDumps(dir)
	return DUMP_DIR + "/" + name, nil
}

// pruneDumps 只保留最新的 MAX_DUMP_FILES 份 dump。
//
// 按修改时间排序而不是文件名：文件名里的时间戳可信，但 mtime 更直接，
// 也不依赖命名规则。清理是尽力而为——出错时静默返回，下次再清。
func pruneDumps(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= MAX_DUMP_FILES {
		return
	}
	type aged struct {
		name string
		mod  time.Time
	}
	files := make([]aged, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, aged{name: entry.Name(), mod: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for index := MAX_DUMP_FILES; index < len(files); index++ {
		_ = os.Remove(filepath.Join(dir, files[index].name))
	}
}

// alignRuneStart 把起点往前挪到 UTF-8 字符边界。
//
// 续字节的形态是 10xxxxxx（0x80–0xBF）。最多回退 3 个字节就能找到
// 字符开头（UTF-8 单字符最长 4 字节）。
func alignRuneStart(raw []byte, index int) int {
	for i := 0; i < 3 && index > 0 && index < len(raw); i++ {
		if raw[index]&0xC0 != 0x80 {
			break
		}
		index--
	}
	return index
}

// alignRuneEnd 把终点往后挪到 UTF-8 字符边界。
func alignRuneEnd(raw []byte, index int) int {
	for i := 0; i < 3 && index > 0 && index < len(raw); i++ {
		if raw[index]&0xC0 != 0x80 {
			break
		}
		index++
	}
	return index
}

// dumpReadError 把「读不到 dump」翻译成可操作的说明。
//
// 原始错误里有容器内绝对路径（/work/data/dumps/xxx），对调用方毫无用处；
// 更关键的是它没说**为什么没了**——dump 只保留最近 50 份，被清理掉是最
// 常见的原因，而补救办法很简单：重新调一次原来那个工具。
func dumpReadError(ref string, err error) string {
	if os.IsNotExist(err) {
		return fmt.Sprintf("dump 文件 %q 不存在。它可能已被清理（只保留最近 %d 份）；"+
			"重新调用原来那个工具即可生成新的", ref, MAX_DUMP_FILES)
	}
	return fmt.Sprintf("读不到 dump %q: %v", ref, err)
}
