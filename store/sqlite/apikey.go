// apikey.go 是凭据表的读写。
//
// 设计要点：
//
//	· 只存哈希：整库泄露也拿不到可用 key
//	· prefix 只用于列表辨认（"nk_7f3a..."），不足以还原
//	· entity / scopes / tools / admin 全部跟着 key 走，
//	  请求头不再参与身份判定
package sqlite

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ErrNoSuchKey 表示查不到这把凭据。
var ErrNoSuchKey = errors.New("凭据不存在")

// APIKey 是一条凭据记录。
type APIKey struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
	Entity string `json:"entity,omitempty"`
	// Entities 是额外的绑定实体。一把凭据可以同时看多个角色
	// （ws 推送会把这些分区全订上）；Entity 是主实体，保持单选以兼容
	// MCP 侧「一个连接一个库」的语义。
	Entities  []string  `json:"entities,omitempty"`
	Scopes    []string  `json:"scopes,omitempty"`
	Tools     []string  `json:"tools,omitempty"`
	Admin     bool      `json:"admin"`
	Enabled   bool      `json:"enabled"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	LastUsed  time.Time `json:"last_used,omitempty"`
	Uses      int64     `json:"uses"`

	// hashValue 是入库的哈希：只在同包内用于二次校验，不进 JSON。
	hashValue secretHash
}

// entitiesJSON 把附加实体序列化成入库文本（nil 存空数组）。
func entitiesJSON(names []string) []byte {
	if len(names) == 0 {
		return []byte("[]")
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return []byte("[]")
	}
	return raw
}

// HashToken 把明文凭据变成入库的哈希。
//
// 加固定前缀是为了让哈希不可跨系统复用（同一个 key 在别的系统里算出的
// 哈希不同），代价只有几字节。
func HashToken(token string) string {
	sum := sha256.Sum256([]byte("neko-api-key\x00" + token))
	return hex.EncodeToString(sum[:])
}

// keyPrefix 取哈希前 8 位做展示前缀。
func keyPrefix(hash string) string {
	if len(hash) <= 8 {
		return hash
	}
	return hash[:8]
}

// AddAPIKey 写入一条凭据。token 是明文，只在这里出现一次。
func (s *Store) AddAPIKey(key APIKey, token string) (APIKey, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return APIKey{}, fmt.Errorf("凭据不能为空")
	}
	if key.ID == "" {
		id, err := randomID("key")
		if err != nil {
			return APIKey{}, err
		}
		key.ID = id
	}
	hash := HashToken(token)
	key.Prefix = keyPrefix(hash)
	if key.CreatedAt.IsZero() {
		key.CreatedAt = time.Now().UTC()
	}
	scopes, err := json.Marshal(nonNil(key.Scopes))
	if err != nil {
		return APIKey{}, err
	}
	tools, err := json.Marshal(nonNil(key.Tools))
	if err != nil {
		return APIKey{}, err
	}
	_, err = s.db.sql.Exec(`INSERT INTO api_key
		(id, name, hash, prefix, entity, entities, scopes, tools, admin, enabled, note, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		key.ID, key.Name, hash, key.Prefix, key.Entity, string(entitiesJSON(key.Entities)),
		string(scopes), string(tools), boolInt(key.Admin), boolInt(key.Enabled),
		key.Note, key.CreatedAt.Unix())
	if err != nil {
		return APIKey{}, fmt.Errorf("写入凭据失败: %w", err)
	}
	return key, nil
}

// LookupAPIKey 按明文 token 找记录，找不到返回 ErrNoSuchKey。
//
// 比较走哈希：库里存的是哈希，用请求带来的 token 算一遍再查，
// 这样即使有 SQL 注入也读不到明文。
func (s *Store) LookupAPIKey(token string) (APIKey, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return APIKey{}, ErrNoSuchKey
	}
	want := HashToken(token)
	row := s.db.sql.QueryRow(`SELECT id, name, hash, prefix, entity, entities, scopes, tools,
		admin, enabled, note, created_at, last_used, uses
		FROM api_key WHERE hash = ?`, want)
	key, err := scanAPIKey(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return APIKey{}, ErrNoSuchKey
		}
		return APIKey{}, err
	}
	// 二次校验：即便索引命中也确认哈希一致。
	if subtle.ConstantTimeCompare([]byte(key.hashValue), []byte(want)) != 1 {
		return APIKey{}, ErrNoSuchKey
	}
	return key, nil
}

