package voice

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type OpeningAudio interface {
	Load(key string) ([]int16, bool)
	Store(key string, pcm []int16)
}

func OpeningKey(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:16])
}

type OpeningCache struct {
	dir        string
	maxEntries int

	mu  sync.Mutex
	mem map[string][]int16
}

func NewOpeningCache(dir string, maxEntries int) *OpeningCache {
	if maxEntries <= 0 {
		maxEntries = 500
	}
	return &OpeningCache{dir: dir, maxEntries: maxEntries, mem: map[string][]int16{}}
}

func (c *OpeningCache) path(key string) string { return filepath.Join(c.dir, key+".pcm") }

func (c *OpeningCache) Load(key string) ([]int16, bool) {
	if key == "" {
		return nil, false
	}
	c.mu.Lock()
	pcm, ok := c.mem[key]
	c.mu.Unlock()
	if ok {
		return pcm, true
	}
	if c.dir == "" {
		return nil, false
	}
	b, err := os.ReadFile(c.path(key))
	if err != nil || len(b) < 2 {
		return nil, false
	}
	pcm = make([]int16, len(b)/2)
	for i := range pcm {
		pcm[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	c.remember(key, pcm)
	return pcm, true
}

func (c *OpeningCache) Store(key string, pcm []int16) {
	if key == "" || len(pcm) == 0 {
		return
	}
	c.remember(key, pcm)
	if c.dir == "" {
		return
	}
	safego.Go("voice.persist", func() { c.persist(key, pcm) })
}

func (c *OpeningCache) remember(key string, pcm []int16) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.mem[key]; !ok && len(c.mem) >= c.maxEntries {
		for k := range c.mem {
			delete(c.mem, k)
			break
		}
	}
	c.mem[key] = pcm
}

func (c *OpeningCache) persist(key string, pcm []int16) {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return
	}
	b := make([]byte, len(pcm)*2)
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(v))
	}
	tmp, err := os.CreateTemp(c.dir, ".opening-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), c.path(key)) != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	c.prune()
}

func (c *OpeningCache) prune() {
	entries, err := os.ReadDir(c.dir)
	if err != nil || len(entries) <= c.maxEntries {
		return
	}
	type aged struct {
		name string
		mod  int64
	}
	files := make([]aged, 0, len(entries))
	for _, e := range entries {
		if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".pcm") {
			files = append(files, aged{e.Name(), info.ModTime().UnixNano()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod < files[j].mod })
	for _, f := range files[:max(0, len(files)-c.maxEntries)] {
		_ = os.Remove(filepath.Join(c.dir, f.name))
	}
}
