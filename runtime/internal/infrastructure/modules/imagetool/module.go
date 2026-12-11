// Package imagetool works on the images of a conversation's workspace: the
// photos a user sent (in attachments/) and those an agent made. It crops,
// resizes, turns, retouches, cuts one photo into several and puts several
// into one, writing each result as a new file and showing it to the model.
package imagetool

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"strings"

	"github.com/disintegration/imaging"

	domainmodule "github.com/tidert/tidert/runtime/internal/domain/module"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
	"github.com/tidert/tidert/runtime/pkg/module"
)

const (
	maxRegions = 30
	maxInputs  = 16
	maxShown   = 6
)

type Module struct {
	module.Base
}

const stepsHelp = `Steps, applied in order, each an object with "op":
- crop {x, y, width, height}: keep that part. Pixels, or percentages of the image with "unit": "percent".
- crop_anchor {width, height, anchor}: keep that size around an anchor (center, top, bottom_right...).
- resize {width, height}: 0 for one of them keeps the proportions. filter: lanczos (default), catmullrom, linear, box, nearest.
- fit {width, height}: shrink to fit inside the box, proportions kept.
- fill {width, height, anchor}: exactly that size, cutting what overflows around the anchor (a square thumbnail).
- rotate {angle, background}: degrees clockwise; 90/180/270 are lossless, other angles widen the canvas (background, transparent by default).
- flip {direction}: horizontal or vertical.
- pad {width, height, color, margin, anchor}: lay the image on a canvas of that size (a square product photo on white), shrunk to fit inside the margin.
- trim {tolerance}: cut away a plain border (scan, screenshot frame).
- overlay {path, anchor or x/y, scale, opacity, margin}: lay another image of the workspace on top (a logo, a watermark); scale is its width in percent of the image.
- background {color}: fill what is transparent.
- brightness / contrast {value -100..100}, saturation {value -100..500}, gamma {value, 1 = unchanged}, hue {value in degrees}.
- sharpen {sigma, default 1}, blur {sigma, default 2}, denoise {radius 1..5}, edges {radius}, grayscale, sepia, invert.
Colours: #rrggbb, #rrggbbaa, white, black, transparent.`

func New() *Module {
	m := &Module{}
	m.Base = module.Base{
		ID:          "image",
		Version:     "1.0.0",
		Description: "Work on the images of the workspace: read their size, crop, resize, turn, retouch, cut one into several, put several into one.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux,
			domainmodule.PlatformMacOS,
			domainmodule.PlatformWindows,
		},
	}
	m.RegisterTool(module.Tool{
		Name: "info",
		Description: "Size, format and weight of images of the workspace (a photo the user sent is in attachments/). " +
			"Read it before cropping by pixels. show true also shows each image.",
		Params: []tool.ParamSpec{
			{Name: "path", Type: "string", Description: "Image path in the workspace, e.g. attachments/photo.jpg.", Path: true},
			{Name: "paths", Type: "array", Description: "Several images at once.", Items: &tool.ParamSpec{Type: "string", Path: true}},
			{Name: "show", Type: "boolean", Description: "Also show the images.", Default: false},
		},
		RiskLevel: tool.RiskLow,
		Handler:   m.info,
	})
	m.RegisterTool(module.Tool{
		Name: "edit",
		Description: "Change an image of the workspace with a list of steps and save the result as a new file " +
			"(never over the original unless output names it), then see the result. A phone photo is put the right way up first.\n" + stepsHelp,
		Params: []tool.ParamSpec{
			{Name: "path", Type: "string", Description: "The image to start from, e.g. attachments/photo.jpg.", Required: true, Path: true},
			{Name: "steps", Type: "array", Description: "The steps, in order (see the tool description).", Required: true, Items: &tool.ParamSpec{Type: "object"}},
			{Name: "output", Type: "string", Description: "Where to save, its extension choosing the format (.jpg, .png, .gif, .bmp, .tiff). Default: next to the source, named -edited.", Path: true},
			{Name: "quality", Type: "integer", Description: "JPEG quality 1..100 (default 90)."},
			{Name: "show", Type: "boolean", Description: "Show the result (default true).", Default: true},
		},
		RiskLevel: tool.RiskLow,
		Handler:   m.edit,
	})
	m.RegisterTool(module.Tool{
		Name: "split",
		Description: "Cut one image into several new ones in a single call: one photo of a shelf or a catalogue page into one photo per product. " +
			"Each region is {x, y, width, height, output} (pixels, or \"unit\": \"percent\"); steps, when given, then apply to each part " +
			"(for example a fill or pad to make them all square).\n" + stepsHelp,
		Params: []tool.ParamSpec{
			{Name: "path", Type: "string", Description: "The image to cut.", Required: true, Path: true},
			{Name: "regions", Type: "array", Description: "The parts to cut, each {x, y, width, height, unit?, output?}.", Required: true, Items: &tool.ParamSpec{Type: "object"}},
			{Name: "steps", Type: "array", Description: "Steps applied to every part after the cut.", Items: &tool.ParamSpec{Type: "object"}},
			{Name: "quality", Type: "integer", Description: "JPEG quality 1..100 (default 90)."},
			{Name: "show", Type: "boolean", Description: "Show the parts (default true, the first six).", Default: true},
		},
		RiskLevel: tool.RiskLow,
		Handler:   m.split,
	})
	m.RegisterTool(module.Tool{
		Name: "combine",
		Description: "Put several images of the workspace into one: side by side (row), one under the other (column) or in a grid. " +
			"Each is scaled to the same height (row), width (column) or cell (grid), with a gap and a background colour.",
		Params: []tool.ParamSpec{
			{Name: "paths", Type: "array", Description: "The images, in order.", Required: true, Items: &tool.ParamSpec{Type: "string", Path: true}},
			{Name: "output", Type: "string", Description: "Where to save (.jpg, .png...).", Required: true, Path: true},
			{Name: "layout", Type: "string", Description: "row, column or grid (default row)."},
			{Name: "columns", Type: "integer", Description: "Grid columns (default: as square as possible)."},
			{Name: "size", Type: "integer", Description: "Height of a row, width of a column, or side of a grid cell, in pixels (default: the smallest image's)."},
			{Name: "gap", Type: "integer", Description: "Space between images in pixels (default 0)."},
			{Name: "background", Type: "string", Description: "Colour of the gaps and empty cells (default white)."},
			{Name: "quality", Type: "integer", Description: "JPEG quality 1..100 (default 90)."},
			{Name: "show", Type: "boolean", Description: "Show the result (default true).", Default: true},
		},
		RiskLevel: tool.RiskLow,
		Handler:   m.combine,
	})
	return m
}

