package imagetool

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/workdir"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
)

var (
	red    = color.NRGBA{255, 0, 0, 255}
	green  = color.NRGBA{0, 255, 0, 255}
	blue   = color.NRGBA{0, 0, 255, 255}
	yellow = color.NRGBA{255, 255, 0, 255}
)

func workspace(t *testing.T) (context.Context, string) {
	t.Helper()
	dir := t.TempDir()
	return workdir.WithPathPolicy(context.Background(), workdir.NewPolicy(workdir.Options{Root: dir})), dir
}

// quad is w×h in four colours: red top-left, green top-right, blue
// bottom-left, yellow bottom-right.
func quad(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := red
			switch {
			case x >= w/2 && y < h/2:
				c = green
			case x < w/2 && y >= h/2:
				c = blue
			case x >= w/2 && y >= h/2:
				c = yellow
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func writePNG(t *testing.T, dir, name string, img image.Image) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readImg(t *testing.T, dir, name string) image.Image {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("%s was not written: %v", name, err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatalf("%s is not an image: %v", name, err)
	}
	return img
}

func call(t *testing.T, fn tool.Handler, ctx context.Context, params any) tool.Result {
	t.Helper()
	raw, _ := json.Marshal(params)
	res, err := fn(ctx, raw)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	return res
}

func near(c color.Color, want color.NRGBA, tol int) bool {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return absInt(int(n.R)-int(want.R)) <= tol && absInt(int(n.G)-int(want.G)) <= tol && absInt(int(n.B)-int(want.B)) <= tol && absInt(int(n.A)-int(want.A)) <= tol
}

func size2(img image.Image) (int, int) { return img.Bounds().Dx(), img.Bounds().Dy() }

func TestImage_CropKeepsExactlyThePartAskedInPixelsOrPercent(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	writePNG(t, dir, "attachments/shelf.png", quad(100, 60))

	res := call(t, m.edit, ctx, map[string]any{"path": "attachments/shelf.png", "output": "out/green.png",
		"steps": []map[string]any{{"op": "crop", "x": 50, "y": 0, "width": 50, "height": 30}}})
	if !res.Success {
		t.Fatal(res.Error)
	}
	g := readImg(t, dir, "out/green.png")
	if w, h := size2(g); w != 50 || h != 30 || !near(g.At(0, 0), green, 0) || !near(g.At(49, 29), green, 0) {
		t.Fatalf("the green quarter alone: %dx%d %v", w, h, g.At(0, 0))
	}
	res = call(t, m.edit, ctx, map[string]any{"path": "attachments/shelf.png", "output": "out/bottom.png",
		"steps": []map[string]any{{"op": "crop", "x": 0, "y": 50, "width": 100, "height": 50, "unit": "percent"}}})
	b := readImg(t, dir, "out/bottom.png")
	if w, h := size2(b); !res.Success || w != 100 || h != 30 || !near(b.At(0, 0), blue, 0) || !near(b.At(99, 0), yellow, 0) {
		t.Fatalf("the bottom half in percent: %v %dx%d", res.Error, w, h)
	}
	res = call(t, m.edit, ctx, map[string]any{"path": "attachments/shelf.png", "steps": []map[string]any{{"op": "crop", "x": 500, "y": 500, "width": 10, "height": 10}}})
	if res.Success || !strings.Contains(res.Error, "outside") {
		t.Fatalf("a part outside the image is refused plainly: %+v", res)
	}
}

func TestImage_RotateTurnsClockwiseLosslesslyAndWidensForOtherAngles(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	writePNG(t, dir, "a.png", quad(100, 60))
	call(t, m.edit, ctx, map[string]any{"path": "a.png", "output": "r90.png", "steps": []map[string]any{{"op": "rotate", "angle": 90}}})
	r := readImg(t, dir, "r90.png")
	if w, h := size2(r); w != 60 || h != 100 {
		t.Fatalf("a quarter turn swaps the sides: %dx%d", w, h)
	}
	// Clockwise: the bottom-left corner comes to the top-left, the top-left to the top-right.
	if !near(r.At(0, 0), blue, 0) || !near(r.At(59, 0), red, 0) || !near(r.At(59, 99), green, 0) {
		t.Fatalf("turned clockwise, pixel for pixel: %v %v %v", r.At(0, 0), r.At(59, 0), r.At(59, 99))
	}
	call(t, m.edit, ctx, map[string]any{"path": "a.png", "output": "r30.png", "steps": []map[string]any{{"op": "rotate", "angle": 30, "background": "#ffffff"}}})
	r = readImg(t, dir, "r30.png")
	if w, h := size2(r); w <= 100 || h <= 60 || !near(r.At(0, 0), color.NRGBA{255, 255, 255, 255}, 0) {
		t.Fatalf("a slanted turn widens the canvas, its corners in the background colour: %dx%d %v", w, h, r.At(0, 0))
	}
	call(t, m.edit, ctx, map[string]any{"path": "a.png", "output": "flip.png", "steps": []map[string]any{{"op": "flip", "direction": "horizontal"}}})
	if f := readImg(t, dir, "flip.png"); !near(f.At(0, 0), green, 0) {
		t.Fatal("a horizontal flip mirrors left and right")
	}
}

// exifJPEG is a w×h JPEG carrying the EXIF orientation a phone writes.
func exifJPEG(t *testing.T, img image.Image, orientation uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	var tiff bytes.Buffer
	tiff.WriteString("MM\x00\x2a\x00\x00\x00\x08")
	_ = binary.Write(&tiff, binary.BigEndian, uint16(1))
	_ = binary.Write(&tiff, binary.BigEndian, []uint16{0x0112, 3})
	_ = binary.Write(&tiff, binary.BigEndian, uint32(1))
	_ = binary.Write(&tiff, binary.BigEndian, []uint16{orientation, 0})
	_ = binary.Write(&tiff, binary.BigEndian, uint32(0))
	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(payload)+2))
	app1 = append(app1, payload...)
	jpg := buf.Bytes()
	return append(append(append([]byte{}, jpg[:2]...), app1...), jpg[2:]...)
}

