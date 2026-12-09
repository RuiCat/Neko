// composition.go resolves template composition graphs and validates that
// composed templates stay disjoint: no field may be owned by two templates.
package entity

import (
	"fmt"
	"sort"
	"strings"
)

// EffectiveParents returns the templates merged before typeName: only the
// explicit parents declared by an @实体/@实例 list, in declaration order.
// Colons in the name are namespace/classification separators and never imply
// inheritance; field composition comes from the list alone.
func EffectiveParents(typeName string, parents map[string][]string) []string {
	out := make([]string, 0, len(parents[typeName]))
	for _, parent := range parents[typeName] {
		if parent == "" || parent == typeName {
			continue
		}
		out = append(out, parent)
	}
	return out
}

// ResolveTemplateOrder returns every template that contributes to typeName in
// merge order (ancestors first, typeName last). Explicitly declared parents must
// exist; a missing implicit colon ancestor is tolerated for legacy types.
func ResolveTemplateOrder(typeName string, templates map[string]map[string]any, parents map[string][]string) ([]string, error) {
	order := []string{}
	state := map[string]int{} // 1 = visiting, 2 = done
	var visit func(name string, stack []string) error
	visit = func(name string, stack []string) error {
		switch state[name] {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("模板组合存在循环依赖: %s", strings.Join(append(stack, name), " -> "))
		}
		state[name] = 1
		for _, parent := range EffectiveParents(name, parents) {
			if parent == name {
				return fmt.Errorf("模板 '%s' 不能把自己声明为父模板", name)
			}
			if _, ok := templates[parent]; !ok {
				return fmt.Errorf("组合模板 '%s' 的父模板 '%s' 不存在", name, parent)
			}
			if err := visit(parent, append(stack, name)); err != nil {
				return err
			}
		}
		state[name] = 2
		order = append(order, name)
		return nil
	}
	if err := visit(typeName, nil); err != nil {
		return nil, err
	}
	return order, nil
}

// TemplateOrder is ResolveTemplateOrder for read paths that must not fail:
// a type that cannot be resolved contributes no templates (no implicit colon
// inheritance is assumed).
func TemplateOrder(typeName string, templates map[string]map[string]any, parents map[string][]string) []string {
	if order, err := ResolveTemplateOrder(typeName, templates, parents); err == nil {
		return order
	}
	return nil
}

// TemplateLeafPaths flattens one template into leaf dotted paths, skipping the
// metadata tables that are not entity data.
func TemplateLeafPaths(data map[string]any) map[string]any {
	out := map[string]any{}
	collectTemplatePaths(data, "", out)
	return out
}

func collectTemplatePaths(data map[string]any, prefix string, out map[string]any) {
	for key, value := range data {
		if key == "__annotations__" || key == "__parents__" {
			continue
		}
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if child, ok := value.(map[string]any); ok {
			collectTemplatePaths(child, path, out)
			continue
		}
		out[path] = value
	}
}

// OverlappingPaths returns paths that collide, including one path being a
// prefix of another (a scalar vs a nested object).
func OverlappingPaths(left, right map[string]any) []string {
	conflicts := []string{}
	for leftPath := range left {
		for rightPath := range right {
			if pathsOverlap(leftPath, rightPath) {
				conflicts = append(conflicts, leftPath+" vs "+rightPath)
			}
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

// pathsOverlap 判断两条路径是否冲突：完全相同，或者一条是另一条的父级。
//
// 不写 `strings.HasPrefix(left, right+".")`：那个 `right+"."` 每次调用都会
// 分配一个新字符串，而 OverlappingPaths 是 O(n²) 的两两比较——`角色基础`
// 组合了 38 个模板，每个内核几百到上千个叶子字段，一次启动就是几百万次
// 调用。实测 CPU profile 里 runtime.concatstrings 占 45%，整体启动 22 秒。
//
// 改成「先比长度、再比前缀、最后看边界字符」，一处分配都没有。
func pathsOverlap(left, right string) bool {
	if left == right {
		return true
	}
	// left 比 right 长：left 可能是 right 的子路径。
	if len(left) > len(right) && left[len(right)] == '.' && strings.HasPrefix(left, right) {
		return true
	}
	// right 比 left 长：right 可能是 left 的子路径。
	if len(right) > len(left) && right[len(left)] == '.' && strings.HasPrefix(right, left) {
		return true
	}
	return false
}

// ValidateComposition enforces the strict single-owner rule for one composed
// type: its own fields may not repeat any ancestor field, and two ancestors may
// not contribute the same path.
func ValidateComposition(typeName string, own map[string]any, templates map[string]map[string]any, parents map[string][]string) []error {
	order, err := ResolveTemplateOrder(typeName, templates, parents)
	if err != nil {
		return []error{err}
	}
	errs := []error{}
	ownPaths := TemplateLeafPaths(own)
	merged := map[string]map[string]any{}
	for _, ancestor := range order {
		if ancestor == typeName {
			continue
		}
		paths, ok := templates[ancestor]
		if !ok {
			continue
		}
		ancestorPaths := TemplateLeafPaths(paths)
		if conflicts := OverlappingPaths(ownPaths, ancestorPaths); len(conflicts) > 0 {
			errs = append(errs, fmt.Errorf("模板 '%s' 不得重定义父模板 '%s' 的字段: %s",
				typeName, ancestor, strings.Join(conflicts, "; ")))
		}
		for other, otherPaths := range merged {
			if conflicts := OverlappingPaths(ancestorPaths, otherPaths); len(conflicts) > 0 {
				errs = append(errs, fmt.Errorf("父模板 '%s' 与 '%s' 的字段冲突: %s",
					ancestor, other, strings.Join(conflicts, "; ")))
			}
		}
		merged[ancestor] = ancestorPaths
	}
	return errs
}

// CheckDuplicatePaths rejects a contribution that repeats a path already owned
// by the same template. Repeating a path is an error even when the value is
// identical, because strict composition requires exactly one owner.
func CheckDuplicatePaths(typeName string, existing, incoming map[string]any) []error {
	if existing == nil || incoming == nil {
		return nil
	}
	conflicts := OverlappingPaths(TemplateLeafPaths(existing), TemplateLeafPaths(incoming))
	if len(conflicts) == 0 {
		return nil
	}
	return []error{fmt.Errorf("模板 '%s' 的字段被重复定义: %s", typeName, strings.Join(conflicts, "; "))}
}

// CopyParents returns a defensive copy of a parent list.
func CopyParents(parents []string) []string {
	if len(parents) == 0 {
		return nil
	}
	return append([]string(nil), parents...)
}

// SameParents reports whether two parent lists are equal.
func SameParents(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
