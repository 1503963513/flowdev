package backup

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

var archiveNamePattern = regexp.MustCompile(`^flowdev-backup-[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[0-9a-f]{8}\.fdb$`)

// ArchiveName returns a collision-resistant UTC name whose timestamp prefix
// sorts chronologically. Randomness prevents overwriting a manual backup made
// during the same instant on coarse clocks.
func ArchiveName(createdAt time.Time) (string, error) {
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate backup name: %w", err)
	}
	return fmt.Sprintf("flowdev-backup-%s-%x.fdb", createdAt.UTC().Format("20060102T150405.000000000Z"), random), nil
}

// listArchives returns only successfully named backup files, newest first. It
// deliberately ignores unrelated files and in-progress partial files.
func listArchives(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !archiveNamePattern.MatchString(entry.Name()) {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil, infoErr
		}
		if info.Mode().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names, nil
}

// pruneArchives keeps the newest keep recognized archives. Unrelated files and
// partial archives are never considered for deletion.
func pruneArchives(directory string, keep int) ([]string, error) {
	if keep < 1 {
		return nil, errors.New("backup retention must be at least one")
	}
	names, err := listArchives(directory)
	if err != nil {
		return nil, err
	}
	if len(names) <= keep {
		return nil, nil
	}
	removed := make([]string, 0, len(names)-keep)
	var firstErr error
	for _, name := range names[keep:] {
		path := filepath.Join(directory, name)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			if firstErr == nil {
				firstErr = fmt.Errorf("remove expired backup %s: %w", name, err)
			}
			continue
		}
		removed = append(removed, name)
	}
	return removed, firstErr
}
