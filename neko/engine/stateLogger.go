package engine

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RuiCat/Neko/vfs"
)

// StateLogger appends tick results to daily JSONL files and prunes old ones.
// Everything goes through vfs.FS, so the log can live on disk or in a database.
type StateLogger struct {
	mu       sync.Mutex
	fs       vfs.FS
	dir      string
	keepDays int
}

// NewStateLogger creates a logger rooted at dir within fs.
func NewStateLogger(fs vfs.FS, dir string, keepDays int) *StateLogger {
	if keepDays <= 0 {
		keepDays = 7
	}
	return &StateLogger{fs: fs, dir: dir, keepDays: keepDays}
}

// Log appends one tick result as a JSON line. snapshots (entity id → key
// values) is optional and mirrors Python's per-tick key-state snapshot.
func (l *StateLogger) Log(result TickResult, scope string, snapshots map[string]map[string]any) error {
	if len(result.Transitions) == 0 && len(result.Conflicts) == 0 {
		return nil
	}
	// 写精简记录而不是完整 TickResult：这个文件没人解析，是给人 grep 的。
	// 一次 tick 的完整结果实测 16 KB–948 KB，一天就能写几十 MB，
	// 而里面的具体值（食物列表、浮点全精度）对「谁动了哪个字段」毫无帮助。
	// 见 leanRecord.go。
	record := result.Lean(scope)
	payload := map[string]any{
		"tick_id": record.TickID, "status": record.Status, "scope": record.Scope,
		"transitions": record.Transitions, "conflicts": record.Conflicts,
		"hint": record.Hint, "write_count": record.WriteCount,
	}
	if len(snapshots) > 0 {
		payload["snapshots"] = snapshots
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	path := l.dir + "/state_" + time.Now().Format("2006-01-02") + ".log"
	if err := l.fs.AppendFile(path, append(raw, '\n'), vfs.WriteOptions{
		Author: "engine", CreateParents: true,
	}); err != nil {
		return err
	}
	l.pruneLocked()
	return nil
}

func (l *StateLogger) pruneLocked() {
	entries, err := l.fs.List(l.dir)
	if err != nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -l.keepDays)
	var stale []string
	for _, entry := range entries {
		name := entry.Name
		if entry.IsDir() || !strings.HasPrefix(name, "state_") || !strings.HasSuffix(name, ".log") {
			continue
		}
		datePart := strings.TrimSuffix(strings.TrimPrefix(name, "state_"), ".log")
		date, err := time.Parse("2006-01-02", datePart)
		if err != nil {
			continue
		}
		if date.Before(cutoff) {
			stale = append(stale, l.dir+"/"+name)
		}
	}
	sort.Strings(stale)
	for _, path := range stale {
		_ = l.fs.Remove(path)
	}
}
