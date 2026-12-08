// Entity-bound path resolvers, field aliases and numeric clamping.
//
// Ported from the resolver and _clamp_value helpers in
// astrbox-plugin/state_machine/engine.py.
package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/neko/entity"
)

// deepSearchField finds a bare field anywhere in the entity data, preferring
// nested non-身体 matches, then top-level matches (Python's _deep_search_field).
func deepSearchField(data map[string]any, fieldName string) (any, bool) {
	type match struct {
		path  string
		value any
	}
	var matches []match
	var walk func(current map[string]any, prefix string)
	walk = func(current map[string]any, prefix string) {
		keys := make([]string, 0, len(current))
		for key := range current {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value := current[key]
			if key == fieldName {
				matches = append(matches, match{path: prefix + key, value: value})
			}
			if child, ok := value.(map[string]any); ok {
				walk(child, prefix+key+".")
			}
		}
	}
	walk(data, "")
	if len(matches) == 0 {
		return nil, false
	}
	for _, item := range matches {
		if strings.Contains(item.path, ".") && !strings.HasPrefix(item.path, config.Current().DefaultStateSubgroup+".") {
			return item.value, true
		}
	}
	for _, item := range matches {
		if !strings.Contains(item.path, ".") {
			return item.value, true
		}
	}
	return matches[0].value, true
}

// getEntityField reads a field path, treating an empty path as the whole data
// snapshot.
func getEntityField(ent *entity.Entity, fields []string) (any, error) {
	if len(fields) == 0 || (len(fields) == 1 && fields[0] == "") {
		return ent.Get("")
	}
	return ent.Get(strings.Join(fields, "."))
}

// newEntityResolver builds the single-subject resolver: current entity id,
// {e} placeholders, then global entity references.
func (m *StateMachine) newEntityResolver(ent *entity.Entity) ValueResolver {
	var resolver ValueResolver
	resolver = func(path string) (any, error) {
		if value, handled := m.evaluateFuncCall(path, resolver, ent); handled {
			return value, nil
		}
		if path == ent.ID || strings.HasPrefix(path, ent.ID+".") {
			return ent.Get(strings.TrimPrefix(strings.TrimPrefix(path, ent.ID), "."))
		}
		if strings.HasPrefix(path, "{e}") {
			fieldPath := strings.TrimPrefix(strings.TrimPrefix(path, "{e}"), ".")
			// 自引用：{e}.ID 返回实体 id。
			//
			// 脚本需要它才能判断「名单里的这一项是不是我自己」——比如读场景的
			// 在场列表、从里面剔除自己。没有这个入口时 `{e}.ID` 会被当成普通
			// 字段，解析失败后**退化成字面量字符串** `"${e}.ID"` 写进数据，
			// 症状是数据里冒出一串看不懂的占位符。
			if fieldPath == "ID" {
				return ent.ID, nil
			}
			value, err := ent.Get(fieldPath)
			if err == nil {
				return value, nil
			}
			if strings.HasPrefix(fieldPath, config.Current().DefaultStateSubgroup+".") {
				data, _ := ent.Get("")
				if snapshot, ok := data.(map[string]any); ok {
					if found, ok := deepSearchField(snapshot, strings.TrimPrefix(fieldPath, config.Current().DefaultStateSubgroup+".")); ok {
						return found, nil
					}
				}
			}
			return nil, err
		}
		selector, fields, err := entity.ParseEntityPath(path)
		if err != nil {
			return nil, fmt.Errorf("无法解析: %s", path)
		}
		// Prefer the entity this rule is executing for when it matches the
		// selector; this keeps wildcard paths ("角色基础[*].x") per-entity instead of
		// silently reading whichever entity sorts first.
		if m.store.EntityMatches(selector, ent) {
			if value, err := getEntityField(ent, fields); err == nil {
				return value, nil
			}
		}
		candidates := m.store.QuerySelector(selector)
		if len(candidates) > 0 {
			return getEntityField(candidates[0], fields)
		}
		return nil, fmt.Errorf("无法解析: %s", path)
	}
	return resolver
}

