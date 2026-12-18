package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"flowdev/backend/internal/maintenance"
	_ "github.com/jackc/pgx/v5/stdlib"
)

const (
	manifestFormatVersion = 1
	manifestArchivePath   = "manifest.json"
	databaseArchivePath   = "database.dump"
	maxManifestBytes      = 16 << 20
	maxBackupImages       = 10_000_000
)

type Artifact struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	FormatVersion     int        `json:"format_version"`
	CreatedAt         time.Time  `json:"created_at"`
	SourceSystemID    string     `json:"source_system_id"`
	SourceDatabaseOID int64      `json:"source_database_oid"`
	Database          Artifact   `json:"database"`
	Images            []Artifact `json:"images"`
}

type Result struct {
	Archive    string
	CreatedAt  time.Time
	Size       int64
	ImageCount int
	Pruned     []string
}

type sourceImage struct {
	storagePath string
	absolute    string
	size        int64
	sha256      string
}

// RunOnce performs a manual or scheduled backup. Failures are reported to every
// active system administrator as a durable system message when the database is
// reachable; the returned error is always non-nil on failure for CLI exit status.
func RunOnce(ctx context.Context, cfg Config) (Result, error) {
	result, err := runOnce(ctx, cfg)
	if err != nil {
		notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		notificationErr := ReportBackupFailure(notifyCtx, cfg, err)
		cancel()
		if notificationErr != nil {
			err = errors.Join(err, fmt.Errorf("notify administrators of backup failure: %w", notificationErr))
		}
		log.Printf("backup state: FAILED error=%s", summarizeError(err))
		return Result{}, err
	}
	log.Printf("backup state: succeeded archive=%s size_bytes=%d images=%d pruned=%d", result.Archive, result.Size, result.ImageCount, len(result.Pruned))
	return result, nil
}

