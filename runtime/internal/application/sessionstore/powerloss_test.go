//go:build linux

package sessionstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

// diskModel keeps what a power cut would leave on disk, by the POSIX rules: a
// file keeps the data it last synced; a name in a directory (a new file, a
// rename) is kept only once that directory is synced. Every sync the store
// makes is one step; image(k) is the disk after a power cut at step k.
type diskModel struct {
	root string
	mu   sync.Mutex
	step int
	data map[uint64][]dataVersion // inode -> its synced contents, oldest first
	dirs map[string][]dirVersion  // directory path -> its synced entries, oldest first
}

type dataVersion struct {
	step    int
	content []byte
}

type dirVersion struct {
	step    int
	entries map[string]dirEntry
}

type dirEntry struct {
	ino uint64
	dir bool
}

func newDiskModel(t *testing.T, root string) *diskModel {
	t.Helper()
	m := &diskModel{root: root, data: map[uint64][]dataVersion{}, dirs: map[string][]dirVersion{}}
	// What is on disk when the model starts is all durable: a restart settled it.
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			entries, err := readEntries(path)
			if err != nil {
				return err
			}
			m.dirs[path] = append(m.dirs[path], dirVersion{step: 0, entries: entries})
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		ino, err := inodeOf(path)
		if err != nil {
			return err
		}
		m.data[ino] = append(m.data[ino], dataVersion{step: 0, content: content})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func inodeOf(path string) (uint64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	return info.Sys().(*syscall.Stat_t).Ino, nil
}

func readEntries(dir string) (map[string]dirEntry, error) {
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]dirEntry, len(list))
	for _, e := range list {
		ino, err := inodeOf(filepath.Join(dir, e.Name()))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		out[e.Name()] = dirEntry{ino: ino, dir: e.IsDir()}
	}
	return out, nil
}

