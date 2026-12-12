package panel

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareQuestionImageKeepsPNGAndBoundsDimensions(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2400, 1200))
	for y := 0; y < 1200; y++ {
		for x := 0; x < 2400; x++ {
			if y%30 < 2 || x%40 < 2 {
				img.Set(x, y, color.Black)
			} else {
				img.Set(x, y, color.White)
			}
		}
	}
	var original bytes.Buffer
	if err := png.Encode(&original, img); err != nil {
		t.Fatal(err)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("question_image", "diagram.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(original.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	dir := t.TempDir()
	app := &App{MediaDir: dir}
	p, err := app.prepareQuestionImage(req)
	if err != nil {
		t.Fatal(err)
	}
	if p == nil || p.MIME != "image/png" {
		t.Fatalf("unexpected prepared image: %#v", p)
	}
	if p.Width > maxQuestionImageSide || p.Height > maxQuestionImageSide {
		t.Fatalf("dimensions not reduced: %dx%d", p.Width, p.Height)
	}
	stored, err := os.ReadFile(filepath.Join(dir, p.ID+".img"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(stored))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != p.Width || cfg.Height != p.Height {
		t.Fatalf("stored dimensions mismatch")
	}
}

func TestPrepareQuestionImageRejectsUnsupportedContent(t *testing.T) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormFile("question_image", "bad.svg")
	_, _ = part.Write([]byte("<svg></svg>"))
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	app := &App{MediaDir: t.TempDir()}
	if _, err := app.prepareQuestionImage(req); err == nil {
		t.Fatal("expected unsupported image error")
	}
}

func TestPrepareQuestionImageNoUpload(t *testing.T) {
	req := httptest.NewRequest("POST", "/", bytes.NewReader(nil))
	app := &App{MediaDir: t.TempDir()}
	p, err := app.prepareQuestionImage(req)
	if err != nil || p != nil {
		t.Fatalf("expected no image, got %#v, %v", p, err)
	}
}
