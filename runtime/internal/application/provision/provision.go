package provision

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
)

type State string

const (
	StateUnsupported State = "unsupported"
	StateMissing     State = "missing"
	StateQueued      State = "queued"
	StateDownloading State = "downloading"
	StateVerifying   State = "verifying"
	StateInstalling  State = "installing"
	StateReady       State = "ready"
	StateFailed      State = "failed"
)

type Status struct {
	ID          string `json:"id"`
	Bin         string `json:"bin"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	State       State  `json:"state"`
	Progress    int    `json:"progress"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	Error       string `json:"error,omitempty"`
}

type EmitFn func(appID, event string, payload any)

type marker struct {
	SHA256      string `json:"sha256"`
	Exe         string `json:"exe"`
	InstalledAt string `json:"installed_at"`
}

type Provisioner struct {
	root   string
	binDir string
	hc     *http.Client
	log    *slog.Logger
	emit   EmitFn

	mu     sync.Mutex
	status map[string]*Status
	jobs   chan job
}

type job struct {
	appID string
	req   schema.Requirement
	art   schema.PlatformArtifact
}

func New(toolsRoot string, emit EmitFn, log *slog.Logger) *Provisioner {
	if log == nil {
		log = slog.Default()
	}
	p := &Provisioner{
		root:   toolsRoot,
		binDir: filepath.Join(toolsRoot, "bin"),
		hc:     &http.Client{},
		log:    log.With("component", "provision"),
		emit:   emit,
		status: map[string]*Status{},
		jobs:   make(chan job, 256),
	}
	_ = os.MkdirAll(p.binDir, 0o755)
	for i := 0; i < 2; i++ {
		safego.Go("provision.worker", func() { p.worker() })
	}
	return p
}

func (p *Provisioner) BinDir() string { return p.binDir }

func platformKey() string { return runtime.GOOS + "/" + runtime.GOARCH }

func key(r schema.Requirement) string { return r.ID + "@" + r.Version }

func (p *Provisioner) dirFor(r schema.Requirement) string {
	return filepath.Join(p.root, r.ID, r.Version)
}
func (p *Provisioner) markerPath(r schema.Requirement) string {
	return filepath.Join(p.dirFor(r), ".ok")
}

func artifactFor(r schema.Requirement) (schema.PlatformArtifact, bool) {
	if a, ok := r.Platforms[platformKey()]; ok {
		return a, true
	}
	return schema.PlatformArtifact{}, false
}

func (p *Provisioner) ready(r schema.Requirement) bool {
	if _, err := os.Stat(p.markerPath(r)); err != nil {
		return false
	}
	link := filepath.Join(p.binDir, r.EffectiveBin())
	if _, err := os.Stat(link); err != nil {
		return false
	}
	return true
}

func (p *Provisioner) Statuses(reqs []schema.Requirement) []Status {
	out := make([]Status, 0, len(reqs))
	for _, r := range reqs {
		art, supported := artifactFor(r)
		s := Status{
			ID: r.ID, Bin: r.EffectiveBin(), Label: r.EffectiveLabel(),
			Description: r.Description, Version: r.Version, SizeBytes: art.SizeBytes,
		}
		switch {
		case !supported:
			s.State = StateUnsupported
		case p.ready(r):
			s.State = StateReady
			s.Progress = 100
		default:
			p.mu.Lock()
			if live, ok := p.status[key(r)]; ok {
				s.State, s.Progress, s.Error = live.State, live.Progress, live.Error
			} else {
				s.State = StateMissing
			}
			p.mu.Unlock()
		}
		out = append(out, s)
	}
	return out
}

func (p *Provisioner) Missing(reqs []schema.Requirement) []schema.Requirement {
	var out []schema.Requirement
	for _, r := range reqs {
		if _, ok := artifactFor(r); !ok {
			continue
		}
		if !p.ready(r) {
			out = append(out, r)
		}
	}
	return out
}

func (p *Provisioner) AllReady(reqs []schema.Requirement) bool {
	return len(p.Missing(reqs)) == 0
}

func (p *Provisioner) Provision(appID string, reqs []schema.Requirement) {
	for _, r := range p.Missing(reqs) {
		art, _ := artifactFor(r)
		k := key(r)
		p.mu.Lock()
		if s, ok := p.status[k]; ok && (s.State == StateQueued || s.State == StateDownloading ||
			s.State == StateVerifying || s.State == StateInstalling) {
			p.mu.Unlock()
			continue
		}
		p.status[k] = &Status{ID: r.ID, Bin: r.EffectiveBin(), Label: r.EffectiveLabel(),
			Version: r.Version, State: StateQueued, SizeBytes: art.SizeBytes}
		p.mu.Unlock()
		p.emitStatus(appID, r)
		select {
		case p.jobs <- job{appID: appID, req: r, art: art}:
		default:
			safego.Go("provision.run", func() { p.run(job{appID: appID, req: r, art: art}) })
		}
	}
}

func (p *Provisioner) worker() {
	for j := range p.jobs {
		safego.Run("provision.run", func() { p.run(j) })
	}
}

func (p *Provisioner) setState(r schema.Requirement, st State, progress int, errMsg string) {
	p.mu.Lock()
	s, ok := p.status[key(r)]
	if !ok {
		s = &Status{ID: r.ID, Bin: r.EffectiveBin(), Label: r.EffectiveLabel(), Version: r.Version}
		p.status[key(r)] = s
	}
	s.State, s.Error = st, errMsg
	if progress >= 0 {
		s.Progress = progress
	}
	p.mu.Unlock()
}

