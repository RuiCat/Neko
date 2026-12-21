// workspaceTools.go 是实体工作区的四类工具：文件 / 记忆 / 任务 / 对话。
//
// 所有工具都只在自己的工作区内读写：实体 id 来自连接绑定（Principal.Entity），
// 不接受参数里传的实体 id。这是隔离的根——一旦允许传参，Header 约束就形同虚设。
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/workspace"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// MAX_FILE_BYTES 限制单次读写的文件大小（1 MiB）。
//
// 上限的意义不是省磁盘，是保护上下文：模型一次读进 10 MiB 文本会把窗口撑爆，
// 而且这类调用通常是误操作。
const MAX_FILE_BYTES = 1 << 20

// MAX_FS_READ_CHUNK 是 fs_read 单次实际返回的字节上限（32 KiB）。
//
// 和 dump 的分块读取同一个值：文件可能有一 MiB（MAX_FILE_BYTES），
// 但一次只该拿 32 KiB —— 「能读」和「该一次读完」是两件事。
const MAX_FS_READ_CHUNK = 32 * 1024

// workspaceOf 取当前连接绑定的实体工作区。
//
// 没有绑定实体时返回错误而不是「用默认实体」：工作区是有归属的数据，
// 猜一个实体等于写进别人的目录。
func (s *Server) workspaceOf(ctx context.Context) (*workspace.Workspace, error) {
	if s.workspaces == nil {
		return nil, errors.New("工作区未启用")
	}
	entityID := entityOf(ctx)
	if entityID == "" {
		return nil, errors.New("这个连接没有绑定实体（凭据记录里要填 entity）")
	}
	ws := s.workspaces.For(entityID)
	if err := ws.Ensure(); err != nil {
		return nil, fmt.Errorf("准备工作区失败: %w", err)
	}
	return ws, nil
}

// workspaceFor 取一个工作区：entityID 为空时是自己，否则是别人。
//
// 读别人的工作区要管理权限。这不是为了保密（消息本来就是要送达的），
// 而是避免一把只该管自己的凭据顺手翻遍所有角色的私聊——那正是「角色之间
// 数据互不可见」要挡住的事。运维排查（比如「消息明明发出去了，对方怎么
// 没收到」）用 admin 凭据来做。
func (s *Server) workspaceFor(ctx context.Context, entityID string) (*workspace.Workspace, error) {
	target := strings.TrimSpace(entityID)
	if target == "" {
		return s.workspaceOf(ctx)
	}
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok {
		return nil, errors.New("缺少身份信息")
	}
	if target != principal.Entity && !principal.Admin {
		return nil, fmt.Errorf("读 %s 的工作区需要管理权限（这把凭据绑定的是 %s）", target, principal.Entity)
	}
	if s.workspaces == nil {
		return nil, errors.New("工作区未启用")
	}
	ws := s.workspaces.For(target)
	// 注意这里**不**调 Ensure：查别人的信箱不该顺手把对方的工作区
	// 目录建出来，那是写操作。目录不存在时 read 会自然返回空。
	return ws, nil
}

// entityOf 取当前连接绑定的实体 id。
func entityOf(ctx context.Context) string {
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok {
		return ""
	}
	return strings.TrimSpace(principal.Entity)
}

// resolveFS 把工具的 path 参数解析成 (FS, 相对该 FS 的路径)。
//
// 只认两种前缀：shared:/ 与 self:/（不写前缀按 self）。除此之外一律拒绝——
// 这是「工具只能碰共享文件夹与自己的工作区」的落地点。
func (s *Server) resolveFS(ctx context.Context, rawPath string) (vfs.FS, string, error) {
	if s.roots == nil {
		return nil, "", errors.New("工作区未启用")
	}
	return s.roots.Resolve(entityOf(ctx), rawPath)
}

// SetWorkspaces 安装工作区管理器（装配时调用一次）。
func (s *Server) SetWorkspaces(manager *workspace.Manager) {
	s.workspaces = manager
	if manager == nil {
		s.roots = nil
		return
	}
	s.roots = &workspace.Roots{Manager: manager}
}

