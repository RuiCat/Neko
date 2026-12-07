// Action operations (set/add/append/emit) and action-value evaluation.
//
// Ported from StateMachine._apply_op and the concatenation helpers in
// astrbox-plugin/state_machine/engine.py.
package engine

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/RuiCat/Neko/internal/config"
	"github.com/RuiCat/Neko/internal/entity"
)

// applyOp runs one op against the triggering entity or an explicit target and
// returns its recorded operation, or nil when nothing happens.
func (m *StateMachine) applyOp(ent *entity.Entity, op Op, resolver ValueResolver, bindings map[int]*entity.Entity) map[string]any {
	target := ent
	switch {
	case op.Entity != "":
		// 默认场景名（如「场景」）在库里没有同名实体时解析成 actor 的当前场景。
		target = m.resolveSceneTarget(ent, op.Entity)
		if target == nil {
			return nil
		}
	case op.Subject > 0 && bindings != nil:
		target = bindings[op.Subject]
		if target == nil {
			return nil
		}
	}

	path := op.Path
	path = strings.ReplaceAll(path, "{e}", target.ID)
	if path == target.ID {
		path = ""
	} else if strings.HasPrefix(path, target.ID+".") {
		path = path[len(target.ID)+1:]
	}
	if op.Subject > 0 {
		varName := fmt.Sprintf("$%d", op.Subject)
		if strings.HasPrefix(path, varName+".") {
			path = path[len(varName)+1:]
		}
	}
	if bindings != nil && strings.HasPrefix(path, "$") {
		keys := sortedBindingKeys(bindings)
		for _, key := range keys {
			varName := fmt.Sprintf("$%d", key)
			if path == varName {
				target = bindings[key]
				path = ""
				break
			}
			if strings.HasPrefix(path, varName+".") {
				target = bindings[key]
				path = path[len(varName)+1:]
				break
			}
		}
	}

	value, valueErr := m.resolveOpValue(op.Value, ent, target, resolver)
	if valueErr != nil {
		// 函数求值失败时**不写**：把 "函数()" 当字面量写进数值字段会污染它，
		// 之后所有读该字段的规则都会跟着失败（体温→体力→…整条代谢级联）。
		// 跳过写入后字段保留上一次的正确值，失败原因进 TickResult.Errors。
		m.recordOpFailure(op, valueErr)
		return nil
	}

	switch op.Op {
	case "set", "":
		oldValue := target.GetOrNone(path)
		newValue := m.clampValue(target, path, value)
		if err := target.Set(path, newValue); err != nil {
			return nil
		}
		m.applyTextEffects(target, value)
		if equalValues(oldValue, newValue) {
			return nil
		}
		return map[string]any{"op": "set", "path": path, "value": value}
	case "add":
		current := target.GetOrNone(path)
		if isFalsy(current) {
			current = 0
		}
		currentNumber, currentOK := toFloatValue(current)
		valueNumber, valueOK := toFloatValue(value)
		var newValue any
		if currentOK && valueOK {
			newValue = m.clampValue(target, path, currentNumber+valueNumber)
		} else {
			newValue = m.clampValue(target, path, value)
		}
		if err := target.Set(path, newValue); err != nil {
			return nil
		}
		return map[string]any{"op": "add", "path": path, "value": value}
	case "append":
		current := target.GetOrNone(path)
		items, ok := current.([]any)
		if !ok {
			items = []any{}
		}
		items = append(items, value)
		// 场景事件流有界：追加后保留最近 N 条（0 = 不限）。
		if path == config.Current().SceneEventField {
			items = trimSceneEvents(items, config.Current().SceneEventLimit)
		}
		if err := target.Set(path, items); err != nil {
			return nil
		}
		return map[string]any{"op": "append", "path": path, "value": value}
	case "emit":
		// 未指定场景（或指定默认场景名）时落到 actor 的当前场景。
		scene := m.resolveSceneTarget(ent, op.Entity)
		if scene == nil {
			return nil
		}
		eventField := config.Current().SceneEventField
		if err := m.appendSceneEvent(scene, eventField, value); err != nil {
			return nil
		}
		return map[string]any{"op": "emit", "path": scene.ID + "." + eventField, "value": value}
	}
	return nil
}

