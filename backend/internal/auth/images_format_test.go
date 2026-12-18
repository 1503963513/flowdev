package auth

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 220, G: 50, B: 40, A: 255})
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func testGIF(t *testing.T) []byte {
	t.Helper()
	palette := color.Palette{color.Black, color.White}
	img := image.NewPaletted(image.Rect(0, 0, 2, 2), palette)
	var out bytes.Buffer
	if err := gif.Encode(&out, img, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func testWebP() []byte {
	payload := make([]byte, 5)
	payload[0] = 0x2f
	// width=1, height=1, alpha=0, version=0
	binary.LittleEndian.PutUint32(payload[1:], 0)
	chunk := append([]byte("VP8L"), make([]byte, 4)...)
	binary.LittleEndian.PutUint32(chunk[4:], uint32(len(payload)))
	chunk = append(chunk, payload...)
	chunk = append(chunk, 0) // RIFF chunks are word aligned.
	out := append([]byte("RIFF"), make([]byte, 4)...)
	binary.LittleEndian.PutUint32(out[4:], uint32(4+len(chunk)))
	out = append(out, []byte("WEBP")...)
	out = append(out, chunk...)
	return out
}

func TestImageFormatDetectionAndFilenameSanitization(t *testing.T) {
	samples := []struct {
		name string
		data []byte
		mime string
		ext  string
	}{
		{name: "PNG", data: testPNG(t), mime: "image/png", ext: ".png"},
		{name: "JPEG", data: testJPEG(t), mime: "image/jpeg", ext: ".jpg"},
		{name: "GIF", data: testGIF(t), mime: "image/gif", ext: ".gif"},
		{name: "WebP", data: testWebP(), mime: "image/webp", ext: ".webp"},
	}
	for _, sample := range samples {
		t.Run(sample.name, func(t *testing.T) {
			mimeType, ext, ok := detectAllowedImage(sample.data)
			if !ok || mimeType != sample.mime || ext != sample.ext {
				t.Fatalf("detect=%q %q %v", mimeType, ext, ok)
			}
		})
	}
	if _, _, ok := detectAllowedImage([]byte("<html>not an image</html>")); ok {
		t.Fatal("HTML was detected as an image")
	}
	name := normalizeImageFilename("C:\\Users\\alice\\Desktop\\..\\微信截图\x00.png", "image/png")
	if name != "微信截图.png" || strings.ContainsAny(name, "\\/\x00") {
		t.Fatalf("unexpected normalized filename %q", name)
	}
	if fallback := normalizeImageFilename("   ", "image/jpeg"); fallback != "image.jpg" {
		t.Fatalf("fallback filename %q", fallback)
	}
}

func TestLoadImageConfigFromEnvironment(t *testing.T) {
	t.Setenv("IMAGE_STORAGE_DIR", t.TempDir())
	t.Setenv("IMAGE_MAX_BYTES", "12345")
	t.Setenv("IMAGE_MAX_PER_UPLOAD", "4")
	t.Setenv("IMAGE_MAX_PER_TASK", "9")
	t.Setenv("IMAGE_MAX_PER_COMMENT", "7")
	cfg, err := loadImageConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.policy.MaxBytes != 12345 || cfg.policy.MaxPerUpload != 4 || cfg.policy.MaxPerTask != 9 || cfg.policy.MaxPerComment != 7 || len(cfg.policy.AllowedTypes) != 4 {
		t.Fatalf("unexpected image config: %+v", cfg)
	}
	t.Setenv("IMAGE_MAX_PER_UPLOAD", "20")
	if _, err = loadImageConfig(); err == nil {
		t.Fatal("invalid upload count policy was accepted")
	}
}
