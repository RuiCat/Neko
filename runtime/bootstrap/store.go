// store.go picks the storage backend. 两种后端实现同一个 entity.Store，
// 上层装配代码对它们一视同仁。
package bootstrap

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/RuiCat/Neko/neko/entity"
	registry "github.com/RuiCat/Neko/neko/script"
	"github.com/RuiCat/Neko/store/sqlite"
)

// openStore builds the storage for one runtime.
//
// 返回值是 registry.RegistryStore：它 = entity.Store + 模板持久化。
// 引擎、脚本、工具都只认这个接口，所以 JSON 与 SQLite 的切换发生在这一处，
// 其余代码不需要知道用的是哪种。
func openStore(options Options) (registry.RegistryStore, error) {
	switch strings.ToLower(strings.TrimSpace(options.StoreKind)) {
	case "", "json":
		store := entity.NewStore(options.DataDir)
		if err := store.Load(); err != nil {
			return nil, fmt.Errorf("加载数据目录失败: %w", err)
		}
		if err := store.MigrateUserEntities(); err != nil {
			return nil, fmt.Errorf("拆分用户实体失败: %w", err)
		}
		return store, nil
	case "sqlite":
		path := options.WorldDB
		if path == "" {
			path = filepath.Join(options.DataDir, "world.db")
		}
		store, err := sqlite.Open(path)
		if err != nil {
			return nil, fmt.Errorf("打开数据库 %s 失败: %w", path, err)
		}
		return store, nil
	}
	return nil, fmt.Errorf("未知的存储后端 %q（可选 json / sqlite）", options.StoreKind)
}
