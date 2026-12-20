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

// JSONLWriter appends compact JSON Lines records to a local file in a concurrency-safe manner.
type JSONLWriter struct {
	mu     sync.Mutex
	file   *os.File
	closed bool
}

// OpenJSONLWriter creates parent directories if needed and opens path in append mode (0600).
func OpenJSONLWriter(path string) (*JSONLWriter, error) {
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

	f, err := os.OpenFile(cleaned, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open log file %q: %w", cleaned, err)
	}
	return &JSONLWriter{file: f}, nil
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
	if _, err := w.file.Write(data); err != nil {
		return fmt.Errorf("write log event: %w", err)
	}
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
