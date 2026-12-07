// 示例内容解析辅助：只覆盖测试需要的 @实例 形状。
package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	neko "github.com/RuiCat/Neko/neko/lang"
)

// sampleInstance 是示例内容里的一条 @实例。
type sampleInstance struct {
	name  string
	id    string
	types []string
	data  map[string]any
}

// collectSampleInstances 递归读取内容目录下的 @实例 块。
func collectSampleInstances(t *testing.T, dir string) []sampleInstance {
	t.Helper()
	var out []sampleInstance
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".neko") {
			return err
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		ast := neko.Parse(string(raw))
		if len(ast.Errors) > 0 {
			t.Fatalf("%s: 解析失败: %v", path, ast.Errors)
		}
		for _, def := range ast.DataDefs {
			// 只取实例。判据是 AST 层的 IsEntity：
			//   @定义 / @实体 → IsEntity=true（模板，含组合模板 角色定义:猫娘）
			//   @实例         → IsEntity=false（数据实例）
			if def.IsEntity {
				continue
			}
			// 与 neko-data apply 同口径：带 [] 类型列表时，名称就是实体 id
			// （角色:咪咪 → id 角色:咪咪）；只有旧写法「类型:实体ID」才截断。
			id := def.TypeName
			if len(def.Parents) == 0 {
				id = instanceID(def.TypeName)
			}
			out = append(out, sampleInstance{
				name:  def.TypeName,
				id:    id,
				types: append([]string(nil), def.Parents...),
				data:  def.Data,
			})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	return out
}

// instanceID 取 @实例 名称的最后一个冒号段作为实体 id。
func instanceID(name string) string {
	if index := strings.LastIndex(name, ":"); index >= 0 {
		return name[index+1:]
	}
	return name
}
