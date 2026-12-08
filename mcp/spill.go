// spill.go 处理「工具返回的数据大到会把客户端上下文撑爆」这种情况。
//
// 为什么不能简单截断：被截断的 JSON 是**不可解析**的，调用方既拿不到完整
// 数据，也看不出哪里缺了——比报错更糟。实测 inventory 返回 162 KB
// （216 条规则全文），客户端把它拼进上下文后直接卡死。
//
// 所以超过上限的响应走「落盘 + 给路径」：数据一个字节都不丢，调用方用
// 分块读取 / 内容检索工具按需取。这也是为什么 spill 逻辑放在框架层但
// 具体落盘位置由业务侧注入——框架不知道工作区在哪，只知道「该落盘了」。
package mcp

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"
)

// MAX_RESULT_BYTES 是单条工具响应的上限（64 KiB）。
//
// 取值的依据：正常的工具响应（一个实体的状态、一页列表）都在 10 KB 以内；
// 而 141 KB 的实体快照、162 KB 的库存统计这类「全量 dump」对上下文是灾难。
// 64 KB 足够容纳任何合理的单次查询结果，又远低于会拖垮客户端的量级。
const MAX_RESULT_BYTES = 64 * 1024

// spillCounter 让同一纳秒内落盘的多份响应不撞名。
var spillCounter atomic.Uint64

// SpillHook 把一份过大的响应写到某个可访问的位置，返回它的标识路径。
//
// 业务侧注入实现（通常是「写进数据目录的 dumps/」）；为 nil 时不落盘，
// 退化成「只报告体积 + 让调用方缩小查询」。返回的路径会原样回给调用方，
// 所以它必须是调用方后续能用工具读到的形式。
type SpillHook func(payload []byte) (string, error)

var spillHook SpillHook

// SetSpillHook 装配落盘实现。只在启动时调用一次。
func SetSpillHook(hook SpillHook) { spillHook = hook }

// SpillName 生成一个不重名的落盘文件名。
//
// 用时间戳 + 单调计数：时间戳让文件按时间可排序，计数负责同一纳秒内的
// 唯一性。不按工具名分类是有意的——框架层不认识工具语义。
func SpillName() string {
	return fmt.Sprintf("result-%s-%04d.json",
		time.Now().Format("20060102-150405.000"), spillCounter.Add(1)%10000)
}

// SpillNotice 是大响应落盘后回给调用方的结构化提示。
//
// 字段名刻意直白：调用方（模型）要能一眼看出「这不是完整数据，去读 file」。
type SpillNotice struct {
	Truncated bool   `json:"truncated"`
	Reason    string `json:"reason"`
	File      string `json:"file,omitempty"`
	Bytes     int    `json:"bytes"`
	Limit     int    `json:"limit"`
	Hint      string `json:"hint"`
}

// spillNotice 拼一条可执行的提示：告诉调用方下一步该用哪个工具。
func spillNotice(size int, file string, spillErr error) SpillNotice {
	notice := SpillNotice{
		Truncated: true,
		Reason:    fmt.Sprintf("响应 %d 字节，超过单条上限 %d 字节", size, MAX_RESULT_BYTES),
		Bytes:     size,
		Limit:     MAX_RESULT_BYTES,
		File:      file,
	}
	switch {
	case spillErr != nil:
		notice.Hint = fmt.Sprintf("落盘失败（%v）。请缩小查询范围后重试，"+
			"例如给分页参数、改用带 entity 的精确查询", spillErr)
	case file == "":
		notice.Hint = "请缩小查询范围后重试（分页参数 / 精确 entity 查询）"
	default:
		notice.Hint = fmt.Sprintf("完整数据已写入 %s。"+
			"用 dump_search 按关键词检索（不占上下文），或用 dump_read 分块读取", file)
	}
	return notice
}

// jsonOrSpill 序列化 value；超过上限时落盘并返回提示。
//
// 序列化失败也走这里：两种失败对调用方是同一件事——「本次调用没拿到数据」。
func jsonOrSpill(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("序列化失败: %w", err)
	}
	if len(raw) <= MAX_RESULT_BYTES {
		return string(raw), nil
	}
	var file string
	var spillErr error
	if spillHook != nil {
		file, spillErr = spillHook(raw)
	}
	notice, err := json.Marshal(spillNotice(len(raw), file, spillErr))
	if err != nil {
		return "", err
	}
	return string(notice), nil
}

// spillText 把一段过大的纯文本落盘，返回给人看的一句话。
//
// 与 jsonOrSpill 的区别：这里没有结构化字段可嵌，所以返回的是**纯文本**，
// 直接把路径写在句子里——调用方是把它当消息读的，不是当 JSON 解析。
func spillText(text string) (string, error) {
	var file string
	var spillErr error
	if spillHook != nil {
		file, spillErr = spillHook([]byte(text))
	}
	if spillErr != nil {
		return "", fmt.Errorf("落盘失败: %w", spillErr)
	}
	if file == "" {
		return "", fmt.Errorf("响应 %d 字节超过上限 %d，且未配置落盘", len(text), MAX_RESULT_BYTES)
	}
	return fmt.Sprintf("响应 %d 字节超过单条上限 %d，完整内容已写入 %s（用 dump_search / dump_read 读取）",
		len(text), MAX_RESULT_BYTES, file), nil
}
