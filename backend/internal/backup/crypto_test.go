package backup

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestArchiveEncryptionRoundTripAcrossFrameBoundaries(t *testing.T) {
	key := testKey(t)
	for _, size := range []int{0, 1, 63, 64, 65, 127, 128, 129, 1025} {
		plain := make([]byte, size)
		if _, err := rand.Read(plain); err != nil {
			t.Fatal(err)
		}
		var encrypted bytes.Buffer
		if err := encryptArchive(&encrypted, bytes.NewReader(plain), key, 64); err != nil {
			t.Fatalf("size %d encrypt: %v", size, err)
		}
		if encrypted.Len() <= len(plain) {
			t.Fatalf("size %d encryption did not add authenticated framing", size)
		}
		var decrypted bytes.Buffer
		if err := decryptArchive(&decrypted, bytes.NewReader(encrypted.Bytes()), key, 64); err != nil {
			t.Fatalf("size %d decrypt: %v", size, err)
		}
		if !bytes.Equal(decrypted.Bytes(), plain) {
			t.Fatalf("size %d plaintext mismatch", size)
		}
		// A fresh salt means even identical plaintext must never reuse ciphertext.
		second := make([]byte, len(plain))
		var another bytes.Buffer
		if err := encryptArchive(&another, bytes.NewReader(second), key, 64); err != nil {
			t.Fatal(err)
		}
		if encrypted.Len() == another.Len() && bytes.Equal(encrypted.Bytes()[:len(archiveMagic)+archiveSaltSize], another.Bytes()[:len(archiveMagic)+archiveSaltSize]) {
			t.Fatal("two archives reused the same salt")
		}
	}
}

func TestArchiveEncryptionRejectsWrongKeyAndAlteration(t *testing.T) {
	key := testKey(t)
	plain := make([]byte, 300)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	var encrypted bytes.Buffer
	if err := encryptArchive(&encrypted, bytes.NewReader(plain), key, 64); err != nil {
		t.Fatal(err)
	}
	valid := encrypted.Bytes()
	attempt := func(name string, archive []byte, candidateKey []byte) {
		t.Helper()
		var output bytes.Buffer
		err := decryptArchive(&output, bytes.NewReader(archive), candidateKey, 64)
		if !errors.Is(err, ErrInvalidArchive) && !errors.Is(err, ErrArchiveTruncated) {
			t.Fatalf("%s: expected integrity error, got %v", name, err)
		}
	}
	wrong := testKey(t)
	attempt("wrong key", valid, wrong)
	mutated := append([]byte(nil), valid...)
	mutated[len(archiveMagic)+2] ^= 0x80
	attempt("header", mutated, key)
	mutated = append([]byte(nil), valid...)
	firstFrame := len(archiveMagic) + archiveSaltSize + frameHeaderSize
	mutated[firstFrame+3] ^= 0x01
	attempt("ciphertext", mutated, key)
	mutated = append([]byte(nil), valid...)
	mutated[firstFrame-1] = 2
	attempt("flag", mutated, key)
	attempt("truncated", valid[:len(valid)-1], key)
	attempt("missing final frame", valid[:len(archiveMagic)+archiveSaltSize], key)
	attempt("trailing data", append(append([]byte(nil), valid...), 0), key)
}

func TestArchiveEncryptionRejectsReorderedFrames(t *testing.T) {
	key := testKey(t)
	plain := make([]byte, 128)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	var encrypted bytes.Buffer
	if err := encryptArchive(&encrypted, bytes.NewReader(plain), key, 64); err != nil {
		t.Fatal(err)
	}
	raw := encrypted.Bytes()
	headerSize := len(archiveMagic) + archiveSaltSize
	ciphertextSize := 64 + 16
	frameSize := frameHeaderSize + ciphertextSize
	reordered := append([]byte(nil), raw[:headerSize]...)
	reordered = append(reordered, raw[headerSize+frameSize:headerSize+2*frameSize]...)
	reordered = append(reordered, raw[headerSize:headerSize+frameSize]...)
	reordered = append(reordered, raw[headerSize+2*frameSize:]...)
	var output bytes.Buffer
	if err := decryptArchive(&output, bytes.NewReader(reordered), key, 64); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("reordered frames accepted: %v", err)
	}
}

func TestLoadKeyRequiresRegularExactKey(t *testing.T) {
	directory := t.TempDir()
	valid := filepath.Join(directory, "valid.key")
	if err := os.WriteFile(valid, testKey(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if key, err := loadKey(valid); err != nil || len(key) != keySize {
		t.Fatalf("valid key failed: %v", err)
	}
	for name, content := range map[string][]byte{"short.key": []byte("secret"), "long.key": make([]byte, keySize+1)} {
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadKey(path); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("%s: expected invalid key, got %v", name, err)
		}
	}
	if _, err := loadKey(directory); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("directory accepted as key: %v", err)
	}
}