// SetRoots 安装两类根（共享文件夹 + 实体工作区）。
func (s *Server) SetRoots(roots *workspace.Roots) {
	s.roots = roots
	if roots != nil {
		s.workspaces = roots.Manager
	}
}

// addWorkspaceTools 注册四类工具。
func (s *Server) addWorkspaceTools(server *sdk.Server) {
	s.addFileTools(server)
	s.addMemoryTools(server)
	s.addTaskTools(server)
	s.addTalkTools(server)
}

// ── 文件 ────────────────────────────────────────────────

// fsListArgs 是 fs_list 的参数。
type fsListArgs struct {
	Dir string `json:"dir,omitempty" jsonschema:"目录；self:/ 或 shared:/ 开头。留空表示 self:/"`
}

// fsReadArgs 是 fs_read 的参数。
type fsReadArgs struct {
	Path     string `json:"path" jsonschema:"路径；self:/ 或 shared:/ 开头"`
	Offset   int    `json:"offset,omitempty" jsonschema:"从第几个字节开始读；默认 0"`
	MaxBytes int    `json:"max_bytes,omitempty" jsonschema:"这次读多少字节；留空默认 8 KiB，上限 32 KiB"`
}

// fsWriteArgs 是 fs_write 的参数。
type fsWriteArgs struct {
	Path    string `json:"path" jsonschema:"工作区 files/ 下的相对路径"`
	Content string `json:"content" jsonschema:"要写入的文本（覆盖）"`
	Append  bool   `json:"append,omitempty" jsonschema:"true 表示追加而不是覆盖"`
}

// fsDeleteArgs 是 fs_delete 的参数。
type fsDeleteArgs struct {
	Path string `json:"path" jsonschema:"要删除的相对路径"`
}

