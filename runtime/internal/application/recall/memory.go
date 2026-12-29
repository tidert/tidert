package recall

import (
	"container/list"
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
)

const DerivationVersion = 2

// Embedder computes dense semantic vectors for passages ("passage") and queries ("query").
// Optional: when nil or temporarily unavailable, Memory still answers with bilingual
// morphological + associative concept (@c_*) + episodic hybrid retrieval in sub-millisecond time.
type Embedder interface {
	EmbedRecall(ctx context.Context, role string, texts []string) ([][]float32, error)
}

type Settings struct {
	PassageBytes      int
	ContextBytes      int
	MaxSessions       int
	MaxToolParts      int
	FuseK             float64
	Params            Params
	Dir               func(sessionID string) string
	Embedder          Embedder
	QueryEmbedTimeout time.Duration
}

func DefaultSettings() Settings {
	return Settings{
		PassageBytes:      800,
		ContextBytes:      400,
		MaxSessions:       256,
		MaxToolParts:      256,
		FuseK:             60,
		Params:            DefaultParams(),
		QueryEmbedTimeout: 120 * time.Millisecond,
	}
}

func (s Settings) normalized() Settings {
	d := DefaultSettings()
	if s.PassageBytes <= 0 {
		s.PassageBytes = d.PassageBytes
	}
	if s.ContextBytes < 0 {
		s.ContextBytes = 0
	}
	if s.MaxSessions <= 0 {
		s.MaxSessions = d.MaxSessions
	}
	if s.MaxToolParts <= 0 {
		s.MaxToolParts = d.MaxToolParts
	}
	if s.FuseK <= 0 {
		s.FuseK = d.FuseK
	}
	if s.QueryEmbedTimeout <= 0 {
		s.QueryEmbedTimeout = d.QueryEmbedTimeout
	}
	return s
}

type Unit struct {
	Session string
	Seq     uint64
	Part    int
	Start   int
	End     int
	Time    int64
	Role    string
	Text    string
}

type Result struct {
	Unit
	Score float64
}

type Source interface {
	Transcript(sessionID string) ([]sessionstore.Message, error)
}

// StreamingSource is an optional fast path implemented by sessionstore.Bus to
// stream indexable messages and compaction episodes strictly after afterSeq
// without reading or allocating the full JSONL history into RAM.
type StreamingSource interface {
	StreamRecallMessages(sessionID string, afterSeq uint64, fn func(sessionstore.Message) bool) error
}

// unitEntry keeps in-RAM metadata compact (~40 bytes + short session ID; zero
// passage body strings in heap RAM whenever diskSegment is active).
type unitEntry struct {
	session    string
	seq        uint64
	time       int64
	textOffset int64
	textLen    uint32
	part       uint16
	roleCode   uint8
	inlineText string
}

type Memory struct {
	set   Settings
	src   Source
	mu    sync.Mutex
	byID  map[string]*list.Element
	order *list.List
}

type sessionMemory struct {
	id        string
	mu        sync.RWMutex
	units     []unitEntry
	own       *Index
	ctx       *Index
	seg       *diskSegment
	vecs      *diskVectors
	embedBusy bool
	upTo      map[string]uint64
	tail      map[string]string
	ready     bool
	building  bool
	pending   []pendingMsg
	loading   map[string][]sessionstore.Message
}

type pendingMsg struct {
	session string
	msg     sessionstore.Message
}

func NewMemory(src Source, s Settings) *Memory {
	return &Memory{set: s.normalized(), src: src, byID: map[string]*list.Element{}, order: list.New()}
}

func (sm *sessionMemory) closeFiles() {
	if sm == nil {
		return
	}
	if sm.seg != nil {
		sm.seg.close()
	}
	if sm.vecs != nil {
		sm.vecs.close()
	}
}

func (sm *sessionMemory) textOf(idx int) string {
	if idx < 0 || idx >= len(sm.units) {
		return ""
	}
	u := &sm.units[idx]
	if u.inlineText != "" || sm.seg == nil {
		return u.inlineText
	}
	return sm.seg.readText(u.textOffset, u.textLen)
}

