// ownership.go 是脚本隔离的两道闸：定义不重名、效果不越角色。
//
// 分工很明确：
//
//	· checkDefinitionConflicts —— 模板名 / 规则 id / 函数名不能重复。
//	  这是「不污染全局」的直接实现：实体脚本想定义 `角色基础` 会被当场
//	  拒绝，而不是悄悄把全局模板改成自己的样子。
//	· checkRoleBoundary —— 实体脚本不能碰别的角色实体。
//	  注意它只管**角色**：写苹果、写场景、建新物品全都放行，因为世界是
//	  共享的，那本来就不是隔离的对象。
package registry

import (
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/config"
	compiler "github.com/RuiCat/Neko/neko/compile"
	"github.com/RuiCat/Neko/neko/entity"
)

// checkOwnership 一次跑完两道闸，结果由 prepareScript 拼进错误列表。
func (r *Registry) checkOwnership(key, owner string, compiled *compiler.Result) []ApplyError {
	if compiled == nil {
		return nil
	}
	errs := r.checkDefinitionConflicts(key, owner, compiled)
	errs = append(errs, r.checkRoleBoundary(owner, compiled)...)
	return errs
}

// checkDefinitionConflicts 拒绝重名定义。
//
// 为什么不加前缀自动隔离：前缀会让「猫猫定义了 角色基础」看起来成功，
// 但实际谁也没用上它——安静的错误比报错难查得多。重名直接拒绝，作者
// 必须给实体自己的模板/规则起个只属于它的名字。
//
// 判据是**归属不同**才算冲突：
//
//	· 全局 ↔ 实体：冲突。这正是「角色脚本不污染全局」要挡住的那一步。
//	· 实体 A ↔ 实体 B：冲突。两个角色的定义互相不可见，同名也说不清是谁的。
//	· 同一归属内的两个脚本：不冲突。这是历史行为（模板深合并、规则 id 后者
//	  替换前者），全局脚本一直这么用，不该被这次改动波及。
//
// 同一个脚本重复应用也不算冲突：按 key 排除自己。
func (r *Registry) checkDefinitionConflicts(key, owner string, compiled *compiler.Result) []ApplyError {
	r.mu.Lock()
	defer r.mu.Unlock()

	var errs []ApplyError
	conflict := func(kind, name string, holder *Entry, hint string) {
		errs = append(errs, ApplyError{
			Severity: "error",
			Block:    "归属冲突",
			Message:  fmt.Sprintf("%s %q 已被%s定义，不能再定义同名%s", kind, name, holder.describe(), kind),
			Hint:     hint,
		})
	}

	for _, typeName := range sortedTemplateNames(compiled.Templates) {
		if holder := r.templateHolderLocked(key, owner, typeName); holder != nil {
			conflict("模板", typeName, holder,
				"实体脚本要定义自己的模板，请起一个只属于它的名字；要改全局模板请改全局脚本")
		}
	}
	for _, rule := range compiled.Rules {
		if holder := r.ruleHolderLocked(key, owner, rule.ID); holder != nil {
			conflict("规则 id", rule.ID, holder,
				"规则 id 全局唯一；改一个 id，或把这条规则放进全局脚本")
		}
	}
	for _, def := range compiled.Funcs {
		if holder := r.funcHolderLocked(key, owner, def.Name); holder != nil {
			conflict("函数", def.Name, holder,
				"函数名全局唯一；实体自己的函数请带上它的前缀，例如 maomao_"+def.Name)
		}
	}
	for _, def := range compiled.Events {
		if holder := r.eventHolderLocked(key, owner, def.Name); holder != nil {
			conflict("事件", def.Name, holder,
				"事件名全局唯一；实体自己的事件请带上它的前缀")
		}
	}
	return errs
}

// describe 把一条注册项转成给人看的归属说明。
func (entry *Entry) describe() string {
	if entry == nil {
		return "未知脚本"
	}
	if entry.Owner == "" {
		return "全局脚本"
	}
	return "实体 " + entry.Owner
}

// templateHolderLocked 找出（除自己外）第一个定义该模板的注册项。
func (r *Registry) templateHolderLocked(key, owner, typeName string) *Entry {
	for entryKey, entry := range r.entries {
		if entryKey == key || entry.Owner == owner {
			continue
		}
		if _, ok := entry.Templates[typeName]; ok {
			return entry
		}
	}
	return nil
}

func (r *Registry) ruleHolderLocked(key, owner, ruleID string) *Entry {
	for entryKey, entry := range r.entries {
		if entryKey == key || entry.Owner == owner {
			continue
		}
		if _, ok := entry.Rules[ruleID]; ok {
			return entry
		}
	}
	return nil
}

func (r *Registry) funcHolderLocked(key, owner, name string) *Entry {
	for entryKey, entry := range r.entries {
		if entryKey == key || entry.Owner == owner {
			continue
		}
		if containsString(entry.Funcs, name) {
			return entry
		}
	}
	return nil
}