func (s *Server) addFileTools(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "fs_list",
		Description: "列出文件（文件名、大小、修改时间）。路径前缀决定看哪一类：" +
			"self:/ 是自己的私有工作区（其他实体看不到），shared:/ 是全库共享的文件夹。" +
			"留空默认 self:/。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args fsListArgs) (*sdk.CallToolResult, any, error) {
		dir := strings.TrimSpace(args.Dir)
		if dir == "" {
			dir = workspace.SCOPE_SELF + ":/"
		}
		target, path, err := s.resolveFS(ctx, dir)
		if err != nil {
			return fail("%s", err)
		}
		if path == "" {
			path = "."
		}
		infos, err := target.List(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return jsonResult(map[string]any{"dir": dir, "entries": []any{}})
			}
			return fail("列目录失败: %s", err)
		}
		entries := make([]map[string]any, 0, len(infos))
		for _, info := range infos {
			entries = append(entries, map[string]any{
				"name": info.Name, "dir": info.IsDir(),
				"size": info.Size, "modified": info.ModTime,
			})
		}
		return jsonResult(map[string]any{"dir": dir, "entries": entries})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name:        "fs_read",
		Description: fmt.Sprintf("读自己工作区 files/ 下的一个文件（上限 %d 字节）。", MAX_FILE_BYTES),
	}, func(ctx context.Context, req *sdk.CallToolRequest, args fsReadArgs) (*sdk.CallToolResult, any, error) {
		path := strings.TrimSpace(args.Path)
		if path == "" {
			return fail("缺少 path")
		}
		target, rel, err := s.resolveFS(ctx, path)
		if err != nil {
			return fail("%s", err)
		}
		info, err := target.Stat(rel)
		if err != nil {
			return fail("读不到 %s: %s", path, err)
		}
		if info.Size > MAX_FILE_BYTES {
			return fail("文件 %s 有 %d 字节，超过上限 %d；用 fs_list 看看是不是选错了", path, info.Size, MAX_FILE_BYTES)
		}
		raw, err := target.ReadFile(rel)
		if err != nil {
			return fail("读不到 %s: %s", path, err)
		}
		// 分块读：大文件不该一次全进上下文。offset/max_bytes 留空时保持
		// 原有行为（整份返回），只在显式给了分块参数时切片。
		if args.Offset > 0 || args.MaxBytes > 0 {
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
			if size > MAX_FS_READ_CHUNK {
				size = MAX_FS_READ_CHUNK
			}
			end := offset + size
			if end > len(raw) {
				end = len(raw)
			}
			return jsonResult(map[string]any{
				"path": path, "size": len(raw), "offset": offset,
				"read": end - offset, "eof": end >= len(raw),
				"content": string(raw[offset:end]),
				"hint":    fmt.Sprintf("下次 offset=%d", end),
			})
		}
		// 没给分块参数但文件偏大时，返回**首块**而不是报错。
		//
		// 原来这里直接 fail：40 KB 的文件（完全在 64 KiB 的响应上限内）
		// 也被拒，调用方要多跑一次才拿到数据。首块带 eof=false 和
		// next offset，调用方照样能读全，但少一次往返。
		//
		// 只在确实读不完时截断：32 KiB 以内的文件照旧整份返回。
		if len(raw) > MAX_FS_READ_CHUNK {
			return jsonResult(map[string]any{
				"path": path, "size": len(raw), "offset": 0,
				"read": MAX_FS_READ_CHUNK, "eof": false,
				"content": string(raw[:MAX_FS_READ_CHUNK]),
				"hint": fmt.Sprintf("文件较大，只返回首块；下次 offset=%d 继续读",
					MAX_FS_READ_CHUNK),
			})
		}
		return jsonResult(map[string]any{"path": path, "size": len(raw), "content": string(raw)})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name: "fs_write",
		Description: "写一个文件。路径前缀 self:/（自己的）或 shared:/（共享的，需要管理权）。" +
			"默认覆盖；append=true 表示追加。父目录会自动创建。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args fsWriteArgs) (*sdk.CallToolResult, any, error) {
		path := strings.TrimSpace(args.Path)
		if path == "" {
			return fail("缺少 path")
		}
		if len(args.Content) > MAX_FILE_BYTES {
			return fail("内容 %d 字节，超过上限 %d", len(args.Content), MAX_FILE_BYTES)
		}
		target, rel, err := s.resolveFS(ctx, path)
		if err != nil {
			return fail("%s", err)
		}
		opts := vfsWriteOptions()
		if args.Append {
			err = target.AppendFile(rel, []byte(args.Content), opts)
		} else {
			err = target.WriteFile(rel, []byte(args.Content), opts)
		}
		if err != nil {
			return fail("写入 %s 失败: %s", path, err)
		}
		mode := "覆盖"
		if args.Append {
			mode = "追加"
		}
		s.notifyWorkspacePath(ctx, "files", "write", path)
		return jsonResult(map[string]any{"path": path, "bytes": len(args.Content), "mode": mode})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name:        "fs_delete",
		Description: "删除自己工作区 files/ 下的一个文件。路径不存在不算错误。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args fsDeleteArgs) (*sdk.CallToolResult, any, error) {
		path := strings.TrimSpace(args.Path)
		if path == "" {
			return fail("缺少 path")
		}
		target, rel, err := s.resolveFS(ctx, path)
		if err != nil {
			return fail("%s", err)
		}
		if err := target.Remove(rel); err != nil {
			return fail("删除 %s 失败: %s", path, err)
		}
		s.notifyWorkspacePath(ctx, "files", "delete", path)
		return jsonResult(map[string]any{"path": path, "deleted": true})
	})
}

// ── 记忆 ────────────────────────────────────────────────

// memorySaveArgs 是 memory_save 的参数。
type memorySaveArgs struct {
	Summary    string   `json:"summary" jsonschema:"一句话摘要（必填）"`
	Body       string   `json:"body,omitempty" jsonschema:"正文细节"`
	Tags       []string `json:"tags,omitempty" jsonschema:"标签，用于检索"`
	Importance int      `json:"importance,omitempty" jsonschema:"重要度 1..5（默认 3），越大越容易想起"`
	Source     string   `json:"source,omitempty" jsonschema:"来源（如 对话/观察/任务）"`
	ID         string   `json:"id,omitempty" jsonschema:"要覆盖已有记忆时填它的 id"`
}

