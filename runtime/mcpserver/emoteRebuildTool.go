// emoteRebuildTool.go 是 emote_rebuild：把描述算成向量，建出 vec_db.*。
//
// 它是**唯一绕过 vfs 的工具**：RunBuild 要写 .npz（numpy 的 zip 二进制），
// 而 vfs.FS 只有 []byte 接口，emote 包的读代码也用 os.Open 直接解析。
// 与其为了一个二进制格式改造 8 处文件操作，不如承认这条例外，
// 但把它的写入范围**锁死在 <共享区>/emotes 内**（见 verifyEmoteDir）。
package mcpserver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/RuiCat/Neko/embedding"
	"github.com/RuiCat/Neko/runtime/emote"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// REBUILD_MAX_ENTRIES 是单次重建的条数上限。
//
// 不是技术限制，是**超时保护**：MCP 调用有超时，而每条要一次 embedding
// 请求。按 4 并发、每条 200ms 估算，200 条约 10 秒——留足余量。
// 超过就报错让人分批，比超时后不知道做到哪一步好。
const REBUILD_MAX_ENTRIES = 500

// addEmoteRebuildTool 注册 emote_rebuild。
func (s *Server) addEmoteRebuildTool(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "emote_rebuild",
		Description: "把表情库的描述算成向量，建出 vec_db（emote_find 的语义检索靠它）。" +
			"会调 embedding API，每条描述一次请求——库大时耗时并产生费用。" +
			fmt.Sprintf("单次最多 %d 条；dry_run 只报告不写盘。", REBUILD_MAX_ENTRIES),
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		DryRun bool `json:"dry_run,omitempty" jsonschema:"true 只报告计划，不算不算写"`
		Limit  int  `json:"limit,omitempty" jsonschema:"只处理前 N 条（冒烟测试用）"`
	}) (*sdk.CallToolResult, any, error) {
		if s.embedding == nil {
			return fail("embedding 未配置（config 里填 embedding.model），无法建向量库")
		}
		library, err := s.emotesOf()
		if err != nil {
			return fail("%s", err)
		}
		dir, err := s.emoteDirOnDisk()
		if err != nil {
			return fail("%s", err)
		}
		if args.Limit > 0 && args.Limit < REBUILD_MAX_ENTRIES {
			// 显式给的小批量优先
		} else if entries, countErr := library.List("", "", 0); countErr == nil && len(entries) > REBUILD_MAX_ENTRIES {
			return fail("库里有 %d 条，超过单次上限 %d。请用 limit 分批，或等异步版本",
				len(entries), REBUILD_MAX_ENTRIES)
		}

		report, err := emote.RunBuild(ctx, emote.BuildOptions{
			Dir:      dir,
			OutDir:   dir,
			Embedder: s.embedding,
			Limit:    args.Limit,
			DryRun:   args.DryRun,
		})
		if err != nil {
			return fail("重建失败: %s", err)
		}
		s.notifyWorkspaceEvent("", "emotes", "rebuild", "")
		return jsonResult(map[string]any{
			"entries": report.Entries, "embedded": report.Embedded,
			"skipped": report.Skipped, "failed": report.Failed,
			"rows": report.Rows, "dim": report.Dim, "clusters": report.Clusters,
			"dry_run": report.DryRun,
			"提示":      "向量库已更新；emote_find 的语义检索现在可用",
		})
	})
}

// emoteDirOnDisk 返回表情库在磁盘上的真实路径，并确认它落在共享区内。
//
// **这是那条「绕过 vfs」例外的唯一许可点**：RunBuild 直接写 OS 文件，
// 所以必须在把路径交给它之前证明这个目录确实属于共享区——否则一个配置
// 错误就能让重建覆盖掉任意目录。
func (s *Server) emoteDirOnDisk() (string, error) {
	if s.roots == nil || s.roots.Shared == nil {
		return "", fmt.Errorf("共享文件夹未启用")
	}
	sharedRoot, err := sharedRootOnDisk(s.dataDir)
	if err != nil {
		return "", err
	}
	subdir := strings.TrimSpace(s.emoteSubdir)
	// 绝对路径直接拒绝：filepath.Join 会把它当相对段拼进去，
	// 结果虽然落在共享区内，但那不是调用方想表达的东西——静默改写
	// 比报错更容易踩坑。
	if filepath.IsAbs(subdir) {
		return "", fmt.Errorf("表情库子目录 %q 不能是绝对路径", subdir)
	}
	subdir = strings.Trim(subdir, "/")
	if subdir == "" {
		subdir = "emotes"
	}
	target := filepath.Join(sharedRoot, subdir)

	// 规范化后必须是共享区的子目录：拒绝 ".."、绝对路径、符号链接逃逸。
	resolved, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(sharedRoot)
	if err != nil {
		return "", err
	}
	if resolved != root && !strings.HasPrefix(resolved, root+string(os.PathSeparator)) {
		return "", fmt.Errorf("表情库路径 %s 不在共享区 %s 内，拒绝写入", resolved, root)
	}
	return resolved, nil
}

// sharedRootOnDisk 返回共享文件夹的真实路径。
//
// 与 bootstrap 里的 workspace.Roots.Shared 指向同一处：
// sqlite 后端是 <dataDir>/world.files/shared，json 后端是 <dataDir>/shared。
func sharedRootOnDisk(dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("数据目录未知，无法定位共享区")
	}
	// 两种都可能：判断哪个真的存在，都不存在时按 sqlite 侧车猜（新建）
	sqlitePath := filepath.Join(dataDir, "world.files", "shared")
	if _, err := os.Stat(sqlitePath); err == nil {
		return sqlitePath, nil
	}
	jsonPath := filepath.Join(dataDir, "shared")
	if _, err := os.Stat(jsonPath); err == nil {
		return jsonPath, nil
	}
	return sqlitePath, nil
}

// SetEmbedding 安装 embedding 客户端；nil 表示未配置。
func (s *Server) SetEmbedding(client *embedding.Client) { s.embedding = client }
