// authorize.go 决定一条连接能订阅哪些分区。
//
// 握手时业务给出「允许集合」，之后每一次 subscribe/unsubscribe 都对着同一份
// 集合判定。早先的做法是握手判一次（按凭据绑定的单个实体）、订阅时再走一遍
// PartitionPolicy——两条路径各写一套规则，结果就是「握手放行的 admin 聚合分区，
// 连上之后再发 subscribe 又被 policy 拒掉」。现在只有一份数据、一个判据。
package ws

import (
	"sort"
	"strings"
)

// PartitionSet 是一条连接允许订阅的分区集合。
//
// nil 表示不限制：单机面板、stdio 这类没有多租户概念的部署用它。
// 空但非 nil 的集合表示「一个都不许」——与「不限」是两件事，不要混。
type PartitionSet map[string]bool

// ParsePartitions 把字符串列表规整成集合：去空白、去重。
func ParsePartitions(names []string) PartitionSet {
	if names == nil {
		return nil
	}
	set := make(PartitionSet, len(names))
	for _, name := range names {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			set[trimmed] = true
		}
	}
	return set
}

// Allow 判定一个目标分区。
func (s PartitionSet) Allow(target string) error {
	if s == nil {
		return nil
	}
	if s[strings.TrimSpace(target)] {
		return nil
	}
	return ErrForbidden
}

// List 返回排序后的分区名（日志与 hello 帧用）。
func (s PartitionSet) List() []string {
	out := make([]string, 0, len(s))
	for name := range s {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ErrForbidden 表示订阅了一个没有权限的分区。
var ErrForbidden = forbiddenError{}

// forbiddenError 是一条给客户端看的拒绝原因。
type forbiddenError struct{}

// Error 实现 error。
func (forbiddenError) Error() string { return "无权订阅该分区" }