func fail(format string, args ...any) (tool.Result, error) {
	return tool.Result{Success: false, Error: fmt.Sprintf(format, args...)}, nil
}

func shown(img image.Image, name string) tool.OutputPart {
	return tool.OutputPart{Kind: tool.OutputImage, Bytes: preview(img), Mime: "image/jpeg", Name: name}
}

func describe(rel string, img image.Image, bytes int64, format string) map[string]any {
	b := img.Bounds()
	out := map[string]any{"path": rel, "width": b.Dx(), "height": b.Dy()}
	if bytes > 0 {
		out["bytes"] = bytes
	}
	if format != "" {
		out["format"] = format
	}
	return out
}

func (m *Module) info(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Path  string   `json:"path"`
		Paths []string `json:"paths"`
		Show  bool     `json:"show"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fail("bad parameters: %v", err)
	}
	paths := p.Paths
	if strings.TrimSpace(p.Path) != "" {
		paths = append([]string{p.Path}, paths...)
	}
	if len(paths) == 0 {
		return fail("give path or paths")
	}
	if len(paths) > maxInputs {
		return fail("%d images at most per call", maxInputs)
	}
	res := tool.Result{Success: true}
	list := make([]map[string]any, 0, len(paths))
	for _, rp := range paths {
		abs, pp, err := place(ctx, rp, false)
		if err != nil {
			return fail("%v", err)
		}
		img, format, err := load(abs, rp)
		if err != nil {
			return fail("%v", err)
		}
		var size int64
		if fi, err := os.Stat(abs); err == nil {
			size = fi.Size()
		}
		d := describe(pp.Rel(abs), img, size, format)
		d["transparent"] = hasTransparency(img)
		list = append(list, d)
		if p.Show && len(res.OutputParts) < maxShown {
			res.OutputParts = append(res.OutputParts, shown(img, pp.Rel(abs)))
		}
	}
	if len(list) == 1 {
		res.Data = list[0]
	} else {
		res.Data = map[string]any{"images": list}
	}
	return res, nil
}

func (m *Module) edit(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Path    string          `json:"path"`
		Steps   json.RawMessage `json:"steps"`
		Output  string          `json:"output"`
		Quality int             `json:"quality"`
		Show    *bool           `json:"show"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fail("bad parameters: %v", err)
	}
	steps, err := decodeSteps(p.Steps)
	if err != nil {
		return fail("%v", err)
	}
	if len(steps) == 0 {
		return fail("give at least one step; the ops are %s", opNames())
	}
	src, pp, err := place(ctx, p.Path, false)
	if err != nil {
		return fail("%v", err)
	}
	img, _, err := load(src, p.Path)
	if err != nil {
		return fail("%v", err)
	}
	img, err = apply(ctx, img, steps)
	if err != nil {
		return fail("%v", err)
	}
	dst := defaultOutput(src, "edited")
	if strings.TrimSpace(p.Output) != "" {
		if dst, _, err = place(ctx, p.Output, true); err != nil {
			return fail("%v", err)
		}
	}
	n, err := save(img, dst, p.Quality)
	if err != nil {
		return fail("%v", err)
	}
	res := tool.Result{Success: true, Data: describe(pp.Rel(dst), img, n, "")}
	if p.Show == nil || *p.Show {
		res.OutputParts = []tool.OutputPart{shown(img, pp.Rel(dst))}
	}
	return res, nil
}

