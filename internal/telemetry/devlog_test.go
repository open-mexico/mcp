package telemetry

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestOpenJSONLWriterAppendAndConcurrency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "logs", "events.jsonl")

	w1, err := OpenJSONLWriter(path)
	if err != nil {
		t.Fatalf("OpenJSONLWriter failed: %v", err)
	}
	if err := w1.WriteEvent(map[string]any{"seq": 0, "phase": "first"}); err != nil {
		t.Fatalf("WriteEvent failed: %v", err)
	}
	if err := w1.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	// Closing twice should be safe.
	if err := w1.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	if err := w1.WriteEvent(map[string]any{"after_close": true}); err == nil {
		t.Fatalf("expected error writing to closed JSONLWriter")
	}

	// Re-open in append mode and write concurrently.
	w2, err := OpenJSONLWriter(path)
	if err != nil {
		t.Fatalf("second OpenJSONLWriter failed: %v", err)
	}
	defer func() { _ = w2.Close() }()

	const workers = 16
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			errCh <- w2.WriteEvent(map[string]any{
				"worker": id,
				"msg":    "line\nwith\nnewlines",
			})
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent WriteEvent failed: %v", err)
		}
	}

	if err := w2.Close(); err != nil {
		t.Fatalf("Close w2 failed: %v", err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open written file: %v", err)
	}
	defer func() { _ = f.Close() }()

	lines := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var obj map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &obj); err != nil {
			t.Fatalf("line %d is not valid JSON: %v (%s)", lines+1, err, scanner.Text())
		}
		lines++
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan error: %v", err)
	}
	if lines != workers+1 {
		t.Fatalf("expected %d JSONL lines, got %d", workers+1, lines)
	}
}

func TestOpenJSONLWriterEmptyPath(t *testing.T) {
	if _, err := OpenJSONLWriter("   "); err == nil {
		t.Fatalf("expected error for empty path")
	}
}

func TestOpenJSONLWriterPermissionsAndBoundedRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")

	// Pre-create with overly permissive 0644 mode; OpenJSONLWriter must tighten to 0600.
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatalf("pre-create file: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod 0644: %v", err)
	}

	w, err := OpenJSONLWriterWithMaxBytes(path, 80)
	if err != nil {
		t.Fatalf("OpenJSONLWriterWithMaxBytes failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat active file: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("expected active log permissions tightened to 0600, got %04o", got)
	}

	// Write enough bytes to trigger rotation to <path>.1.
	for i := range 5 {
		if err := w.WriteEvent(map[string]any{"seq": i, "payload": "0123456789abcdef0123456789abcdef"}); err != nil {
			t.Fatalf("WriteEvent %d failed: %v", i, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	backupInfo, err := os.Stat(path + ".1")
	if err != nil {
		t.Fatalf("expected rotated backup %s.1 to exist: %v", path, err)
	}
	if got := backupInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("expected backup log permissions 0600, got %04o", got)
	}
	activeInfo, err := os.Stat(path)
	if err != nil || activeInfo.Size() == 0 {
		t.Fatalf("expected active log recreated and non-empty: info=%+v err=%v", activeInfo, err)
	}
}