// observe records one sync: a directory's entries, or a file's whole content
// read through its descriptor (its name may already point to another file).
func (m *diskModel) observe(f *os.File) {
	info, err := f.Stat()
	if err != nil {
		panic(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.step++
	if info.IsDir() {
		entries, err := readEntries(f.Name())
		if err != nil {
			panic(err)
		}
		m.dirs[f.Name()] = append(m.dirs[f.Name()], dirVersion{step: m.step, entries: entries})
		return
	}
	content, err := os.ReadFile(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	if err != nil {
		panic(err)
	}
	ino := info.Sys().(*syscall.Stat_t).Ino
	m.data[ino] = append(m.data[ino], dataVersion{step: m.step, content: content})
}

func (m *diskModel) now() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.step
}

// image writes into dst the disk as a power cut at step k leaves it.
func (m *diskModel) image(t *testing.T, k int, dst string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	var build func(src, out string)
	build = func(src, out string) {
		var entries map[string]dirEntry
		for _, v := range m.dirs[src] {
			if v.step <= k {
				entries = v.entries
			}
		}
		for name, e := range entries {
			if e.dir {
				if err := os.MkdirAll(filepath.Join(out, name), 0o755); err != nil {
					t.Fatal(err)
				}
				build(filepath.Join(src, name), filepath.Join(out, name))
				continue
			}
			var content []byte
			for _, v := range m.data[e.ino] {
				if v.step <= k {
					content = v.content
				}
			}
			if err := os.WriteFile(filepath.Join(out, name), content, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	build(m.root, dst)
}

type confirmed struct {
	sid     string
	seq     uint64
	content string
	step    int
}

// Whatever the store confirmed as durable is there after a power cut at any
// later moment: the events of a session that existed, of sessions created on
// the way, with their metadata written as the daemon writes it.
func TestPowerLoss_EveryConfirmedEventSurvives(t *testing.T) {
	bus, paths, stop := setupDurableBusT(t)
	ctx := context.Background()
	old := "s-existing"
	for i := range 3 {
		if _, err := bus.AppendDurable(ctx, msgEvent(old, fmt.Sprintf("before-%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := bus.SyncMetaToDisk(old); err != nil {
		t.Fatal(err)
	}

	model := newDiskModel(t, paths.Root)
	syncObserver = model.observe
	t.Cleanup(func() { syncObserver = nil })

	var done []confirmed
	sids := []string{old, "s-new-1", "s-new-2"}
	for i := range 8 {
		for _, sid := range sids {
			content := fmt.Sprintf("%s-%d", sid, i)
			seq, err := bus.AppendDurable(ctx, msgEvent(sid, content))
			if err != nil {
				t.Fatal(err)
			}
			done = append(done, confirmed{sid: sid, seq: seq, content: content, step: model.now()})
			if i%3 == 2 {
				if err := bus.SyncMetaToDisk(sid); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	stop()
	syncObserver = nil

	last := model.now()
	for k := 0; k <= last; k++ {
		dst := t.TempDir()
		model.image(t, k, dst)
		loaded := map[string]map[uint64]string{}
		for _, c := range done {
			if c.step > k {
				continue
			}
			got, ok := loaded[c.sid]
			if !ok {
				got = map[uint64]string{}
				res, err := Load(NewPaths(dst), c.sid, LoadOptions{Mode: JSONLStrict})
				if err != nil {
					t.Fatalf("power cut at step %d of %d: session %s does not load: %v", k, last, c.sid, err)
				}
				for _, msg := range res.State.Messages {
					got[msg.Seq] = msg.Content
				}
				loaded[c.sid] = got
			}
			if got[c.seq] != c.content {
				t.Fatalf("power cut at step %d of %d: %s seq %d, confirmed at step %d, is lost (have %q)", k, last, c.sid, c.seq, c.step, got[c.seq])
			}
		}
	}
	t.Logf("%d confirmed events checked against %d power cuts", len(done), last+1)
}

func TestPowerLoss_ConcurrentWritersLoseNoConfirmedEvent(t *testing.T) {
	for _, tc := range []struct {
		name string
		tune func(*DiskFlusherConfig)
	}{
		{"serial syncs", func(c *DiskFlusherConfig) { c.SyncParallel = 1 }},
		{"parallel syncs, tiny file cache", func(c *DiskFlusherConfig) { c.SyncParallel = 8; c.FDCachePerShard = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) { powerLossConcurrentWriters(t, tc.tune) })
	}
}

func powerLossConcurrentWriters(t *testing.T, tune func(*DiskFlusherConfig)) {
	bus, paths, stop := setupDurableBusT(t, tune)
	ctx := context.Background()
	model := newDiskModel(t, paths.Root)
	syncObserver = model.observe
	t.Cleanup(func() { syncObserver = nil })

	sids := []string{"s-busy-1", "s-busy-2", "s-busy-3", "s-busy-4", "s-busy-5"}
	var mu sync.Mutex
	var done []confirmed
	var wg sync.WaitGroup
	for w := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 4 {
				sid := sids[(w+i)%len(sids)]
				content := fmt.Sprintf("w%02d-%d", w, i)
				seq, err := bus.AppendDurable(ctx, msgEvent(sid, content))
				if err != nil {
					t.Error(err)
					return
				}
				step := model.now()
				mu.Lock()
				done = append(done, confirmed{sid: sid, seq: seq, content: content, step: step})
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	stop()
	syncObserver = nil

	last := model.now()
	for k := 0; k <= last; k++ {
		dst := t.TempDir()
		model.image(t, k, dst)
		loaded := map[string]map[uint64]string{}
		for _, c := range done {
			if c.step > k {
				continue
			}
			got, ok := loaded[c.sid]
			if !ok {
				got = map[uint64]string{}
				res, err := Load(NewPaths(dst), c.sid, LoadOptions{Mode: JSONLStrict})
				if err != nil {
					t.Fatalf("power cut at step %d of %d: session %s does not load: %v", k, last, c.sid, err)
				}
				for _, msg := range res.State.Messages {
					got[msg.Seq] = msg.Content
				}
				loaded[c.sid] = got
			}
			if got[c.seq] != c.content {
				t.Fatalf("power cut at step %d of %d: %s seq %d, confirmed at step %d, is lost (have %q)", k, last, c.sid, c.seq, c.step, got[c.seq])
			}
		}
	}
	t.Logf("%d events confirmed by concurrent writers, checked against %d power cuts", len(done), last+1)
}

// Compaction moves the oldest events into a snapshot and rewrites the events
// file without them: at no power cut may an event confirmed before or after it
// be missing.
func TestPowerLoss_CompactionLosesNoConfirmedEvent(t *testing.T) {
	bus, paths, stop := setupDurableBusT(t)
	ctx := context.Background()
	sid := "s-compacted"
	var done []confirmed
	add := func(content string, step int) {
		t.Helper()
		seq, err := bus.AppendDurable(ctx, msgEvent(sid, content))
		if err != nil {
			t.Fatal(err)
		}
		if step < 0 {
			step = 0
		}
		done = append(done, confirmed{sid: sid, seq: seq, content: content, step: step})
	}
	for i := range 6 {
		add(fmt.Sprintf("before-%d", i), -1)
	}

	model := newDiskModel(t, paths.Root)
	syncObserver = model.observe
	t.Cleanup(func() { syncObserver = nil })

	state, err := bus.State(sid)
	if err != nil {
		t.Fatal(err)
	}
	c := bus.Compactor(CompactorConfig{Fsync: true})
	if _, err := c.Compact(ctx, state, CompactOptions{TruncateMode: TruncateSync, Gate: bus}); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		content := fmt.Sprintf("after-%d", i)
		seq, err := bus.AppendDurable(ctx, msgEvent(sid, content))
		if err != nil {
			t.Fatal(err)
		}
		done = append(done, confirmed{sid: sid, seq: seq, content: content, step: model.now()})
	}
	stop()
	syncObserver = nil

	last := model.now()
	for k := 0; k <= last; k++ {
		dst := t.TempDir()
		model.image(t, k, dst)
		res, err := Load(NewPaths(dst), sid, LoadOptions{Mode: JSONLStrict})
		if err != nil {
			t.Fatalf("power cut at step %d of %d: the session does not load: %v", k, last, err)
		}
		got := map[uint64]string{}
		for _, msg := range res.State.Messages {
			got[msg.Seq] = msg.Content
		}
		for _, c := range done {
			if c.step <= k && got[c.seq] != c.content {
				t.Fatalf("power cut at step %d of %d: seq %d (%s), confirmed at step %d, is lost", k, last, c.seq, c.content, c.step)
			}
		}
	}
	t.Logf("%d confirmed events checked against %d power cuts around a compaction", len(done), last+1)
}
