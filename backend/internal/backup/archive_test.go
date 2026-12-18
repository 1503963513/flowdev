package backup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type failingBackupWriter struct{}

func (failingBackupWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriteArchiveReturnsWhenDestinationFails(t *testing.T) {
	dump := bytes.Repeat([]byte("test data"), 1024)
	file := filepath.Join(t.TempDir(), "database.dump")
	if err := os.WriteFile(file, dump, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- writeArchive(failingBackupWriter{}, bytes.Repeat([]byte{1}, 32), []byte(`{}`), file, sha(dump), nil)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected destination failure")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("backup stalled after destination failure")
	}
}

func TestRestoreRejectsSourceDatabaseIdentityRegardlessOfHost(t *testing.T) {
	manifest := Manifest{SourceSystemID: "12345", SourceDatabaseOID: 42}
	if err := checkRestoreIdentity(manifest, "12345", 42); err == nil {
		t.Fatal("accepted archive's source database")
	}
	if err := checkRestoreIdentity(Manifest{}, "12345", 42); err == nil {
		t.Fatal("accepted archive without source identity")
	}
	if err := checkRestoreIdentity(manifest, "12345", 43); err != nil {
		t.Fatalf("rejected separate database: %v", err)
	}
}

func buildTestArchive(t *testing.T, key []byte, dump []byte, images map[string][]byte, mutate func(*Manifest)) []byte {
	t.Helper()
	manifest := Manifest{FormatVersion: manifestFormatVersion, CreatedAt: time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC), Database: Artifact{Path: databaseArchivePath, Size: int64(len(dump)), SHA256: sha(dump)}}
	for name, data := range images {
		manifest.Images = append(manifest.Images, Artifact{Path: "images/" + name, Size: int64(len(data)), SHA256: sha(data)})
	}
	if mutate != nil {
		mutate(&manifest)
	}
	manifestData, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var plain bytes.Buffer
	archive := tar.NewWriter(&plain)
	for _, entry := range []struct {
		name string
		data []byte
	}{{manifestArchivePath, manifestData}, {databaseArchivePath, dump}} {
		if err := writeTarBytes(archive, entry.name, entry.data); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range images {
		if err := writeTarBytes(archive, "images/"+name, data); err != nil {
			t.Fatal(err)
		}
	}
	if err = archive.Close(); err != nil {
		t.Fatal(err)
	}
	var encrypted bytes.Buffer
	if err = encryptArchive(&encrypted, &plain, key, 128); err != nil {
		t.Fatal(err)
	}
	return encrypted.Bytes()
}

func writeTestArchive(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "backup.fdb")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInspectArchiveAuthenticatesAndExtractsValidatedFiles(t *testing.T) {
	key := testKey(t)
	dump := []byte("PGDMP test database dump bytes")
	images := map[string][]byte{"2026/12/18/first.png": []byte("first image payload"), "2026/12/18/second.jpg": []byte("second image payload")}
	path := writeTestArchive(t, buildTestArchive(t, key, dump, images, nil))
	manifest, err := VerifyArchive(path, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Images) != 2 || manifest.Database.SHA256 != sha(dump) {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	destination := filepath.Join(t.TempDir(), "restore")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = inspectArchive(path, key, destination); err != nil {
		t.Fatal(err)
	}
	for name, want := range images {
		got, readErr := os.ReadFile(filepath.Join(destination, "images", filepath.FromSlash(name)))
		if readErr != nil || !bytes.Equal(got, want) {
			t.Fatalf("extracted image %s mismatch: %v", name, readErr)
		}
	}
	if got, readErr := os.ReadFile(filepath.Join(destination, databaseArchivePath)); readErr != nil || !bytes.Equal(got, dump) {
		t.Fatalf("extracted dump mismatch: %v", readErr)
	}
	if _, err = inspectArchive(path, testKey(t), destination); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("wrong key accepted: %v", err)
	}
}

func TestInspectArchiveRejectsMismatchedChecksumsAndUnsafeManifestPaths(t *testing.T) {
	key := testKey(t)
	dump := []byte("database dump")
	t.Run("checksum mismatch", func(t *testing.T) {
		archive := buildTestArchive(t, key, dump, nil, func(manifest *Manifest) { manifest.Database.SHA256 = string(bytes.Repeat([]byte{'a'}, 64)) })
		if _, err := VerifyArchive(writeTestArchive(t, archive), key); err == nil {
			t.Fatal("manifest checksum mismatch accepted")
		}
	})
	t.Run("traversal path", func(t *testing.T) {
		archive := buildTestArchive(t, key, dump, nil, func(manifest *Manifest) {
			manifest.Images = []Artifact{{Path: "images/../../escape.png", Size: 1, SHA256: sha([]byte("x"))}}
		})
		destination := filepath.Join(t.TempDir(), "restore")
		if err := os.Mkdir(destination, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := inspectArchive(writeTestArchive(t, archive), key, destination); err == nil {
			t.Fatal("traversal manifest accepted")
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(destination), "escape.png")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("traversal wrote outside staging: %v", err)
		}
	})
	t.Run("duplicate artifact", func(t *testing.T) {
		archive := buildTestArchive(t, key, dump, nil, func(manifest *Manifest) {
			manifest.Images = []Artifact{manifest.Database}
		})
		if _, err := VerifyArchive(writeTestArchive(t, archive), key); err == nil {
			t.Fatal("duplicate artifact accepted")
		}
	})
	t.Run("unsupported version", func(t *testing.T) {
		archive := buildTestArchive(t, key, dump, nil, func(manifest *Manifest) { manifest.FormatVersion = 99 })
		if _, err := VerifyArchive(writeTestArchive(t, archive), key); err == nil {
			t.Fatal("future archive version accepted")
		}
	})
}

func TestInspectArchiveRejectsMissingAndUnexpectedEntries(t *testing.T) {
	key := testKey(t)
	dump := []byte("database dump")
	image := []byte("image")
	manifest := Manifest{FormatVersion: manifestFormatVersion, CreatedAt: time.Now().UTC(), Database: Artifact{Path: databaseArchivePath, Size: int64(len(dump)), SHA256: sha(dump)}, Images: []Artifact{{Path: "images/2026/12/18/one.png", Size: int64(len(image)), SHA256: sha(image)}}}
	manifestData, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for name, extra := range map[string]bool{"missing image": false, "unexpected entry": true} {
		t.Run(name, func(t *testing.T) {
			var plain bytes.Buffer
			archive := tar.NewWriter(&plain)
			if err = writeTarBytes(archive, manifestArchivePath, manifestData); err != nil {
				t.Fatal(err)
			}
			if err = writeTarBytes(archive, databaseArchivePath, dump); err != nil {
				t.Fatal(err)
			}
			if extra {
				if err = writeTarBytes(archive, "unrelated.txt", []byte("no")); err != nil {
					t.Fatal(err)
				}
			}
			if err = archive.Close(); err != nil {
				t.Fatal(err)
			}
			var encrypted bytes.Buffer
			if err = encryptArchive(&encrypted, &plain, key, 128); err != nil {
				t.Fatal(err)
			}
			if _, err = VerifyArchive(writeTestArchive(t, encrypted.Bytes()), key); err == nil {
				t.Fatal("invalid archive entry set accepted")
			}
		})
	}
}
