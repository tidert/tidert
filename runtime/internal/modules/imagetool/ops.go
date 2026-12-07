package imagetool

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/anthonynsimon/bild/adjust"
	"github.com/anthonynsimon/bild/effect"
	"github.com/disintegration/imaging"
)

// num reads a number sent as 120 or as "120".
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil {
		return fmt.Errorf("%q is not a number", s)
	}
	*n = num(f)
	return nil
}

// step is one operation of an edit, applied in the order given.
type step struct {
	Op         string `json:"op"`
	X          num    `json:"x"`
	Y          num    `json:"y"`
	Width      num    `json:"width"`
	Height     num    `json:"height"`
	Unit       string `json:"unit"`
	Anchor     string `json:"anchor"`
	Angle      num    `json:"angle"`
	Direction  string `json:"direction"`
	Value      num    `json:"value"`
	Sigma      num    `json:"sigma"`
	Radius     num    `json:"radius"`
	Filter     string `json:"filter"`
	Color      string `json:"color"`
	Margin     num    `json:"margin"`
	Tolerance  num    `json:"tolerance"`
	Path       string `json:"path"`
	Opacity    *num   `json:"opacity"`
	Scale      num    `json:"scale"`
	Background string `json:"background"`
}

// decodeSteps accepts the steps as a list or as that list written as a string.
func decodeSteps(raw json.RawMessage) ([]step, error) {
	var steps []step
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		raw = json.RawMessage(s)
	}
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, fmt.Errorf("steps must be a list of {\"op\": ...}: %v", err)
	}
	return steps, nil
}

type opFunc func(ctx context.Context, img image.Image, s step) (image.Image, error)

var ops map[string]opFunc

func init() {
	ops = map[string]opFunc{
		"crop":        opCrop,
		"crop_anchor": opCropAnchor,
		"resize":      opResize,
		"fit":         opFit,
		"fill":        opFill,
		"rotate":      opRotate,
		"flip":        opFlip,
		"pad":         opPad,
		"trim":        opTrim,
		"overlay":     opOverlay,
		"background":  opBackground,
		"brightness":  adjustOp(brightness),
		"contrast":    adjustOp(contrast),
		"saturation":  adjustOp(saturation),
		"gamma": func(_ context.Context, img image.Image, s step) (image.Image, error) {
			if s.Value <= 0 {
				return nil, fmt.Errorf("gamma needs a value above 0 (below 1 darkens, above 1 lightens)")
			}
			return imaging.AdjustGamma(img, float64(s.Value)), nil
		},
		"hue": adjustOp(hue),
		"sharpen": func(_ context.Context, img image.Image, s step) (image.Image, error) {
			return imaging.Sharpen(img, orDefault(float64(s.Sigma), 1)), nil
		},
		"blur": func(_ context.Context, img image.Image, s step) (image.Image, error) {
			return imaging.Blur(img, orDefault(float64(s.Sigma), 2)), nil
		},
		"grayscale": plain(func(img image.Image) image.Image { return imaging.Grayscale(img) }),
		"invert":    plain(func(img image.Image) image.Image { return imaging.Invert(img) }),
		"sepia":     plain(func(img image.Image) image.Image { return effect.Sepia(img) }),
		"denoise": func(_ context.Context, img image.Image, s step) (image.Image, error) {
			return effect.Median(img, clamp(orDefault(float64(s.Radius), 1), 1, 5)), nil
		},
		"edges": func(_ context.Context, img image.Image, s step) (image.Image, error) {
			return effect.EdgeDetection(img, clamp(orDefault(float64(s.Radius), 1), 1, 5)), nil
		},
	}
}

