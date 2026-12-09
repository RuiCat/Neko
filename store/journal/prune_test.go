// prune_test.go 守「交互日志不会无限增长」。
package journal

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeDay 在 dir 里造一个指定日期的日志文件。
func writeDay(t *testing.T, dir string, day time.Time) string {
	t.Helper()
	path := dailyPath(dir, day)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestPruneRemovesOldFiles 验证超过保留天数的文件在跨天写时被删掉。
//
// 这个文件原来只写不删：按天分文件却从不清理。密集 tick 下一天 4.8 MB，
// 一年 1.7 GB，而这个目录没有任何提示会告诉你它在长。
func TestPruneRemovesOldFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	old := writeDay(t, dir, now.AddDate(0, 0, -40))    // 40 天前，该删
	border := writeDay(t, dir, now.AddDate(0, 0, -29)) // 29 天前，该留
	today := writeDay(t, dir, now)                     // 今天，该留

	writer := NewWriterKeepDays(dir, 30)
	defer writer.Close()
	writer.pruneBefore(now)

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("40 天前的日志应被删除，实际还在")
	}
	for _, path := range []string{border, today} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s 不该被删除: %v", filepath.Base(path), err)
		}
	}
}

// TestPruneKeepsTodayWhenKeepDaysZero 验证 keepDays<=0 时一条都不删。
//
// 「不清理」必须是显式可选的：有人可能就是要留全量做回放。
func TestPruneKeepsTodayWhenKeepDaysZero(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	old := writeDay(t, dir, now.AddDate(0, 0, -400))

	writer := NewWriterKeepDays(dir, 0)
	defer writer.Close()
	writer.pruneBefore(now)

	if _, err := os.Stat(old); err != nil {
		t.Errorf("keepDays=0 时不该删任何文件: %v", err)
	}
}

// TestPruneIgnoresForeignFiles 验证不碰不是日志的文件。
//
// 数据目录里经常有别人放的东西（备份、笔记）。按后缀+日期双条件过滤，
// 一个 `2026-12-01.jsonl.bak` 不会被误删。
func TestPruneIgnoresForeignFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	keep := []string{
		filepath.Join(dir, "2026-01-01.jsonl.bak"),
		filepath.Join(dir, "notes.txt"),
		filepath.Join(dir, "backup"),
	}
	for _, path := range keep {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writer := NewWriterKeepDays(dir, 30)
	defer writer.Close()
	writer.pruneBefore(now)
	for _, path := range keep {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s 不该被清理逻辑删掉: %v", filepath.Base(path), err)
		}
	}
}

// TestWritePrunesOnNewDay 验证清理真的挂在写入路径上（不是只能手动调）。
func TestWritePrunesOnNewDay(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	old := writeDay(t, dir, now.AddDate(0, 0, -45))

	writer := NewWriterKeepDays(dir, 30)
	defer writer.Close()
	if err := writer.write(TurnRecord{TurnID: "evt_test_1", StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("写入新一天的记录时应顺手清掉超期文件")
	}
}