type region struct {
	X      num    `json:"x"`
	Y      num    `json:"y"`
	Width  num    `json:"width"`
	Height num    `json:"height"`
	Unit   string `json:"unit"`
	Output string `json:"output"`
}

func (m *Module) split(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Path    string          `json:"path"`
		Regions json.RawMessage `json:"regions"`
		Steps   json.RawMessage `json:"steps"`
		Quality int             `json:"quality"`
		Show    *bool           `json:"show"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fail("bad parameters: %v", err)
	}
	var regions []region
	rr := p.Regions
	if len(rr) > 0 && rr[0] == '"' {
		var s string
		_ = json.Unmarshal(rr, &s)
		rr = json.RawMessage(s)
	}
	if err := json.Unmarshal(rr, &regions); err != nil || len(regions) == 0 {
		return fail("regions must be a list of {x, y, width, height}")
	}
	if len(regions) > maxRegions {
		return fail("%d parts at most per call", maxRegions)
	}
	steps, err := decodeSteps(p.Steps)
	if err != nil {
		return fail("%v", err)
	}
	src, pp, err := place(ctx, p.Path, false)
	if err != nil {
		return fail("%v", err)
	}
	img, _, err := load(src, p.Path)
	if err != nil {
		return fail("%v", err)
	}
	// Every part is checked and made before any is written: a bad region
	// leaves the workspace as it was.
	type part struct {
		img image.Image
		dst string
	}
	parts := make([]part, 0, len(regions))
	used := map[string]bool{}
	for i, r := range regions {
		cut, err := opCrop(ctx, img, step{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height, Unit: r.Unit})
		if err != nil {
			return fail("region %d: %v", i+1, err)
		}
		if cut, err = apply(ctx, cut, steps); err != nil {
			return fail("region %d: %v", i+1, err)
		}
		dst := ""
		if strings.TrimSpace(r.Output) != "" {
			if dst, _, err = place(ctx, r.Output, true); err != nil {
				return fail("region %d: %v", i+1, err)
			}
		} else {
			for n := i + 1; dst == "" || used[dst] || fileExists(dst); n++ {
				dst = strings.TrimSuffix(src, extOf(src)) + fmt.Sprintf("-part%d", n) + outExt(src)
			}
		}
		if used[dst] {
			return fail("region %d: two parts are saved to the same file %s", i+1, pp.Rel(dst))
		}
		used[dst] = true
		parts = append(parts, part{cut, dst})
	}
	res := tool.Result{Success: true}
	list := make([]map[string]any, 0, len(parts))
	for _, pt := range parts {
		n, err := save(pt.img, pt.dst, p.Quality)
		if err != nil {
			return fail("%s: %v", pp.Rel(pt.dst), err)
		}
		list = append(list, describe(pp.Rel(pt.dst), pt.img, n, ""))
		if (p.Show == nil || *p.Show) && len(res.OutputParts) < maxShown {
			res.OutputParts = append(res.OutputParts, shown(pt.img, pp.Rel(pt.dst)))
		}
	}
	res.Data = map[string]any{"parts": list}
	return res, nil
}

func (m *Module) combine(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Paths      []string `json:"paths"`
		Output     string   `json:"output"`
		Layout     string   `json:"layout"`
		Columns    num      `json:"columns"`
		Size       num      `json:"size"`
		Gap        num      `json:"gap"`
		Background string   `json:"background"`
		Quality    int      `json:"quality"`
		Show       *bool    `json:"show"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fail("bad parameters: %v", err)
	}
	if len(p.Paths) < 2 {
		return fail("give at least two images to combine")
	}
	if len(p.Paths) > maxInputs {
		return fail("%d images at most", maxInputs)
	}
	bg, err := parseColor(p.Background, color.White)
	if err != nil {
		return fail("%v", err)
	}
	imgs := make([]image.Image, 0, len(p.Paths))
	for _, rp := range p.Paths {
		abs, _, err := place(ctx, rp, false)
		if err != nil {
			return fail("%v", err)
		}
		img, _, err := load(abs, rp)
		if err != nil {
			return fail("%v", err)
		}
		imgs = append(imgs, img)
	}
	dst, pp, err := place(ctx, p.Output, true)
	if err != nil {
		return fail("%v", err)
	}
	gap := max(0, int(p.Gap))
	var out image.Image
	switch strings.ToLower(strings.TrimSpace(orStr(p.Layout, "row"))) {
	case "row":
		h := int(p.Size)
		if h <= 0 {
			h = smallest(imgs, func(b image.Rectangle) int { return b.Dy() })
		}
		out = strip(imgs, bg, gap, func(img image.Image) image.Image { return imaging.Resize(img, 0, h, imaging.Lanczos) }, true)
	case "column":
		w := int(p.Size)
		if w <= 0 {
			w = smallest(imgs, func(b image.Rectangle) int { return b.Dx() })
		}
		out = strip(imgs, bg, gap, func(img image.Image) image.Image { return imaging.Resize(img, w, 0, imaging.Lanczos) }, false)
	case "grid":
		cols := int(p.Columns)
		if cols <= 0 {
			cols = int(math.Ceil(math.Sqrt(float64(len(imgs)))))
		}
		cell := int(p.Size)
		if cell <= 0 {
			cell = smallest(imgs, func(b image.Rectangle) int { return min(b.Dx(), b.Dy()) })
		}
		rows := (len(imgs) + cols - 1) / cols
		w, h := cols*cell+(cols-1)*gap, rows*cell+(rows-1)*gap
		if w > maxSide || h > maxSide {
			return fail("the grid would be %dx%d: %d pixels a side at most; give a smaller size", w, h, maxSide)
		}
		canvas := imaging.New(w, h, bg)
		for i, img := range imgs {
			fitted := imaging.Fit(img, cell, cell, imaging.Lanczos)
			fb := fitted.Bounds()
			x, y := (i%cols)*(cell+gap), (i/cols)*(cell+gap)
			canvas = imaging.Overlay(canvas, fitted, image.Pt(x+(cell-fb.Dx())/2, y+(cell-fb.Dy())/2), 1)
		}
		out = canvas
	default:
		return fail("layout is row, column or grid")
	}
	n, err := save(out, dst, p.Quality)
	if err != nil {
		return fail("%v", err)
	}
	res := tool.Result{Success: true, Data: describe(pp.Rel(dst), out, n, "")}
	if p.Show == nil || *p.Show {
		res.OutputParts = []tool.OutputPart{shown(out, pp.Rel(dst))}
	}
	return res, nil
}