func TestImage_APhonePhotoIsPutTheRightWayUpBeforeAnything(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	if err := os.WriteFile(filepath.Join(dir, "phone.jpg"), exifJPEG(t, quad(40, 20), 6), 0o644); err != nil {
		t.Fatal(err)
	}
	res := call(t, m.info, ctx, map[string]any{"path": "phone.jpg"})
	d, _ := res.Data.(map[string]any)
	if !res.Success || d["width"] != 20 || d["height"] != 40 {
		t.Fatalf("a photo the phone marked as turned is read upright: %+v %v", d, res.Error)
	}
}

func TestImage_ResizeFitFillAndPadGiveTheSizesAsked(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	writePNG(t, dir, "p.png", quad(400, 200))
	cases := []struct {
		name string
		step map[string]any
		w, h int
	}{
		{"resize.png", map[string]any{"op": "resize", "width": 100}, 100, 50},
		{"fit.png", map[string]any{"op": "fit", "width": 100, "height": 100}, 100, 50},
		{"fill.png", map[string]any{"op": "fill", "width": 100, "height": 100}, 100, 100},
		{"pad.png", map[string]any{"op": "pad", "width": 200, "height": 200, "margin": 10, "color": "#ffffff"}, 200, 200},
		{"anchor.png", map[string]any{"op": "crop_anchor", "width": 50, "height": 50, "anchor": "bottom_right"}, 50, 50},
	}
	for _, c := range cases {
		res := call(t, m.edit, ctx, map[string]any{"path": "p.png", "output": c.name, "steps": []map[string]any{c.step}})
		img := readImg(t, dir, c.name)
		if w, h := size2(img); !res.Success || w != c.w || h != c.h {
			t.Fatalf("%v gives %dx%d, want %dx%d (%s)", c.step, w, h, c.w, c.h, res.Error)
		}
	}
	pad := readImg(t, dir, "pad.png")
	if !near(pad.At(0, 0), color.NRGBA{255, 255, 255, 255}, 0) || !near(pad.At(100, 100), yellow, 30) {
		t.Fatalf("pad lays the photo centred on white: corner %v centre %v", pad.At(0, 0), pad.At(100, 100))
	}
	if a := readImg(t, dir, "anchor.png"); !near(a.At(25, 25), yellow, 0) {
		t.Fatal("crop_anchor bottom_right keeps the bottom-right corner")
	}
}