func sortedBindingKeys(bindings map[int]*entity.Entity) []int {
	keys := make([]int, 0, len(bindings))
	for key := range bindings {
		keys = append(keys, key)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}

// errOpCallFailed marks an action value whose function call failed. The caller
// skips the whole operation rather than writing the call text.
type errOpCallFailed struct{ cause error }

func (e *errOpCallFailed) Error() string { return e.cause.Error() }

// resolveOpValue evaluates concat expressions, $ path references and &{field}
// placeholders; anything unresolvable stays a literal. A failed function call is
// the one exception: it returns an error so the caller can skip the write.
func (m *StateMachine) resolveOpValue(value any, ent, target *entity.Entity, resolver ValueResolver) (any, error) {
	text, ok := value.(string)
	if !ok {
		return value, nil
	}
	if isFunctionCall(text) {
		resolved, handled, err := m.evaluateFuncCallStrict(text, resolver, ent)
		if err != nil {
			return nil, &errOpCallFailed{cause: err}
		}
		if handled {
			value = resolved
			if resolvedText, ok := resolved.(string); ok {
				text = resolvedText
			} else {
				text = ""
			}
		}
	} else if resolved, ok := evalConcatExpr(text, resolver); ok {
		value = resolved
		text = resolved
	} else if resolved, ok := resolveDollarValue(text, resolver); ok {
		value = resolved
		if resolvedText, ok := resolved.(string); ok {
			text = resolvedText
		} else {
			text = ""
		}
	}
	if strings.Contains(text, "&{") {
		value = m.replacePlaceholders(text, target)
	}
	return value, nil
}

// MAX_OP_FAILURE_NOTES bounds how many failure lines one tick records, so a
// first tick against a half-configured entity cannot flood the result.
const MAX_OP_FAILURE_NOTES = 8

// recordOpFailure appends one action-value failure to the current tick result,
// deduplicated by rule+path. Failures used to be silent literals; making them
// visible is what lets an author notice a missing field instead of watching the
// value freeze at the call text.
func (m *StateMachine) recordOpFailure(op Op, err error) {
	result := m.tickResult
	if result == nil {
		return
	}
	message := fmt.Sprintf("规则 '%s' 的动作 %s 求值失败，已跳过该写入: %v", m.currentRule, op.Path, err)
	for _, existing := range result.Errors {
		if existing == message {
			return
		}
	}
	if len(result.Errors) >= MAX_OP_FAILURE_NOTES {
		return
	}
	result.Errors = append(result.Errors, message)
}

// resolveDollarValue resolves "$..." / "{e}..." action-value references against
// the current-entity context. "$.路径" is normalised to "{e}.路径"; a bare
// "$路径" keeps its selector/global-entity meaning first and falls back to the
// current entity only when that lookup fails. "$1"/"$2" multi-subject
// references keep their existing form and are not normalised.
func resolveDollarValue(text string, resolver ValueResolver) (any, bool) {
	switch {
	case strings.HasPrefix(text, "{e}"):
		value, err := resolver(text)
		return value, err == nil
	case !strings.HasPrefix(text, "$"):
		return nil, false
	case strings.HasPrefix(text, "$."):
		value, err := resolver("{e}" + text[1:])
		return value, err == nil
	case isMultiSubjectRef(text):
		// 多主体 $1/$2 先保留 "$N." 前缀交给多主体 resolver（它只认这个形态）；
		// 失败再退回旧行为（剥掉 "$"），保证单主体上下文不回归。
		if value, err := resolver(text); err == nil {
			return value, true
		}
		value, err := resolver(text[1:])
		return value, err == nil
	case strings.HasPrefix(text, "$["), text == "$":
		// 类型引用 $[...] 与裸 "$" 维持原有解析路径。
		value, err := resolver(text[1:])
		return value, err == nil
	}
	value, err := resolver(text[1:])
	if err != nil {
		value, err = resolver("{e}." + text[1:])
	}
	return value, err == nil
}

// isMultiSubjectRef reports whether text is a "$1"/"$2" style multi-subject
// reference that must stay in its original form for the multi resolver.
func isMultiSubjectRef(text string) bool {
	runes := []rune(text)
	return len(runes) > 1 && runes[0] == '$' && runes[1] >= '0' && runes[1] <= '9'
}

func (m *StateMachine) replacePlaceholders(text string, target *entity.Entity) string {
	limit := len(text)
	for round := 0; round < limit; round++ {
		start := strings.Index(text, "&{")
		if start < 0 {
			return text
		}
		end := strings.Index(text[start:], "}")
		if end < 0 {
			return text
		}
		end += start
		field := text[start+2 : end]
		placeholder := text[start : end+1]
		fieldValue := target.GetOrNone(field)
		if fieldValue != nil {
			text = strings.Replace(text, placeholder, pyString(fieldValue), 1)
			continue
		}
		if field == "自称" {
			text = strings.Replace(text, placeholder, target.ID, 1)
			continue
		}
		// Unresolved placeholder: leave it untouched and stop scanning.
		return text
	}
	return text
}

// applyTextEffects mirrors the side effect of a set op whose value is effect
// text ("撒娇+15" / "安全等级=red").
func (m *StateMachine) applyTextEffects(target *entity.Entity, value any) {
	text, ok := value.(string)
	if !ok {
		return
	}
	hasAssign := strings.ContainsAny(text, ":=：＝")
	hasEffect := strings.ContainsAny(text, "+-＋－")
	if hasAssign {
		ApplyAssign(target, text)
	}
	if hasEffect {
		ApplyEffects(target, text)
	}
}

func isFunctionCall(text string) bool {
	trimmed := strings.TrimRight(text, " \t")
	return strings.Contains(trimmed, "(") && strings.HasSuffix(trimmed, ")")
}

// splitConcatExpr splits "A + B + C" on plus signs that have whitespace on
// both sides, ignoring quoted strings. It returns nil when the text is not a
// concat expression.
func splitConcatExpr(value string) []string {
	runes := []rune(value)
	var parts []string
	var buffer []rune
	for i := 0; i < len(runes); {
		ch := runes[i]
		if ch == '"' || ch == '\'' {
			quote := ch
			buffer = append(buffer, ch)
			i++
			for i < len(runes) {
				current := runes[i]
				buffer = append(buffer, current)
				if current == '\\' && i+1 < len(runes) {
					buffer = append(buffer, runes[i+1])
					i += 2
					continue
				}
				i++
				if current == quote {
					break
				}
			}
			continue
		}
		if ch == '+' {
			previousSpace := len(buffer) == 0 || isSpaceRune(buffer[len(buffer)-1])
			nextSpace := i+1 < len(runes) && isSpaceRune(runes[i+1])
			if previousSpace && nextSpace {
				parts = append(parts, strings.TrimSpace(string(buffer)))
				buffer = buffer[:0]
				i++
				continue
			}
			buffer = append(buffer, ch)
			i++
			continue
		}
		buffer = append(buffer, ch)
		i++
	}
	if len(parts) == 0 {
		return nil
	}
	parts = append(parts, strings.TrimSpace(string(buffer)))
	return parts
}

func isSpaceRune(ch rune) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r'
}