func (sm *sessionMemory) unitOf(idx int) Unit {
	u := &sm.units[idx]
	return Unit{
		Session: u.session,
		Seq:     u.seq,
		Part:    int(u.part),
		Time:    u.time,
		Role:    decodeRole(u.roleCode),
		Text:    sm.textOf(idx),
	}
}

func (m *Memory) session(sid string, create bool) *sessionMemory {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el, ok := m.byID[sid]; ok {
		m.order.MoveToFront(el)
		return el.Value.(*sessionMemory)
	}
	if !create {
		return nil
	}
	sm := &sessionMemory{
		id:      sid,
		own:     NewIndex(m.set.Params, SemanticConceptAnalyzer()),
		ctx:     NewIndex(m.set.Params, ExactCodeAnalyzer()),
		upTo:    map[string]uint64{},
		tail:    map[string]string{},
		loading: map[string][]sessionstore.Message{},
	}
	m.byID[sid] = m.order.PushFront(sm)
	for m.order.Len() > m.set.MaxSessions {
		last := m.order.Back()
		m.order.Remove(last)
		evicted := last.Value.(*sessionMemory)
		delete(m.byID, evicted.id)
		evicted.mu.Lock()
		evicted.closeFiles()
		evicted.mu.Unlock()
	}
	return sm
}

func (m *Memory) Observe(ev sessionstore.Event) {
	m.ObserveInto(ev.SessionID, ev)
}

func EventMessage(ev sessionstore.Event) (sessionstore.Message, bool) {
	if msg, ok := sessionstore.RecallEventMessage(&ev); ok {
		return msg, true
	}
	switch {
	case ev.Type == sessionstore.EventToolResult && ev.Tool != nil && ev.Tool.CallID != "":
		return sessionstore.ToolResultMessage(&ev), true
	case ev.Message != nil && indexedEvent(ev.Type) && ev.Message.Role != "system":
		seq := ev.Seq
		msg := sessionstore.Message{Seq: seq, Role: ev.Message.Role, TsUnixNano: ev.TsUnixNano}
		msg.Parts, msg.Content, msg.ToolCallIDs, msg.Attachments = sessionstore.NormalizeMessageParts(ev.Message)
		return msg, true
	}
	return sessionstore.Message{}, false
}

func (m *Memory) ObserveInto(key string, ev sessionstore.Event) {
	if ev.SessionID == "" || key == "" {
		return
	}
	msg, ok := EventMessage(ev)
	if !ok {
		return
	}
	sm := m.session(key, false)
	if sm == nil {
		return
	}
	sm.mu.Lock()
	if !sm.ready {
		sm.pending = append(sm.pending, pendingMsg{ev.SessionID, msg})
		sm.mu.Unlock()
		return
	}
	if waiting, busy := sm.loading[ev.SessionID]; busy {
		sm.loading[ev.SessionID] = append(waiting, msg)
		sm.mu.Unlock()
		return
	}
	added := m.addLocked(sm, ev.SessionID, msg)
	sm.mu.Unlock()
	if added > 0 {
		m.scheduleEmbeddings(sm)
	}
}

func (m *Memory) Include(key, sid string) bool {
	sm := m.session(key, false)
	if sm == nil {
		return false
	}
	sm.mu.Lock()
	if _, busy := sm.loading[sid]; busy || !sm.ready {
		sm.mu.Unlock()
		return false
	}
	sm.loading[sid] = nil
	after := sm.upTo[sid]
	sm.mu.Unlock()

	added := 0
	if ss, ok := m.src.(StreamingSource); ok {
		var streamed []sessionstore.Message
		_ = ss.StreamRecallMessages(sid, after, func(msg sessionstore.Message) bool {
			streamed = append(streamed, msg)
			return true
		})
		if len(streamed) > 0 {
			sm.mu.Lock()
			for i := range streamed {
				added += m.addLocked(sm, sid, streamed[i])
			}
			for _, msg := range sm.loading[sid] {
				added += m.addLocked(sm, sid, msg)
			}
			delete(sm.loading, sid)
			sm.mu.Unlock()
			if added > 0 {
				m.scheduleEmbeddings(sm)
			}
			return true
		}
	}

	msgs, _ := m.src.Transcript(sid)
	sm.mu.Lock()
	for i := range msgs {
		added += m.addLocked(sm, sid, msgs[i])
	}
	for _, msg := range sm.loading[sid] {
		added += m.addLocked(sm, sid, msg)
	}
	delete(sm.loading, sid)
	sm.mu.Unlock()
	if added > 0 {
		m.scheduleEmbeddings(sm)
	}
	return true
}

