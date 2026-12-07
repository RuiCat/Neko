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
	payload := map[string]any{
		"tick_id": result.TickID, "status": result.Status, "scope": scope,
		"transitions": result.Transitions, "conflicts": result.Conflicts,
		"hint": result.ReplyHint,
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