// memoryRecallArgs 是 memory_recall 的参数。
type memoryRecallArgs struct {
	Query string   `json:"query,omitempty" jsonschema:"关键词（在摘要与正文里做不区分大小写的匹配）"`
	Tags  []string `json:"tags,omitempty" jsonschema:"只取带这些标签之一的记忆"`
	Limit int      `json:"limit,omitempty" jsonschema:"最多返回几条（默认 10）"`
}

func (s *Server) addMemoryTools(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "memory_save",
		Description: "把一条记忆写进自己的工作区（落盘，跨会话保留）。" +
			"重要度 1..5 决定它以后被检索到的优先顺序。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args memorySaveArgs) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceOf(ctx)
		if err != nil {
			return fail("%s", err)
		}
		id, err := ws.Memory().Save(workspace.Memory{
			ID: strings.TrimSpace(args.ID), Summary: args.Summary, Body: args.Body,
			Tags: args.Tags, Importance: args.Importance, Source: args.Source,
		})
		if err != nil {
			return fail("保存记忆失败: %s", err)
		}
		s.notifyWorkspace(ws, "memory", "save", id)
		return jsonResult(map[string]any{"id": id, "saved": true})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name: "memory_recall",
		Description: "在自己的记忆里检索。排序优先级：重要度 → 关键词位置 → 时间。" +
			"不传 query 和 tags 时等同于按重要度列出。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args memoryRecallArgs) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceOf(ctx)
		if err != nil {
			return fail("%s", err)
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 10
		}
		items, err := ws.Memory().Recall(args.Query, args.Tags, limit)
		if err != nil {
			return fail("检索失败: %s", err)
		}
		return jsonResult(map[string]any{"count": len(items), "memories": items})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name:        "memory_list",
		Description: "按重要度与时间列出自己的全部记忆。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		Limit  int    `json:"limit,omitempty" jsonschema:"最多返回几条（默认 20）"`
		Entity string `json:"entity,omitempty" jsonschema:"读哪个实体的发件箱；留空表示自己。查别人的需要管理权限"`
	}) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceFor(ctx, args.Entity)
		if err != nil {
			return fail("%s", err)
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		items, err := ws.Memory().List(limit)
		if err != nil {
			return fail("列举失败: %s", err)
		}
		return jsonResult(map[string]any{"count": len(items), "memories": items})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name:        "memory_forget",
		Description: "删掉自己的一条记忆。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		ID string `json:"id" jsonschema:"记忆 id"`
	}) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceOf(ctx)
		if err != nil {
			return fail("%s", err)
		}
		if strings.TrimSpace(args.ID) == "" {
			return fail("缺少 id")
		}
		if err := ws.Memory().Remove(args.ID); err != nil {
			return fail("删除失败: %s", err)
		}
		s.notifyWorkspace(ws, "memory", "forget", args.ID)
		return jsonResult(map[string]any{"id": args.ID, "forgotten": true})
	})
}

// ── 任务 ────────────────────────────────────────────────

// taskAddArgs 是 task_add 的参数。
type taskAddArgs struct {
	Title    string   `json:"title" jsonschema:"任务标题（必填）"`
	Priority int      `json:"priority,omitempty" jsonschema:"优先级 0..9，越大越急"`
	Due      string   `json:"due,omitempty" jsonschema:"截止时间（自由文本）"`
	Notes    string   `json:"notes,omitempty" jsonschema:"备注"`
	Tags     []string `json:"tags,omitempty" jsonschema:"标签"`
}

// taskUpdateArgs 是 task_update 的参数。
type taskUpdateArgs struct {
	ID       string `json:"id" jsonschema:"任务 id"`
	Status   string `json:"status,omitempty" jsonschema:"新状态：todo/doing/done/blocked/cancelled"`
	Note     string `json:"note,omitempty" jsonschema:"这一笔的备注（进时间线）"`
	Evidence string `json:"evidence,omitempty" jsonschema:"完成证据（命令、路径、提交号）"`
}

