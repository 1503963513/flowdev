package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRemoveStaleDumpsOnlyRemovesAbandonedPlaintextDumps(t *testing.T) {
	directory := t.TempDir()
	remove := []string{".database-123.dump", ".database-old.dump"}
	keep := []string{"slow_pg_dump", ".database-note.txt", "unrelated.dump"}
	for _, name := range append(append([]string{}, remove...), keep...) {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeStaleDumps(directory); err != nil {
		t.Fatal(err)
	}
	for _, name := range remove {
		if _, err := os.Stat(filepath.Join(directory, name)); !os.IsNotExist(err) {
			t.Fatalf("stale dump %s still exists: %v", name, err)
		}
	}
	for _, name := range keep {
		if _, err := os.Stat(filepath.Join(directory, name)); err != nil {
			t.Fatalf("unrelated staging file %s removed: %v", name, err)
		}
	}
}

func TestTruncateRunesDoesNotSplitUTF8(t *testing.T) {
	input := strings.Repeat("备份路径", 200)
	got := summarizeError(&simpleError{text: input})
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 501 {
		t.Fatalf("invalid truncated summary: valid=%v runes=%d", utf8.ValidString(got), utf8.RuneCountInString(got))
	}
	if got := truncateRunes("ok", 10); got != "ok" {
		t.Fatalf("short text changed: %q", got)
	}
}

type simpleError struct{ text string }

func (e *simpleError) Error() string { return e.text }