func (r *Registry) eventHolderLocked(key, owner, name string) *Entry {
	for entryKey, entry := range r.entries {
		if entryKey == key || entry.Owner == owner {
			continue
		}
		if containsString(entry.Events, name) {
			return entry
		}
	}
	return nil
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

// checkRoleBoundary 拒绝实体脚本触碰别的角色实体。
//
// 这正是「角色层的定义约束」：猫猫的脚本不能改梦梦的数据。判据走
// entity.IsRoleEntity——类型链里带角色内核才算角色，所以写 `苹果`、
// `客厅`、`房子` 一律放行，世界本身是共享的。
//
// 只在实体脚本（owner 非空）里检查：全局脚本本来就服务所有角色，
// 让它当「谁都能改」的例外是合理的。
func (r *Registry) checkRoleBoundary(owner string, compiled *compiler.Result) []ApplyError {
	if owner == "" || r.store == nil {
		return nil
	}
	kernel := config.Current().RoleKernelTemplate
	var errs []ApplyError
	reported := map[string]bool{}

	// report 保证同一个目标只报一次：一条规则里多个 op 写同一个实体时，
	// 报十遍同一句话只会淹掉真正的问题。
	report := func(target, where string) {
		if reported[target] {
			return
		}
		reported[target] = true
		errs = append(errs, ApplyError{
			Severity: "error",
			Block:    "角色边界",
			Message:  fmt.Sprintf("%s 的脚本不能改角色实体 %q（%s）", owner, target, where),
			Hint:     "角色之间的数据互不可见；要影响别的角色，让那个角色自己的脚本来做",
		})
	}

	for _, rule := range compiled.Rules {
		// 触发主体只能是属主自己，**不论目标是角色还是世界实体**。
		// 判定不依赖对方是否存在：`@规则[角色:梦梦]` 在梦梦还没建时也要拒绝，
		// 否则这条规则会静静躺着，等梦梦一建出来就开始对它生效。
		if target := concreteEntityRef(rule.Match); target != "" && target != owner {
			reported[target] = true
			errs = append(errs, ApplyError{
				Severity: "error",
				Block:    "角色边界",
				Message:  fmt.Sprintf("%s 的脚本把规则主体写成了 %q（规则主体）", owner, target),
				Hint:     "实体脚本的规则只能以自己为主体；要改别人，让那个实体自己的脚本去做",
			})
		}
		for _, branch := range rule.Branches {
			for _, op := range branch.Then {
				// 显式指向某个实体（emit 之类）。
				if op.Entity != "" && op.Entity != owner {
					if entity.IsRoleEntity(r.store, kernel, op.Entity) {
						report(op.Entity, "规则动作")
					}
					continue
				}
				// 写法 `角色:梦梦.标记 = X` 经编译器变成 `{e}.角色:梦梦.标记`：
				// 它**不会**写到梦梦身上，而是在自己身上建一个叫「角色:梦梦」
				// 的嵌套字段。这几乎一定是作者搞错了，直接拒绝比留下一个
				// 看起来生效、其实没生效的字段好。
				if target := crossEntityPathPrefix(op.Path); target != "" && target != owner {
					if entity.IsRoleEntity(r.store, kernel, target) {
						report(target, "规则动作（这个写法改的是自己的嵌套字段，不是对方）")
					}
				}
			}
		}
	}
	sort.SliceStable(errs, func(i, j int) bool { return errs[i].Message < errs[j].Message })
	return errs
}

// concreteEntityRef 从 match 表达式里取出确定的实体 id。
//
// `角色:梦梦` → "角色:梦梦"；`角色基础[*]`、`[*]`、`*` 这类通配返回 ""，
// 因为通配由执行期的属主过滤处理，不需要在编译期判定。
func concreteEntityRef(match string) string {
	trimmed := strings.TrimSpace(match)
	if trimmed == "" {
		return ""
	}
	if strings.ContainsAny(trimmed, "*?[") {
		return ""
	}
	return trimmed
}

// crossEntityPathPrefix 从 `{e}.<实体>.字段` 里取出 <实体>。
//
// 编译器把「写别人」的写法统一改写成 `{e}.` 前缀，所以这里能把目标捞出来。
// 普通字段路径（`{e}.标记`）的第一段不是实体 id，靠 IsRoleEntity 过滤。
func crossEntityPathPrefix(path string) string {
	if !strings.HasPrefix(path, "{e}.") {
		return ""
	}
	rest := strings.TrimPrefix(path, "{e}.")
	index := strings.Index(rest, ".")
	if index < 0 {
		return ""
	}
	return rest[:index]
}

// sortedTemplateNames 按名排序模板键，让报错顺序稳定可复现。
func sortedTemplateNames(items map[string]map[string]any) []string {
	names := make([]string, 0, len(items))
	for name := range items {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