// evalConcatExpr evaluates a concat expression, returning ok=false when the
// text is not a concat expression or any fragment cannot be resolved.
func evalConcatExpr(value string, resolver ValueResolver) (string, bool) {
	fragments := splitConcatExpr(value)
	if len(fragments) < 2 {
		return value, false
	}
	var builder strings.Builder
	for _, fragment := range fragments {
		resolved, err := resolveConcatFragment(fragment, resolver)
		if err != nil {
			return value, false
		}
		builder.WriteString(resolved)
	}
	return builder.String(), true
}

func resolveConcatFragment(fragment string, resolver ValueResolver) (string, error) {
	fragment = strings.TrimSpace(fragment)
	if fragment == "" {
		return "", fmt.Errorf("空片段")
	}
	if fragment[0] == '"' || fragment[0] == '\'' {
		if len(fragment) >= 2 && fragment[len(fragment)-1] == fragment[0] {
			return fragment[1 : len(fragment)-1], nil
		}
	}
	if strings.HasPrefix(fragment, "$") {
		runes := []rune(fragment)
		if len(runes) > 1 && runes[1] >= '0' && runes[1] <= '9' {
			value, err := resolver(fragment)
			if err != nil {
				return "", err
			}
			return pyString(value), nil
		}
		if strings.HasPrefix(fragment, "$[") {
			closeIndex := strings.Index(fragment, "]")
			if closeIndex >= 0 {
				inner := fragment[2:closeIndex]
				rest := fragment[closeIndex+1:]
				if strings.HasPrefix(inner, "*") {
					value, err := resolver(fragment[1:])
					if err != nil {
						return "", err
					}
					return pyString(value), nil
				}
				value, err := resolver("{e}" + rest)
				if err != nil {
					return "", err
				}
				return pyString(value), nil
			}
		}
		if fragment == "$" {
			value, err := resolver("{e}")
			if err != nil {
				return "", err
			}
			return pyString(value), nil
		}
		if strings.HasPrefix(fragment, "$.") {
			value, err := resolver("{e}" + fragment[1:])
			if err != nil {
				return "", err
			}
			return pyString(value), nil
		}
		value, err := resolver(fragment[1:])
		if err != nil {
			return "", err
		}
		return pyString(value), nil
	}
	if strings.HasPrefix(fragment, "{e}") {
		value, err := resolver(fragment)
		if err != nil {
			return "", err
		}
		return pyString(value), nil
	}
	if number, err := strconv.Atoi(fragment); err == nil {
		return strconv.Itoa(number), nil
	}
	if number, err := strconv.ParseFloat(fragment, 64); err == nil {
		return pyFloatString(number), nil
	}
	return "", fmt.Errorf("无法解析片段: %s", fragment)
}

func isFalsy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case bool:
		return !typed
	case int:
		return typed == 0
	case int64:
		return typed == 0
	case float64:
		return typed == 0
	case string:
		return typed == ""
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return false
}

// equalValues compares like Python's == for the scalar/collection types here.
func equalValues(left, right any) bool {
	leftNumber, leftNumeric := toFloatValue(left)
	rightNumber, rightNumeric := toFloatValue(right)
	if leftNumeric && rightNumeric {
		return leftNumber == rightNumber
	}
	return reflect.DeepEqual(left, right)
}
