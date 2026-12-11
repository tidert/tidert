package docextract

import (
	"context"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
	"strings"
	"sync"
	"time"
)

type OCRBackend interface {
	OCR(ctx context.Context, mime string, data []byte) (string, error)
}

type Service struct {
	mu      sync.Mutex
	cache   map[string]string
	pending map[string]struct{}
	ocr     OCRBackend
	timeout time.Duration
}

const cacheCap = 256

func NewService(ocr OCRBackend, timeout time.Duration) *Service {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &Service{
		cache:   make(map[string]string),
		pending: make(map[string]struct{}),
		ocr:     ocr,
		timeout: timeout,
	}
}

func (s *Service) SetOCR(b OCRBackend) {
	s.mu.Lock()
	s.ocr = b
	s.mu.Unlock()
}

func (s *Service) Extract(hash, mime string, data []byte) (string, bool) {
	if hash != "" {
		s.mu.Lock()
		if t, hit := s.cache[hash]; hit {
			s.mu.Unlock()
			return t, t != ""
		}
		s.mu.Unlock()
	}
	if t, ok := Extract(mime, data); ok {
		s.store(hash, t)
		return t, true
	}
	s.mu.Lock()
	hasOCR := s.ocr != nil
	s.mu.Unlock()
	if hasOCR && ocrEligible(mime) {
		s.enqueueOCR(hash, mime, data)
	}
	return "", false
}

func (s *Service) store(hash, text string) {
	if hash == "" {
		return
	}
	s.mu.Lock()
	if len(s.cache) >= cacheCap {
		s.cache = make(map[string]string)
	}
	s.cache[hash] = text
	s.mu.Unlock()
}

func (s *Service) enqueueOCR(hash, mime string, data []byte) {
	s.mu.Lock()
	if hash != "" {
		_, busy := s.pending[hash]
		_, done := s.cache[hash]
		if busy || done {
			s.mu.Unlock()
			return
		}
		s.pending[hash] = struct{}{}
	}
	ocr, timeout := s.ocr, s.timeout
	s.mu.Unlock()
	if ocr == nil {
		return
	}

	cp := make([]byte, len(data))
	copy(cp, data)
	go func() {
		defer safego.Recover("docextract.enqueueOCR")
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		text, err := ocr.OCR(ctx, mime, cp)
		if err != nil {
			text = ""
		}
		s.store(hash, strings.TrimSpace(text))
		if hash != "" {
			s.mu.Lock()
			delete(s.pending, hash)
			s.mu.Unlock()
		}
	}()
}

func ocrEligible(mime string) bool {
	m := normalizeMime(mime)
	return m == "application/pdf" || strings.HasPrefix(m, "image/")
}

var defaultService = NewService(nil, 0)

func SetOCR(b OCRBackend) { defaultService.SetOCR(b) }

const ocrNowTimeout = 3 * time.Minute

func OCRNow(hash, mime string, data []byte) (string, bool) {
	s := defaultService
	s.mu.Lock()
	if t, hit := s.cache[hash]; hash != "" && hit && t != "" {
		s.mu.Unlock()
		return t, true
	}
	b := s.ocr
	s.mu.Unlock()
	if b == nil || !ocrEligible(mime) {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), ocrNowTimeout)
	defer cancel()
	text, err := b.OCR(ctx, mime, data)
	if text = strings.TrimSpace(text); err != nil || text == "" {
		return "", false
	}
	s.store(hash, text)
	return text, true
}

const ScannedNote = "[scanned PDF, text read by OCR — check names, dates and numbers before relying on them]\n"

func ExtractNow(hash, mime string, data []byte) (string, bool) {
	if normalizeMime(mime) != "application/pdf" {
		return defaultService.Extract(hash, mime, data)
	}
	return defaultService.extractPDFNow(hash, mime, data)
}

func (s *Service) extractPDFNow(hash, mime string, data []byte) (string, bool) {
	if hash != "" {
		s.mu.Lock()
		if t, hit := s.cache[hash]; hit {
			s.mu.Unlock()
			return t, t != ""
		}
		s.mu.Unlock()
	}
	if t, ok := Extract(mime, data); ok && strings.TrimSpace(t) != "" {
		s.store(hash, t)
		return t, true
	}
	s.mu.Lock()
	b := s.ocr
	s.mu.Unlock()
	if b == nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), ocrNowTimeout)
	defer cancel()
	text, err := b.OCR(ctx, mime, data)
	if text = strings.TrimSpace(text); err != nil || text == "" {
		s.store(hash, "")
		return "", false
	}
	text = ScannedNote + text
	s.store(hash, text)
	return text, true
}

func CachedExtract(hash, mime string, data []byte) (string, bool) {
	return defaultService.Extract(hash, mime, data)
}
