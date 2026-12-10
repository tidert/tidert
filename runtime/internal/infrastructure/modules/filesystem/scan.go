package filesystem

import (
	"bytes"
	"context"
	"fmt"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

var skipDirs = map[string]struct{}{
	".git": {}, ".hg": {}, ".svn": {}, ".bzr": {},
	"node_modules": {}, ".venv": {}, "venv": {}, "__pycache__": {},
	".mypy_cache": {}, ".pytest_cache": {}, ".ruff_cache": {}, ".tox": {},
	"dist": {}, "build": {}, "target": {}, ".next": {}, ".nuxt": {},
	".idea": {}, ".vscode": {}, ".cache": {}, "vendor": {},
	".svelte-kit": {}, ".turbo": {}, ".parcel-cache": {}, ".angular": {},
	".astro": {}, ".vercel": {}, ".netlify": {}, ".expo": {}, ".docusaurus": {},
	"bower_components": {}, "coverage": {}, ".nyc_output": {},
	".gradle": {}, ".terraform": {}, ".serverless": {}, ".dart_tool": {},
	".pub-cache": {}, "Pods": {}, ".bundle": {},
}

func isSkipped(name, absPath string) bool {
	if _, ok := skipDirs[name]; ok {
		return true
	}

	if name == "git" {
		parent := filepath.Base(filepath.Dir(absPath))
		if parent == ".fluxrt" {
			return true
		}
	}
	return false
}

func IsNoiseDir(name string) bool {
	_, ok := skipDirs[name]
	return ok
}

func isProtectedFile(absPath string) bool {
	parent := filepath.Base(filepath.Dir(absPath))
	base := filepath.Base(absPath)
	return parent == ".fluxrt" && base == "settings.yaml"
}

type grepMatch struct {
	File    string   `json:"file"`
	LineNum int      `json:"line"`
	Ref     string   `json:"ref"`
	Text    string   `json:"text"`
	Before  []string `json:"before,omitempty"`
	After   []string `json:"after,omitempty"`
}

type grepOutput string

const (
	grepContent grepOutput = "content"
	grepFiles   grepOutput = "files_with_matches"
	grepCount   grepOutput = "count"
)

type grepRequest struct {
	root        string
	base        string
	rel         func(abs string) (string, bool)
	confine     func(abs string) bool
	ignore      *ignoreRules
	re          *regexp.Regexp
	literal     []byte
	include     string
	includeAlts []string
	mode        grepOutput
	contextN    int
	maxResults  int
	maxFileSize int64
}

type grepResult struct {
	Matches   []grepMatch
	Files     []string
	Count     int
	Truncated bool
	Scanned   int
}

type fileHits struct {
	file    string
	matches []grepMatch
	count   int
}

var bufPool = sync.Pool{New: func() any { b := make([]byte, 64*1024); return &b }}

type fileEnumerator func(yield func(path string) bool)

func acceptFile(req grepRequest, path, name string) bool {
	if req.include != "" {
		matched := false
		for _, pat := range req.includeAlts {
			if ok, _ := filepath.Match(pat, name); ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if req.ignore != nil {
		if rel, ok := relUnder(req.base, path); ok && req.ignore.ignored(rel, false) {
			return false
		}
	}
	if req.confine != nil && !req.confine(path) {
		return false
	}
	return true
}

func walkEnum(req grepRequest) fileEnumerator {
	return func(yield func(string) bool) {
		_ = filepath.WalkDir(req.root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if isSkipped(d.Name(), p) && p != req.root {
					return filepath.SkipDir
				}
				if req.ignore != nil && p != req.root {
					if rel, ok := relUnder(req.base, p); ok && req.ignore.ignored(rel, true) {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			if isProtectedFile(p) {
				return nil
			}
			if !acceptFile(req, p, d.Name()) {
				return nil
			}
			if !yield(p) {
				return filepath.SkipAll
			}
			return nil
		})
	}
}

func listEnum(req grepRequest, files []string) fileEnumerator {
	return func(yield func(string) bool) {
		for _, p := range files {
			if !acceptFile(req, p, filepath.Base(p)) {
				continue
			}
			if !yield(p) {
				return
			}
		}
	}
}

func runGrep(ctx context.Context, req grepRequest, enum fileEnumerator) (grepResult, error) {

	workers := runtime.GOMAXPROCS(0) * 4
	if workers < 4 {
		workers = 4
	}
	if workers > 64 {
		workers = 64
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	paths := make(chan string, 256)
	out := make(chan fileHits, workers)
	var scanned int64
	var capped atomic.Bool

	go func() {
		defer safego.Recover("filesystem.runGrep")
		defer close(paths)
		enum(func(p string) bool {
			if ctx.Err() != nil || capped.Load() {
				return false
			}
			select {
			case paths <- p:
				return true
			case <-ctx.Done():
				return false
			}
		})
	}()

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer safego.Recover("filesystem.runGrep")
			defer wg.Done()
			for p := range paths {
				if ctx.Err() != nil || capped.Load() {
					return
				}
				atomic.AddInt64(&scanned, 1)
				fh := scanFile(p, req)
				if fh.count == 0 && len(fh.matches) == 0 {
					continue
				}
				rel, ok := req.rel(p)
				if !ok {
					continue
				}
				fh.file = rel
				for i := range fh.matches {
					fh.matches[i].File = rel
					fh.matches[i].Ref = fmt.Sprintf("%s:%d", rel, fh.matches[i].LineNum)
				}
				select {
				case out <- fh:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer safego.Recover("filesystem.runGrep")
		wg.Wait()
		close(out)
	}()

	res := grepResult{}
	total := 0
	for fh := range out {
		switch req.mode {
		case grepFiles:
			res.Files = append(res.Files, fh.file)
			total++
		case grepCount:
			res.Count += fh.count
			total += fh.count
		default:
			res.Matches = append(res.Matches, fh.matches...)
			total += len(fh.matches)
		}
		if req.maxResults > 0 && total >= req.maxResults && !capped.Load() {
			res.Truncated = true
			capped.Store(true)
			cancel()
		}
	}
	res.Scanned = int(atomic.LoadInt64(&scanned))

	switch req.mode {
	case grepFiles:
		sort.Strings(res.Files)
		res.Files = dedupSorted(res.Files)
		if req.maxResults > 0 && len(res.Files) > req.maxResults {
			res.Files = res.Files[:req.maxResults]
		}
	case grepCount:

	default:
		sort.SliceStable(res.Matches, func(a, b int) bool {
			if res.Matches[a].File != res.Matches[b].File {
				return res.Matches[a].File < res.Matches[b].File
			}
			return res.Matches[a].LineNum < res.Matches[b].LineNum
		})
		if req.maxResults > 0 && len(res.Matches) > req.maxResults {
			res.Matches = res.Matches[:req.maxResults]
		}
	}
	if err := ctx.Err(); err != nil && !res.Truncated {
		return res, err
	}
	return res, nil
}

func scanFile(path string, req grepRequest) fileHits {
	var fh fileHits
	f, err := os.Open(path)
	if err != nil {
		return fh
	}
	defer f.Close()

	limit := req.maxFileSize
	if limit <= 0 {
		limit = 10 << 20
	}

	bp := bufPool.Get().(*[]byte)
	defer bufPool.Put(bp)
	buf, ok := readInto(bp, f, limit)
	if !ok || isBinary(buf) {
		return fh
	}

	if req.mode == grepFiles {
		if req.matchesBuf(buf) {
			fh.count = 1
		}
		return fh
	}

	offsets := req.matchOffsets(buf)
	if len(offsets) == 0 {
		return fh
	}
	lines := splitKeep(buf)
	starts := lineStartOffsets(lines)
	lastLine := -1
	for _, off := range offsets {
		ln := lineOf(starts, off)
		if ln == lastLine {
			continue
		}
		lastLine = ln
		if req.mode == grepCount {
			fh.count++
			continue
		}
		fh.matches = append(fh.matches, contentMatch(lines, ln, req.contextN))
	}
	return fh
}

func (req grepRequest) matchesBuf(buf []byte) bool {
	if req.literal != nil {
		return bytes.Contains(buf, req.literal)
	}
	return req.re.Match(buf)
}

func (req grepRequest) matchOffsets(buf []byte) []int {
	if req.literal != nil {
		var offs []int
		for off := 0; off < len(buf); {
			i := bytes.Index(buf[off:], req.literal)
			if i < 0 {
				break
			}
			offs = append(offs, off+i)
			off += i + len(req.literal)
		}
		return offs
	}
	locs := req.re.FindAllIndex(buf, -1)
	offs := make([]int, len(locs))
	for i, loc := range locs {
		offs[i] = loc[0]
	}
	return offs
}

func contentMatch(lines [][]byte, i, contextN int) grepMatch {
	gm := grepMatch{LineNum: i + 1, Text: safeLine(lines[i])}
	if contextN > 0 {
		lo := i - contextN
		if lo < 0 {
			lo = 0
		}
		for k := lo; k < i; k++ {
			gm.Before = append(gm.Before, safeLine(lines[k]))
		}
		hi := i + contextN
		if hi >= len(lines) {
			hi = len(lines) - 1
		}
		for k := i + 1; k <= hi; k++ {
			gm.After = append(gm.After, safeLine(lines[k]))
		}
	}
	return gm
}

const maxMatchLineBytes = 2000

func safeLine(raw []byte) string {
	b := trimEOL(raw)
	truncated := false
	if len(b) > maxMatchLineBytes {
		b = b[:maxMatchLineBytes]
		truncated = true
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for _, r := range string(b) {
		switch {
		case r == '\t':
			sb.WriteByte('\t')
		case r == utf8.RuneError || unicode.IsControl(r):
			sb.WriteByte(' ')
		default:
			sb.WriteRune(r)
		}
	}
	s := sb.String()
	if truncated {
		s += " …[line truncated]"
	}
	return s
}

func readInto(bp *[]byte, f *os.File, limit int64) ([]byte, bool) {
	buf := (*bp)[:0]
	r := io.LimitReader(f, limit+1)
	for {
		if len(buf) == cap(buf) {
			grown := make([]byte, len(buf), max2(cap(buf)*2, 64*1024))
			copy(grown, buf)
			buf = grown
		}
		n, e := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if e == io.EOF {
			break
		}
		if e != nil {
			*bp = buf
			return nil, false
		}
	}
	*bp = buf
	if int64(len(buf)) > limit {
		return nil, false
	}
	return buf, true
}

func isBinary(buf []byte) bool {
	n := len(buf)
	if n > 8192 {
		n = 8192
	}
	return bytes.IndexByte(buf[:n], 0) >= 0
}

func splitKeep(buf []byte) [][]byte {
	var out [][]byte
	start := 0
	for i := 0; i < len(buf); i++ {
		if buf[i] == '\n' {
			out = append(out, buf[start:i+1])
			start = i + 1
		}
	}
	if start < len(buf) {
		out = append(out, buf[start:])
	}
	return out
}

func lineStartOffsets(lines [][]byte) []int {
	starts := make([]int, len(lines))
	off := 0
	for i, l := range lines {
		starts[i] = off
		off += len(l)
	}
	return starts
}

func lineOf(starts []int, off int) int {
	i := sort.Search(len(starts), func(i int) bool { return starts[i] > off })
	if i == 0 {
		return 0
	}
	return i - 1
}

func trimEOL(b []byte) []byte { return bytes.TrimRight(b, "\r\n") }

func dedupSorted(s []string) []string {
	if len(s) < 2 {
		return s
	}
	w := 1
	for i := 1; i < len(s); i++ {
		if s[i] != s[w-1] {
			s[w] = s[i]
			w++
		}
	}
	return s[:w]
}

func max2(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func compilePattern(pattern string, multiline bool) (re *regexp.Regexp, literal []byte, err error) {
	if !multiline && regexp.QuoteMeta(pattern) == pattern {
		return nil, []byte(pattern), nil
	}
	flags := "m"
	if multiline {
		flags += "s"
	}
	re, err = regexp.Compile("(?" + flags + ")" + pattern)
	return re, nil, err
}
