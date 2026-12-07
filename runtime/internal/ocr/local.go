package ocr

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxPages = 30
	textTimeout     = 2 * time.Minute
	ocrTimeout      = 5 * time.Minute
)

func PDFText(data []byte) string {
	ctx, cancel := context.WithTimeout(context.Background(), textTimeout)
	defer cancel()
	return pdfToText(ctx, data)
}

func LocalOCR(ctx context.Context, data []byte, maxPages int) string {
	if maxPages <= 0 {
		maxPages = defaultMaxPages
	}
	ctx, cancel := context.WithTimeout(ctx, ocrTimeout)
	defer cancel()
	return localOCR(ctx, data, maxPages)
}

func LocalAvailable() bool {
	_, e1 := exec.LookPath("pdftoppm")
	_, e2 := exec.LookPath("tesseract")
	return e1 == nil && e2 == nil
}

type localBackend struct{ maxPages int }

func (b localBackend) OCR(ctx context.Context, mime string, data []byte) (string, error) {
	m := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	if m == "application/pdf" {
		return LocalOCR(ctx, data, b.maxPages), nil
	}
	if strings.HasPrefix(m, "image/") {
		return imageOCR(ctx, data), nil
	}
	return "", nil
}

func imageOCR(ctx context.Context, data []byte) string {
	tess, err := exec.LookPath("tesseract")
	if err != nil {
		return ""
	}
	dir, err := os.MkdirTemp("", "ocrimg-*")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(dir)
	img := filepath.Join(dir, "in")
	if err := os.WriteFile(img, data, 0o600); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, ocrTimeout)
	defer cancel()
	args := []string{img, "stdout"}
	if lang := ocrLangArg(ctx, tess, img); lang != "" {
		args = append(args, "-l", lang)
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, tess, args...)
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return ""
	}
	return out.String()
}

func pdfToText(ctx context.Context, data []byte) string {
	bin, err := exec.LookPath("pdftotext")
	if err != nil {
		return ""
	}
	f, err := os.CreateTemp("", "kbpdf-*.pdf")
	if err != nil {
		return ""
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return ""
	}
	f.Close()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "-q", "-layout", "-nopgbrk", f.Name(), "-") // "-" → stdout
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return ""
	}
	return out.String()
}
func localOCR(ctx context.Context, data []byte, maxPages int) string {
	ppm, err1 := exec.LookPath("pdftoppm")
	tess, err2 := exec.LookPath("tesseract")
	if err1 != nil || err2 != nil {
		return ""
	}
	dir, err := os.MkdirTemp("", "kbocr-*")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		return ""
	}
	if err := exec.CommandContext(ctx, ppm, "-png", "-r", "200", "-l", strconv.Itoa(maxPages), src, filepath.Join(dir, "page")).Run(); err != nil {
		return ""
	}
	imgs, _ := filepath.Glob(filepath.Join(dir, "page*.png"))
	if len(imgs) == 0 {
		return ""
	}
	lang := ocrLangArg(ctx, tess, imgs[0])
	var all strings.Builder
	for _, img := range imgs {
		var out bytes.Buffer
		args := []string{img, "stdout"}
		if lang != "" {
			args = append(args, "-l", lang)
		}
		cmd := exec.CommandContext(ctx, tess, args...)
		cmd.Stdout = &out
		if cmd.Run() == nil {
			all.WriteString(out.String())
			all.WriteByte('\n')
		}
	}
	return all.String()
}

var (
	ocrLangsOnce sync.Once
	ocrInstalled map[string]bool
)

func installedOCRLangs() map[string]bool {
	ocrLangsOnce.Do(func() {
		ocrInstalled = map[string]bool{}
		tess, err := exec.LookPath("tesseract")
		if err != nil {
			return
		}
		out, err := exec.Command(tess, "--list-langs").CombinedOutput()
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(out), "\n") {
			l := strings.TrimSpace(line)
			if l != "" && !strings.Contains(l, " ") { // skip the "List of..." header
				ocrInstalled[l] = true
			}
		}
	})
	return ocrInstalled
}

var scriptToLangs = map[string][]string{
	"Latin":      {"fra", "eng"},
	"Han":        {"chi_sim", "chi_tra"},
	"HanS":       {"chi_sim"},
	"HanS_vert":  {"chi_sim_vert"},
	"HanT":       {"chi_tra"},
	"HanT_vert":  {"chi_tra_vert"},
	"Japanese":   {"jpn"},
	"Korean":     {"kor"},
	"Cyrillic":   {"rus", "ukr", "bul", "srp"},
	"Arabic":     {"ara", "fas", "urd"},
	"Greek":      {"ell"},
	"Hebrew":     {"heb"},
	"Devanagari": {"hin", "mar", "nep", "san"},
	"Bengali":    {"ben"},
	"Tamil":      {"tam"},
	"Thai":       {"tha"},
	"Georgian":   {"kat"},
	"Armenian":   {"hye"},
}

func detectScript(ctx context.Context, tess, img string) string {
	out, err := exec.CommandContext(ctx, tess, img, "stdout", "--psm", "0").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if s := strings.TrimSpace(line); strings.HasPrefix(s, "Script:") {
			return strings.TrimSpace(strings.TrimPrefix(s, "Script:"))
		}
	}
	return ""
}
func ocrLangArg(ctx context.Context, tess, img string) string {
	for _, env := range []string{"FLUXRT_OCR_LANGS", "FLUXRT_KB_OCR_LANGS"} {
		if forced := strings.TrimSpace(os.Getenv(env)); forced != "" {
			return forced
		}
	}
	return pickOCRLangs(installedOCRLangs(), detectScript(ctx, tess, img))
}
func pickOCRLangs(installed map[string]bool, script string) string {
	if len(installed) == 0 {
		return ""
	}
	prefs := scriptToLangs[script]
	if len(prefs) == 0 {
		prefs = []string{"fra", "eng"} // default to Latin
	}
	var pick []string
	for _, l := range prefs {
		if installed[l] {
			pick = append(pick, l)
		}
	}
	if len(pick) == 0 {
		if installed["eng"] {
			return "eng"
		}
		return ""
	}
	return strings.Join(pick, "+")
}
