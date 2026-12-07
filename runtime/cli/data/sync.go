// sync：把模板新增的字段补到已有实体上（与启动时的自动对齐同一套逻辑）。
//
// 单独给一个命令的理由：启动对齐只在服务起来时跑一次。运行中改了内核脚本、
// 加了新字段之后，用这个命令（或 MCP 的 entity_sync_schema）立即生效，
// 不必重启——重启一次要十几秒。
package data

import (
	"flag"
	"fmt"
	"sort"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/runtime/bootstrap"
)

// runSync 对齐实体与模板的字段。
func runSync(runtime *bootstrap.Runtime, args []string) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "只报告会补哪些字段，不写盘")
	only := fs.String("entity", "", "只对齐这一个实体（留空=全部）")
	_ = fs.Parse(args)

	if *dryRun {
		entities := runtime.Store.ListAll()
		sort.Slice(entities, func(i, j int) bool { return entities[i].ID < entities[j].ID })
		added, orphaned, shown := 0, 0, 0
		for _, ent := range entities {
			if *only != "" && ent.ID != *only {
				continue
			}
			diff := entity.PreviewSchema(runtime.Store, ent)
			if len(diff.Added) == 0 && len(diff.Orphaned) == 0 {
				continue
			}
			shown++
			added += len(diff.Added)
			orphaned += len(diff.Orphaned)
			fmt.Printf("would sync %s: +%v", diff.EntityID, diff.Added)
			if len(diff.Orphaned) > 0 {
				fmt.Printf("  悬空(不删) %v", diff.Orphaned)
			}
			fmt.Println()
		}
		fmt.Printf("sync dry-run 完成：%d 个实体会变，补 %d 个字段，%d 个悬空\n", shown, added, orphaned)
		return nil
	}

	if *only != "" {
		diff, err := entity.SyncOneSchema(runtime.Store, *only)
		if err != nil {
			return err
		}
		fmt.Printf("synced %s: +%v 悬空(不删) %v\n", diff.EntityID, diff.Added, diff.Orphaned)
		return nil
	}
	report, err := entity.SyncAllSchemas(runtime.Store)
	if err != nil {
		return err
	}
	for _, diff := range report.Diffs {
		fmt.Printf("synced %s: +%v", diff.EntityID, diff.Added)
		if len(diff.Orphaned) > 0 {
			fmt.Printf("  悬空(不删) %v", diff.Orphaned)
		}
		fmt.Println()
	}
	fmt.Printf("sync 完成：检查 %d 个实体，补 %d 个字段，%d 个悬空\n",
		report.EntityCount, report.AddedCount, report.OrphanedCount)
	return nil
}
