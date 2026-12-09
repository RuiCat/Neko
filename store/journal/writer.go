// writer.go appends turn records to daily JSONL files from a single background
// goroutine, so a slow disk never holds the tick gate.
package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrQueueFull means the background writer is behind and the record was
// dropped; the tick path must never block on journal IO.
var ErrQueueFull = errors.New("journal: 队列已满，记录已丢弃")

// ErrClosed means the writer has already been closed.
var ErrClosed = errors.New("journal: writer 已关闭")

// DEFAULT_QUEUE_SIZE bounds the pending records held in memory.
const DEFAULT_QUEUE_SIZE = 1024

// DEFAULT_KEEP_DAYS 是交互日志的保留天数。
//
// 这个文件原来**只写不删**：按天分文件，但从不清理旧文件。实测一次密集
// 测试（一天 4500 个 tick × 1 KB/行）留下 4.8 MB/天，一年就是 1.7 GB。
// 真实使用一天只有几十个 tick、几十 KB，但「默认不会无限增长」比
// 「正常情况下够小」更值得保证——前者不需要人记得去清。
//
// 30 天：足够回溯一个月内「这个角色那天为什么那样」，又不至于攒成几十 GB。
// 和 stateLogger 的 7 天不同，因为这份是审计记录，不是运行日志。
const DEFAULT_KEEP_DAYS = 30

// Writer serialises records onto disk. Append never blocks on IO; Close drains
// the queue and reports the first write error seen.
type Writer struct {
	dir     string
	queue   chan TurnRecord
	done    chan struct{}
	closeMu sync.RWMutex
	closed  bool
	dropped atomic.Int64
	failed  atomic.Int64
	errMu   sync.Mutex
	lastErr error
	// keepDays 是保留天数；0 表示不清理。
	keepDays int
	// lastPrunedDay 是上次清理时的日期（YYYY-MM-DD）。
	// 只在 loop goroutine 里读写，不需要锁。
	lastPrunedDay string
}

// NewWriter creates a writer for dir and starts its background goroutine.
func NewWriter(dir string) *Writer {
	return NewWriterKeepDays(dir, DEFAULT_KEEP_DAYS)
}

// NewWriterKeepDays 是同 NewWriter 的可配置版本；keepDays <= 0 表示不清理。
func NewWriterKeepDays(dir string, keepDays int) *Writer {
	writer := &Writer{
		dir:      dir,
		queue:    make(chan TurnRecord, DEFAULT_QUEUE_SIZE),
		done:     make(chan struct{}),
		keepDays: keepDays,
	}
	go writer.loop()
	return writer
}

// Append queues one record. It returns ErrQueueFull when the queue is full and
// ErrClosed after Close; callers on the tick path may ignore the error.
func (w *Writer) Append(record TurnRecord) error {
	w.closeMu.RLock()
	defer w.closeMu.RUnlock()
	if w.closed {
		return ErrClosed
	}
	select {
	case w.queue <- record:
		return nil
	default:
		w.dropped.Add(1)
		return ErrQueueFull
	}
}

// Close drains the queue, stops the goroutine and returns the last write error.
func (w *Writer) Close() error {
	w.closeMu.Lock()
	if w.closed {
		w.closeMu.Unlock()
		return w.lastError()
	}
	w.closed = true
	close(w.queue)
	w.closeMu.Unlock()
	<-w.done
	return w.lastError()
}

// Dropped reports how many records were dropped because the queue was full.
func (w *Writer) Dropped() int64 { return w.dropped.Load() }

// Failed reports how many records failed to reach disk.
func (w *Writer) Failed() int64 { return w.failed.Load() }

func (w *Writer) lastError() error {
	w.errMu.Lock()
	defer w.errMu.Unlock()
	return w.lastErr
}

func (w *Writer) loop() {
	defer close(w.done)
	for record := range w.queue {
		if err := w.write(record); err != nil {
			w.failed.Add(1)
			w.errMu.Lock()
			w.lastErr = err
			w.errMu.Unlock()
		}
	}
}

// write appends one record to the file of its local start date.
func (w *Writer) write(record TurnRecord) error {
	raw, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("journal: 序列化失败: %w", err)
	}
	if err := os.MkdirAll(w.dir, 0o755); err != nil {
		return fmt.Errorf("journal: 创建目录失败: %w", err)
	}
	// 跨天时清一次旧文件。放在写之前、按日期去重，
	// 是为了让「清理」跟着日历走而不是跟着写入次数走——
	// 每次写都扫一遍目录，在密集 tick 下是不必要的 IO。
	if day := record.StartedAt.Format("2006-01-02"); day != w.lastPrunedDay {
		w.lastPrunedDay = day
		w.pruneBefore(record.StartedAt)
	}
	path := dailyPath(w.dir, record.StartedAt)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("journal: 打开 %s 失败: %w", path, err)
	}
	defer file.Close()
	if _, err := file.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("journal: 写入 %s 失败: %w", path, err)
	}
	return nil
}

// pruneBefore 删除早于 keepDays 的日志文件。
//
// 只按**文件名里的日期**判断，不看 mtime：文件可能被复制/恢复过，
// mtime 不可信，而文件名是写入时按 StartedAt 生成的。
func (w *Writer) pruneBefore(now time.Time) {
	if w.keepDays <= 0 {
		return
	}
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	cutoff := now.AddDate(0, 0, -w.keepDays)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		day, err := time.Parse("2006-01-02", strings.TrimSuffix(entry.Name(), ".jsonl"))
		if err != nil {
			continue
		}
		if day.Before(cutoff) {
			_ = os.Remove(filepath.Join(w.dir, entry.Name()))
		}
	}
}

// dailyPath is shared by the reader and by tests so the file naming lives in
// exactly one place.
func dailyPath(dir string, day time.Time) string {
	return filepath.Join(dir, day.Format("2006-01-02")+".jsonl")
}

// WriterAPI is what the tick path needs from the journal writer.
type WriterAPI interface {
	Append(record TurnRecord) error
	Close() error
	Dropped() int64
	Failed() int64
}

var _ WriterAPI = (*Writer)(nil)
