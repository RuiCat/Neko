// validateWrite.go 把模板声明的约束（类型 / min / max）暴露给工具写入路径。
//
// 规则写入早就走 clampValue 了，但 `entity_state_set` 走的是
// `ent.Set()` 直写 —— 完全绕过约束。这个缺口在真实使用里很危险：
// 模型是自由文本写入方，往 `身体.体力` 写「很多」、写 -50、写 99999
// 都会被照单全收，而体力是整条生理链的输入（行动能耗、代谢消耗、
// 状态词判定都读它），一旦变成字符串或负数，下游不是报错就是静默算错。
package engine

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/neko/entity"
)

// ValidateWrite 按模板注解检查一次写入，返回应当真正落盘的值。
//
// 两类问题分开处理，因为它们的「正确修法」不同：
//
//   - **类型不符**（往 int 写字符串）→ 报错。这不是「差一点」，
//     是调用方搞错了字段，静默改成 0 会让错误继续传播。
//   - **超出范围**（写 99999 到 0–100）→ 夹到边界并告诉调用方。
//     写 99999 通常是「想写满」，夹住就是本意。
//
// 没有注解的路径原样放行：没有声明就没有约束。
func (m *StateMachine) ValidateWrite(target *entity.Entity, path string, value any) (any, error) {
	schema := m.fieldSchema(target, path)
	if schema == nil {
		return value, nil
	}
	if message := validateTypeOnly(schema, value); message != "" {
		// 不带 path 前缀：调用方（writeEntityPathsIn）已经在自己的错误里
		// 拼了 path，两处都拼会变成「身体.体力: 身体.体力: ...」。
		return nil, errors.New(message)
	}
	return m.clampValue(target, path, value), nil
}

// validateTypeOnly 只查类型与 null，不查范围 —— 范围交给 clampValue，
// 它的继承规则（祖先声明逐字段生效）比 FieldSchema 单点判断更完整。
func validateTypeOnly(schema *entity.FieldSchema, value any) string {
	if value == nil {
		// 数值/布尔字段写 null 必须拒：它们没有「空」的含义，
		// 写进去之后任何 `f.体力 - 1` 都会变成 `int - <nil>`，
		// 整条结算链静默跳过（实测代谢体温被这么打断过）。
		// 字符串字段放行 —— 清空文案是正常操作。
		switch schema.Type {
		case "int", "float", "bool":
			return fmt.Sprintf("不能写 null（声明类型是 %s）", schema.Type)
		}
		return ""
	}
	switch schema.Type {
	case "int":
		if !isWholeNumber(value) {
			return fmt.Sprintf("需要整数（声明类型 int），收到 %v", value)
		}
	case "float":
		if _, ok := toFloatValue(value); !ok {
			return fmt.Sprintf("需要数字，收到 %v", value)
		}
	case "str":
		if _, ok := value.(string); !ok {
			return fmt.Sprintf("需要字符串，收到 %v", value)
		}
	case "bool":
		if _, ok := value.(bool); !ok {
			return fmt.Sprintf("需要布尔值，收到 %v", value)
		}
	}
	return ""
}

// fieldSchema 取某路径的声明（按继承顺序，子模板覆盖父模板）。
func (m *StateMachine) fieldSchema(target *entity.Entity, path string) *entity.FieldSchema {
	if target == nil {
		return nil
	}
	// 每个类型都要走一遍，不只是第一个。
	//
	// 组合实体（`@实例 X [角色基础, 角色定义:猫娘]`）里 角色基础 的父链
	// 覆盖了全部内核，走第一个够用；但 `CreateWithTypes([A, B])` 这种
	// **兄弟类型**（互不为父）只看 A 的链会漏掉 B 声明的约束 ——
	// 实测两个内核都有「阶段」时，B 那条声明完全不生效。
	var found *entity.FieldSchema
	for _, ancestor := range m.resolveOrderAll(target) {
		m.store.WithTemplate(ancestor, func(template map[string]any) {
			annotations, ok := template["__annotations__"].(map[string]any)
			if !ok {
				return
			}
			// 只在这个模板**自己声明的域**里找。
			//
			// 否则同名叶子会串台：`事件内核` 有个 `阶段[int,min:0,max:99]`，
			// 而 `行动内核.阶段` 是字符串 —— 后缀匹配会把整数字段那条声明
			// 套到字符串字段上，于是 `行动.阶段 = ""` 被报「需要整数」。
			// 实测这个误判在改行动状态时立刻炸出来。
			domain := strings.SplitN(path, ".", 2)[0]
			if !templateDeclaresDomain(template, domain) {
				return
			}
			schema := schemaFromAnnotations(annotations, path)
			if schema != nil {
				found = schema
			}
		})
	}
	return found
}

// schemaFromAnnotations 按完整路径找注解，找不到时退回「同名叶子字段」。
//
// 退回是必要的：注解的键是定义时的相对路径（`社交.主人互动`），
// 而调用方给的路径可能多一层前缀。沿用 clampValue 里同一套后缀匹配，
// 保证两处对「哪条声明管这个字段」的判断一致。
func schemaFromAnnotations(annotations map[string]any, path string) *entity.FieldSchema {
	raw, ok := annotations[path]
	if !ok && strings.Contains(path, ".") {
		tail := "." + path[strings.LastIndex(path, ".")+1:]
		keys := make([]string, 0, len(annotations))
		for key := range annotations {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if strings.HasSuffix(key, tail) {
				raw, ok = annotations[key], true
				break
			}
		}
	}
	if !ok {
		return nil
	}
	fields, isMap := raw.(map[string]any)
	if !isMap {
		return nil
	}
	schema := &entity.FieldSchema{FieldName: path}
	if text, ok := fields["type"].(string); ok {
		schema.Type = text
	}
	if number, ok := toFloatValue(fields["min"]); ok {
		schema.Min = &number
	}
	if number, ok := toFloatValue(fields["max"]); ok {
		schema.Max = &number
	}
	return schema
}

// isWholeNumber reports whether value is an integer-valued number.
func isWholeNumber(value any) bool {
	number, ok := toFloatValue(value)
	if !ok {
		return false
	}
	return number == float64(int64(number))
}

// templateDeclaresDomain 报告模板是否声明了某个顶层域（"行动" / "事件" …）。
//
// 声明域 = 模板里有这个键，或注解里有这个域下的路径。
func templateDeclaresDomain(template map[string]any, domain string) bool {
	if domain == "" {
		return false
	}
	if _, ok := template[domain]; ok {
		return true
	}
	annotations, ok := template["__annotations__"].(map[string]any)
	if !ok {
		return false
	}
	prefix := domain + "."
	for key := range annotations {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// resolveOrderAll 汇总实体的每条类型链（去重，保持顺序）。
func (m *StateMachine) resolveOrderAll(target *entity.Entity) []string {
	types := make([]string, 0, len(target.Types)+1)
	if strings.TrimSpace(target.Type) != "" {
		types = append(types, target.Type)
	}
	types = append(types, target.Types...)
	seen := make(map[string]bool, len(types))
	order := make([]string, 0, len(types))
	for _, typeName := range types {
		for _, ancestor := range m.store.ResolveOrder(typeName) {
			if seen[ancestor] {
				continue
			}
			seen[ancestor] = true
			order = append(order, ancestor)
		}
	}
	return order
}
