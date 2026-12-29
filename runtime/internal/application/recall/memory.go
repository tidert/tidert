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
		ContextBytes:      640,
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
		const batchSize = 8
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
	depth := max(k*4, 80)
	// Automatic pre-turn recall specificity gate (beforeSeq > 0):
	// short procedural commands without question/memory cues or rare entity anchors
	// (e.g. "relance", "continue", "corrige ça proprement") must inject 0 bytes of noise.
	if beforeSeq > 0 && isLowSpecificityProceduralTurn(query) {
		if n < 32 || sm.ctx.MaxTermIDF(query) < 5.0 {
			return nil, true
		}
	}
	ownHits := pruneLexicalTail(sm.own.LexicalFiltered(query, depth, allow))
	ctxHits := pruneLexicalTail(sm.ctx.LexicalFiltered(query, depth, allow))
	var denseHits []Hit
	if len(qVec) > 0 && sm.vecs != nil {
		denseHits = sm.vecs.search(qVec, n, depth, allow)
	}

	lists := make([]weightedHits, 0, 7)
	lists = append(lists,
		weightedHits{weight: 1.30, hits: ownHits},
		weightedHits{weight: 0.90, hits: ctxHits},
		weightedHits{weight: 1.25, hits: denseHits},
	)
	// Multi-clause sub-query decomposition for multi-hop and temporal questions:
	// each distinct sub-clause gets its own BM25 top-K so a high-IDF anchor in one
	// half of the question ("Air Fryer", "doctor's appointment") never drowns out
	// the complementary hop ("kitchen gadget" -> Instant Pot, "go to bed" -> 2 AM).
	subDepth := max(k*2, 32)
	for _, subQ := range splitRecallSubQueries(query) {
		subHits := pruneLexicalTail(sm.own.LexicalFiltered(subQ, subDepth, allow))
		if len(subHits) > 0 {
			lists = append(lists, weightedHits{weight: 0.55, hits: subHits})
		}
	}

	fused := fuseWeightedWithRoles(m.set.FuseK, sm.units, lists...)
	fused = expandCoherentNeighbors(fused, sm.units, allow)
	fused = diversifyByMessage(fused, sm.units)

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
	acc := make(map[int]float64, 96)
	for _, wl := range lists {
		if wl.weight <= 0 || len(wl.hits) == 0 {
			continue
		}
		topScore := wl.hits[0].Score
		for rank, h := range wl.hits {
			rrf := 1.0 / (fuseK + float64(rank))
			contrib := rrf
			if topScore > 0 && h.Score > 0 {
				// Score-calibrated RRF: blends rank stability with normalized BM25/cosine magnitude
				// so rare-entity anchors stay well above single-word tail noise.
				rel := min(h.Score/topScore, 1.0)
				contrib = 0.50*rrf + 0.50*(rel/fuseK)
			}
			acc[h.Doc] += wl.weight * contrib
		}
	}
	if len(acc) == 0 {
		return nil
	}
	totalUnits := float64(max(len(units), 1))
	out := make([]Hit, 0, len(acc))
	for doc, score := range acc {
		if doc >= 0 && doc < len(units) {
			score *= roleWeight(units[doc].roleCode)
			// +10% temporal recency gradient breaks ties and slight length differences in favor
			// of the latest knowledge update ("port 18920" superseding "port 8085", "moved to the suburbs")
			// without ever letting unrelated recent filler beat older multi-term matches.
			score *= 1.0 + 0.10*(float64(doc)/totalUnits)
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

func splitRecallSubQueries(q string) []string {
	if len(q) < 32 {
		return nil
	}
	low := strings.ToLower(q)
	type pivot struct {
		sep      string
		minTerms int
	}
	pivots := []pivot{
		{" on the day before ", 2}, {" the day before ", 2}, {" the day after ", 2},
		{" avant que ", 2}, {" apres que ", 2}, {" après que ", 2},
		{" before ", 2}, {" after ", 2}, {" while ", 2}, {" when ", 2}, {" since ", 2}, {" until ", 2},
		{" avant ", 2}, {" apres ", 2}, {" après ", 2}, {" pendant ", 2}, {" quand ", 2}, {" depuis ", 2},
		{"; ", 2}, {" : ", 2},
		// Conjunctions only split full multi-clause questions (>= 3 content words per clause),
		// never tight single-fact noun pairs like "email and port" or "March and April".
		{" ainsi que ", 3}, {" and ", 3}, {" et ", 3}, {", ", 3},
	}
	var rawParts []string
	minRequired := 2
	rem := q
	remLow := low
	for _, pv := range pivots {
		if idx := strings.Index(remLow, pv.sep); idx > 0 {
			left := strings.TrimSpace(rem[:idx])
			right := strings.TrimSpace(rem[idx+len(pv.sep):])
			if left != "" && right != "" {
				if pv.minTerms > minRequired {
					minRequired = pv.minTerms
				}
				rawParts = append(rawParts, left)
				rem = right
				remLow = strings.ToLower(right)
				if len(rawParts) >= 3 {
					break
				}
			}
		}
	}
	if len(rawParts) == 0 {
		return nil
	}
	if rem != "" {
		rawParts = append(rawParts, rem)
	}
	out := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		terms := analyzeText(p, false)
		if len(terms) >= minRequired {
			out = append(out, p)
			if len(out) >= 4 {
				break
			}
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// pruneLexicalTail drops low-BM25 tail candidates before RRF fusion while keeping
// enough depth for multi-hop evidence and conversational context hits.
func pruneLexicalTail(hits []Hit) []Hit {
	if len(hits) <= 4 || hits[0].Score <= 0 {
		return hits
	}
	top := hits[0].Score
	for i := 1; i < len(hits); i++ {
		minRatio := 0.20
		if i < 12 {
			minRatio = 0.10
		}
		if hits[i].Score < top*minRatio {
			return hits[:i]
		}
	}
	return hits
}

func isConversationalRole(rc uint8) bool {
	return rc == roleCodeUser || rc == roleCodeAssistant
}

// expandCoherentNeighbors performs three human-like episodic memory associations
// on top conversational hits (never expanding massive tool dumps):
//  1. Multi-part message coherence: sibling chunks (Part P-1, Part P+1, and Part 0 heading)
//     of the same message so split answers are never amputated across 800-byte boundaries.
//  2. Conversational Dyad Coupling (stimulus -> reply): when turn T matches strongly
//     (e.g. "Where did you go on that road trip?" or "How do I make a French omelette?"),
//     the immediate conversational reply turn T+1 ("Pacific Northwest", "Ingredients: 2-3 eggs")
//     often omits the question's keywords or uses pronouns ("They", "them", "it"); coupling
//     brings the reply turn along (plus T+2 if T+1 was a brief <140-byte clarification).
//  3. Micro-Gap Episode Stitching: when two top-6 conversational hits sit 1-2 turns apart
//     in the same session, bridges the 1-2 sandwiched turns connecting them.
func expandCoherentNeighbors(fused []Hit, units []unitEntry, allow func(doc int) bool) []Hit {
	if len(fused) == 0 {
		return nil
	}
	top := fused[0].Score
	if top > 0 && len(fused) > 10 {
		for i := 10; i < len(fused); i++ {
			if fused[i].Score < top*0.30 {
				fused = fused[:i]
				break
			}
		}
	}
	primaryCount := min(6, len(fused))
	var primaries [6]Hit
	copy(primaries[:primaryCount], fused[:primaryCount])

	idxByDoc := make(map[int]int, len(fused)+16)
	for i, h := range fused {
		idxByDoc[h.Doc] = i
	}
	changed := false
	boost := func(doc int, minScore float64) {
		if doc < 0 || doc >= len(units) {
			return
		}
		if allow != nil && !allow(doc) {
			return
		}
		if pos, exists := idxByDoc[doc]; exists {
			if fused[pos].Score < minScore {
				fused[pos].Score = minScore
				changed = true
			}
			return
		}
		idxByDoc[doc] = len(fused)
		fused = append(fused, Hit{Doc: doc, Score: minScore})
		changed = true
	}

	for i := 0; i < primaryCount; i++ {
		p := primaries[i]
		if p.Doc < 0 || p.Doc >= len(units) {
			continue
		}
		u := units[p.Doc]
		if !isConversationalRole(u.roleCode) {
			continue
		}
		// 1. Same-message chunk coherence (top 4 primary hits).
		if i < 4 {
			if prev := p.Doc - 1; prev >= 0 && units[prev].session == u.session && units[prev].seq == u.seq {
				boost(prev, p.Score*0.91)
			}
			if next := p.Doc + 1; next < len(units) && units[next].session == u.session && units[next].seq == u.seq {
				boost(next, p.Score*0.90)
			}
			if u.part > 1 {
				if head := p.Doc - int(u.part); head >= 0 && units[head].session == u.session && units[head].seq == u.seq && units[head].part == 0 {
					boost(head, p.Score*0.86)
				}
			}
		}

		// 2. Role-Aware Asymmetric Conversational Dyad Coupling (top 5 conversational primaries):
		//  - When an assistant reply T matches (often echoing category words like "kitchen appliance"
		//    or "vehicle model"), couple strongly BACKWARD to the preceding user turn T-1 where the
		//    user stated the concrete entity ("a smoker", "Ford F-150").
		//  - When a user/speaker turn T matches, couple strongly FORWARD to the immediate reply T+1
		//    ("road trip?" -> "Pacific Northwest"), and couple gently backward only when T-1 is also
		//    a user/speaker turn rather than the tail of the prior unrelated assistant response.
		if i < 5 {
			prevEnd := p.Doc - 1
			for prevEnd >= 0 && units[prevEnd].session == u.session && units[prevEnd].seq == u.seq {
				prevEnd--
			}
			if prevEnd >= 0 && units[prevEnd].session == u.session && isConversationalRole(units[prevEnd].roleCode) {
				prevSeq := units[prevEnd].seq
				prevStart := prevEnd
				for prevStart > 0 && units[prevStart-1].session == u.session && units[prevStart-1].seq == prevSeq {
					prevStart--
				}
				if u.roleCode == roleCodeAssistant && units[prevStart].roleCode == roleCodeUser {
					backFactor := 0.84
					if i >= 2 {
						backFactor = 0.78
					}
					boost(prevStart, p.Score*backFactor)
				} else if u.roleCode == roleCodeUser && units[prevStart].roleCode == roleCodeUser && i < 2 {
					boost(prevStart, p.Score*0.68)
				}
			}

			nextIdx := p.Doc + 1
			for nextIdx < len(units) && units[nextIdx].session == u.session && units[nextIdx].seq == u.seq {
				nextIdx++
			}
			if nextIdx < len(units) && units[nextIdx].session == u.session && isConversationalRole(units[nextIdx].roleCode) && units[nextIdx].part == 0 {
				if u.roleCode == roleCodeUser || i < 2 {
					dyadFactor := 0.84
					if u.roleCode == roleCodeAssistant {
						dyadFactor = 0.72
					} else if i >= 2 {
						dyadFactor = 0.78
					}
					boost(nextIdx, p.Score*dyadFactor)
					if u.roleCode == roleCodeUser && units[nextIdx].textLen > 0 && units[nextIdx].textLen < 180 {
						afterReply := nextIdx + 1
						for afterReply < len(units) && units[afterReply].session == u.session && units[afterReply].seq == units[nextIdx].seq {
							afterReply++
						}
						if afterReply < len(units) && units[afterReply].session == u.session && isConversationalRole(units[afterReply].roleCode) && units[afterReply].part == 0 {
							boost(afterReply, p.Score*0.75)
						}
					}
				}
			}
		}
	}

	// 3. Micro-Gap Episode Stitching between nearby top-6 conversational hits.
	for i := 0; i < primaryCount; i++ {
		for j := i + 1; j < primaryCount; j++ {
			a, b := primaries[i], primaries[j]
			if a.Doc > b.Doc {
				a, b = b, a
			}
			if a.Doc < 0 || b.Doc >= len(units) || b.Doc-a.Doc <= 1 || b.Doc-a.Doc > 3 {
				continue
			}
			if units[a.Doc].session != units[b.Doc].session {
				continue
			}
			if !isConversationalRole(units[a.Doc].roleCode) || !isConversationalRole(units[b.Doc].roleCode) {
				continue
			}
			bridgeScore := min(a.Score, b.Score) * 0.82
			for mid := a.Doc + 1; mid < b.Doc; mid++ {
				if units[mid].session == units[a.Doc].session && isConversationalRole(units[mid].roleCode) {
					boost(mid, bridgeScore)
				}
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

// diversifyByMessage prevents a single multi-chunk verbose message (e.g. a 6-part
// recommendation list or tool dump) from monopolizing the top recall slots before
// distinct evidence turns get a chance to appear. Pass 1 allows up to 2 parts per
// user/assistant message (preserving Part 0 + Part 1 coherence) and 1 part per
// tool/episode message; Pass 2 appends remaining parts in score order.
func diversifyByMessage(fused []Hit, units []unitEntry) []Hit {
	if len(fused) <= 2 {
		return fused
	}
	type msgKey struct {
		session string
		seq     uint64
	}
	counts := make(map[msgKey]int, len(fused))
	pass1 := make([]Hit, 0, len(fused))
	var pass2 []Hit
	for _, h := range fused {
		if h.Doc < 0 || h.Doc >= len(units) {
			continue
		}
		u := units[h.Doc]
		key := msgKey{session: u.session, seq: u.seq}
		capPass1 := 1
		if isConversationalRole(u.roleCode) {
			capPass1 = 2
		}
		if counts[key] < capPass1 {
			counts[key]++
			pass1 = append(pass1, h)
		} else {
			pass2 = append(pass2, h)
		}
	}
	if len(pass2) == 0 {
		return pass1
	}
	return append(pass1, pass2...)
}

func isLowSpecificityProceduralTurn(q string) bool {
	if strings.Contains(q, "?") || strings.ContainsAny(q, "0123456789/@") {
		return false
	}
	low := strings.ToLower(q)
	for _, cue := range []string{
		"quel", "quelle", "quels", "quelles", "comment", "pourquoi", "combien",
		"rappelle", "souvien", "debut", "début", "avant", "historique", "memoire", "mémoire",
		"what", "where", "when", "which", "who", "whom", "whose", "how", "why",
		"remember", "recall", "earlier", "previous", "before",
	} {
		if strings.Contains(low, cue) {
			return false
		}
	}
	lex := analyzeText(q, false)
	for _, t := range lex {
		if strings.ContainsAny(t, ".-_") {
			return false
		}
	}
	return len(lex) <= 2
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