func (m *Memory) Ready(key string) bool {
	sm := m.session(key, false)
	if sm == nil {
		return false
	}
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.ready
}

func indexedEvent(t sessionstore.EventType) bool {
	switch t {
	case sessionstore.EventUserMessage, sessionstore.EventAssistantMessage:
		return true
	}
	return false
}

func (m *Memory) Warm(sid string) {
	m.WarmFrom(sid, []string{sid})
}

func (m *Memory) WarmFrom(key string, sessions []string) {
	sm := m.session(key, true)
	sm.mu.Lock()
	if sm.ready || sm.building {
		sm.mu.Unlock()
		return
	}
	sm.building = true
	sm.mu.Unlock()

	var seg *diskSegment
	var vecs *diskVectors
	var dir string
	if len(sessions) == 1 && sessions[0] == key && m.set.Dir != nil && !strings.HasPrefix(key, "\x00") {
		dir = m.set.Dir(key)
	}
	if dir != "" {
		sm.mu.Lock()
		ds, err := openDiskSegment(dir, func(rec segmentRecord) {
			m.replayDiskRecordLocked(sm, key, rec)
		})
		if err == nil {
			seg = ds
			sm.seg = ds
		}
		vecs = openDiskVectors(dir)
		sm.vecs = vecs
		sm.mu.Unlock()
	} else {
		sm.mu.Lock()
		sm.vecs = openDiskVectors("")
		sm.mu.Unlock()
	}

	if ss, ok := m.src.(StreamingSource); ok {
		for _, sid := range sessions {
			sm.mu.RLock()
			after := sm.upTo[sid]
			sm.mu.RUnlock()
			streamedAny := false
			_ = ss.StreamRecallMessages(sid, after, func(msg sessionstore.Message) bool {
				streamedAny = true
				sm.mu.Lock()
				m.addLocked(sm, sid, msg)
				sm.mu.Unlock()
				return true
			})
			// Fallback to Transcript when in-memory test Bus has no disk Root configured.
			if !streamedAny && after == 0 {
				if msgs, _ := m.src.Transcript(sid); len(msgs) > 0 {
					sm.mu.Lock()
					for j := range msgs {
						m.addLocked(sm, sid, msgs[j])
					}
					sm.mu.Unlock()
				}
			}
		}
	} else {
		for _, sid := range sessions {
			msgs, _ := m.src.Transcript(sid)
			if len(msgs) == 0 {
				continue
			}
			sm.mu.Lock()
			for j := range msgs {
				m.addLocked(sm, sid, msgs[j])
			}
			sm.mu.Unlock()
		}
	}

	sm.mu.Lock()
	for _, p := range sm.pending {
		m.addLocked(sm, p.session, p.msg)
	}
	sm.pending = nil
	sm.ready, sm.building = true, false
	_ = seg
	sm.mu.Unlock()

	m.scheduleEmbeddings(sm)
}

func (m *Memory) replayDiskRecordLocked(sm *sessionMemory, session string, rec segmentRecord) {
	if rec.seq > sm.upTo[session] {
		sm.upTo[session] = rec.seq
	}
	sm.units = append(sm.units, unitEntry{
		session:    session,
		seq:        rec.seq,
		time:       rec.time,
		textOffset: rec.textOffset,
		textLen:    rec.textLen,
		part:       rec.part,
		roleCode:   rec.role,
	})
	sm.own.Add(Doc{Seq: rec.seq, Part: int(rec.part), Time: rec.time, Text: rec.text})
	sm.ctx.Add(Doc{Seq: rec.seq, Part: int(rec.part), Time: rec.time, Text: sm.tail[session] + "\n" + rec.text})
	sm.tail[session] = lastBytes(sm.tail[session]+"\n"+rec.text, m.set.ContextBytes)
}

func (m *Memory) Tracked(sid string) bool {
	return m.session(sid, false) != nil
}

