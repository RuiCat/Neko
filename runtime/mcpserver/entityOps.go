// entityOps.go hosts the gated entity writes and deletes shared by the MCP
// tools and the control plane.
package mcpserver

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/observation"
	"github.com/RuiCat/Neko/store/hardstate"
)

// ErrEntityMissing marks a write or delete against an unknown entity.
var ErrEntityMissing = errors.New("实体不存在")

// ErrEntityUnremovable 表示实体**看得见但删不掉**：它在别的库里。
//
// 绑定角色的视图是「自己的库 ⊕ 全局库」，读能读到全局实体，
// 但 Delete 只作用于自己的库（全局库里的世界/场景不该被某个角色删掉）。
// 不区分这两种情况的话，错误信息会说「不存在」，而同一句话里列出的
// 可用实体里又有它——自相矛盾，排查时极其误导。
var ErrEntityUnremovable = errors.New("实体不在本视图可删的范围内")

// ErrPathInvalid marks a rejected dotted path write.
var ErrPathInvalid = errors.New("路径无效")

// setValues validates the single/batch forms of entity_state_set and decodes
// them into dotted path -> value. The historical value string keeps its
// JSON-or-text parsing; batch string values use the same rule.
func (a entitySetArgs) setValues() (map[string]any, error) {
	if len(a.Values) > 0 && (a.Path != "" || a.Value != "") {
		return nil, fmt.Errorf("path/value 与 values 不能同时使用")
	}
	if len(a.Values) == 0 {
		if strings.TrimSpace(a.Path) == "" {
			return nil, fmt.Errorf("缺少 path/value 或 values")
		}
		return map[string]any{a.Path: parseValue(a.Value)}, nil
	}
	values := make(map[string]any, len(a.Values))
	for path, raw := range a.Values {
		if strings.TrimSpace(path) == "" {
			return nil, fmt.Errorf("values 的路径不能为空")
		}
		value := raw
		if text, ok := raw.(string); ok {
			value = parseValue(text)
		}
		values[path] = value
	}
	return values, nil
}

// WriteEntityPaths applies dotted path values to one entity under the shared
// state gate, warns about hard-state writes and saves the store. It returns the
// written paths in ascending order; callers must hold no state gate.
func (s *Server) WriteEntityPaths(entityID string, values map[string]any, source string) ([]string, error) {
	return s.writeEntityPathsIn(s.store, entityID, values, source)
}

// writeEntityPathsIn is WriteEntityPaths against an explicit store. Tool
// handlers pass resolveStore(ctx) so the write lands in the connection's own
// library; the control plane passes the union view.
func (s *Server) writeEntityPathsIn(store entity.Store, entityID string, values map[string]any, source string) ([]string, error) {
	paths := make([]string, 0, len(values))
	for path := range values {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, fmt.Errorf("%w: 没有要写入的路径", ErrPathInvalid)
	}
	changes := make([]observation.Change, 0, len(paths))
	err := s.WithStateWrite(func() error {
		ent := store.Get(entityID)
		if ent == nil {
			return fmt.Errorf("%w: '%s'", ErrEntityMissing, entityID)
		}
		for _, path := range paths {
			if check := hardstate.CheckWrite(s.hardStateSchema, entityID, path, source); check.HardState && !check.Allowed {
				log.Printf("astrbox: 硬状态写入告警: %s", check.Reason)
			}
			from, _ := ent.Get(path)
			value := values[path]
			// 模板声明了类型/范围就照它来。规则写入早就走 clampValue 了，
			// 但工具写入是直写 —— 模型往 身体.体力 写「很多」、写 -50、
			// 写 99999 都会被照单全收，而体力是整条生理链的输入。
			if s.machine != nil {
				validated, err := s.machine.ValidateWrite(ent, path, value)
				if err != nil {
					return fmt.Errorf("%w: %s: %s", ErrPathInvalid, path, err)
				}
				value = validated
			}
			if err := ent.Set(path, value); err != nil {
				return fmt.Errorf("%w: %s: %s", ErrPathInvalid, path, err)
			}
			changes = append(changes, observation.Change{
				Path: path, From: from, To: value,
			})
		}
		if err := store.Save(); err != nil {
			return fmt.Errorf("保存失败: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 直接写入（MCP/控制面）同样进入观察流，订阅推送才看得到内容变化。
	s.observeDirect(entityID, changes, source)
	return paths, nil
}

// DeleteEntity removes one entity, its change board and saves the store. It
// reports ErrEntityMissing for an unknown entity.
func (s *Server) DeleteEntity(entityID string) error {
	return s.deleteEntityIn(s.store, entityID)
}

// deleteEntityIn is DeleteEntity against an explicit store.
func (s *Server) deleteEntityIn(store entity.Store, entityID string) error {
	return s.WithStateWrite(func() error {
		if !store.Delete(entityID) {
			// 删不掉时区分「根本没有」和「在别的库」：
			// 后者要告诉调用方真正的原因，而不是谎报不存在。
			if store.Get(entityID) != nil {
				return fmt.Errorf("%w: '%s'（它属于全局库；角色视图只能删自己库里的实体，"+
					"要删全局实体请用管理凭据或直接改数据层）", ErrEntityUnremovable, entityID)
			}
			return fmt.Errorf("%w: '%s'", ErrEntityMissing, entityID)
		}
		if s.observations != nil {
			s.observations.Delete(observation.ScopeForEntity(entityID))
		}
		if err := store.Save(); err != nil {
			return fmt.Errorf("保存失败: %w", err)
		}
		return nil
	})
}

// CreateEntity creates one entity from its template chain unless the id is
// already present, and saves the store under the shared state gate. It reports
// created=false for an existing entity so callers can be idempotent.
func (s *Server) CreateEntity(entityID, typeName string, data map[string]any) (bool, error) {
	return s.createEntityIn(s.store, entityID, typeName, data)
}

// createEntityIn is CreateEntity against an explicit store.
func (s *Server) createEntityIn(store entity.Store, entityID, typeName string, data map[string]any) (bool, error) {
	if store.Get(entityID) != nil {
		return false, nil
	}
	var created bool
	err := s.WithStateWrite(func() error {
		ent, err := store.Create(entityID, typeName, data, nil)
		if err != nil {
			return err
		}
		if err := store.Save(); err != nil {
			return fmt.Errorf("保存失败: %w", err)
		}
		s.seedObservations(ent.ID, ent.Snapshot())
		created = true
		return nil
	})
	return created, err
}
