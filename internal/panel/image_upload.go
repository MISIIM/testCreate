package panel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxQuestionImageUpload = 10 << 20
	maxQuestionImagePixels = 24_000_000
	maxQuestionImageSide   = 1200
)

func nullableImageID(p *preparedImage) any {
	if p == nil {
		return nil
	}
	return p.ID
}

type preparedImage struct {
	ID, MIME      string
	Width, Height int
	Size          int64
	Hash          []byte
	Path          string
}

// prepareQuestionImage bounds upload/decode memory, strips metadata by decoding
// and re-encoding, keeps PNG diagrams lossless, and re-encodes photographs as
// high-quality JPEG. Max-side resizing is bilinear to avoid jagged text/lines.
func (a *App) prepareQuestionImage(r *http.Request) (*preparedImage, error) {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		return nil, nil
	}
	fh, header, err := r.FormFile("question_image")
	if err != nil {
		if err == http.ErrMissingFile {
			return nil, nil
		}
		return nil, fmt.Errorf("بارگذاری تصویر ناموفق بود")
	}
	defer fh.Close()
	if header.Size > maxQuestionImageUpload {
		return nil, fmt.Errorf("حجم تصویر نباید بیشتر از ۱۰ مگابایت باشد")
	}
	raw, err := io.ReadAll(io.LimitReader(fh, maxQuestionImageUpload+1))
	if err != nil || len(raw) > maxQuestionImageUpload {
		return nil, fmt.Errorf("خواندن تصویر ناموفق بود یا حجم آن بیش از ۱۰ مگابایت است")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") {
		return nil, fmt.Errorf("فقط تصویر PNG یا JPEG پذیرفته می‌شود")
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > maxQuestionImagePixels {
		return nil, fmt.Errorf("ابعاد تصویر بیش از حد مجاز است")
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("فایل تصویر معتبر نیست")
	}
	img := fitImage(decoded, maxQuestionImageSide)
	var out bytes.Buffer
	mime := "image/png"
	if format == "jpeg" {
		mime = "image/jpeg"
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 92})
	} else {
		err = png.Encode(&out, img)
	}
	if err != nil {
		return nil, fmt.Errorf("فشرده‌سازی تصویر ناموفق بود")
	}
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return nil, err
	}
	hexID := hex.EncodeToString(idBytes[:])
	id := hexID[:8] + "-" + hexID[8:12] + "-" + hexID[12:16] + "-" + hexID[16:20] + "-" + hexID[20:]
	if err := os.MkdirAll(a.MediaDir, 0750); err != nil {
		return nil, fmt.Errorf("مسیر ذخیره تصویر در دسترس نیست")
	}
	path := filepath.Join(a.MediaDir, id+".img")
	if err := os.WriteFile(path, out.Bytes(), 0640); err != nil {
		return nil, fmt.Errorf("ذخیره تصویر ناموفق بود")
	}
	bounds := img.Bounds()
	sum := sha256.Sum256(out.Bytes())
	return &preparedImage{ID: id, MIME: mime, Width: bounds.Dx(), Height: bounds.Dy(), Size: int64(out.Len()), Hash: sum[:], Path: path}, nil
}

// Store metadata in the same transaction as its question reference.
func (p *preparedImage) insert(ctx context.Context, tx *sql.Tx, tenantID, userID int64) error {
	if p == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO files(id,tenant_id,kind,mime,width_px,height_px,size_bytes,sha256,created_by)
		VALUES($1,$2,'question_image',$3,$4,$5,$6,$7,$8)`, p.ID, tenantID, p.MIME, p.Width, p.Height, p.Size, p.Hash, userID)
	return err
}

func FitImage(src image.Image, maxSide int) image.Image {
	return fitImage(src, maxSide)
}

func fitImage(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxSide && h <= maxSide {
		return src
	}
	scale := math.Min(float64(maxSide)/float64(w), float64(maxSide)/float64(h))
	nw, nh := int(math.Round(float64(w)*scale)), int(math.Round(float64(h)*scale))
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := float64(y) * float64(h) / float64(nh)
		y0 := int(sy)
		fy := sy - float64(y0)
		if y0 >= h-1 {
			y0 = h - 1
			fy = 0
		}
		y1 := min(y0+1, h-1)
		for x := 0; x < nw; x++ {
			sx := float64(x) * float64(w) / float64(nw)
			x0 := int(sx)
			fx := sx - float64(x0)
			if x0 >= w-1 {
				x0 = w - 1
				fx = 0
			}
			x1 := min(x0+1, w-1)
			c00 := color.NRGBAModel.Convert(src.At(b.Min.X+x0, b.Min.Y+y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(b.Min.X+x1, b.Min.Y+y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(b.Min.X+x0, b.Min.Y+y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(b.Min.X+x1, b.Min.Y+y1)).(color.NRGBA)
			lerp := func(a, b, c, d uint8) uint8 {
				top := float64(a)*(1-fx) + float64(b)*fx
				bot := float64(c)*(1-fx) + float64(d)*fx
				v := top*(1-fy) + bot*fy
				if v < 0 {
					v = 0
				}
				if v > 255 {
					v = 255
				}
				return uint8(math.Round(v))
			}
			dst.SetNRGBA(x, y, color.NRGBA{R: lerp(c00.R, c10.R, c01.R, c11.R), G: lerp(c00.G, c10.G, c01.G, c11.G), B: lerp(c00.B, c10.B, c01.B, c11.B), A: lerp(c00.A, c10.A, c01.A, c11.A)})
		}
	}
	return dst
}