func opNames() string {
	names := make([]string, 0, len(ops))
	for k := range ops {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func apply(ctx context.Context, img image.Image, steps []step) (image.Image, error) {
	for i, s := range steps {
		fn, ok := ops[strings.ToLower(strings.TrimSpace(s.Op))]
		if !ok {
			return nil, fmt.Errorf("step %d: unknown op %q; the ops are %s", i+1, s.Op, opNames())
		}
		out, err := fn(ctx, img, s)
		if err != nil {
			return nil, fmt.Errorf("step %d (%s): %w", i+1, s.Op, err)
		}
		b := out.Bounds()
		if b.Dx() < 1 || b.Dy() < 1 {
			return nil, fmt.Errorf("step %d (%s) leaves an empty image", i+1, s.Op)
		}
		if b.Dx() > maxSide || b.Dy() > maxSide {
			return nil, fmt.Errorf("step %d (%s) makes the image %dx%d: %d pixels a side at most", i+1, s.Op, b.Dx(), b.Dy(), maxSide)
		}
		img = out
	}
	return img, nil
}

func brightness(img image.Image, v float64) image.Image {
	return imaging.AdjustBrightness(img, clamp(v, -100, 100))
}

func contrast(img image.Image, v float64) image.Image {
	return imaging.AdjustContrast(img, clamp(v, -100, 100))
}

func saturation(img image.Image, v float64) image.Image {
	return imaging.AdjustSaturation(img, clamp(v, -100, 500))
}

func hue(img image.Image, v float64) image.Image {
	return adjust.Hue(img, int(math.Round(clamp(v, -360, 360))))
}

func plain(fn func(image.Image) image.Image) opFunc {
	return func(_ context.Context, img image.Image, _ step) (image.Image, error) { return fn(img), nil }
}

func adjustOp(fn func(image.Image, float64) image.Image) opFunc {
	return func(_ context.Context, img image.Image, s step) (image.Image, error) {
		return fn(img, float64(s.Value)), nil
	}
}

// length reads a size or position along a side of total pixels: pixels by
// default, or a percentage of that side with unit "percent".
func length(v num, total int, unit string) int {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(unit)), "percent") || strings.TrimSpace(unit) == "%" {
		return int(math.Round(float64(v) / 100 * float64(total)))
	}
	return int(math.Round(float64(v)))
}

func opCrop(_ context.Context, img image.Image, s step) (image.Image, error) {
	b := img.Bounds()
	x, y := length(s.X, b.Dx(), s.Unit), length(s.Y, b.Dy(), s.Unit)
	w, h := length(s.Width, b.Dx(), s.Unit), length(s.Height, b.Dy(), s.Unit)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("give the width and height of the part to keep")
	}
	r := image.Rect(b.Min.X+x, b.Min.Y+y, b.Min.X+x+w, b.Min.Y+y+h).Intersect(b)
	if r.Empty() {
		return nil, fmt.Errorf("the part %d,%d %dx%d is outside the %dx%d image", x, y, w, h, b.Dx(), b.Dy())
	}
	return imaging.Crop(img, r), nil
}

func opCropAnchor(_ context.Context, img image.Image, s step) (image.Image, error) {
	b := img.Bounds()
	w, h := length(s.Width, b.Dx(), s.Unit), length(s.Height, b.Dy(), s.Unit)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("give the width and height to keep")
	}
	a, err := anchor(s.Anchor)
	if err != nil {
		return nil, err
	}
	return imaging.CropAnchor(img, min(w, b.Dx()), min(h, b.Dy()), a), nil
}

func size(img image.Image, s step) (int, int) {
	b := img.Bounds()
	return length(s.Width, b.Dx(), s.Unit), length(s.Height, b.Dy(), s.Unit)
}

func opResize(_ context.Context, img image.Image, s step) (image.Image, error) {
	w, h := size(img, s)
	if w < 0 || h < 0 || (w == 0 && h == 0) {
		return nil, fmt.Errorf("give a width, a height, or both (0 for one keeps the proportions)")
	}
	f, err := filter(s.Filter)
	if err != nil {
		return nil, err
	}
	return imaging.Resize(img, w, h, f), nil
}

func opFit(_ context.Context, img image.Image, s step) (image.Image, error) {
	w, h := size(img, s)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("give the width and height of the box to fit in")
	}
	f, err := filter(s.Filter)
	if err != nil {
		return nil, err
	}
	return imaging.Fit(img, w, h, f), nil
}

func opFill(_ context.Context, img image.Image, s step) (image.Image, error) {
	w, h := size(img, s)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("give the exact width and height to fill")
	}
	f, err := filter(s.Filter)
	if err != nil {
		return nil, err
	}
	a, err := anchor(s.Anchor)
	if err != nil {
		return nil, err
	}
	return imaging.Fill(img, w, h, a, f), nil
}