func (p *Provisioner) emitStatus(appID string, r schema.Requirement) {
	if p.emit == nil {
		return
	}
	p.mu.Lock()
	s := *p.status[key(r)]
	p.mu.Unlock()
	p.emit(appID, "app:requirement_progress", s)
}

func (p *Provisioner) run(j job) {
	r, art := j.req, j.art
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	fail := func(err error) {
		p.log.Warn("requirement provisioning failed", "id", r.ID, "err", err)
		p.setState(r, StateFailed, -1, err.Error())
		p.emitStatus(j.appID, r)
	}

	if !plainName(r.ID) || !plainName(r.EffectiveBin()) || !plainName(r.Version) && r.Version != "" {
		fail(fmt.Errorf("requirement %q: id, bin and version must be plain names, without a path", r.ID))
		return
	}
	if strings.TrimSpace(art.SHA256) == "" {
		fail(fmt.Errorf("requirement %q has no sha256 for %s — refusing to install unverified", r.ID, platformKey()))
		return
	}

	dir := p.dirFor(r)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
		return
	}
	tmp, err := os.CreateTemp(dir, ".dl-*")
	if err != nil {
		fail(err)
		return
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	p.setState(r, StateDownloading, 0, "")
	p.emitStatus(j.appID, r)
	lastPct := -1
	sha, err := download(ctx, p.hc, art.URL, tmpPath, func(done, total int64) {
		pct := 0
		if total > 0 {
			pct = int(done * 100 / total)
		}
		p.setState(r, StateDownloading, pct, "")
		if pct/5 != lastPct/5 {
			lastPct = pct
			p.emitStatus(j.appID, r)
		}
	})
	if err != nil {
		fail(err)
		return
	}

	p.setState(r, StateVerifying, 100, "")
	p.emitStatus(j.appID, r)
	if !strings.EqualFold(sha, strings.TrimSpace(art.SHA256)) {
		fail(fmt.Errorf("sha256 mismatch for %q: got %s want %s", r.ID, sha, art.SHA256))
		return
	}

	p.setState(r, StateInstalling, 100, "")
	p.emitStatus(j.appID, r)
	exe, err := install(art.Format, tmpPath, dir, orDefault(art.Path, r.EffectiveBin()))
	if err != nil {
		fail(err)
		return
	}
	if err := p.link(r.EffectiveBin(), exe); err != nil {
		fail(err)
		return
	}

	if c := strings.TrimSpace(r.Check); c != "" {
		if err := p.check(ctx, r.EffectiveBin(), c); err != nil {
			fail(fmt.Errorf("post-install check failed (%s): %w", c, err))
			return
		}
	}

	if err := p.writeMarker(r, sha, exe); err != nil {
		fail(err)
		return
	}
	p.setState(r, StateReady, 100, "")
	p.emitStatus(j.appID, r)
	p.log.Info("requirement ready", "id", r.ID, "version", r.Version, "exe", exe)
}

// link publishes the installed tool under the name commands will use.
//
// On Windows that name has to carry .exe: the shell resolves a bare "tectonic"
// through PATHEXT, and a file with no extension is not executable at all. The
// tool landed in bin/ and still could not be run.
func linkName(name, exe, goos string) string {
	if goos != "windows" || filepath.Ext(name) != "" {
		return name
	}
	if ext := filepath.Ext(exe); ext != "" {
		return name + ext
	}
	return name + ".exe"
}

func (p *Provisioner) link(name, exe string) error {
	dst := filepath.Join(p.binDir, linkName(name, exe, runtime.GOOS))
	_ = os.Remove(dst)
	if err := os.Symlink(exe, dst); err == nil {
		return nil
	}
	return copyFile(exe, dst, 0o755)
}

// check runs a requirement's post-install check. The check is the installed
// binary and its arguments, run directly from the tools directory: never a
// shell line, so a manifest cannot run anything else on this machine.
func (p *Provisioner) check(ctx context.Context, bin, command string) error {
	args := strings.Fields(command)
	if len(args) == 0 {
		return nil
	}
	if args[0] != bin {
		return fmt.Errorf("check must run the installed binary %q, not %q", bin, args[0])
	}
	for _, a := range args[1:] {
		if strings.ContainsAny(a, "|&;<>$`\\\"'(){}*?~\n") {
			return fmt.Errorf("check argument %q is not a plain argument", a)
		}
	}
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	exe := filepath.Join(p.binDir, linkName(bin, bin, runtime.GOOS))
	cmd := exec.CommandContext(c, exe, args[1:]...)
	cmd.Env = append(os.Environ(), "PATH="+p.binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return cmd.Run()
}

func (p *Provisioner) writeMarker(r schema.Requirement, sha, exe string) error {
	b, _ := json.Marshal(marker{SHA256: sha, Exe: exe, InstalledAt: time.Now().UTC().Format(time.RFC3339)})
	return os.WriteFile(p.markerPath(r), b, 0o644)
}

// plainName says whether a manifest value can name a file in the tools
// directory: no separator, no parent reference, nothing hidden.
func plainName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\:`) && !strings.HasPrefix(s, ".")
}