// taskListArgs 是 task_list 的参数。
type taskListArgs struct {
	Status string `json:"status,omitempty" jsonschema:"只看这个状态；留空表示全部"`
	Limit  int    `json:"limit,omitempty" jsonschema:"最多返回几条（默认 20）"`
}

func (s *Server) addTaskTools(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "task_add",
		Description: "在自己的工作区新建一条任务。状态默认 todo。" +
			"排序规则：doing > todo > blocked > done > cancelled，同状态下优先级高的在前。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args taskAddArgs) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceOf(ctx)
		if err != nil {
			return fail("%s", err)
		}
		id, err := ws.Tasks().Add(workspace.Task{
			Title: args.Title, Priority: args.Priority, Due: args.Due,
			Notes: args.Notes, Tags: args.Tags,
		})
		if err != nil {
			return fail("新建任务失败: %s", err)
		}
		s.notifyWorkspace(ws, "tasks", "add", id)
		return jsonResult(map[string]any{"id": id, "created": true})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name: "task_update",
		Description: "改自己的一条任务：状态、备注、证据。每次改动都会进时间线。" +
			"标 done 时建议带 evidence，方便以后核对。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args taskUpdateArgs) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceOf(ctx)
		if err != nil {
			return fail("%s", err)
		}
		if strings.TrimSpace(args.ID) == "" {
			return fail("缺少 id")
		}
		task, err := ws.Tasks().Update(args.ID, args.Status, args.Note, args.Evidence)
		if err != nil {
			return fail("更新任务失败: %s", err)
		}
		s.notifyWorkspace(ws, "tasks", "update", task.ID)
		return jsonResult(task)
	})

	sdk.AddTool(server, &sdk.Tool{
		Name:        "task_list",
		Description: "列出自己的任务。未完成的排在前面。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args taskListArgs) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceOf(ctx)
		if err != nil {
			return fail("%s", err)
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		tasks, err := ws.Tasks().List(args.Status, limit)
		if err != nil {
			return fail("列举任务失败: %s", err)
		}
		return jsonResult(map[string]any{"count": len(tasks), "tasks": tasks})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name:        "task_drop",
		Description: "删掉自己的一条任务。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		ID string `json:"id" jsonschema:"任务 id"`
	}) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceOf(ctx)
		if err != nil {
			return fail("%s", err)
		}
		if strings.TrimSpace(args.ID) == "" {
			return fail("缺少 id")
		}
		if err := ws.Tasks().Remove(args.ID); err != nil {
			return fail("删除失败: %s", err)
		}
		s.notifyWorkspace(ws, "tasks", "drop", args.ID)
		return jsonResult(map[string]any{"id": args.ID, "dropped": true})
	})
}

// ── 对话 ────────────────────────────────────────────────

// talkSendArgs 是 talk_send 的参数。
type talkSendArgs struct {
	To    string `json:"to" jsonschema:"接收方实体 id（如 角色:梦梦）"`
	Body  string `json:"body" jsonschema:"消息正文"`
	Topic string `json:"topic,omitempty" jsonschema:"话题标签（可选）"`
}

// talkInboxArgs 是 talk_inbox 的参数。
type talkInboxArgs struct {
	Limit    int    `json:"limit,omitempty" jsonschema:"最多返回几条（默认 20）"`
	MarkRead bool   `json:"mark_read,omitempty" jsonschema:"填 true 表示读的同时标记已读"`
	Entity   string `json:"entity,omitempty" jsonschema:"读哪个实体的信箱；留空表示自己。查别人的需要管理权限"`
}