// ListAPIKeys 列出全部凭据（不含哈希）。
func (s *Store) ListAPIKeys() ([]APIKey, error) {
	rows, err := s.db.sql.Query(`SELECT id, name, hash, prefix, entity, entities, scopes, tools,
		admin, enabled, note, created_at, last_used, uses
		FROM api_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		key, scanErr := scanAPIKey(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, key)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, rows.Err()
}

// UpdateAPIKey 改一条凭据的可变字段。零值字段保持不变（用指针表达「没传」）。
func (s *Store) UpdateAPIKey(id string, patch APIKeyPatch) (APIKey, error) {
	current, err := s.GetAPIKey(id)
	if err != nil {
		return APIKey{}, err
	}
	sets := []string{}
	args := []any{}
	if patch.Name != nil {
		current.Name = *patch.Name
		sets, args = append(sets, "name = ?"), append(args, current.Name)
	}
	if patch.Entities != nil {
		current.Entities = *patch.Entities
		sets = append(sets, "entities = ?")
		args = append(args, string(entitiesJSON(current.Entities)))
	}
	if patch.Entity != nil {
		current.Entity = *patch.Entity
		sets, args = append(sets, "entity = ?"), append(args, current.Entity)
	}
	if patch.Note != nil {
		current.Note = *patch.Note
		sets, args = append(sets, "note = ?"), append(args, current.Note)
	}
	if patch.Scopes != nil {
		current.Scopes = *patch.Scopes
		raw, marshalErr := json.Marshal(nonNil(current.Scopes))
		if marshalErr != nil {
			return APIKey{}, marshalErr
		}
		sets, args = append(sets, "scopes = ?"), append(args, string(raw))
	}
	if patch.Tools != nil {
		current.Tools = *patch.Tools
		raw, marshalErr := json.Marshal(nonNil(current.Tools))
		if marshalErr != nil {
			return APIKey{}, marshalErr
		}
		sets, args = append(sets, "tools = ?"), append(args, string(raw))
	}
	if patch.Admin != nil {
		current.Admin = *patch.Admin
		sets, args = append(sets, "admin = ?"), append(args, boolInt(current.Admin))
	}
	if patch.Enabled != nil {
		current.Enabled = *patch.Enabled
		sets, args = append(sets, "enabled = ?"), append(args, boolInt(current.Enabled))
	}
	if len(sets) == 0 {
		return current, nil
	}
	args = append(args, id)
	if _, err := s.db.sql.Exec("UPDATE api_key SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...); err != nil {
		return APIKey{}, err
	}
	return s.GetAPIKey(id)
}

// APIKeyPatch 是一次更新。nil 表示「不改这个字段」。
type APIKeyPatch struct {
	Name     *string
	Entity   *string
	Entities *[]string
	Scopes   *[]string
	Tools    *[]string
	Admin    *bool
	Enabled  *bool
	Note     *string
}

// GetAPIKey 按 id 取一条。
func (s *Store) GetAPIKey(id string) (APIKey, error) {
	row := s.db.sql.QueryRow(`SELECT id, name, hash, prefix, entity, entities, scopes, tools,
		admin, enabled, note, created_at, last_used, uses
		FROM api_key WHERE id = ?`, id)
	key, err := scanAPIKey(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return APIKey{}, ErrNoSuchKey
		}
		return APIKey{}, err
	}
	return key, nil
}

// DeleteAPIKey 删一条凭据。
func (s *Store) DeleteAPIKey(id string) error {
	result, err := s.db.sql.Exec("DELETE FROM api_key WHERE id = ?", id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNoSuchKey
	}
	return nil
}

// TouchAPIKey 记一次使用（异步叫用，失败不影响请求）。
func (s *Store) TouchAPIKey(id string) {
	_, _ = s.db.sql.Exec("UPDATE api_key SET uses = uses + 1, last_used = ? WHERE id = ?",
		time.Now().UTC().Unix(), id)
}

// CountAdminKeys 返回还有几把可用的管理凭据。
//
// 用于防止「把最后一把管理 key 删掉/降权之后再也进不去」。
func (s *Store) CountAdminKeys() (int, error) {
	var count int
	err := s.db.sql.QueryRow("SELECT COUNT(*) FROM api_key WHERE admin = 1 AND enabled = 1").Scan(&count)
	return count, err
}

// rowScanner 让 QueryRow 与 Rows 共用一套扫描逻辑。
type rowScanner interface {
	Scan(dest ...any) error
}

// secretHash 只在本文件内传递哈希，不导出到 APIKey 的 JSON。
type secretHash string

// scanAPIKey 把一行读成 APIKey。
func scanAPIKey(row rowScanner) (APIKey, error) {
	var (
		key         APIKey
		hash        string
		scopesRaw   string
		entitiesRaw string
		toolsRaw    string
		admin       int
		enabled     int
		created     int64
		lastUsed    int64
	)
	if err := row.Scan(&key.ID, &key.Name, &hash, &key.Prefix, &key.Entity,
		&entitiesRaw, &scopesRaw, &toolsRaw, &admin, &enabled, &key.Note, &created, &lastUsed, &key.Uses); err != nil {
		return APIKey{}, err
	}
	if entitiesRaw != "" {
		_ = json.Unmarshal([]byte(entitiesRaw), &key.Entities)
	}
	if scopesRaw != "" {
		_ = json.Unmarshal([]byte(scopesRaw), &key.Scopes)
	}
	if toolsRaw != "" {
		_ = json.Unmarshal([]byte(toolsRaw), &key.Tools)
	}
	key.Admin = admin != 0
	key.Enabled = enabled != 0
	if created > 0 {
		key.CreatedAt = time.Unix(created, 0).UTC()
	}
	if lastUsed > 0 {
		key.LastUsed = time.Unix(lastUsed, 0).UTC()
	}
	key.hashValue = secretHash(hash)
	return key, nil
}

// boolInt 把 bool 变成 SQLite 的 0/1。
func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// nonNil 保证 JSON 出来是 [] 而不是 null。
func nonNil(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}

// randomID 生成短随机 id（前缀 + 8 字节 base64url）。
func randomID(prefix string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("读随机源失败: %w", err)
	}
	return prefix + "-" + base64.RawURLEncoding.EncodeToString(buf), nil
}
