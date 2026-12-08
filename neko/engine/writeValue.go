// writeValue.go 限制单条写入记录里携带的值体积。
//
// 为什么要在源头限：`EntityWrite.From/To` 会被三处使用——state 日志（写盘）、
// 观察总线（推送）、tick 的工具响应。实测一次 tick 的 writes 是 745 条、
// 647 KB，其中单条 `器官性状.肠道.内容` 就有 190 KB（食物列表，浮点保留
// 17 位精度）。不限制的话：
//
//	state 日志一天 62 MB
//	每次 tick 往磁盘写 1 MB
//	工具响应直接撑爆客户端
//
// 而这三处都不需要完整值：
//
//	state 日志  要能 grep 出「什么时候谁动了哪个字段」
//	观察总线    要能渲染成一条给人看的推送（本来就有 12 项 / 1200 字预算）
//	tool 响应   要能告诉模型「动了哪些路径」
//
// 具体数值随时可以 entity_state_get 查到，而且是结算后的真值。
package engine

import (
	"encoding/json"
	"fmt"
)

// MAX_WRITE_VALUE_BYTES 是单条写入记录里 From/To 的字节上限（4 KiB）。
//
// 取 4 KiB 的理由：正常字段（体力、情绪、状态词）都是几十字节；
// 4 KiB 足够容纳任何合理的单个字段值，又能把 190 KB 的列表挡在外面。
const MAX_WRITE_VALUE_BYTES = 4 * 1024

// capWriteValue 把过大的写入值换成一个**说明性预览**。
//
// 两条约束：
//   - 字符串必须仍是字符串：publishTick 对「推送消息」这类路径做
//     `change.To.(string)` 断言，换成 map 会静默丢掉推送。
//   - 列表/字典换成带计数的标记：保留「它是什么、有多大」，丢掉具体内容。
func capWriteValue(value any) any {
	capped, _ := capWriteValueChanged(value)
	return capped
}

// capWriteValueChanged 是 capWriteValue 的完整形态：多返回一个「有没有改动」。
//
// 为什么要这个标志而不是比较前后值：Go 里切片和 map 不可比较，
// `capped == value` 会直接 panic。用标志位既避免 panic，也省一次比较。
func capWriteValueChanged(value any) (any, bool) {
	if value == nil {
		return nil, false
	}
	raw, err := json.Marshal(value)
	if err != nil || len(raw) <= MAX_WRITE_VALUE_BYTES {
		return value, false
	}
	if text, ok := value.(string); ok {
		// 截到上限的一半余量，给中文（3 字节/字）留够位置。
		limit := MAX_WRITE_VALUE_BYTES / 2
		if limit > len(text) {
			limit = len(text)
		}
		return text[:limit] + fmt.Sprintf("…（共 %d 字节，已截断）", len(raw)), true
	}
	switch typed := value.(type) {
	case []any:
		return map[string]any{
			"__truncated__": true, "type": "list",
			"items": len(typed), "bytes": len(raw),
			"preview": previewOf(typed),
		}, true
	case map[string]any:
		return map[string]any{
			"__truncated__": true, "type": "map",
			"keys": len(typed), "bytes": len(raw),
		}, true
	default:
		return map[string]any{
			"__truncated__": true, "type": fmt.Sprintf("%T", value), "bytes": len(raw),
		}, true
	}
}

// previewOf 取列表的头两项作为可读预览。
//
// 两项而不是一项：食物列表这类数据，看一两条就能判断「是不是正常的食物条目」，
// 再多对排查没有增量价值。
func previewOf(items []any) []any {
	limit := 2
	if len(items) < limit {
		limit = len(items)
	}
	out := make([]any, 0, limit)
	for _, item := range items[:limit] {
		out = append(out, item)
	}
	return out
}

// capOperationValue 把一条 operation 记录里的 value 限幅，其余字段不动。
//
// 必须**在去重之后**调用：operationKey 用完整值做键，先限幅会让两个不同的
// 大列表（比如前后两次食物追加）得到同样的预览，被误判成同一个操作而跳过。
func capOperationValue(operation map[string]any) map[string]any {
	if operation == nil {
		return nil
	}
	value, exists := operation["value"]
	if !exists {
		return operation
	}
	capped, changed := capWriteValueChanged(value)
	if !changed {
		return operation
	}
	out := make(map[string]any, len(operation))
	for key, item := range operation {
		out[key] = item
	}
	out["value"] = capped
	return out
}