// Forget drops what is held under key; it is built again from disk when next needed.
func (m *Memory) Forget(key string) {
	m.mu.Lock()
	var evicted *sessionMemory
	if el, ok := m.byID[key]; ok {
		m.order.Remove(el)
		evicted = el.Value.(*sessionMemory)
		delete(m.byID, key)
	}
	m.mu.Unlock()
	if evicted != nil {
		evicted.mu.Lock()
		evicted.closeFiles()
		evicted.mu.Unlock()
	}
}

func (m *Memory) Rebuild(sid string) {
	m.Forget(sid)
	m.Warm(sid)
}

// InlineTextBytesForTest reports how many bytes of passage body strings are
// retained in Go heap RAM for sid (0 when disk-backed).
func (m *Memory) InlineTextBytesForTest(sid string) int {
	sm := m.session(sid, false)
	if sm == nil {
		return 0
	}
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	total := 0
	for i := range sm.units {
		total += len(sm.units[i].inlineText)
	}
	return total
}

func selectSpansForRole(role string, spans []Span, maxToolParts int) []Span {
	if role != "tool" || maxToolParts <= 0 || len(spans) <= maxToolParts {
		return spans
	}
	head := maxToolParts / 2
	tail := maxToolParts - head
	out := make([]Span, 0, maxToolParts)
	out = append(out, spans[:head]...)
	out = append(out, spans[len(spans)-tail:]...)
	return out
}

func (m *Memory) addLocked(sm *sessionMemory, session string, msg sessionstore.Message) int {
	if msg.Seq == 0 || msg.Seq <= sm.upTo[session] || msg.Role == "system" {
		return 0
	}
	sm.upTo[session] = msg.Seq
	body := MessageText(msg)
	if strings.TrimSpace(body) == "" {
		return 0
	}
	header := unitHeader(msg)
	rcode := encodeRole(msg.Role)
	spans := selectSpansForRole(msg.Role, Split(body, m.set.PassageBytes), m.set.MaxToolParts)
	added := 0
	for part, sp := range spans {
		fullText := header + body[sp.Start:sp.End]
		entry := unitEntry{
			session:  session,
			seq:      msg.Seq,
			time:     msg.TsUnixNano,
			part:     uint16(min(part, 65535)),
			roleCode: rcode,
		}
		if sm.seg != nil {
			if off, tlen, err := sm.seg.appendRecord(msg.Seq, msg.TsUnixNano, part, rcode, fullText); err == nil {
				entry.textOffset = off
				entry.textLen = tlen
			} else {
				entry.inlineText = fullText
			}
		} else {
			entry.inlineText = fullText
		}
		sm.units = append(sm.units, entry)
		sm.own.Add(Doc{Seq: entry.seq, Part: part, Time: entry.time, Text: fullText})
		sm.ctx.Add(Doc{Seq: entry.seq, Part: part, Time: entry.time, Text: sm.tail[session] + "\n" + fullText})
		sm.tail[session] = lastBytes(sm.tail[session]+"\n"+fullText, m.set.ContextBytes)
		added++
	}
	return added
}

