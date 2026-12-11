package imagetool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/disintegration/imaging"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"github.com/tidert/tidert/runtime/internal/application/workdir"
)

const (
	maxInputBytes = 40 << 20
	maxPixels     = 50_000_000
	maxSide       = 10_000
	previewSide   = 1024
)

// place resolves a path inside the session's workspace; nothing outside it is
// ever read or written.
func place(ctx context.Context, raw string, write bool) (string, workdir.PathPolicy, error) {
	pp, ok := workdir.PathPolicyFromContext(ctx)
	if !ok || !pp.HasWorkdir() {
		return "", pp, errors.New("images are worked on in the conversation's workspace, and this one has none")
	}
	abs, err := pp.Enforce(raw)
	if err != nil {
		return "", pp, err
	}
	if write && pp.DeniesWrite(abs) {
		return "", pp, fmt.Errorf("%s is read-only: write the result elsewhere in the workspace", raw)
	}
	return abs, pp, nil
}

// load opens an image the right way up (a phone photo's EXIF orientation
// applied) after checking it is a real, reasonably sized image.
func load(abs, raw string) (image.Image, string, error) {
	fi, err := os.Stat(abs)
	if err != nil || fi.IsDir() {
		return nil, "", fmt.Errorf("no image at %s", raw)
	}
	if fi.Size() > maxInputBytes {
		return nil, "", fmt.Errorf("%s is %d MB: images of up to %d MB are read", raw, fi.Size()>>20, maxInputBytes>>20)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, "", fmt.Errorf("%s could not be read", raw)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("%s is not an image this tool reads (JPEG, PNG, GIF, WebP, BMP or TIFF)", raw)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return nil, "", fmt.Errorf("%s is %dx%d: images of up to %d million pixels are read", raw, cfg.Width, cfg.Height, maxPixels/1_000_000)
	}
	img, err := imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
	if err != nil {
		return nil, "", fmt.Errorf("%s could not be decoded: %v", raw, err)
	}
	return img, format, nil
}

// save writes the image in the format its name says, replacing the file only
// once it is complete. A JPEG has no transparency: what was see-through is
// laid on white rather than turning black.
func save(img image.Image, abs string, quality int) (int64, error) {
	format, err := imaging.FormatFromFilename(abs)
	if err != nil {
		return 0, fmt.Errorf("the result must be named .jpg, .png, .gif, .bmp or .tiff, not %q", filepath.Ext(abs))
	}
	b := img.Bounds()
	if b.Dx() > maxSide || b.Dy() > maxSide {
		return 0, fmt.Errorf("the result would be %dx%d: %d pixels a side at most", b.Dx(), b.Dy(), maxSide)
	}
	if format == imaging.JPEG {
		img = flatten(img, color.White)
	}
	if quality <= 0 || quality > 100 {
		quality = 90
	}
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, img, format, imaging.JPEGQuality(quality), imaging.PNGCompressionLevel(png.BestCompression)); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return 0, err
	}
	tmp := abs + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return 0, err
	}
	if err := os.Rename(tmp, abs); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	return int64(buf.Len()), nil
}

func flatten(img image.Image, bg color.Color) image.Image {
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Over)
	return out
}

// preview is a lighter JPEG of the result, shown to the model so it sees what
// it made without paying for the full image.
func preview(img image.Image) []byte {
	b := img.Bounds()
	if b.Dx() > previewSide || b.Dy() > previewSide {
		img = imaging.Fit(img, previewSide, previewSide, imaging.Lanczos)
	}
	var buf bytes.Buffer
	if jpeg.Encode(&buf, flatten(img, color.White), &jpeg.Options{Quality: 80}) != nil {
		return nil
	}
	return buf.Bytes()
}

// defaultOutput is where a result goes when the caller names none: next to
// the source, never over it.
func defaultOutput(src, suffix string) string {
	ext := strings.ToLower(filepath.Ext(src))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".tif", ".tiff":
	default:
		ext = ".png"
	}
	base := strings.TrimSuffix(src, filepath.Ext(src)) + "-" + suffix
	out := base + ext
	for i := 2; fileExists(out); i++ {
		out = fmt.Sprintf("%s-%d%s", base, i, ext)
	}
	return out
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