// newMultiResolver builds the multi-subject resolver: $1/$2 bindings, {e} as
// the first subject, then global entity references.
func (m *StateMachine) newMultiResolver(bindings map[int]*entity.Entity) ValueResolver {
	var resolver ValueResolver
	resolver = func(path string) (any, error) {
		if len(bindings) == 0 {
			return nil, fmt.Errorf("多主体绑定为空")
		}
		keys := make([]int, 0, len(bindings))
		for key := range bindings {
			keys = append(keys, key)
		}
		sort.Ints(keys)
		if value, handled := m.evaluateFuncCall(path, resolver, bindings[keys[0]]); handled {
			return value, nil
		}
		for _, key := range keys {
			varName := fmt.Sprintf("$%d", key)
			if path == varName {
				return bindings[key].Get("")
			}
			if strings.HasPrefix(path, varName+".") {
				return bindings[key].Get(strings.TrimPrefix(path, varName+"."))
			}
		}
		if strings.HasPrefix(path, "{e}") {
			first := bindings[keys[0]]
			fieldPath := strings.TrimPrefix(strings.TrimPrefix(path, "{e}"), ".")
			return first.Get(fieldPath)
		}
		selector, fields, err := entity.ParseEntityPath(path)
		if err != nil {
			return nil, fmt.Errorf("无法解析: %s", path)
		}
		candidates := m.store.QuerySelector(selector)
		if len(candidates) == 0 {
			return nil, fmt.Errorf("无法解析: %s", path)
		}
		return getEntityField(candidates[0], fields)
	}
	return resolver
}

// clampValue clamps numeric values using template __annotations__ min/max,
// falling back to suffix matching when the path is not exact. Constraints are
// inherited field-by-field: an ancestor's min/max applies unless a more derived
// template defines it.
func (m *StateMachine) clampValue(target *entity.Entity, path string, value any) any {
	number, numeric := toFloatValue(value)
	if !numeric {
		return value
	}
	// 取目标**用于解析模板链的类型**：Type 为空时退回 Types 的第一项。
	//
	// `@实例 角色:猫猫 [角色基础, 角色定义:猫娘]` 建出来的实体 Type 是空的，
	// 类型只在 Types 里。只用 Type 会让 ResolveOrder("") 返回空，
	// 于是**模板声明的 min/max 全部失效**——实测 主人互动 声明 0–100，
	// 一路加到 306 都没被夹。
	typeName := clampTypeName(target)
	if low, high, cached := m.cachedBounds(typeName, path); cached {
		if low != nil && number < *low {
			return *low
		}
		if high != nil && number > *high {
			return *high
		}
		return value
	}

	var low, high *float64
	// WithTemplate avoids GetTemplate's full deep copy; clampValue runs on every
	// numeric write, so copying whole templates (hundreds of annotation entries)
	// here dominated tick cost.
	// 遍历实体的**每条**类型链，不只第一个。
	//
	// `CreateWithTypes([A, B])` 这种兄弟类型（互不为父）只看 A 的链会漏掉
	// B 声明的 min/max —— 同一个实体的两组约束只有一组生效，很反直觉。
	for _, ancestor := range m.resolveOrderAll(target) {
		m.store.WithTemplate(ancestor, func(template map[string]any) {
			annotations, ok := template["__annotations__"].(map[string]any)
			if !ok {
				return
			}
			rawSchema, found := annotations[path]
			if !found && strings.Contains(path, ".") {
				tail := "." + path[strings.LastIndex(path, ".")+1:]
				keys := make([]string, 0, len(annotations))
				for key := range annotations {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				for _, key := range keys {
					if strings.HasSuffix(key, tail) {
						rawSchema, found = annotations[key], true
						break
					}
				}
			}
			if !found {
				return
			}
			schema, ok := rawSchema.(map[string]any)
			if !ok {
				return
			}
			if minValue, ok := toFloatValue(schema["min"]); ok {
				low = &minValue
			}
			if maxValue, ok := toFloatValue(schema["max"]); ok {
				high = &maxValue
			}
		})
	}
	m.storeBounds(typeName, path, low, high)
	if low != nil && number < *low {
		return *low
	}
	if high != nil && number > *high {
		return *high
	}
	return value
}

// clampTypeName 取一个能解析出模板链的类型名。
//
// Type 优先（老式单类型实体），为空时退回 Types 的第一项。两者都空说明
// 这个实体没有模板，clamp 直接跳过——那是对的，没有声明就没有约束。
func clampTypeName(target *entity.Entity) string {
	if target == nil {
		return ""
	}
	if strings.TrimSpace(target.Type) != "" {
		return target.Type
	}
	if len(target.Types) > 0 {
		return target.Types[0]
	}
	return ""
}