func randomToken(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func runOnce(ctx context.Context, cfg Config) (Result, error) {
	key, err := loadKey(cfg.KeyFile)
	if err != nil {
		return Result{}, err
	}
	if err = os.MkdirAll(cfg.BackupDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("create backup directory: %w", err)
	}
	if err = os.MkdirAll(cfg.StagingDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("create backup staging directory: %w", err)
	}
	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return Result{}, fmt.Errorf("open database for backup: %w", err)
	}
	defer db.Close()
	if err = db.PingContext(ctx); err != nil {
		return Result{}, fmt.Errorf("connect database for backup: %w", err)
	}
	lockConn, err := db.Conn(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("reserve maintenance lock connection: %w", err)
	}
	defer lockConn.Close()
	// Wait for an in-progress cleanup, then keep cleanup out until the snapshot
	// transaction has ended and every referenced image has been archived.
	if _, err = lockConn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, maintenance.LockKey); err != nil {
		return Result{}, fmt.Errorf("acquire backup maintenance lock: %w", err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = lockConn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock($1)`, maintenance.LockKey)
		cancel()
	}()
	if err = removeStaleDumps(cfg.StagingDir); err != nil {
		return Result{}, err
	}

	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Result{}, fmt.Errorf("begin backup snapshot: %w", err)
	}
	defer tx.Rollback()
	var snapshot string
	if err = tx.QueryRowContext(ctx, `SELECT pg_export_snapshot()`).Scan(&snapshot); err != nil {
		return Result{}, fmt.Errorf("export consistent database snapshot: %w", err)
	}
	startedAt := time.Now().UTC()
	var sourceSystemID string
	var sourceDatabaseOID int64
	if err = tx.QueryRowContext(ctx, `SELECT (pg_control_system()).system_identifier::text, oid::bigint FROM pg_database WHERE datname=current_database()`).Scan(&sourceSystemID, &sourceDatabaseOID); err != nil {
		return Result{}, fmt.Errorf("identify source database: %w", err)
	}
	images, err := collectSnapshotImages(ctx, tx, cfg.ImageDir)
	if err != nil {
		return Result{}, err
	}
	dumpFile, err := os.CreateTemp(cfg.StagingDir, ".database-*.dump")
	if err != nil {
		return Result{}, fmt.Errorf("create staged database dump: %w", err)
	}
	dumpPath := dumpFile.Name()
	if err = dumpFile.Close(); err != nil {
		_ = os.Remove(dumpPath)
		return Result{}, fmt.Errorf("prepare staged database dump: %w", err)
	}
	defer os.Remove(dumpPath)
	// pg_dump runs inside the exported repeatable-read snapshot while the
	// exporting transaction and maintenance lock both remain open.
	if err = runPgDump(ctx, cfg, snapshot, dumpPath); err != nil {
		return Result{}, err
	}
	databaseHash, databaseSize, err := hashFile(dumpPath)
	if err != nil {
		return Result{}, fmt.Errorf("hash database dump: %w", err)
	}
	if databaseSize == 0 {
		return Result{}, errors.New("database dump is empty")
	}
	manifest := Manifest{
		FormatVersion:     manifestFormatVersion,
		CreatedAt:         startedAt,
		SourceSystemID:    sourceSystemID,
		SourceDatabaseOID: sourceDatabaseOID,
		Database:          Artifact{Path: databaseArchivePath, Size: databaseSize, SHA256: databaseHash},
		Images:            make([]Artifact, 0, len(images)),
	}
	for _, image := range images {
		manifest.Images = append(manifest.Images, Artifact{Path: "images/" + image.storagePath, Size: image.size, SHA256: image.sha256})
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Result{}, fmt.Errorf("encode backup manifest: %w", err)
	}
	archiveName, err := ArchiveName(startedAt)
	if err != nil {
		return Result{}, err
	}
	finalPath := filepath.Join(cfg.BackupDir, archiveName)
	partialToken, err := randomToken(8)
	if err != nil {
		return Result{}, fmt.Errorf("generate partial backup name: %w", err)
	}
	partialPath := filepath.Join(cfg.BackupDir, ".flowdev-backup-"+partialToken+".partial")
	output, err := os.OpenFile(partialPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Result{}, fmt.Errorf("create encrypted backup output: %w", err)
	}
	published := false
	defer func() {
		_ = output.Close()
		if !published {
			_ = os.Remove(partialPath)
		}
	}()
	if err = writeArchive(output, key, manifestBytes, dumpPath, databaseHash, images); err != nil {
		return Result{}, err
	}
	if err = output.Sync(); err != nil {
		return Result{}, fmt.Errorf("sync encrypted backup: %w", err)
	}
	if err = output.Close(); err != nil {
		return Result{}, fmt.Errorf("close encrypted backup: %w", err)
	}
	if err = os.Rename(partialPath, finalPath); err != nil {
		return Result{}, fmt.Errorf("publish encrypted backup: %w", err)
	}
	published = true
	info, err := os.Stat(finalPath)
	if err != nil {
		return Result{}, fmt.Errorf("inspect published backup: %w", err)
	}
	pruned, pruneErr := pruneArchives(cfg.BackupDir, cfg.Retention)
	result := Result{Archive: finalPath, CreatedAt: startedAt, Size: info.Size(), ImageCount: len(images), Pruned: pruned}
	if pruneErr != nil {
		// The new backup is already durable. Report retention cleanup separately
		// without disguising the successful backup as a failed snapshot.
		return result, fmt.Errorf("backup published but retention cleanup failed: %w", pruneErr)
	}
	return result, nil
}

func collectSnapshotImages(ctx context.Context, tx *sql.Tx, imageDir string) ([]sourceImage, error) {
	rows, err := tx.QueryContext(ctx, `SELECT storage_path,byte_size FROM images WHERE deleted_at IS NULL AND detached_at IS NULL ORDER BY storage_path`)
	if err != nil {
		return nil, fmt.Errorf("list referenced images in snapshot: %w", err)
	}
	defer rows.Close()
	images := make([]sourceImage, 0)
	for rows.Next() {
		var stored string
		var expectedSize int64
		if err = rows.Scan(&stored, &expectedSize); err != nil {
			return nil, fmt.Errorf("read referenced image metadata: %w", err)
		}
		absolute, pathErr := safeImagePath(imageDir, stored)
		if pathErr != nil {
			return nil, fmt.Errorf("referenced image path is unsafe: %w", pathErr)
		}
		info, statErr := os.Lstat(absolute)
		if statErr != nil {
			return nil, fmt.Errorf("referenced image %s is unavailable: %w", stored, statErr)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("referenced image %s is not a regular file", stored)
		}
		if expectedSize <= 0 || info.Size() != expectedSize {
			return nil, fmt.Errorf("referenced image %s size does not match database metadata", stored)
		}
		digest, _, hashErr := hashFile(absolute)
		if hashErr != nil {
			return nil, fmt.Errorf("hash referenced image %s: %w", stored, hashErr)
		}
		if len(images) >= maxBackupImages {
			return nil, errors.New("referenced image count exceeds backup safety limit")
		}
		images = append(images, sourceImage{storagePath: stored, absolute: absolute, size: expectedSize, sha256: digest})
		if err = ctx.Err(); err != nil {
			return nil, err
		}
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate referenced images: %w", err)
	}
	return images, nil
}

func safeImagePath(imageDir, stored string) (string, error) {
	if stored == "" || strings.ContainsRune(stored, '\x00') || strings.Contains(stored, "\\") || path.IsAbs(stored) || path.Clean(stored) != stored || stored == "." || stored == ".." || strings.HasPrefix(stored, "../") {
		return "", errors.New("invalid stored image path")
	}
	root, err := filepath.Abs(imageDir)
	if err != nil {
		return "", err
	}
	absolute := filepath.Join(root, filepath.FromSlash(stored))
	if !pathWithin(absolute, root) || absolute == root {
		return "", errors.New("stored image path escapes image directory")
	}
	return absolute, nil
}

func hashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

type limitedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	original := len(data)
	if b.limit <= 0 {
		return original, nil
	}
	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if len(data) > remaining {
			_, _ = b.buffer.Write(data[:remaining])
		} else {
			_, _ = b.buffer.Write(data)
		}
	}
	return original, nil
}

func runPgDump(ctx context.Context, cfg Config, snapshot, destination string) error {
	args := []string{
		"--format=custom",
		"--compress=6",
		"--no-owner",
		"--no-privileges",
		"--lock-wait-timeout=30000",
		"--snapshot=" + snapshot,
		"--file=" + destination,
		"--dbname=" + cfg.DatabaseURL,
	}
	command := exec.CommandContext(ctx, cfg.PgDump, args...)
	command.Env = append(os.Environ(), "PGCONNECT_TIMEOUT=15")
	output := &limitedBuffer{limit: 8192}
	command.Stdout = output
	command.Stderr = output
	if err := command.Run(); err != nil {
		detail := strings.TrimSpace(output.buffer.String())
		if cfg.DatabaseURL != "" {
			detail = strings.ReplaceAll(detail, cfg.DatabaseURL, "[database-url]")
		}
		if detail != "" {
			return fmt.Errorf("pg_dump failed: %w: %s", err, detail)
		}
		return fmt.Errorf("pg_dump failed: %w", err)
	}
	return nil
}

// writeArchive streams tar records through the archive encryptor without ever
// writing a plaintext tar to persistent backup storage.
func writeArchive(output io.Writer, key, manifestBytes []byte, dumpPath, expectedDatabaseHash string, images []sourceImage) error {
	reader, writer := io.Pipe()
	encryptionErrors := make(chan error, 1)
	go func() {
		err := encryptArchive(output, reader, key, backupChunkSize)
		_ = reader.CloseWithError(err)
		encryptionErrors <- err
	}()
	tarErr := func() error {
		archive := tar.NewWriter(writer)
		if err := writeTarBytes(archive, manifestArchivePath, manifestBytes); err != nil {
			return err
		}
		if err := writeTarFile(archive, databaseArchivePath, dumpPath, expectedDatabaseHash); err != nil {
			return err
		}
		for _, image := range images {
			if err := writeTarFile(archive, "images/"+image.storagePath, image.absolute, image.sha256); err != nil {
				return err
			}
		}
		return archive.Close()
	}()
	if tarErr != nil {
		_ = writer.CloseWithError(tarErr)
	} else {
		_ = writer.Close()
	}
	encryptErr := <-encryptionErrors
	if encryptErr != nil {
		if tarErr != nil && !errors.Is(encryptErr, tarErr) {
			return errors.Join(tarErr, encryptErr)
		}
		return fmt.Errorf("encrypt backup: %w", encryptErr)
	}
	return tarErr
}

func writeTarHeader(archive *tar.Writer, name string, size int64, modified time.Time) error {
	return archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size, ModTime: modified, Typeflag: tar.TypeReg, Format: tar.FormatPAX})
}

func writeTarBytes(archive *tar.Writer, name string, data []byte) error {
	if err := writeTarHeader(archive, name, int64(len(data)), time.Unix(0, 0).UTC()); err != nil {
		return fmt.Errorf("write %s header: %w", name, err)
	}
	if _, err := archive.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

func writeTarFile(archive *tar.Writer, name, sourcePath, expectedHash string) error {
	file, err := os.Open(sourcePath)
	if err != nil {
		return fmt.Errorf("open %s for backup: %w", name, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("inspect %s for backup: %w", name, err)
	}
	if !info.Mode().IsRegular() || info.Size() < 0 {
		return fmt.Errorf("backup entry %s is not a regular file", name)
	}
	if err = writeTarHeader(archive, name, info.Size(), info.ModTime().UTC()); err != nil {
		return fmt.Errorf("write %s header: %w", name, err)
	}
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(archive, hash), file)
	if err != nil {
		return fmt.Errorf("archive %s: %w", name, err)
	}
	if written != info.Size() || hex.EncodeToString(hash.Sum(nil)) != expectedHash {
		return fmt.Errorf("file %s changed while backup was being archived", name)
	}
	return nil
}

func validateArtifactPath(name string, image bool) error {
	if !image {
		if name != databaseArchivePath {
			return errors.New("unexpected database artifact path")
		}
		return nil
	}
	if !strings.HasPrefix(name, "images/") {
		return errors.New("unexpected image artifact path")
	}
	stored := strings.TrimPrefix(name, "images/")
	if _, err := safeImagePath(".", stored); err != nil {
		return err
	}
	return nil
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validateManifest(manifest Manifest) (map[string]Artifact, error) {
	expected := make(map[string]Artifact, len(manifest.Images)+1)
	if manifest.FormatVersion != manifestFormatVersion {
		return nil, fmt.Errorf("unsupported backup format version %d", manifest.FormatVersion)
	}
	if manifest.CreatedAt.IsZero() {
		return nil, errors.New("backup manifest has no creation time")
	}
	if manifest.Database.Size <= 0 || !validDigest(manifest.Database.SHA256) || validateArtifactPath(manifest.Database.Path, false) != nil {
		return nil, errors.New("backup manifest has invalid database metadata")
	}
	expected[manifest.Database.Path] = manifest.Database
	if len(manifest.Images) > maxBackupImages {
		return nil, errors.New("backup manifest lists too many images")
	}
	for _, artifact := range manifest.Images {
		if artifact.Size <= 0 || !validDigest(artifact.SHA256) || validateArtifactPath(artifact.Path, true) != nil {
			return nil, errors.New("backup manifest has invalid image metadata")
		}
		if _, exists := expected[artifact.Path]; exists {
			return nil, errors.New("backup manifest contains duplicate entries")
		}
		expected[artifact.Path] = artifact
	}
	return expected, nil
}

// inspectArchive authenticates the encrypted stream and verifies every tar entry.
// When destination is non-empty it also extracts validated files into that new
// directory for the manual restore command.
func inspectArchive(archivePath string, key []byte, destination string) (Manifest, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return Manifest{}, fmt.Errorf("open backup archive: %w", err)
	}
	defer file.Close()
	reader, writer := io.Pipe()
	decryptionErrors := make(chan error, 1)
	go func() {
		decryptionErrors <- decryptArchive(writer, file, key, backupChunkSize)
		_ = writer.Close()
	}()
	success := false
	defer func() {
		if !success {
			_ = reader.Close()
		}
	}()
	tarReader := tar.NewReader(reader)
	manifestHeader, err := tarReader.Next()
	if err != nil {
		_ = reader.Close()
		decryptErr := <-decryptionErrors
		if decryptErr != nil {
			return Manifest{}, fmt.Errorf("decrypt backup: %w", decryptErr)
		}
		return Manifest{}, errors.New("backup archive is empty")
	}
	if manifestHeader.Name != manifestArchivePath || manifestHeader.Typeflag != tar.TypeReg || manifestHeader.Size < 0 || manifestHeader.Size > maxManifestBytes {
		_ = reader.Close()
		<-decryptionErrors
		return Manifest{}, errors.New("backup manifest is missing or invalid")
	}
	manifestData, err := io.ReadAll(io.LimitReader(tarReader, maxManifestBytes+1))
	if err != nil {
		_ = reader.Close()
		decryptErr := <-decryptionErrors
		if decryptErr != nil {
			return Manifest{}, fmt.Errorf("decrypt backup: %w", decryptErr)
		}
		return Manifest{}, fmt.Errorf("read backup manifest: %w", err)
	}
	if len(manifestData) > maxManifestBytes {
		_ = reader.Close()
		<-decryptionErrors
		return Manifest{}, errors.New("backup manifest is too large")
	}
	var manifest Manifest
	if err = json.Unmarshal(manifestData, &manifest); err != nil {
		_ = reader.Close()
		<-decryptionErrors
		return Manifest{}, errors.New("backup manifest cannot be decoded")
	}
	expected, err := validateManifest(manifest)
	if err != nil {
		_ = reader.Close()
		<-decryptionErrors
		return Manifest{}, err
	}
	seen := make(map[string]bool, len(expected))
	for {
		header, nextErr := tarReader.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			_ = reader.Close()
			decryptErr := <-decryptionErrors
			if decryptErr != nil {
				return Manifest{}, fmt.Errorf("decrypt backup: %w", decryptErr)
			}
			return Manifest{}, fmt.Errorf("read backup archive: %w", nextErr)
		}
		artifact, known := expected[header.Name]
		if !known || seen[header.Name] || header.Typeflag != tar.TypeReg || header.Size != artifact.Size {
			_ = reader.Close()
			<-decryptionErrors
			return Manifest{}, fmt.Errorf("backup archive has unexpected entry %q", header.Name)
		}
		seen[header.Name] = true
		hash := sha256.New()
		var sink io.Writer = hash
		var extracted *os.File
		if destination != "" {
			target := filepath.Join(destination, filepath.FromSlash(header.Name))
			if !pathWithin(target, destination) || target == destination {
				_ = reader.Close()
				<-decryptionErrors
				return Manifest{}, errors.New("backup entry escapes restore directory")
			}
			if err = os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				_ = reader.Close()
				<-decryptionErrors
				return Manifest{}, fmt.Errorf("create restore staging directory: %w", err)
			}
			extracted, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				_ = reader.Close()
				<-decryptionErrors
				return Manifest{}, fmt.Errorf("create restore staging file: %w", err)
			}
			sink = io.MultiWriter(hash, extracted)
		}
		written, copyErr := io.Copy(sink, tarReader)
		if extracted != nil {
			if syncErr := extracted.Sync(); copyErr == nil {
				copyErr = syncErr
			}
			if closeErr := extracted.Close(); copyErr == nil {
				copyErr = closeErr
			}
		}
		if copyErr != nil {
			_ = reader.Close()
			decryptErr := <-decryptionErrors
			if decryptErr != nil {
				return Manifest{}, fmt.Errorf("decrypt backup: %w", decryptErr)
			}
			return Manifest{}, fmt.Errorf("verify backup entry %s: %w", header.Name, copyErr)
		}
		if written != artifact.Size || hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 {
			_ = reader.Close()
			<-decryptionErrors
			return Manifest{}, fmt.Errorf("backup entry %s failed integrity verification", header.Name)
		}
	}
	if len(seen) != len(expected) {
		return Manifest{}, errors.New("backup archive is missing required files")
	}
	decryptErr := <-decryptionErrors
	if decryptErr != nil {
		return Manifest{}, fmt.Errorf("decrypt backup: %w", decryptErr)
	}
	success = true
	return manifest, nil
}

// VerifyArchive checks encryption, frame ordering, manifest and every file hash
// without writing plaintext to disk.
func VerifyArchive(archivePath string, key []byte) (Manifest, error) {
	return inspectArchive(archivePath, key, "")
}

// ReportBackupFailure records a durable system.backup_failed message for every
// currently active system administrator. It is intentionally idempotent only in
// the sense that each failed run is a separate incident. If the database cannot
// be reached the caller still has the FAILED log and non-zero exit status.
func ReportBackupFailure(ctx context.Context, cfg Config, _ error) error {
	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	body := "最近一次备份失败，请检查备份服务日志、独立备份存储、加密密钥和数据库连接。在下次成功备份前请勿删除现有备份。"
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO notifications(user_id,kind,title,body)
		SELECT id,'system.backup_failed','FlowDev 备份失败',$1 FROM users WHERE active AND is_system_admin`, body)
	if err != nil {
		return err
	}
	if _, err = result.RowsAffected(); err != nil {
		return err
	}
	return tx.Commit()
}