// strip lays images one after the other, along a row or a column.
func strip(imgs []image.Image, bg color.Color, gap int, scale func(image.Image) image.Image, row bool) image.Image {
	scaled := make([]image.Image, len(imgs))
	w, h := 0, 0
	for i, img := range imgs {
		scaled[i] = scale(img)
		b := scaled[i].Bounds()
		if row {
			w += b.Dx()
			h = max(h, b.Dy())
		} else {
			h += b.Dy()
			w = max(w, b.Dx())
		}
	}
	if row {
		w += gap * (len(imgs) - 1)
	} else {
		h += gap * (len(imgs) - 1)
	}
	canvas := imaging.New(max(w, 1), max(h, 1), bg)
	at := 0
	for _, img := range scaled {
		b := img.Bounds()
		if row {
			canvas = imaging.Overlay(canvas, img, image.Pt(at, 0), 1)
			at += b.Dx() + gap
		} else {
			canvas = imaging.Overlay(canvas, img, image.Pt(0, at), 1)
			at += b.Dy() + gap
		}
	}
	return canvas
}

func smallest(imgs []image.Image, side func(image.Rectangle) int) int {
	s := side(imgs[0].Bounds())
	for _, img := range imgs[1:] {
		s = min(s, side(img.Bounds()))
	}
	return max(1, min(s, maxSide))
}

func hasTransparency(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return !o.Opaque()
	}
	return false
}

func extOf(p string) string {
	if i := strings.LastIndex(p, "."); i > strings.LastIndex(p, "/") {
		return p[i:]
	}
	return ""
}

func outExt(src string) string {
	switch e := strings.ToLower(extOf(src)); e {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".tif", ".tiff":
		return e
	}
	return ".png"
}
