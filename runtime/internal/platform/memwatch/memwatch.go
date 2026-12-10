package memwatch

import (
	"context"
	"fmt"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"runtime/metrics"
	rpprof "runtime/pprof"
	"strconv"
	"strings"
	"time"
)

const (
	envPprofAddr = "FLUXRT_PPROF_ADDR"
	envThreshold = "FLUXRT_MEMWATCH_MB"
	envDir       = "FLUXRT_MEMWATCH_DIR"
	growthFactor = 1.5
	minInterval  = time.Minute
	pollEvery    = 5 * time.Second
)

type Config struct {
	PprofAddr   string
	ThresholdMB int
	Dir         string
	Poll        time.Duration
	Read        func() uint64
}

func FromEnv(dataDir string) Config {
	mb, _ := strconv.Atoi(strings.TrimSpace(os.Getenv(envThreshold)))
	dir := strings.TrimSpace(os.Getenv(envDir))
	if dir == "" && dataDir != "" {
		dir = filepath.Join(dataDir, "diag")
	}
	return Config{PprofAddr: strings.TrimSpace(os.Getenv(envPprofAddr)), ThresholdMB: mb, Dir: dir}
}

func Start(ctx context.Context, cfg Config, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	if cfg.PprofAddr != "" {
		if err := servePprof(ctx, cfg.PprofAddr, log); err != nil {
			log.Warn("memwatch: pprof not started", "addr", cfg.PprofAddr, "err", err)
		}
	}
	if cfg.ThresholdMB > 0 && cfg.Dir != "" {
		w := &watcher{cfg: cfg, log: log}
		if w.cfg.Poll <= 0 {
			w.cfg.Poll = pollEvery
		}
		if w.cfg.Read == nil {
			w.cfg.Read = heapBytes
		}
		safego.Go("memwatch.loop", func() { w.loop(ctx) })
		log.Info("memwatch: watching heap", "threshold_mb", cfg.ThresholdMB, "dir", cfg.Dir)
	}
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func servePprof(ctx context.Context, addr string, log *slog.Logger) error {
	if !loopback(addr) {
		return fmt.Errorf("refusing a non-loopback address")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		defer safego.Recover("memwatch.servePprof")
		_ = srv.Serve(ln)
	}()
	go func() {
		defer safego.Recover("memwatch.servePprof")
		<-ctx.Done()
		_ = srv.Close()
	}()
	log.Info("memwatch: pprof listening", "addr", ln.Addr().String())
	return nil
}

func heapBytes() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return s[0].Value.Uint64()
}

type watcher struct {
	cfg      Config
	log      *slog.Logger
	next     uint64
	lastDump time.Time
}

func (w *watcher) loop(ctx context.Context) {
	t := time.NewTicker(w.cfg.Poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.check(time.Now())
		}
	}
}

func (w *watcher) check(now time.Time) bool {
	if w.next == 0 {
		w.next = uint64(w.cfg.ThresholdMB) << 20
	}
	heap := w.cfg.Read()
	if heap < w.next || now.Sub(w.lastDump) < minInterval {
		return false
	}
	w.lastDump = now
	w.next = uint64(float64(heap) * growthFactor)
	files, err := dump(w.cfg.Dir, now, heap)
	if err != nil {
		w.log.Warn("memwatch: dump failed", "heap_mb", heap>>20, "err", err)
		return false
	}
	w.log.Warn("memwatch: heap above threshold, profile written", "heap_mb", heap>>20, "next_mb", w.next>>20, "files", files)
	return true
}

func dump(dir string, now time.Time, heap uint64) ([]string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	stamp := fmt.Sprintf("%s-%dmb", now.UTC().Format("20060102-150405"), heap>>20)
	var out []string
	for _, p := range []struct {
		name  string
		file  string
		debug int
	}{
		{"heap", "heap-" + stamp + ".pprof", 0},
		{"goroutine", "goroutines-" + stamp + ".txt", 2},
	} {
		path := filepath.Join(dir, p.file)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return out, err
		}
		err = rpprof.Lookup(p.name).WriteTo(f, p.debug)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return out, err
		}
		out = append(out, path)
	}
	return out, nil
}
