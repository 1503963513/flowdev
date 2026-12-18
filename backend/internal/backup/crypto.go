package backup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	keySize         = 32
	archiveSaltSize = 32
	frameHeaderSize = 5
	backupChunkSize = 1 << 20
)

var (
	archiveMagic        = [8]byte{'F', 'L', 'O', 'W', 'B', 'A', 'K', 1}
	ErrInvalidKey       = errors.New("backup encryption key must contain exactly 32 raw bytes")
	ErrInvalidArchive   = errors.New("encrypted backup is invalid or has been altered")
	ErrArchiveTruncated = errors.New("encrypted backup is truncated")
)

// loadKey loads the dedicated raw binary encryption key. The key stays outside
// backup storage and is never written into the archive or logs.
func loadKey(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open backup encryption key: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect backup encryption key: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != keySize {
		return nil, ErrInvalidKey
	}
	key := make([]byte, keySize)
	if _, err = io.ReadFull(file, key); err != nil {
		return nil, ErrInvalidKey
	}
	return key, nil
}

// LoadKey reads the configured raw 32-byte encryption key for archive verification.
func LoadKey(cfg Config) ([]byte, error) { return loadKey(cfg.KeyFile) }

// ValidateKey fails fast when the daemon cannot access a correctly sized key.
func ValidateKey(cfg Config) error {
	_, err := loadKey(cfg.KeyFile)
	return err
}

func deriveArchiveKey(masterKey, header []byte) ([]byte, error) {
	mac := hmac.New(sha256.New, masterKey)
	_, _ = mac.Write([]byte("flowdev-backup-key-v1\x00"))
	_, _ = mac.Write(header)
	return mac.Sum(nil), nil
}

func archiveAEAD(key, header []byte) (cipher.AEAD, error) {
	derived, err := deriveArchiveKey(key, header)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func archiveFrameParts(header []byte, counter uint64, final bool) (nonce, additional []byte) {
	nonce = make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[4:], counter)
	additional = make([]byte, len(header)+9)
	copy(additional, header)
	binary.BigEndian.PutUint64(additional[len(header):len(header)+8], counter)
	if final {
		additional[len(additional)-1] = 1
	}
	return nonce, additional
}

// encryptArchive writes a salted AES-256-GCM archive in independently authenticated
// frames. A fresh salt per archive derives a unique subkey; the header, counter,
// final-frame marker, and every frame are authenticated.
func encryptArchive(dst io.Writer, src io.Reader, masterKey []byte, chunkSize int) error {
	if len(masterKey) != keySize {
		return ErrInvalidKey
	}
	if chunkSize <= 0 || chunkSize > backupChunkSize {
		chunkSize = backupChunkSize
	}
	header := make([]byte, len(archiveMagic)+archiveSaltSize)
	copy(header, archiveMagic[:])
	if _, err := rand.Read(header[len(archiveMagic):]); err != nil {
		return fmt.Errorf("generate backup salt: %w", err)
	}
	aead, err := archiveAEAD(masterKey, header)
	if err != nil {
		return err
	}
	if _, err = dst.Write(header); err != nil {
		return err
	}
	buffer := make([]byte, chunkSize)
	current := buffer
	n, readErr := io.ReadFull(src, current)
	if readErr == io.EOF {
		return writeEncryptedFrame(dst, aead, header, 0, nil, true)
	}
	if readErr != nil && readErr != io.ErrUnexpectedEOF {
		return readErr
	}
	current = current[:n]
	if readErr == io.ErrUnexpectedEOF {
		return writeEncryptedFrame(dst, aead, header, 0, current, true)
	}
	counter := uint64(0)
	for {
		next := make([]byte, chunkSize)
		nextN, nextErr := io.ReadFull(src, next)
		switch nextErr {
		case io.EOF:
			return writeEncryptedFrame(dst, aead, header, counter, current, true)
		case io.ErrUnexpectedEOF:
			if err := writeEncryptedFrame(dst, aead, header, counter, current, false); err != nil {
				return err
			}
			counter++
			return writeEncryptedFrame(dst, aead, header, counter, next[:nextN], true)
		case nil:
			if err := writeEncryptedFrame(dst, aead, header, counter, current, false); err != nil {
				return err
			}
			counter++
			current = next[:nextN]
		default:
			return nextErr
		}
	}
}

func writeEncryptedFrame(dst io.Writer, aead cipher.AEAD, header []byte, counter uint64, plaintext []byte, final bool) error {
	nonce, additional := archiveFrameParts(header, counter, final)
	ciphertextLength := len(plaintext) + aead.Overhead()
	if ciphertextLength > int(^uint32(0)) {
		return errors.New("backup frame is too large")
	}
	frame := make([]byte, frameHeaderSize+ciphertextLength)
	binary.BigEndian.PutUint32(frame[:4], uint32(ciphertextLength))
	if final {
		frame[4] = 1
	}
	aead.Seal(frame[frameHeaderSize:frameHeaderSize], nonce, plaintext, additional)
	_, err := dst.Write(frame)
	return err
}

// decryptArchive authenticates every frame before writing its plaintext. It
// rejects a wrong key, reordered or modified frames, truncation, and trailing data.
func decryptArchive(dst io.Writer, src io.Reader, masterKey []byte, chunkSize int) error {
	if len(masterKey) != keySize {
		return ErrInvalidKey
	}
	if chunkSize <= 0 || chunkSize > backupChunkSize {
		chunkSize = backupChunkSize
	}
	header := make([]byte, len(archiveMagic)+archiveSaltSize)
	if _, err := io.ReadFull(src, header); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return ErrArchiveTruncated
		}
		return err
	}
	for index, value := range archiveMagic {
		if header[index] != value {
			return ErrInvalidArchive
		}
	}
	aead, err := archiveAEAD(masterKey, header)
	if err != nil {
		return err
	}
	for counter := uint64(0); ; counter++ {
		if counter == ^uint64(0) {
			return ErrInvalidArchive
		}
		var frameHeader [frameHeaderSize]byte
		if _, err = io.ReadFull(src, frameHeader[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return ErrArchiveTruncated
			}
			return err
		}
		ciphertextLength := int(binary.BigEndian.Uint32(frameHeader[:4]))
		if ciphertextLength < aead.Overhead() || ciphertextLength > chunkSize+aead.Overhead() {
			return ErrInvalidArchive
		}
		flag := frameHeader[4]
		if flag > 1 {
			return ErrInvalidArchive
		}
		ciphertext := make([]byte, ciphertextLength)
		if _, err = io.ReadFull(src, ciphertext); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return ErrArchiveTruncated
			}
			return err
		}
		nonce, additional := archiveFrameParts(header, counter, flag == 1)
		plaintext, openErr := aead.Open(nil, nonce, ciphertext, additional)
		if openErr != nil {
			// A truncated frame can still have a complete length and ciphertext
			// only when the final frame is missing, which is caught above.
			return ErrInvalidArchive
		}
		if len(plaintext) > 0 {
			if _, err = dst.Write(plaintext); err != nil {
				return err
			}
		}
		if flag == 1 {
			var trailing [1]byte
			n, readErr := src.Read(trailing[:])
			if n != 0 || (readErr != io.EOF && readErr != nil) {
				return ErrInvalidArchive
			}
			if readErr == nil {
				return ErrInvalidArchive
			}
			return nil
		}
	}
}