func opRotate(_ context.Context, img image.Image, s step) (image.Image, error) {
	angle := math.Mod(float64(s.Angle), 360)
	if angle < 0 {
		angle += 360
	}
	switch angle {
	case 0:
		return img, nil
	case 90:
		return imaging.Rotate270(img), nil
	case 180:
		return imaging.Rotate180(img), nil
	case 270:
		return imaging.Rotate90(img), nil
	}
	bg, err := parseColor(s.Background, color.Transparent)
	if err != nil {
		return nil, err
	}
	// imaging turns counter-clockwise; the angle given here turns clockwise.
	return imaging.Rotate(img, -angle, bg), nil
}

func opFlip(_ context.Context, img image.Image, s step) (image.Image, error) {
	switch strings.ToLower(strings.TrimSpace(s.Direction)) {
	case "", "horizontal", "h":
		return imaging.FlipH(img), nil
	case "vertical", "v":
		return imaging.FlipV(img), nil
	}
	return nil, fmt.Errorf("direction is horizontal or vertical")
}

// opPad lays the image on a canvas of the size given (a square product photo
// on white), shrunk first when it would not fit inside the margin.
func opPad(_ context.Context, img image.Image, s step) (image.Image, error) {
	w, h := size(img, s)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("give the canvas width and height")
	}
	bg, err := parseColor(s.Color, color.White)
	if err != nil {
		return nil, err
	}
	a, err := anchor(s.Anchor)
	if err != nil {
		return nil, err
	}
	m := length(s.Margin, min(w, h), s.Unit)
	inner := image.Pt(w-2*m, h-2*m)
	if inner.X < 1 || inner.Y < 1 {
		return nil, fmt.Errorf("the margin leaves no room for the image")
	}
	b := img.Bounds()
	if b.Dx() > inner.X || b.Dy() > inner.Y {
		img = imaging.Fit(img, inner.X, inner.Y, imaging.Lanczos)
		b = img.Bounds()
	}
	canvas := imaging.New(w, h, bg)
	return imaging.Overlay(canvas, img, anchoredAt(a, image.Pt(w, h), b.Size(), m), 1), nil
}

// opTrim cuts away a border of one plain colour (a scan's white edge, a
// screenshot's frame), compared with the top-left pixel.
func opTrim(_ context.Context, img image.Image, s step) (image.Image, error) {
	b := img.Bounds()
	ref := color.NRGBAModel.Convert(img.At(b.Min.X, b.Min.Y)).(color.NRGBA)
	tol := int(clamp(orDefault(float64(s.Tolerance), 10), 0, 255))
	same := func(x, y int) bool {
		c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
		return absInt(int(c.R)-int(ref.R)) <= tol && absInt(int(c.G)-int(ref.G)) <= tol &&
			absInt(int(c.B)-int(ref.B)) <= tol && absInt(int(c.A)-int(ref.A)) <= tol
	}
	rowPlain := func(y int) bool {
		for x := b.Min.X; x < b.Max.X; x++ {
			if !same(x, y) {
				return false
			}
		}
		return true
	}
	colPlain := func(x, top, bottom int) bool {
		for y := top; y < bottom; y++ {
			if !same(x, y) {
				return false
			}
		}
		return true
	}
	top, bottom := b.Min.Y, b.Max.Y
	for top < bottom && rowPlain(top) {
		top++
	}
	for bottom > top && rowPlain(bottom-1) {
		bottom--
	}
	if top >= bottom {
		return nil, fmt.Errorf("the image is one plain colour: nothing to keep")
	}
	left, right := b.Min.X, b.Max.X
	for left < right && colPlain(left, top, bottom) {
		left++
	}
	for right > left && colPlain(right-1, top, bottom) {
		right--
	}
	return imaging.Crop(img, image.Rect(left, top, right, bottom)), nil
}