func (s *Server) addTalkTools(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "talk_send",
		Description: "给另一个实体发一条消息：写进对方 inbox，自己留一份 outbox。" +
			"对方不在线也没关系，下次 talk_inbox 能捞到。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args talkSendArgs) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceOf(ctx)
		if err != nil {
			return fail("%s", err)
		}
		message, err := s.workspaces.Send(ws.EntityID(), args.To, args.Body, args.Topic)
		if err != nil {
			return fail("发送失败: %s", err)
		}
		// 推给接收方分区：在线就能立刻看到。
		target := s.workspaces.For(args.To)
		s.notifyWorkspace(target, "talk", "send", message.ID)
		return jsonResult(message)
	})

	sdk.AddTool(server, &sdk.Tool{
		Name: "talk_inbox",
		Description: "读收到的消息，最新的在前。默认读自己；查别人的信箱需要管理权限" +
			"（运维排查时用得到：消息确实写进了对方 inbox，但对方不在线就读不到）。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args talkInboxArgs) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceFor(ctx, args.Entity)
		if err != nil {
			return fail("%s", err)
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		messages, err := ws.Talk().Inbox(limit)
		if err != nil {
			return fail("读收件箱失败: %s", err)
		}
		if args.MarkRead && len(messages) > 0 {
			ids := make([]string, 0, len(messages))
			for _, message := range messages {
				ids = append(ids, message.ID)
			}
			if _, err := ws.Talk().MarkRead(ids); err != nil {
				return fail("标记已读失败: %s", err)
			}
		}
		return jsonResult(map[string]any{"count": len(messages), "messages": messages})
	})

	sdk.AddTool(server, &sdk.Tool{
		Name:        "talk_outbox",
		Description: "读发出的消息，最新的在前。默认读自己；查别人的需要管理权限。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		Limit  int    `json:"limit,omitempty" jsonschema:"最多返回几条（默认 20）"`
		Entity string `json:"entity,omitempty" jsonschema:"读哪个实体的发件箱；留空表示自己。查别人的需要管理权限"`
	}) (*sdk.CallToolResult, any, error) {
		ws, err := s.workspaceFor(ctx, args.Entity)
		if err != nil {
			return fail("%s", err)
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		messages, err := ws.Talk().Outbox(limit)
		if err != nil {
			return fail("读发件箱失败: %s", err)
		}
		return jsonResult(map[string]any{"count": len(messages), "messages": messages})
	})
}

// vfsWriteOptions 是工作区写入的通用选项。
func vfsWriteOptions() vfs.WriteOptions { return vfs.WriteOptions{} }

// notifyWorkspaceEvent 是 notifyWorkspace 的 id 版：entityID 为空表示
// 「无归属」（共享区的变更），调用方决定推给谁。
func (s *Server) notifyWorkspaceEvent(entityID, area, op, id string) {
	if s.workspaceObserver == nil {
		return
	}
	s.workspaceObserver(entityID, area, op, id)
}

// notifyWorkspace 把工作区的变化推给该实体的 ws 分区与聚合分区。
//
// 不推内容只推「哪个区域、什么操作、哪个 id」：客户端要细节就自己来读，
// 推送里塞整份数据会让帧体积失控（一个记事本可能几百 KB）。
func (s *Server) notifyWorkspace(ws *workspace.Workspace, area, op, id string) {
	if s.workspaceObserver == nil {
		return
	}
	s.workspaceObserver(ws.EntityID(), area, op, id)
}

// SetWorkspaceObserver 安装工作区变化的下游消费者（ws 推送）。
func (s *Server) SetWorkspaceObserver(observer func(entityID, area, op, id string)) {
	s.workspaceObserver = observer
}

// notifyWorkspacePath 按路径前缀推分区后推一条工作区事件。
//
// 共享目录的变更没有归属实体，推给聚合分区（只有 admin 能订阅）；自己的
// 文件推给该实体分区。这样面板能看到共享区变化，普通客户端只看自己的。
func (s *Server) notifyWorkspacePath(ctx context.Context, area, op, path string) {
	entityID := entityOf(ctx)
	if strings.HasPrefix(strings.ToLower(path), workspace.SCOPE_SHARED) {
		entityID = ""
	}
	s.notifyWorkspaceEvent(entityID, area, op, path)
}