func TestImage_TrimCutsAPlainBorderAndOverlayLaysALogo(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	framed := image.NewNRGBA(image.Rect(0, 0, 50, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 50; x++ {
			framed.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
			if x >= 10 && x < 40 && y >= 10 && y < 30 {
				framed.SetNRGBA(x, y, red)
			}
		}
	}
	writePNG(t, dir, "scan.png", framed)
	call(t, m.edit, ctx, map[string]any{"path": "scan.png", "output": "trim.png", "steps": []map[string]any{{"op": "trim"}}})
	if w, h := size2(readImg(t, dir, "trim.png")); w != 30 || h != 20 {
		t.Fatalf("the white frame is cut away: %dx%d", w, h)
	}

	logo := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for i := range logo.Pix {
		logo.Pix[i] = 255
	}
	for y := 0; y < 10; y++ {
		for x := 0; x < 10; x++ {
			logo.SetNRGBA(x, y, blue)
		}
	}
	writePNG(t, dir, "logo.png", logo)
	writePNG(t, dir, "photo.png", quad(100, 100))
	res := call(t, m.edit, ctx, map[string]any{"path": "photo.png", "output": "marked.png",
		"steps": []map[string]any{{"op": "overlay", "path": "logo.png", "scale": 20, "anchor": "bottom_right"}}})
	mk := readImg(t, dir, "marked.png")
	if !res.Success || !near(mk.At(99, 99), blue, 0) || !near(mk.At(79, 99), yellow, 0) || !near(mk.At(80, 80), blue, 0) {
		t.Fatalf("the logo, a fifth of the width, sits in the bottom-right corner: %v %v %v (%s)", mk.At(99, 99), mk.At(79, 99), mk.At(80, 80), res.Error)
	}
	res = call(t, m.edit, ctx, map[string]any{"path": "photo.png", "steps": []map[string]any{{"op": "overlay", "path": "../logo.png"}}})
	if res.Success {
		t.Fatal("a logo outside the workspace is never read")
	}
}

func TestImage_ATransparentImageSavedAsJPEGTurnsWhiteNotBlack(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	clear := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	writePNG(t, dir, "logo.png", clear)
	info := call(t, m.info, ctx, map[string]any{"path": "logo.png"})
	if d := info.Data.(map[string]any); d["transparent"] != true {
		t.Fatalf("info says the image has transparency: %+v", d)
	}
	call(t, m.edit, ctx, map[string]any{"path": "logo.png", "output": "logo.jpg", "steps": []map[string]any{{"op": "resize", "width": 20}}})
	if c := readImg(t, dir, "logo.jpg").At(10, 10); !near(c, color.NRGBA{255, 255, 255, 255}, 3) {
		t.Fatalf("see-through becomes white in a JPEG: %v", c)
	}
}

func TestImage_SplitCutsEveryPartOrNoneAndNamesThemApart(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	writePNG(t, dir, "attachments/shelf.png", quad(200, 100))
	res := call(t, m.split, ctx, map[string]any{"path": "attachments/shelf.png",
		"regions": []map[string]any{{"x": 0, "y": 0, "width": 100, "height": 50, "output": "products/red.jpg"}, {"x": 100, "y": 50, "width": 100, "height": 50}},
		"steps":   []map[string]any{{"op": "pad", "width": 300, "height": 300}}})
	if !res.Success {
		t.Fatal(res.Error)
	}
	parts := res.Data.(map[string]any)["parts"].([]map[string]any)
	if len(parts) != 2 || parts[0]["path"] != "products/red.jpg" || parts[1]["path"] != "attachments/shelf-part2.png" {
		t.Fatalf("each part named as asked, or after the source: %+v", parts)
	}
	if r := readImg(t, dir, "products/red.jpg"); !near(r.At(150, 150), red, 10) || r.Bounds().Dx() != 300 {
		t.Fatal("the red part, made square on white")
	}
	if len(res.OutputParts) != 2 {
		t.Fatalf("the model sees each part: %d", len(res.OutputParts))
	}
	res = call(t, m.split, ctx, map[string]any{"path": "attachments/shelf.png",
		"regions": []map[string]any{{"x": 0, "y": 0, "width": 50, "height": 50, "output": "products/ok.png"}, {"x": 900, "y": 900, "width": 5, "height": 5}}})
	if res.Success || fileExists(filepath.Join(dir, "products/ok.png")) {
		t.Fatalf("a bad region leaves the workspace untouched: %+v", res)
	}
	res = call(t, m.split, ctx, map[string]any{"path": "attachments/shelf.png",
		"regions": []map[string]any{{"x": 0, "y": 0, "width": 50, "height": 50, "output": "same.png"}, {"x": 50, "y": 0, "width": 50, "height": 50, "output": "same.png"}}})
	if res.Success {
		t.Fatal("two parts never overwrite each other")
	}
}

func TestImage_CombinePutsImagesInARowAColumnOrAGrid(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	writePNG(t, dir, "a.png", quad(100, 50))
	writePNG(t, dir, "b.png", quad(40, 40))
	writePNG(t, dir, "c.png", quad(80, 40))
	res := call(t, m.combine, ctx, map[string]any{"paths": []string{"a.png", "b.png", "c.png"}, "output": "row.png", "gap": 10})
	if w, h := size2(readImg(t, dir, "row.png")); !res.Success || h != 40 || w != 80+40+80+20 {
		t.Fatalf("a row at the smallest height, gaps between: %dx%d %s", w, h, res.Error)
	}
	call(t, m.combine, ctx, map[string]any{"paths": []string{"a.png", "b.png"}, "output": "col.png", "layout": "column", "size": 60})
	if w, h := size2(readImg(t, dir, "col.png")); w != 60 || h != 30+60 {
		t.Fatalf("a column at the width asked: %dx%d", w, h)
	}
	call(t, m.combine, ctx, map[string]any{"paths": []string{"a.png", "b.png", "c.png"}, "output": "grid.jpg", "layout": "grid", "size": 50, "gap": 2})
	if w, h := size2(readImg(t, dir, "grid.jpg")); w != 102 || h != 102 {
		t.Fatalf("three images in a 2×2 grid of 50 px cells: %dx%d", w, h)
	}
}

func TestImage_NothingLeavesTheWorkspaceAndBadInputIsSaidPlainly(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	writePNG(t, dir, "a.png", quad(20, 20))
	outside := filepath.Join(filepath.Dir(dir), "stolen.png")
	for _, p := range []map[string]any{
		{"path": "../a.png", "steps": []map[string]any{{"op": "grayscale"}}},
		{"path": "a.png", "output": "../out.png", "steps": []map[string]any{{"op": "grayscale"}}},
		{"path": "a.png", "output": outside, "steps": []map[string]any{{"op": "grayscale"}}},
	} {
		if res := call(t, m.edit, ctx, p); res.Success {
			t.Fatalf("outside the workspace is refused: %v", p)
		}
	}
	if fileExists(outside) {
		t.Fatal("nothing written outside")
	}
	if res := call(t, m.edit, context.Background(), map[string]any{"path": "a.png", "steps": []map[string]any{{"op": "grayscale"}}}); res.Success {
		t.Fatal("no workspace, no image work")
	}
	if res := call(t, m.edit, ctx, map[string]any{"path": "a.png", "steps": []map[string]any{{"op": "sparkle"}}}); res.Success || !strings.Contains(res.Error, "grayscale") {
		t.Fatalf("an unknown op lists the ops: %s", res.Error)
	}
	if res := call(t, m.edit, ctx, map[string]any{"path": "a.png", "steps": []map[string]any{}}); res.Success {
		t.Fatal("an edit needs a step")
	}
	if res := call(t, m.edit, ctx, map[string]any{"path": "a.png", "output": "a.webp", "steps": []map[string]any{{"op": "grayscale"}}}); res.Success || !strings.Contains(res.Error, ".jpg") {
		t.Fatalf("a format it cannot write is said with those it can: %s", res.Error)
	}
	if res := call(t, m.edit, ctx, map[string]any{"path": "a.png", "steps": []map[string]any{{"op": "resize", "width": 20000}}}); res.Success {
		t.Fatal("a result too large is refused")
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := call(t, m.info, ctx, map[string]any{"path": "notes.txt"}); res.Success || !strings.Contains(res.Error, "not an image") {
		t.Fatalf("a text file is not an image: %+v", res)
	}
}

// giantPNG is a tiny valid PNG whose header claims a huge size.
func giantPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1)))
	b := buf.Bytes()
	// IHDR data starts at 16: width, height.
	binary.BigEndian.PutUint32(b[16:], 9000)
	binary.BigEndian.PutUint32(b[20:], 9000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

func TestImage_AGiantImageIsRefusedBeforeItIsDecoded(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	if err := os.WriteFile(filepath.Join(dir, "bomb.png"), giantPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	res := call(t, m.info, ctx, map[string]any{"path": "bomb.png"})
	if res.Success || !strings.Contains(res.Error, "million pixels") {
		t.Fatalf("an 81-million-pixel image is never decoded: %+v", res)
	}
}

func TestImage_WebPIsReadAndAModelsLooseParametersAreUnderstood(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	webp, _ := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA=")
	if err := os.WriteFile(filepath.Join(dir, "tiny.webp"), webp, 0o644); err != nil {
		t.Fatal(err)
	}
	if res := call(t, m.info, ctx, map[string]any{"path": "tiny.webp"}); !res.Success || res.Data.(map[string]any)["format"] != "webp" {
		t.Fatalf("a WebP photo is read: %+v", res)
	}
	writePNG(t, dir, "a.png", quad(100, 50))
	raw := `{"path":"a.png","output":"s.png","steps":"[{\"op\":\"resize\",\"width\":\"50\"},{\"op\":\"brightness\",\"value\":\"10%\"}]"}`
	res, _ := m.edit(ctx, json.RawMessage(raw))
	if w, h := size2(readImg(t, dir, "s.png")); !res.Success || w != 50 || h != 25 {
		t.Fatalf("steps sent as a string and numbers as text still work: %dx%d %s", w, h, res.Error)
	}
}

func TestImage_TheResultIsShownLightAndNeverOverwritesTheSource(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	writePNG(t, dir, "big.png", quad(3000, 1000))
	before, _ := os.ReadFile(filepath.Join(dir, "big.png"))
	res := call(t, m.edit, ctx, map[string]any{"path": "big.png", "steps": []map[string]any{{"op": "sharpen"}}})
	res2 := call(t, m.edit, ctx, map[string]any{"path": "big.png", "steps": []map[string]any{{"op": "grayscale"}}})
	if !res.Success || res.Data.(map[string]any)["path"] != "big-edited.png" || res2.Data.(map[string]any)["path"] != "big-edited-2.png" {
		t.Fatalf("results go next to the source, each under its own name: %v %v", res.Data, res2.Data)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "big.png"))
	if !bytes.Equal(before, after) {
		t.Fatal("the source is never changed")
	}
	if len(res.OutputParts) != 1 || res.OutputParts[0].Kind != tool.OutputImage {
		t.Fatal("the model sees the result")
	}
	shownImg, err := jpeg.Decode(bytes.NewReader(res.OutputParts[0].Bytes))
	if w, h := size2(shownImg); err != nil || w != 1024 || h != 341 {
		t.Fatalf("what the model sees is a light copy, 1024 px at most: %dx%d %v", w, h, err)
	}
	if res := call(t, m.edit, ctx, map[string]any{"path": "big.png", "show": false, "steps": []map[string]any{{"op": "invert"}}}); len(res.OutputParts) != 0 {
		t.Fatal("show false shows nothing")
	}
}

func TestImage_EveryRetouchRuns(t *testing.T) {
	ctx, dir := workspace(t)
	m := New()
	writePNG(t, dir, "a.png", quad(60, 60))
	for _, op := range []map[string]any{
		{"op": "brightness", "value": 20}, {"op": "contrast", "value": -20}, {"op": "saturation", "value": 50},
		{"op": "gamma", "value": 1.2}, {"op": "hue", "value": 90}, {"op": "sharpen"}, {"op": "blur", "sigma": 1},
		{"op": "denoise"}, {"op": "edges"}, {"op": "grayscale"}, {"op": "sepia"}, {"op": "invert"},
		{"op": "background", "color": "#000000"},
	} {
		if res := call(t, m.edit, ctx, map[string]any{"path": "a.png", "show": false, "steps": []map[string]any{op}}); !res.Success {
			t.Fatalf("%v: %s", op, res.Error)
		}
	}
	if res := call(t, m.edit, ctx, map[string]any{"path": "a.png", "steps": []map[string]any{{"op": "gamma", "value": 0}}}); res.Success {
		t.Fatal("a gamma of 0 is refused")
	}
	gray := readImg(t, dir, "a-edited-10.png")
	if c := color.NRGBAModel.Convert(gray.At(0, 0)).(color.NRGBA); c.R != c.G || c.G != c.B {
		t.Fatalf("grayscale has no colour left: %v", c)
	}
}
