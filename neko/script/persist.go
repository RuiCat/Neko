// persist.go 只管一件事：注册表在脚本与磁盘之间来回。
//
// scripts.json 是派生索引而不是事实来源（源文件才是），所以这里的读写
// 必须宽容：解析失败时不覆盖原文件，缺字段时按默认补上。
package registry

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"

	neko "github.com/RuiCat/Neko/neko/lang"
	"github.com/RuiCat/Neko/vfs"
)

func (r *Registry) load() error {
	raw, err := r.fs.ReadFile(r.registryPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var payload struct {
		Scripts map[string]*Entry `json:"scripts"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("scripts.json 解析失败（未修改原文件）: %w", err)
	}
	if payload.Scripts != nil {
		r.entries = payload.Scripts
	}
	r.order = scriptOrder(raw)
	return nil
}

// Save atomically writes scripts.json.
func (r *Registry) Save() error {
	raw, err := marshalScripts(r.order, r.entries)
	if err != nil {
		return err
	}
	return r.fs.WriteFile(r.registryPath, raw, vfs.WriteOptions{
		Author: "registry", CreateParents: true,
	})
}

// scriptOrder extracts the top-level scripts key order from scripts.json.
func scriptOrder(raw []byte) []string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil
	}
	order := []string{}
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return order
		}
		key, _ := keyToken.(string)
		if key != "scripts" {
			var skip any
			_ = decoder.Decode(&skip)
			continue
		}
		if _, err := decoder.Token(); err != nil {
			return order
		}
		for decoder.More() {
			nameToken, err := decoder.Token()
			if err != nil {
				return order
			}
			name, _ := nameToken.(string)
			order = append(order, name)
			var skip any
			_ = decoder.Decode(&skip)
		}
	}
	return order
}

// marshalScripts writes scripts.json while preserving the loaded key order.
func marshalScripts(order []string, entries map[string]*Entry) ([]byte, error) {
	names := make([]string, 0, len(entries))
	seen := map[string]bool{}
	for _, name := range order {
		if _, ok := entries[name]; ok && !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	extras := make([]string, 0)
	for name := range entries {
		if !seen[name] {
			extras = append(extras, name)
		}
	}
	sort.Strings(extras)
	names = append(names, extras...)

	var builder bytes.Buffer
	builder.WriteString("{\n  \"version\": 1,\n  \"scripts\": {")
	for index, name := range names {
		raw, err := json.Marshal(entries[name])
		if err != nil {
			return nil, err
		}
		if index > 0 {
			builder.WriteString(",")
		}
		nameRaw, _ := json.Marshal(name)
		builder.WriteString("\n    ")
		builder.Write(nameRaw)
		builder.WriteString(": ")
		builder.Write(raw)
	}
	builder.WriteString("\n  }\n}\n")
	return builder.Bytes(), nil
}

func removeName(names []string, target string) []string {
	out := names[:0]
	for _, name := range names {
		if name != target {
			out = append(out, name)
		}
	}
	return out
}

func toFuncRecords(defs []neko.FuncDef) []FuncDefRecord {
	out := make([]FuncDefRecord, 0, len(defs))
	for _, def := range defs {
		params := make([][]string, 0, len(def.Params))
		for _, param := range def.Params {
			params = append(params, []string{param.Name, param.Type})
		}
		out = append(out, FuncDefRecord{Name: def.Name, Params: params, ReturnType: def.ReturnType, Body: def.Body})
	}
	return out
}

func textHash(text string) string {
	sum := sha1.Sum([]byte(text))
	return hex.EncodeToString(sum[:])
}
