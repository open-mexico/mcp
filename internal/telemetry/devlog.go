package telemetry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// DefaultMaxDevLogBytes bounds local dev JSONL log files before rotating to `<path>.1` (64 MiB).
const DefaultMaxDevLogBytes int64 = 64 << 20

// JSONLWriter appends compact JSON Lines records to a local file in a concurrency-safe manner.
// Local dev trace logs may include unredacted query parameters and response snippets; files are
// enforced as 0600 and bounded by maxBytes (rotating to `<path>.1` when exceeded).
type JSONLWriter struct {
	mu       sync.Mutex
	path     string
	file     *os.File
	size     int64
	maxBytes int64
	closed   bool
}

// OpenJSONLWriter creates parent directories if needed and opens path in append mode (0600).
func OpenJSONLWriter(path string) (*JSONLWriter, error) {
	return OpenJSONLWriterWithMaxBytes(path, DefaultMaxDevLogBytes)
}

// OpenJSONLWriterWithMaxBytes opens path in append mode with 0600 permissions enforced
// even on pre-existing files, rotating to `<path>.1` whenever maxBytes (> 0) is exceeded.
func OpenJSONLWriterWithMaxBytes(path string, maxBytes int64) (*JSONLWriter, error) {
	cleaned := strings.TrimSpace(path)
	if cleaned == "" {
		return nil, errors.New("log file path must not be empty")
	}

	dir := filepath.Dir(cleaned)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create log directory %q: %w", dir, err)
		}
	}

	f, size, err := openRestrictedAppendFile(cleaned)
	if err != nil {
		return nil, err
	}
	return &JSONLWriter{
		path:     cleaned,
		file:     f,
		size:     size,
		maxBytes: maxBytes,
	}, nil
}

func openRestrictedAppendFile(path string) (*os.File, int64, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, 0, fmt.Errorf("open log file %q: %w", path, err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, 0, fmt.Errorf("chmod log file %q: %w", path, err)
	}
	var size int64
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	return f, size, nil
}

// WriteEvent serializes v as a single JSON line and appends it to the file.
func (w *JSONLWriter) WriteEvent(v any) error {
	if w == nil {
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal log event: %w", err)
	}
	data = append(data, '\n')

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || w.file == nil {
		return errors.New("jsonl writer is closed")
	}
	if w.maxBytes > 0 && w.size > 0 && w.size+int64(len(data)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return err
		}
	}
	n, err := w.file.Write(data)
	w.size += int64(n)
	if err != nil {
		return fmt.Errorf("write log event: %w", err)
	}
	return nil
}

func (w *JSONLWriter) rotateLocked() error {
	if err := w.file.Close(); err != nil {
		w.file = nil
		return fmt.Errorf("close log file before rotation: %w", err)
	}
	w.file = nil
	backup := w.path + ".1"
	if err := os.Rename(w.path, backup); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("rotate log file %q: %w", w.path, err)
	}
	_ = os.Chmod(backup, 0o600)
	f, size, err := openRestrictedAppendFile(w.path)
	if err != nil {
		return err
	}
	w.file = f
	w.size = size
	return nil
}

// Close closes the underlying file. Calling Close more than once is a no-op.
func (w *JSONLWriter) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