func summarizeError(err error) string {
	if err == nil {
		return ""
	}
	return truncateRunes(strings.Join(strings.Fields(err.Error()), " "), 500)
}

// truncateRunes bounds log and notification text without splitting a UTF-8
// code point, which could otherwise make PostgreSQL reject an alert body when a
// source path or diagnostic contains Chinese text.
func truncateRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(strings.ToValidUTF8(text, "?"))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "?"
}

// ListArchiveFiles exposes the retention-visible archives for the operator CLI.
func ListArchiveFiles(directory string) ([]string, error) { return listArchives(directory) }

// removeStaleDumps clears plaintext pg_dump staging files left by a previous
// hard-killed process. Callers must own the maintenance lock so no active
// backup's temporary file can be removed.
func removeStaleDumps(directory string) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspect backup staging directory: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), ".database-") || !strings.HasSuffix(entry.Name(), ".dump") {
			continue
		}
		if err = os.Remove(filepath.Join(directory, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, fmt.Errorf("remove stale plaintext staging file %s: %w", entry.Name(), err))
		}
	}
	return errors.Join(failures...)
}

// CleanupStaging is called once by the daemon at startup. It only removes stale
// staging dumps while holding the maintenance lock, so a concurrently running
// manual backup is never disturbed. If another maintenance operation holds the
// lock it skips cleanup; a later backup cleans its own stale files under lock.
func CleanupStaging(ctx context.Context, cfg Config) error {
	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.PingContext(ctx); err != nil {
		return err
	}
	lockConn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer lockConn.Close()
	var locked bool
	if err = lockConn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, maintenance.LockKey).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = lockConn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock($1)`, maintenance.LockKey)
		cancel()
	}()
	return removeStaleDumps(cfg.StagingDir)
}