func (m *Memory) scheduleEmbeddings(sm *sessionMemory) {
	if m.set.Embedder == nil || sm == nil {
		return
	}
	sm.mu.Lock()
	if sm.embedBusy || sm.vecs == nil {
		sm.mu.Unlock()
		return
	}
	sm.embedBusy = true
	sm.mu.Unlock()

	safego.Go("recall.embed", func() {
		defer func() {
			sm.mu.Lock()
			sm.embedBusy = false
			sm.mu.Unlock()
		}()
		const batchSize = 32
		for {
			sm.mu.RLock()
			vecs := sm.vecs
			n := len(sm.units)
			if vecs == nil {
				sm.mu.RUnlock()
				return
			}
			var ids []uint32
			var texts []string
			for i := 0; i < n && len(ids) < batchSize; i++ {
				uid := uint32(i)
				if !vecs.has(uid) {
					tx := sm.textOf(i)
					if tx != "" {
						ids = append(ids, uid)
						texts = append(texts, tx)
					}
				}
			}
			sm.mu.RUnlock()
			if len(ids) == 0 {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			embs, err := m.set.Embedder.EmbedRecall(ctx, "passage", texts)
			cancel()
			if err != nil || len(embs) != len(ids) {
				return
			}
			vecs.addBatch(ids, embs)
		}
	})
}

func (m *Memory) Search(sid, query string, k int) ([]Result, bool) {
	return m.searchInternal(sid, query, k, "", "", 0)
}

func (m *Memory) SearchBefore(sid, query string, k int, beforeSeq uint64) ([]Result, bool) {
	return m.searchInternal(sid, query, k, "", sid, beforeSeq)
}

func (m *Memory) SearchExcept(key, query string, k int, except string) ([]Result, bool) {
	return m.searchInternal(key, query, k, except, "", 0)
}

func (m *Memory) searchInternal(key, query string, k int, except string, beforeSession string, beforeSeq uint64) ([]Result, bool) {
	sm := m.session(key, false)
	if sm == nil {
		return nil, false
	}
	sm.mu.RLock()
	ready := sm.ready
	vecs := sm.vecs
	sm.mu.RUnlock()
	if !ready {
		return nil, false
	}

	var qVec []float32
	if m.set.Embedder != nil && vecs != nil && vecs.count() > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), m.set.QueryEmbedTimeout)
		embs, err := m.set.Embedder.EmbedRecall(ctx, "query", []string{query})
		cancel()
		if err == nil && len(embs) == 1 {
			qVec = embs[0]
		}
	}

	sm.mu.RLock()
	defer sm.mu.RUnlock()
	if !sm.ready {
		return nil, false
	}
	n := len(sm.units)
	if n == 0 || k <= 0 {
		return nil, true
	}
	var allow func(doc int) bool
	if except != "" || beforeSeq > 0 {
		allow = func(doc int) bool {
			if doc < 0 || doc >= len(sm.units) {
				return false
			}
			u := &sm.units[doc]
			if except != "" && u.session == except {
				return false
			}
			if beforeSeq > 0 && u.session == beforeSession && u.seq >= beforeSeq {
				return false
			}
			return true
		}
	}
	depth := max(k*4, 64)
	ownHits := pruneLexicalTail(sm.own.LexicalFiltered(query, depth, allow))
	ctxHits := pruneLexicalTail(sm.ctx.LexicalFiltered(query, depth, allow))
	var denseHits []Hit
	if len(qVec) > 0 && sm.vecs != nil {
		denseHits = sm.vecs.search(qVec, n, depth, allow)
	}

	fused := fuseWeightedWithRoles(m.set.FuseK, sm.units,
		weightedHits{weight: 1.30, hits: ownHits},
		weightedHits{weight: 0.85, hits: ctxHits},
		weightedHits{weight: 1.10, hits: denseHits},
	)
	fused = expandCoherentNeighbors(fused, sm.units, allow)

	out := make([]Result, 0, min(k, len(fused)))
	for _, h := range fused {
		if len(out) >= k {
			break
		}
		if h.Doc < 0 || h.Doc >= len(sm.units) {
			continue
		}
		if allow != nil && !allow(h.Doc) {
			continue
		}
		out = append(out, Result{Unit: sm.unitOf(h.Doc), Score: h.Score})
	}
	return out, true
}

type weightedHits struct {
	weight float64
	hits   []Hit
}

func fuseWeightedWithRoles(fuseK float64, units []unitEntry, lists ...weightedHits) []Hit {
	if fuseK <= 0 {
		fuseK = 60
	}
	acc := make(map[int]float64, 64)
	for _, wl := range lists {
		if wl.weight <= 0 || len(wl.hits) == 0 {
			continue
		}
		for rank, h := range wl.hits {
			acc[h.Doc] += wl.weight / (fuseK + float64(rank))
		}
	}
	if len(acc) == 0 {
		return nil
	}
	out := make([]Hit, 0, len(acc))
	for doc, score := range acc {
		if doc >= 0 && doc < len(units) {
			score *= roleWeight(units[doc].roleCode)
		}
		out = append(out, Hit{Doc: doc, Score: score})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Doc > out[j].Doc
	})
	return out
}

// pruneLexicalTail drops low-BM25 tail candidates before rank-only RRF fusion so
// unrelated passages matching a single generic word do not receive near-top RRF scores.
func pruneLexicalTail(hits []Hit) []Hit {
	if len(hits) <= 2 || hits[0].Score <= 0 {
		return hits
	}
	top := hits[0].Score
	for i := 1; i < len(hits); i++ {
		minRatio := 0.24
		if i < 8 {
			minRatio = 0.12
		}
		if hits[i].Score < top*minRatio {
			return hits[:i]
		}
	}
	return hits
}