// opOverlay lays another image of the workspace on this one: a logo, a
// watermark, a badge. scale is its width as a percentage of this image's.
func opOverlay(ctx context.Context, img image.Image, s step) (image.Image, error) {
	if strings.TrimSpace(s.Path) == "" {
		return nil, fmt.Errorf("give the path of the image to lay on top")
	}
	abs, _, err := place(ctx, s.Path, false)
	if err != nil {
		return nil, err
	}
	top, _, err := load(abs, s.Path)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if s.Scale > 0 {
		top = imaging.Resize(top, max(1, int(math.Round(float64(s.Scale)/100*float64(b.Dx())))), 0, imaging.Lanczos)
	}
	opacity := 1.0
	if s.Opacity != nil {
		opacity = clamp(float64(*s.Opacity), 0, 1)
	}
	var at image.Point
	if strings.TrimSpace(s.Anchor) == "" && (s.X != 0 || s.Y != 0) {
		at = image.Pt(length(s.X, b.Dx(), s.Unit), length(s.Y, b.Dy(), s.Unit))
	} else {
		a, err := anchor(orStr(s.Anchor, "bottom_right"))
		if err != nil {
			return nil, err
		}
		at = anchoredAt(a, b.Size(), top.Bounds().Size(), length(s.Margin, min(b.Dx(), b.Dy()), s.Unit))
	}
	return imaging.Overlay(img, top, at.Add(b.Min), opacity), nil
}

func opBackground(_ context.Context, img image.Image, s step) (image.Image, error) {
	bg, err := parseColor(s.Color, color.White)
	if err != nil {
		return nil, err
	}
	return flatten(img, bg), nil
}

var anchors = map[string]imaging.Anchor{
	"center": imaging.Center, "top_left": imaging.TopLeft, "top": imaging.Top, "top_right": imaging.TopRight,
	"left": imaging.Left, "right": imaging.Right, "bottom_left": imaging.BottomLeft, "bottom": imaging.Bottom, "bottom_right": imaging.BottomRight,
}

func anchor(s string) (imaging.Anchor, error) {
	key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(orStr(s, "center"))), "-", "_")
	a, ok := anchors[key]
	if !ok {
		return imaging.Center, fmt.Errorf("anchor %q: center, top, bottom, left, right, top_left, top_right, bottom_left or bottom_right", s)
	}
	return a, nil
}

// anchoredAt is where an item of size item sits inside a box of size box.
func anchoredAt(a imaging.Anchor, box, item image.Point, margin int) image.Point {
	x := map[bool]int{true: margin, false: box.X - item.X - margin}
	y := map[bool]int{true: margin, false: box.Y - item.Y - margin}
	cx, cy := (box.X-item.X)/2, (box.Y-item.Y)/2
	switch a {
	case imaging.TopLeft:
		return image.Pt(x[true], y[true])
	case imaging.Top:
		return image.Pt(cx, y[true])
	case imaging.TopRight:
		return image.Pt(x[false], y[true])
	case imaging.Left:
		return image.Pt(x[true], cy)
	case imaging.Right:
		return image.Pt(x[false], cy)
	case imaging.BottomLeft:
		return image.Pt(x[true], y[false])
	case imaging.Bottom:
		return image.Pt(cx, y[false])
	case imaging.BottomRight:
		return image.Pt(x[false], y[false])
	}
	return image.Pt(cx, cy)
}

var filters = map[string]imaging.ResampleFilter{
	"lanczos": imaging.Lanczos, "catmullrom": imaging.CatmullRom, "linear": imaging.Linear,
	"box": imaging.Box, "nearest": imaging.NearestNeighbor,
}

func filter(s string) (imaging.ResampleFilter, error) {
	f, ok := filters[strings.ToLower(strings.TrimSpace(orStr(s, "lanczos")))]
	if !ok {
		return imaging.Lanczos, fmt.Errorf("filter %q: lanczos (sharpest), catmullrom, linear, box or nearest (pixel art)", s)
	}
	return f, nil
}

// parseColor reads #rgb, #rrggbb, #rrggbbaa, "white", "black" or
// "transparent".
func parseColor(s string, def color.Color) (color.Color, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "":
		return def, nil
	case "white":
		return color.White, nil
	case "black":
		return color.Black, nil
	case "transparent", "none":
		return color.Transparent, nil
	}
	hex := strings.TrimPrefix(s, "#")
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	if len(hex) == 6 {
		hex += "ff"
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if len(hex) != 8 || err != nil {
		return nil, fmt.Errorf("colour %q: write it #rrggbb, white, black or transparent", s)
	}
	return color.NRGBA{R: uint8(v >> 24), G: uint8(v >> 16), B: uint8(v >> 8), A: uint8(v)}, nil
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func orDefault(v, def float64) float64 {
	if v <= 0 {
		return def
	}
	return v
}

func orStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
