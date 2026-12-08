package previewshot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

// layoutAudit runs in the page and lists what a customer's screen would show wrong: the page wider
// than the screen, something sticking out, a control too small for a finger, text too small to read,
// a word or a price split across two lines, a picture that did not load.
const layoutAudit = `() => {
  const W = document.documentElement.clientWidth;
  const clipped = (e) => { for (let p = e.parentElement; p; p = p.parentElement) if (/(hidden|auto|scroll|clip)/.test(getComputedStyle(p).overflowX)) return true; return false; };
  const visible = (e) => { const r = e.getBoundingClientRect(); const s = getComputedStyle(e); return r.width > 0 && r.height > 0 && s.visibility !== "hidden" && s.display !== "none" && Number(s.opacity) > 0.05; };
  const name = (e) => (e.getAttribute("aria-label") || e.textContent || e.tagName).trim().replace(/\s+/g, " ").slice(0, 40);
  const out = [];
  if (document.documentElement.scrollWidth > W + 1) out.push("the page is " + document.documentElement.scrollWidth + "px wide on a " + W + "px screen");
  for (const e of document.querySelectorAll("body *")) {
    const r = e.getBoundingClientRect();
    if (r.right > W + 1 && !clipped(e) && getComputedStyle(e).position !== "fixed" && visible(e)) out.push("sticks out of the screen: " + name(e));
  }
  for (const e of document.querySelectorAll("button, a[href], summary")) {
    if (!visible(e) || (clipped(e) && e.getBoundingClientRect().right > W)) continue;
    const r = e.getBoundingClientRect();
    if (r.height < 32 && r.width < 40) out.push("too small to tap (" + Math.round(r.width) + "x" + Math.round(r.height) + "): " + name(e));
  }
  for (const e of document.querySelectorAll("body *")) {
    if (![...e.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim()) || !visible(e)) continue;
    const fs = parseFloat(getComputedStyle(e).fontSize);
    if (fs < 11) out.push("text " + fs + "px, too small: " + name(e));
  }
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const el = n.parentElement;
    if (!el || !visible(el) || /^(SCRIPT|STYLE)$/.test(el.tagName)) continue;
    const re = /[^\s\-‐‑]+/g;
    for (let m = re.exec(n.textContent); m; m = re.exec(n.textContent)) {
      if (m[0].length < 2) continue;
      const range = document.createRange();
      range.setStart(n, m.index);
      range.setEnd(n, m.index + m[0].length);
      const tops = new Set([...range.getClientRects()].filter((r) => r.width > 0).map((r) => Math.round(r.top)));
      if (tops.size > 1) out.push("word cut across two lines: " + m[0]);
    }
  }
  for (const img of document.querySelectorAll("img")) if (visible(img) && img.complete && img.naturalWidth === 0) out.push("picture not loaded: " + (img.currentSrc || img.src).slice(-60));
  return JSON.stringify([...new Set(out)].slice(0, 40));
}`

const scrollThrough = `async () => {
  for (let y = 0; y < document.body.scrollHeight; y += 600) { window.scrollTo(0, y); await new Promise((r) => setTimeout(r, 60)); }
  window.scrollTo(0, 0);
}`

type layoutParams struct {
	URL    string `json:"url"`
	Widths []int  `json:"widths"`
	Shots  []int  `json:"shots"`
}

// layoutCheck opens a page at each width, scrolls it through so lazy pictures load, and reports
// what is wrong at each; for the widths in shots it also returns the whole page as a JPEG.
func (m *Module) layoutCheck(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p layoutParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err.Error()), nil
	}
	target := strings.TrimSpace(p.URL)
	if target == "" {
		return errResult("url is required"), nil
	}
	if len(p.Widths) == 0 {
		p.Widths = []int{320, 390, 768, 1024, 1440}
	}
	select {
	case m.tabs <- struct{}{}:
		defer func() { <-m.tabs }()
	case <-ctx.Done():
		return errResult("preview capture busy, try again shortly"), nil
	}
	br, err := m.ensureBrowser()
	if err != nil {
		return errResult(err.Error()), nil
	}
	problems := map[string][]string{}
	shots := map[string]string{}
	for _, w := range p.Widths {
		found, shot, err := m.auditAt(ctx, br, target, w, containsInt(p.Shots, w))
		if err != nil {
			return errResult(fmt.Sprintf("at %dpx: %s", w, err)), nil
		}
		if len(found) > 0 {
			problems[fmt.Sprint(w)] = found
		}
		if shot != "" {
			shots[fmt.Sprint(w)] = shot
		}
	}
	return tool.Result{Success: true, Data: map[string]any{"problems": problems, "shots": shots}}, nil
}

func (m *Module) auditAt(ctx context.Context, br *rod.Browser, target string, width int, shot bool) ([]string, string, error) {
	page, err := br.Page(proto.TargetCreateTarget{})
	if err != nil {
		return nil, "", err
	}
	page = page.Context(ctx)
	defer func() { _ = page.Close() }()
	h := 900
	if width < 768 {
		h = 800
	}
	_ = page.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: width, Height: h, DeviceScaleFactor: 1, Mobile: width < 768})
	if err := page.Timeout(navTimeout).Navigate(target); err != nil {
		return nil, "", fmt.Errorf("navigate: %w", err)
	}
	if err := page.Timeout(navTimeout).WaitLoad(); err != nil {
		return nil, "", fmt.Errorf("wait load: %w", err)
	}
	pause := func(d time.Duration) error {
		select {
		case <-time.After(d):
			return nil
		case <-ctx.Done():
			return fmt.Errorf("check canceled")
		}
	}
	if err := pause(2 * time.Second); err != nil {
		return nil, "", err
	}
	_, _ = page.Timeout(20 * time.Second).Eval(scrollThrough)
	if err := pause(time.Second); err != nil {
		return nil, "", err
	}
	res, err := page.Timeout(20 * time.Second).Eval(layoutAudit)
	if err != nil {
		return nil, "", fmt.Errorf("audit: %w", err)
	}
	var found []string
	_ = json.Unmarshal([]byte(res.Value.Str()), &found)
	img := ""
	if shot {
		if buf, err := page.Timeout(shotTimeout).Screenshot(true, shotOpts("jpeg")); err == nil && len(buf) > 0 {
			img = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf)
		}
	}
	return found, img, nil
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
