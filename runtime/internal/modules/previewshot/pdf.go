package previewshot

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/go-rod/rod"
)

// pdf.js (legacy ESM build) embedded so a PDF preview renders entirely inside the
// worker's Chromium — no CDN, no system binary. Only the core + worker are needed;
// pdf.js runs the worker from a blob URL we build in the page.
//
//go:embed pdfjs/pdf.min.mjs
var pdfjsCore string

//go:embed pdfjs/pdf.worker.min.mjs
var pdfjsWorker string

const (
	pdfFetchTimeout  = 12 * time.Second
	pdfRenderTimeout = 20 * time.Second
	pdfMaxBytes      = 40 << 20 // never buffer an absurd PDF for a thumbnail
)

// Minimal, self-contained page: a white canvas pdf.js paints one page onto.
const pdfShellHTML = `<!doctype html><meta charset="utf-8">` +
	`<style>html,body{margin:0;padding:0;background:#fff;overflow:hidden}` +
	`::-webkit-scrollbar{display:none}#c{display:block}</style>` +
	`<canvas id="c"></canvas>`

// Renders page `pageNum` (1-based, clamped to doc.numPages). Resolves
// {pageCount, page} so the Go caller can drive multipage Sight Loop.
const pdfRenderJS = `(pdfSrc, wSrc, b64, width, pageNum) => new Promise((resolve, reject) => {
  (async () => {
    try {
      const lib = await import(URL.createObjectURL(new Blob([pdfSrc], {type:'text/javascript'})));
      lib.GlobalWorkerOptions.workerSrc = URL.createObjectURL(new Blob([wSrc], {type:'text/javascript'}));
      const bin = atob(b64);
      const data = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) data[i] = bin.charCodeAt(i);
      const doc = await lib.getDocument({data, disableAutoFetch:true, disableStream:true}).promise;
      const pageCount = doc.numPages | 0;
      let want = Number(pageNum);
      if (!Number.isFinite(want) || want < 1) want = 1;
      want = Math.min(Math.max(1, Math.floor(want)), Math.max(1, pageCount));
      const page = await doc.getPage(want);
      const base = page.getViewport({scale:1});
      const scale = Math.min(3, Math.max(0.2, width / base.width));
      const vp = page.getViewport({scale});
      const c = document.getElementById('c');
      c.width = Math.ceil(vp.width);
      c.height = Math.ceil(vp.height);
      await page.render({canvasContext: c.getContext('2d'), viewport: vp}).promise;
      resolve(JSON.stringify({ pageCount, page: want }));
    } catch (e) { reject(new Error(String((e && e.message) || e))); }
  })();
})`

type pdfRenderMeta struct {
	PageCount int `json:"pageCount"`
	Page      int `json:"page"`
}

// renderPDF fetches the PDF over HTTP (in the worker, off the daemon), decodes the
// requested page with pdf.js inside the page, and screenshots the viewport.
func (m *Module) renderPDF(ctx context.Context, page *rod.Page, target string, format string, pageNum int) ([]byte, pdfRenderMeta, error) {
	var meta pdfRenderMeta
	data, err := fetchPDFBytes(ctx, target)
	if err != nil {
		return nil, meta, err
	}
	if err := page.SetDocumentContent(pdfShellHTML); err != nil {
		return nil, meta, fmt.Errorf("set content: %w", err)
	}
	if pageNum < 1 {
		pageNum = 1
	}
	b64 := base64.StdEncoding.EncodeToString(data)
	obj, err := page.Timeout(pdfRenderTimeout).Eval(pdfRenderJS, pdfjsCore, pdfjsWorker, b64, viewportW, pageNum)
	if err != nil {
		return nil, meta, fmt.Errorf("render: %w", err)
	}
	if obj != nil {
		_ = json.Unmarshal([]byte(obj.Value.Str()), &meta)
	}
	if meta.Page < 1 {
		meta.Page = pageNum
	}
	buf, err := page.Timeout(shotTimeout).Screenshot(false, shotOpts(format))
	if err != nil {
		return nil, meta, fmt.Errorf("screenshot: %w", err)
	}
	return buf, meta, nil
}

func fetchPDFBytes(ctx context.Context, target string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, pdfFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch pdf: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch pdf: status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, pdfMaxBytes))
	if err != nil {
		return nil, fmt.Errorf("read pdf: %w", err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("fetch pdf: empty body")
	}
	return data, nil
}