// expandCoherentNeighbors prunes weak RRF stragglers and brings along immediate
// sibling parts (and part 0 heading) of top user/assistant multi-part hits so
// split answers (such as a heading/tagline in Part 0 and a comparison table in Part 1)
// are never amputated across 800-byte chunk boundaries.
func expandCoherentNeighbors(fused []Hit, units []unitEntry, allow func(doc int) bool) []Hit {
	if len(fused) == 0 {
		return nil
	}
	top := fused[0].Score
	if top > 0 && len(fused) > 6 {
		for i := 6; i < len(fused); i++ {
			if fused[i].Score < top*0.44 {
				fused = fused[:i]
				break
			}
		}
	}
	primaryCount := min(3, len(fused))
	var primaries [3]Hit
	copy(primaries[:primaryCount], fused[:primaryCount])

	idxByDoc := make(map[int]int, len(fused)+6)
	for i, h := range fused {
		idxByDoc[h.Doc] = i
	}
	boost := func(doc int, minScore float64) {
		if allow != nil && !allow(doc) {
			return
		}
		if pos, exists := idxByDoc[doc]; exists {
			if fused[pos].Score < minScore {
				fused[pos].Score = minScore
			}
			return
		}
		idxByDoc[doc] = len(fused)
		fused = append(fused, Hit{Doc: doc, Score: minScore})
	}

	changed := false
	for i := 0; i < primaryCount; i++ {
		p := primaries[i]
		if p.Doc < 0 || p.Doc >= len(units) {
			continue
		}
		u := units[p.Doc]
		if u.roleCode != roleCodeUser && u.roleCode != roleCodeAssistant {
			continue
		}
		if prev := p.Doc - 1; prev >= 0 && units[prev].session == u.session && units[prev].seq == u.seq {
			boost(prev, p.Score*0.91)
			changed = true
		}
		if next := p.Doc + 1; next < len(units) && units[next].session == u.session && units[next].seq == u.seq {
			boost(next, p.Score*0.90)
			changed = true
		}
		if u.part > 1 {
			if head := p.Doc - int(u.part); head >= 0 && units[head].session == u.session && units[head].seq == u.seq && units[head].part == 0 {
				boost(head, p.Score*0.86)
				changed = true
			}
		}
	}
	if changed {
		sort.Slice(fused, func(i, j int) bool {
			if fused[i].Score != fused[j].Score {
				return fused[i].Score > fused[j].Score
			}
			return fused[i].Doc > fused[j].Doc
		})
	}
	return fused
}

func (m *Memory) Stats(sid string) (units int, upTo uint64, ready bool) {
	sm := m.session(sid, false)
	if sm == nil {
		return 0, 0, false
	}
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return len(sm.units), sm.upTo[sid], sm.ready
}

func unitHeader(msg sessionstore.Message) string {
	var b strings.Builder
	if msg.TsUnixNano > 0 {
		b.WriteString("[")
		b.WriteString(time.Unix(0, msg.TsUnixNano).UTC().Format("2006-01-02 15:04 Mon"))
		b.WriteString("] ")
	}
	b.WriteString(msg.Role)
	b.WriteString(": ")
	return b.String()
}

func lastBytes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && s[i]&0xC0 == 0x80 {
		i++
	}
	return s[i:]
}

func MessageText(m sessionstore.Message) string {
	var b strings.Builder
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(s)
		}
	}
	for _, p := range m.Parts {
		switch {
		case p.Type == sessionstore.PartTypeText:
			add(p.Text)
		case p.ToolCall != nil:
			args, _ := json.Marshal(p.ToolCall.Args)
			add("called " + p.ToolCall.Name + " " + string(args))
		case p.ToolResult != nil:
			if p.ToolResult.Error != "" {
				add("error: " + p.ToolResult.Error)
			}
			for _, rp := range p.ToolResult.Parts {
				if rp.Type == sessionstore.PartTypeText {
					add(rp.Text)
				}
			}
		}
	}
	if b.Len() == 0 {
		add(m.Content)
	}
	return b.String()
}
