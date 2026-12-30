package recall

import (
	"container/list"
	"context"
	"encoding/json"
	"hash/fnv"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
)

const DerivationVersion = 3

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
	speakerTag uint8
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
	artifacts *artifactIndex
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
		id:        sid,
		own:       NewIndex(m.set.Params, SemanticConceptAnalyzer()),
		ctx:       NewIndex(m.set.Params, ExactCodeAnalyzer()),
		artifacts: newArtifactIndex(),
		upTo:      map[string]uint64{},
		tail:      map[string]string{},
		loading:   map[string][]sessionstore.Message{},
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
	ts := rec.time
	if ts == 0 {
		ts = parseLeadingTimestamp(rec.text)
	}
	docID := len(sm.units)
	sm.units = append(sm.units, unitEntry{
		session:    session,
		seq:        rec.seq,
		time:       ts,
		textOffset: rec.textOffset,
		textLen:    rec.textLen,
		part:       rec.part,
		roleCode:   rec.role,
		speakerTag: extractTurnSpeakerTag(rec.text),
	})
	sm.own.Add(Doc{Seq: rec.seq, Part: int(rec.part), Time: ts, Text: rec.text})
	sm.ctx.Add(Doc{Seq: rec.seq, Part: int(rec.part), Time: ts, Text: sm.tail[session] + "\n" + rec.text})
	if sm.artifacts != nil {
		sm.artifacts.addUnit(docID, rec.text)
	}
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
	msgTime := msg.TsUnixNano
	if msgTime == 0 {
		msgTime = parseLeadingTimestamp(body)
	}
	spTag := extractTurnSpeakerTag(body)
	header := unitHeader(msg)
	rcode := encodeRole(msg.Role)
	spans := selectSpansForRole(msg.Role, Split(body, m.set.PassageBytes), m.set.MaxToolParts)
	added := 0
	for part, sp := range spans {
		fullText := header + body[sp.Start:sp.End]
		entry := unitEntry{
			session:    session,
			seq:        msg.Seq,
			time:       msgTime,
			textLen:    uint32(len(fullText)),
			part:       uint16(min(part, 65535)),
			roleCode:   rcode,
			speakerTag: spTag,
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
		docID := len(sm.units)
		sm.units = append(sm.units, entry)
		sm.own.Add(Doc{Seq: entry.seq, Part: part, Time: entry.time, Text: fullText})
		sm.ctx.Add(Doc{Seq: entry.seq, Part: part, Time: entry.time, Text: sm.tail[session] + "\n" + fullText})
		if sm.artifacts != nil {
			sm.artifacts.addUnit(docID, fullText)
		}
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
	return m.searchInternal(sid, query, k, nil, 0, "", "", 0)
}

func (m *Memory) SearchBefore(sid, query string, k int, beforeSeq uint64) ([]Result, bool) {
	return m.searchInternal(sid, query, k, nil, 0, "", sid, beforeSeq)
}

func (m *Memory) SearchExcept(key, query string, k int, except string) ([]Result, bool) {
	return m.searchInternal(key, query, k, nil, 0, except, "", 0)
}

// SearchWithOptions executes the full V3 cognitive retrieval pipeline with an optional
// precomputed query embedding vector qVec, an explicit reference timestamp refUnixNano
// (0 falls back to latest session timestamp), and an optional active-tail cutoff beforeSeq.
func (m *Memory) SearchWithOptions(sid, query string, k int, qVec []float32, refUnixNano int64, beforeSeq uint64) ([]Result, bool) {
	beforeSess := ""
	if beforeSeq > 0 {
		beforeSess = sid
	}
	return m.searchInternal(sid, query, k, qVec, refUnixNano, "", beforeSess, beforeSeq)
}

func (m *Memory) searchInternal(key, query string, k int, providedQVec []float32, refUnixNano int64, except string, beforeSession string, beforeSeq uint64) ([]Result, bool) {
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

	qVec := providedQVec
	if len(qVec) == 0 && m.set.Embedder != nil && vecs != nil && vecs.count() > 0 {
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
	depth := max(k*4, 160)
	if beforeSeq > 0 && isLowSpecificityProceduralTurn(query) {
		if n < 32 || sm.ctx.MaxTermIDF(query) < 5.0 {
			return nil, true
		}
	}
	prag := classifyQueryPragmatics(query)
	ownHits := pruneLexicalTail(sm.own.LexicalFiltered(query, depth, allow))
	ctxHits := pruneLexicalTail(sm.ctx.LexicalFiltered(query, depth, allow))
	var denseHits []Hit
	if len(qVec) > 0 && sm.vecs != nil {
		denseHits = sm.vecs.search(qVec, n, depth, allow)
	}

	lists := make([]weightedHits, 0, 12)
	lists = append(lists,
		weightedHits{weight: 1.30, hits: ownHits},
		weightedHits{weight: 0.90, hits: ctxHits},
		weightedHits{weight: 1.25, hits: denseHits},
	)
	// V3 Multi-facet sub-query decomposition (C8): numbered clauses, comparisons, and temporal bridges.
	subDepth := max(k*2, 64)
	facets := extractQueryFacets(query)
	var facetLists [][]Hit
	for _, fQ := range facets {
		fOwn := pruneLexicalTail(sm.own.LexicalFiltered(fQ, subDepth, allow))
		fCtx := pruneLexicalTail(sm.ctx.LexicalFiltered(fQ, subDepth, allow))
		if len(fOwn) > 0 || len(fCtx) > 0 {
			lists = append(lists, weightedHits{weight: 0.72, hits: fOwn})
			if len(fCtx) > 0 {
				lists = append(lists, weightedHits{weight: 0.45, hits: fCtx})
			}
			fFused := fuseWeightedWithPragmatics(m.set.FuseK, sm.units, prag,
				weightedHits{weight: 1.30, hits: fOwn},
				weightedHits{weight: 0.90, hits: fCtx},
			)
			if len(fFused) > 0 {
				facetLists = append(facetLists, fFused)
			}
		}
	}

	fused := fuseWeightedWithPragmatics(m.set.FuseK, sm.units, prag, lists...)
	fused = applyCrossModalConsensus(fused, ownHits, ctxHits, denseHits)
	fused = applySpeakerSubjectBoost(query, fused, sm.units)
	fused = applyRelativeTemporalBoostAt(query, fused, sm.units, refUnixNano, allow)
	fused = applyEventAnchoredTemporalBridge(query, fused, facetLists, sm.units, allow)

	// Zero-API-cost In-RAM int8 Rocchio Vector Pseudo-Relevance Feedback (C11c):
	// shifts qVec slightly toward the top-3 cross-modal consensus seeds in sm.vecs
	// to surface co-subspace multi-hop & multi-session episodes (e.g. sibling hobbies/devices).
	if len(qVec) > 0 && sm.vecs != nil && len(fused) >= 2 {
		prfVec := make([]float32, len(qVec))
		copy(prfVec, qVec)
		weights := [3]float32{0.22, 0.14, 0.09}
		usedSeeds := 0
		for i := 0; i < len(fused) && usedSeeds < 3; i++ {
			u := sm.units[fused[i].Doc]
			if u.roleCode == roleCodeEpisode {
				continue
			}
			if sv := sm.vecs.unitVectorFloat32(fused[i].Doc); len(sv) == len(prfVec) {
				w := weights[usedSeeds]
				for j := range prfVec {
					prfVec[j] += w * sv[j]
				}
				usedSeeds++
			}
		}
		if usedSeeds > 0 {
			prfHits := sm.vecs.search(prfVec, n, depth, allow)
			if len(prfHits) > 0 {
				prfWeight := 0.52
				if prag.aggregation || prag.ordinalSequence {
					prfWeight = 0.68
				}
				fused = blendCoEpisodicPPR(fused, prfHits, sm.units, prag, query)
				_ = prfWeight
			}
		}
	}

	if len(fused) > 0 && n >= 16 {
		pprHits := sm.own.CoEpisodicPPR(query, fused, 10, 18, max(k*2, 64), allow)
		if len(pprHits) > 0 {
			fused = blendCoEpisodicPPR(fused, pprHits, sm.units, prag, query)
		}
	}

	fused = applyCausalArtifactSpreading(query, fused, facetLists, sm.units, sm.artifacts, allow)
	fused = expandCoherentNeighborsV3(fused, facetLists, sm.units, prag, allow)
	fused = submodularDensityPackV3(fused, facetLists, sm.units, sm.own, prag)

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

type queryPragmatics struct {
	assistantTarget    bool
	userAutobio        bool
	personalizedAdvice bool
	aggregation        bool
	ordinalSequence    bool
	currentState       bool
}

func classifyQueryPragmatics(query string) queryPragmatics {
	norm := strings.ReplaceAll(strings.ToLower(query), "’", "'")
	low := " " + norm + " "
	var p queryPragmatics
	for _, cue := range []string{
		" did you ", " had you ", " have you ", " were you ",
		" you recommended", " you suggested", " you mentioned", " you gave", " you provided",
		" you explained", " you listed", " you shared", " you told", " you wrote", " you created",
		" asked you ", " you to recommend", " you to suggest", " according to your",
		" your recommendation", " your suggestion", " your list", " your recipe", " your explanation",
		" tu m'as", " vous m'avez", " ton conseil", " ta liste", " ton explication",
	} {
		if strings.Contains(low, cue) {
			p.assistantTarget = true
			break
		}
	}
	for _, cue := range []string{
		" order of ", " chronological order", " earliest to latest", " latest to earliest",
		" oldest to newest", " newest to oldest", " sequence of ", " which came first",
		" in a row", " consecutive day",
	} {
		if strings.Contains(low, cue) {
			p.ordinalSequence = true
			p.aggregation = true
			break
		}
	}
	if !p.aggregation {
		for _, cue := range []string{
			" how many ", " how much total", " how much money", " total amount", " total cost",
			" in total", " combined", " all the ", " what activities", " what events",
			" what books", " what types", " what kinds", " in what ways", " different ",
			" both ", " in common", " personality traits",
			" combien de ", " combien d'", " quelles activites", " quels livres",
		} {
			if strings.Contains(low, cue) {
				p.aggregation = true
				break
			}
		}
	}
	// Grammatical plural set-enumeration & inferential trait detection:
	// e.g., "What martial arts has...", "What symbols are...", "How did Gina promote...", "Would Melanie..."
	if !p.aggregation && hasPluralSetOrInferentialPattern(norm) {
		p.aggregation = true
	}
	for _, cue := range []string{
		" current ", " currently ", " usually ", " these days", " nowadays", " right now",
		" so far", " sticking to ", " latest ", " most recent ", " still ",
		" actuellement", " maintenant", " d'habitude", " jusqu'ici",
	} {
		if strings.Contains(low, cue) {
			p.currentState = true
			break
		}
	}
	if !p.assistantTarget {
		for _, cue := range []string{
			" can you recommend", " could you recommend", " can you suggest", " could you suggest",
			" any suggestions", " any tips", " helpful tips", " some tips", " any advice",
			" what should i ", " do you think it would", " might find interesting",
			" would i like", " likely enjoy", " me conseille", " me recommande",
		} {
			if strings.Contains(low, cue) {
				p.personalizedAdvice = true
				p.userAutobio = true
				break
			}
		}
		if !p.userAutobio {
			for _, cue := range []string{
				" did i ", " have i ", " had i ", " do i ", " am i ", " was i ",
				" i bought", " i visited", " i attended", " i spent", " i used", " i made", " i took",
				" my ", " ai-je ", " j'ai ", " suis-je ",
			} {
				if strings.Contains(low, cue) {
					p.userAutobio = true
					break
				}
			}
		}
		if !p.userAutobio && p.aggregation && (strings.Contains(low, " i ") || strings.Contains(low, " my ")) {
			p.userAutobio = true
		}
	}
	return p
}

func pragmaticRoleWeight(rc uint8, prag queryPragmatics) float64 {
	if prag.assistantTarget {
		switch rc {
		case roleCodeAssistant:
			return 1.32
		case roleCodeUser:
			return 0.96
		}
	}
	if prag.personalizedAdvice {
		switch rc {
		case roleCodeUser:
			return 1.56
		case roleCodeAssistant:
			return 0.56
		}
	}
	if prag.userAutobio {
		switch rc {
		case roleCodeUser:
			if prag.aggregation {
				return 1.46
			}
			return 1.30
		case roleCodeAssistant:
			if prag.aggregation {
				return 0.66
			}
			return 0.80
		}
	}
	return roleWeight(rc)
}

func fuseWeightedWithRoles(fuseK float64, units []unitEntry, lists ...weightedHits) []Hit {
	return fuseWeightedWithPragmatics(fuseK, units, queryPragmatics{}, lists...)
}

func fuseWeightedWithPragmatics(fuseK float64, units []unitEntry, prag queryPragmatics, lists ...weightedHits) []Hit {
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
	recencySlope := 0.10
	if prag.currentState && !prag.ordinalSequence {
		recencySlope = 0.28
	}
	out := make([]Hit, 0, len(acc))
	for doc, score := range acc {
		if doc >= 0 && doc < len(units) {
			score *= pragmaticRoleWeight(units[doc].roleCode, prag)
			score *= 1.0 + recencySlope*(float64(doc)/totalUnits)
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

func blendCoEpisodicPPR(fused []Hit, pprHits []Hit, units []unitEntry, prag queryPragmatics, query string) []Hit {
	if len(fused) == 0 || len(pprHits) == 0 {
		return fused
	}
	topFused := fused[0].Score
	topPPR := pprHits[0].Score
	if topFused <= 0 || topPPR <= 0 {
		return fused
	}
	// Precompute speaker multipliers if the session is speaker-tagged.
	var spCounts [256]int
	tagged := 0
	for i := range units {
		if t := units[i].speakerTag; t != 0 {
			spCounts[t]++
			tagged++
		}
	}
	var spQueried [256]bool
	spActive := false
	if tagged*5 >= len(units)*2 {
		distinct, qCnt := 0, 0
		for t := 1; t < 256; t++ {
			if spCounts[t] >= 3 {
				distinct++
			}
		}
		if distinct >= 2 {
			for _, raw := range strings.Fields(query) {
				tok := strings.Trim(raw, "?!.,:;\"'()[]{}")
				tok = strings.TrimSuffix(strings.TrimSuffix(tok, "'s"), "’s")
				if isCapitalizedNameToken(tok) {
					tag := hashSpeakerTag(tok)
					if spCounts[tag] >= 3 && !spQueried[tag] {
						spQueried[tag] = true
						qCnt++
					}
				}
			}
			spActive = qCnt > 0 && qCnt < distinct
		}
	}

	idxByDoc := make(map[int]int, len(fused)+len(pprHits))
	for i, h := range fused {
		idxByDoc[h.Doc] = i
	}
	pprWeight := 0.62
	if prag.aggregation {
		pprWeight = 0.78
	}
	const pprK = 60.0
	for rank, ph := range pprHits {
		if ph.Doc < 0 || ph.Doc >= len(units) {
			continue
		}
		rel := min(ph.Score/topPPR, 1.0)
		// Calibrate on the canonical RRF unit scale (1/pprK) rather than topFused so multi-list
		// lexical spikes never inflate PPR tail candidates above 1-hop @c_* persona/concept hits.
		contrib := 0.50*(1.0/(pprK+float64(rank))) + 0.50*(rel/pprK)
		delta := pprWeight * contrib
		u := units[ph.Doc]
		delta *= pragmaticRoleWeight(u.roleCode, prag)
		if spActive && u.speakerTag != 0 && spCounts[u.speakerTag] >= 3 {
			if spQueried[u.speakerTag] {
				delta *= 1.25
			} else {
				delta *= 0.88
			}
		}
		if pos, ok := idxByDoc[ph.Doc]; ok {
			fused[pos].Score += delta * 0.75
		} else {
			idxByDoc[ph.Doc] = len(fused)
			fused = append(fused, Hit{Doc: ph.Doc, Score: delta})
		}
	}
	sort.Slice(fused, func(i, j int) bool {
		if fused[i].Score != fused[j].Score {
			return fused[i].Score > fused[j].Score
		}
		return fused[i].Doc > fused[j].Doc
	})
	return fused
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
	if len(hits) <= 12 || hits[0].Score <= 0 {
		return hits
	}
	top := hits[0].Score
	for i := 1; i < len(hits); i++ {
		minRatio := 0.10
		if i < 40 {
			minRatio = 0.06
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
	return expandCoherentNeighborsWithPragmatics(fused, units, queryPragmatics{}, allow)
}

func expandCoherentNeighborsWithPragmatics(fused []Hit, units []unitEntry, prag queryPragmatics, allow func(doc int) bool) []Hit {
	if len(fused) == 0 {
		return nil
	}
	top := fused[0].Score
	if top > 0 && len(fused) > 140 {
		for i := 140; i < len(fused); i++ {
			if fused[i].Score < top*0.035 {
				fused = fused[:i]
				break
			}
		}
	}
	primaryCount := min(7, len(fused))
	var primaries [7]Hit
	copy(primaries[:primaryCount], fused[:primaryCount])

	idxByDoc := make(map[int]int, len(fused)+24)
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
		// 1. Same-message chunk coherence (top 4 primary hits; damped on multi-episode aggregation).
		if i < 4 && !(prag.aggregation && u.roleCode == roleCodeAssistant) {
			sibFactor := 0.90
			if prag.aggregation {
				sibFactor = 0.74
			}
			if prev := p.Doc - 1; prev >= 0 && units[prev].session == u.session && units[prev].seq == u.seq {
				boost(prev, p.Score*sibFactor)
			}
			if next := p.Doc + 1; next < len(units) && units[next].session == u.session && units[next].seq == u.seq {
				boost(next, p.Score*sibFactor)
			}
			if u.part > 1 {
				if head := p.Doc - int(u.part); head >= 0 && units[head].session == u.session && units[head].seq == u.seq && units[head].part == 0 {
					boost(head, p.Score*(sibFactor-0.04))
				}
			}
		}

		// 2. Role-Aware & Cross-Speaker Asymmetric Dyad Coupling + Stride-2 Same-Speaker Continuation:
		if i < 6 {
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
				pu := units[prevStart]
				if u.roleCode == roleCodeAssistant && pu.roleCode == roleCodeUser {
					backFactor := 0.84
					if i >= 2 {
						backFactor = 0.78
					}
					boost(prevStart, p.Score*backFactor)
				} else if u.speakerTag != 0 && pu.speakerTag != 0 && u.speakerTag != pu.speakerTag && i < 5 {
					// Cross-speaker dialogue stimulus <- reaction ("Take a look at this" <- "Gorgeous sunrise painting!").
					boost(prevStart, p.Score*0.80)
				} else if u.roleCode == roleCodeUser && pu.roleCode == roleCodeUser && i < 2 {
					boost(prevStart, p.Score*0.68)
				}

				// Stride-2 backward same-speaker episodic continuation (T-2 -> reply -> T in same scene timestamp).
				if i < 5 {
					p2End := prevStart - 1
					if p2End >= 0 && units[p2End].session == u.session && isConversationalRole(units[p2End].roleCode) {
						p2Seq := units[p2End].seq
						p2Start := p2End
						for p2Start > 0 && units[p2Start-1].session == u.session && units[p2Start-1].seq == p2Seq {
							p2Start--
						}
						u2 := units[p2Start]
						if u2.roleCode == u.roleCode && u2.speakerTag == u.speakerTag && u.time > 0 && u2.time == u.time {
							boost(p2Start, p.Score*0.66)
						}
					}
				}
			}

			nextIdx := p.Doc + 1
			for nextIdx < len(units) && units[nextIdx].session == u.session && units[nextIdx].seq == u.seq {
				nextIdx++
			}
			if nextIdx < len(units) && units[nextIdx].session == u.session && isConversationalRole(units[nextIdx].roleCode) && units[nextIdx].part == 0 {
				nu := units[nextIdx]
				// On first-person autobiographical fan-out aggregation or personalized advice,
				// do NOT drag 800-byte assistant reply tutorials along behind every user turn!
				skipAsstDyad := (prag.personalizedAdvice || (prag.userAutobio && prag.aggregation)) && u.roleCode == roleCodeUser && nu.roleCode == roleCodeAssistant
				if !skipAsstDyad && (u.roleCode == roleCodeUser || i < 2) {
					dyadFactor := 0.84
					if prag.userAutobio && u.roleCode == roleCodeUser && nu.roleCode == roleCodeAssistant {
						dyadFactor = 0.56
					} else if u.roleCode == roleCodeAssistant {
						dyadFactor = 0.72
					} else if i >= 2 {
						dyadFactor = 0.78
					}
					boost(nextIdx, p.Score*dyadFactor)
					if u.roleCode == roleCodeUser && nu.textLen > 0 && nu.textLen < 180 {
						afterReply := nextIdx + 1
						for afterReply < len(units) && units[afterReply].session == u.session && units[afterReply].seq == nu.seq {
							afterReply++
						}
						if afterReply < len(units) && units[afterReply].session == u.session && isConversationalRole(units[afterReply].roleCode) && units[afterReply].part == 0 {
							boost(afterReply, p.Score*0.75)
						}
					}
				}

				// Stride-2 (and on personalizedAdvice, full same-episode user-turn) continuation:
				if i < 5 && u.time > 0 {
					if prag.personalizedAdvice && u.roleCode == roleCodeUser {
						// Pull sibling user disclosures from the exact same conversation episode timestamp.
						for scan := p.Doc - 1; scan >= max(0, p.Doc-14); scan-- {
							su := units[scan]
							if su.session != u.session || su.time != u.time {
								break
							}
							if su.roleCode == roleCodeUser && su.part == 0 {
								boost(scan, p.Score*0.76)
							}
						}
						for scan := p.Doc + 1; scan < min(len(units), p.Doc+15); scan++ {
							su := units[scan]
							if su.session != u.session || su.time != u.time {
								break
							}
							if su.roleCode == roleCodeUser && su.part == 0 {
								boost(scan, p.Score*0.76)
							}
						}
					} else {
						n2Idx := nextIdx + 1
						for n2Idx < len(units) && units[n2Idx].session == u.session && units[n2Idx].seq == nu.seq {
							n2Idx++
						}
						if n2Idx < len(units) && units[n2Idx].session == u.session && isConversationalRole(units[n2Idx].roleCode) && units[n2Idx].part == 0 {
							u2 := units[n2Idx]
							if u2.roleCode == u.roleCode && u2.speakerTag == u.speakerTag && u2.time == u.time {
								boost(n2Idx, p.Score*0.66)
							}
						}
					}
				}
			}
		}
	}

	// 3. Micro-Gap Episode Stitching between nearby top-7 conversational hits.
	for i := 0; i < primaryCount; i++ {
		for j := i + 1; j < primaryCount; j++ {
			a, b := primaries[i], primaries[j]
			if a.Doc > b.Doc {
				a, b = b, a
			}
			if a.Doc < 0 || b.Doc >= len(units) || b.Doc-a.Doc <= 1 || b.Doc-a.Doc > 4 {
				continue
			}
			if units[a.Doc].session != units[b.Doc].session {
				continue
			}
			if !isConversationalRole(units[a.Doc].roleCode) || !isConversationalRole(units[b.Doc].roleCode) {
				continue
			}
			bridgeScore := min(a.Score, b.Score) * 0.80
			for mid := a.Doc + 1; mid < b.Doc; mid++ {
				if units[mid].session == units[a.Doc].session && isConversationalRole(units[mid].roleCode) {
					if prag.userAutobio && prag.aggregation && units[mid].roleCode == roleCodeAssistant {
						continue
					}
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

func submodularDensityPack(fused []Hit, units []unitEntry, own *Index) []Hit {
	return submodularDensityPackWithPragmatics(fused, units, own, queryPragmatics{})
}

func episodeBucket(u unitEntry) int64 {
	if u.time > 0 {
		return u.time / int64(30*time.Minute)
	}
	return -int64(u.seq/6 + 1)
}

func submodularDensityPackWithPragmatics(fused []Hit, units []unitEntry, own *Index, prag queryPragmatics) []Hit {
	if len(fused) <= 3 {
		return fused
	}
	poolLimit := min(len(fused), 128)
	pool := make([]Hit, poolLimit)
	copy(pool, fused[:poolLimit])
	tail := fused[poolLimit:]

	type msgKey struct {
		session string
		seq     uint64
	}
	used := make([]bool, poolLimit)
	msgCounts := make(map[msgKey]int, poolLimit)
	epCounts := make(map[int64]int, 32)
	coveredTerms := make(map[string]int, 160)
	selected := make([]Hit, 0, len(fused))

	alpha := 0.16
	if prag.aggregation {
		alpha = 0.22
	}

	for step := 0; step < poolLimit; step++ {
		bestIdx := -1
		bestUtil := -1.0
		for i := 0; i < poolLimit; i++ {
			if used[i] {
				continue
			}
			h := pool[i]
			if h.Doc < 0 || h.Doc >= len(units) {
				used[i] = true
				continue
			}
			u := units[h.Doc]
			util := h.Score

			// 1. Per-message diminishing returns.
			cnt := msgCounts[msgKey{session: u.session, seq: u.seq}]
			if isConversationalRole(u.roleCode) {
				if prag.aggregation || (prag.personalizedAdvice && u.roleCode == roleCodeAssistant) {
					if cnt == 1 {
						util *= 0.56
					} else if cnt >= 2 {
						util *= 0.30
					}
				} else {
					if cnt == 1 {
						util *= 0.94
					} else if cnt >= 2 {
						util *= 0.50
					}
				}
			} else if cnt >= 1 {
				util *= 0.48
			}

			// 2. Conciseness / token-density normalization.
			byteLen := int(u.textLen)
			if byteLen <= 0 {
				byteLen = len(u.inlineText)
			}
			if byteLen > 300 {
				util /= math.Pow(float64(min(byteLen, 1200))/300.0, alpha)
			}

			// 3. Submodular term-coverage novelty + Temporal Episode Facility-Location bonus.
			if step > 0 {
				if own != nil {
					terms := own.DocTermSlice(h.Doc)
					if len(terms) > 0 {
						novel := 0
						for _, t := range terms {
							if coveredTerms[t] == 0 {
								novel++
							}
						}
						novelRatio := float64(novel) / float64(len(terms))
						util *= 0.88 + 0.18*novelRatio
					}
				}
				if (prag.aggregation || prag.ordinalSequence) && epCounts[episodeBucket(u)] == 0 {
					util *= 1.12
				}
			}

			if util > bestUtil {
				bestUtil = util
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			break
		}
		used[bestIdx] = true
		chosen := pool[bestIdx]
		u := units[chosen.Doc]
		msgCounts[msgKey{session: u.session, seq: u.seq}]++
		epCounts[episodeBucket(u)]++
		if own != nil {
			for _, t := range own.DocTermSlice(chosen.Doc) {
				coveredTerms[t]++
			}
		}
		selected = append(selected, chosen)
	}
	if len(tail) > 0 {
		selected = append(selected, tail...)
	}
	return selected
}

func countTurnParts(units []unitEntry, doc int) (firstIdx, lastIdx, count int) {
	u := units[doc]
	firstIdx, lastIdx = doc, doc
	for firstIdx > 0 && units[firstIdx-1].session == u.session && units[firstIdx-1].seq == u.seq {
		firstIdx--
	}
	for lastIdx+1 < len(units) && units[lastIdx+1].session == u.session && units[lastIdx+1].seq == u.seq {
		lastIdx++
	}
	return firstIdx, lastIdx, lastIdx - firstIdx + 1
}

// expandCoherentNeighborsV3 extends V2 neighbor coherence with:
//  1. Per-facet primary coverage so secondary query facets also stitch their split parts/dyads.
//  2. Bounded multi-part coherence for compact tool results (<= 6 parts, e.g. git diff + pytest)
//     and adjacent tool <-> assistant verification summaries (never expanding huge tool logs).
func expandCoherentNeighborsV3(fused []Hit, facetLists [][]Hit, units []unitEntry, prag queryPragmatics, allow func(doc int) bool) []Hit {
	fused = expandCoherentNeighborsWithPragmatics(fused, units, prag, allow)
	if len(fused) == 0 {
		return nil
	}
	idxByDoc := make(map[int]int, len(fused)+24)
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
		if pos, ok := idxByDoc[doc]; ok {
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

	// Collect top-6 global hits + top-2 hits of each facet for compact tool & facet sibling coherence.
	var seeds []Hit
	seen := map[int]bool{}
	for i := 0; i < min(6, len(fused)); i++ {
		seeds = append(seeds, fused[i])
		seen[fused[i].Doc] = true
	}
	for _, fl := range facetLists {
		for i := 0; i < min(2, len(fl)); i++ {
			doc := fl[i].Doc
			if !seen[doc] {
				sc := fl[i].Score
				if pos, ok := idxByDoc[doc]; ok {
					sc = fused[pos].Score
				}
				seeds = append(seeds, Hit{Doc: doc, Score: sc})
				seen[doc] = true
			}
		}
	}

	for rank, sh := range seeds {
		if sh.Doc < 0 || sh.Doc >= len(units) {
			continue
		}
		u := units[sh.Doc]
		if u.roleCode == roleCodeTool {
			firstIdx, lastIdx, nParts := countTurnParts(units, sh.Doc)
			// Only stitch compact tool outputs (<= 6 parts, ~4.8 KB), never huge logs.
			if nParts >= 2 && nParts <= 6 && rank < 6 {
				for sib := firstIdx; sib <= lastIdx; sib++ {
					if sib != sh.Doc {
						boost(sib, sh.Score*0.86)
					}
				}
			}
			// Couple tool verification output with immediately following assistant summary turn.
			if next := lastIdx + 1; next < len(units) && units[next].session == u.session && units[next].roleCode == roleCodeAssistant && units[next].part == 0 {
				boost(next, sh.Score*0.88)
			}
		} else if u.roleCode == roleCodeAssistant && rank < 6 {
			firstIdx, _, _ := countTurnParts(units, sh.Doc)
			// If an assistant verification turn directly follows a compact tool verification turn, pull head & tail of that tool turn.
			if prev := firstIdx - 1; prev >= 0 && units[prev].session == u.session && units[prev].roleCode == roleCodeTool {
				tFirst, tLast, nParts := countTurnParts(units, prev)
				if nParts <= 6 {
					for sib := tFirst; sib <= tLast; sib++ {
						boost(sib, sh.Score*0.82)
					}
				}
			}
		} else if isConversationalRole(u.roleCode) && rank >= 4 {
			// Facet primary conversational hit outside global top-4: ensure its immediate sibling part/reply is stitched.
			if next := sh.Doc + 1; next < len(units) && units[next].session == u.session && units[next].seq == u.seq {
				boost(next, sh.Score*0.85)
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

// submodularDensityPackV3 (C8) enforces Quota-Balanced Multi-Facet Facility Location
// before global submodular greedy selection so multi-entity / multi-repository / 2-event
// queries never let a single high-TF facet monopolize the token budget.
func submodularDensityPackV3(fused []Hit, facetLists [][]Hit, units []unitEntry, own *Index, prag queryPragmatics) []Hit {
	packed := submodularDensityPackWithPragmatics(fused, units, own, prag)
	if len(facetLists) < 2 || len(packed) <= 4 {
		return packed
	}
	scoreByDoc := make(map[int]float64, len(packed))
	for _, h := range packed {
		scoreByDoc[h.Doc] = h.Score
	}
	topGlobal := packed[0].Score
	if topGlobal <= 0 {
		return packed
	}

	// Reserve up to 2 high-salience primary representatives per facet in round-robin order.
	var pinned []Hit
	pinnedSet := make(map[int]bool, 8)
	for round := 0; round < 2; round++ {
		for _, fl := range facetLists {
			picked := 0
			for _, fh := range fl {
				if pinnedSet[fh.Doc] || fh.Doc < 0 || fh.Doc >= len(units) {
					continue
				}
				sc := scoreByDoc[fh.Doc]
				if sc < topGlobal*0.24 {
					continue
				}
				pinned = append(pinned, Hit{Doc: fh.Doc, Score: sc})
				pinnedSet[fh.Doc] = true
				// If this pinned doc is part of a compact tool/assistant verification pair, also pin its immediate sibling part.
				u := units[fh.Doc]
				if u.roleCode == roleCodeTool || u.roleCode == roleCodeAssistant {
					firstIdx, lastIdx, nParts := countTurnParts(units, fh.Doc)
					if nParts <= 5 {
						for sib := firstIdx; sib <= lastIdx; sib++ {
							if !pinnedSet[sib] && scoreByDoc[sib] >= topGlobal*0.20 {
								pinned = append(pinned, Hit{Doc: sib, Score: scoreByDoc[sib]})
								pinnedSet[sib] = true
							}
						}
					}
				}
				picked++
				if picked >= 1 {
					break
				}
			}
		}
	}
	if len(pinned) == 0 {
		return packed
	}
	out := make([]Hit, 0, len(packed))
	out = append(out, pinned...)
	for _, h := range packed {
		if !pinnedSet[h.Doc] {
			out = append(out, h)
		}
	}
	return out
}

func hashSpeakerTag(s string) uint8 {
	h := fnv.New32a()
	for _, r := range s {
		fr := foldRune(r)
		if fr >= 'a' && fr <= 'z' {
			var b [1]byte
			b[0] = byte(fr)
			_, _ = h.Write(b[:])
		}
	}
	return uint8(h.Sum32()%251) + 1
}

func isCapitalizedNameToken(w string) bool {
	if len(w) < 2 || len(w) > 18 || w[0] < 'A' || w[0] > 'Z' {
		return false
	}
	hasLower := false
	for i := 1; i < len(w); i++ {
		c := w[i]
		if c >= 'a' && c <= 'z' {
			hasLower = true
			continue
		}
		if c >= 'A' && c <= 'Z' {
			continue
		}
		return false
	}
	return hasLower
}

func extractTurnSpeakerTag(s string) uint8 {
	s = stripDocHeader(s)
	// Strip optional leading bracketed timestamp inside message body, e.g. "[1:56 pm on 8 May, 2023] Speaker: ...".
	if strings.HasPrefix(s, "[") {
		if idx := strings.Index(s, "] "); idx > 0 && idx < 48 {
			s = s[idx+2:]
		}
	}
	colon := strings.Index(s, ": ")
	if colon < 2 || colon > 24 {
		return 0
	}
	label := strings.TrimSpace(s[:colon])
	words := strings.Fields(label)
	if len(words) == 0 || len(words) > 2 {
		return 0
	}
	// Require every word before ": " to be a TitleCase name token (rejects "Iteration 1.0:", "Pause perso:", "HTTP:").
	for _, w := range words {
		if !isCapitalizedNameToken(w) {
			return 0
		}
	}
	first := words[0]
	switch strings.ToLower(first) {
	case "user", "assistant", "tool", "system", "episode", "error", "warning", "note",
		"step", "part", "summary", "context", "result", "output", "status", "iteration",
		"phase", "section", "update", "question", "answer", "option", "choice":
		return 0
	}
	return hashSpeakerTag(first)
}

// applySpeakerSubjectBoost grounds multi-party / named-speaker transcripts using
// First-Person Speaker Attribution: when a session has >=2 recurring speakers and
// the query names a specific subset of them, turns authored BY the queried speaker
// are boosted over short vocative backchannels ("Wow X, cool!") authored by others.
// Zero-cost no-op on standard single-user/assistant sessions without speaker prefixes.
func applySpeakerSubjectBoost(query string, fused []Hit, units []unitEntry) []Hit {
	if len(fused) == 0 || len(units) < 6 {
		return fused
	}
	var counts [256]int
	taggedUnits := 0
	for i := range units {
		if tag := units[i].speakerTag; tag != 0 {
			counts[tag]++
			taggedUnits++
		}
	}
	// Only activate speaker attribution when the transcript actually uses explicit speaker
	// prefixes on >= 40% of units (prevents accidental activation on "Title: ..." headings).
	if taggedUnits*5 < len(units)*2 {
		return fused
	}
	distinct := 0
	for tag := 1; tag < 256; tag++ {
		if counts[tag] >= 3 {
			distinct++
		}
	}
	if distinct < 2 {
		return fused
	}
	var queried [256]bool
	queriedCount := 0
	for _, raw := range strings.Fields(query) {
		tok := strings.Trim(raw, "?!.,:;\"'()[]{}")
		tok = strings.TrimSuffix(strings.TrimSuffix(tok, "'s"), "’s")
		if !isCapitalizedNameToken(tok) {
			continue
		}
		tag := hashSpeakerTag(tok)
		if counts[tag] >= 3 && !queried[tag] {
			queried[tag] = true
			queriedCount++
		}
	}
	if queriedCount == 0 || queriedCount >= distinct {
		return fused
	}
	for i := range fused {
		d := fused[i].Doc
		if d < 0 || d >= len(units) {
			continue
		}
		tag := units[d].speakerTag
		if tag == 0 || counts[tag] < 3 {
			continue
		}
		if queried[tag] {
			fused[i].Score *= 1.28
		} else {
			fused[i].Score *= 0.88
		}
	}
	sort.Slice(fused, func(i, j int) bool {
		if fused[i].Score != fused[j].Score {
			return fused[i].Score > fused[j].Score
		}
		return fused[i].Doc > fused[j].Doc
	})
	return fused
}

func parseLeadingTimestamp(s string) int64 {
	s = strings.TrimSpace(s)
	if len(s) < 10 || s[0] != '[' {
		return 0
	}
	end := strings.IndexByte(s, ']')
	if end <= 4 || end > 44 {
		return 0
	}
	stamp := strings.TrimSpace(s[1:end])
	// Strip parenthesized day-of-week like "2023/05/20 (Sat) 14:38".
	if lp := strings.IndexByte(stamp, '('); lp >= 0 {
		if rp := strings.IndexByte(stamp[lp:], ')'); rp > 0 {
			stamp = strings.TrimSpace(stamp[:lp]) + " " + strings.TrimSpace(stamp[lp+rp+1:])
		}
	}
	// Strip "7:55 pm on 9 June, 2023" prefix before "on ".
	if onIdx := strings.Index(stamp, " on "); onIdx >= 0 {
		stamp = strings.TrimSpace(stamp[onIdx+4:])
	}
	for _, layout := range []string{
		"2006-01-02 15:04 Mon",
		"2006-01-02 15:04",
		"2006/01/02 15:04",
		"2006-01-02",
		"2006/01/02",
		"2 January, 2006",
		"2 January 2006",
		"January 2, 2006",
	} {
		if t, err := time.Parse(layout, stamp); err == nil {
			return t.UTC().UnixNano()
		}
	}
	return 0
}

func detectRelativeTimeWindow(query string, refUnixNano int64) (loNano, hiNano int64, ok bool) {
	if refUnixNano <= 0 {
		return 0, 0, false
	}
	low := strings.ToLower(query)
	const day = int64(24 * time.Hour)
	switch {
	case strings.Contains(low, "yesterday") || strings.Contains(low, " hier"):
		return refUnixNano - 3*day, refUnixNano, true
	case strings.Contains(low, "couple of days ago") || strings.Contains(low, "few days ago") || strings.Contains(low, "quelques jours"):
		return refUnixNano - 5*day, refUnixNano, true
	case strings.Contains(low, "last week") || strings.Contains(low, "a week ago") || strings.Contains(low, "past week") || strings.Contains(low, "semaine derniere") || strings.Contains(low, "semaine dernière"):
		return refUnixNano - 12*day, refUnixNano - 2*day, true
	case strings.Contains(low, "past two weeks") || strings.Contains(low, "last two weeks") || strings.Contains(low, "last 2 weeks"):
		return refUnixNano - 18*day, refUnixNano, true
	case strings.Contains(low, "last month") || strings.Contains(low, "past month") || strings.Contains(low, "mois dernier"):
		return refUnixNano - 42*day, refUnixNano, true
	case strings.Contains(low, "last two months") || strings.Contains(low, "past two months") || strings.Contains(low, "last 2 months"):
		return refUnixNano - 70*day, refUnixNano, true
	case strings.Contains(low, "past three months") || strings.Contains(low, "last three months") || strings.Contains(low, "last 3 months") || strings.Contains(low, "trois derniers mois"):
		return refUnixNano - 100*day, refUnixNano, true
	case strings.Contains(low, "last four months") || strings.Contains(low, "past four months") || strings.Contains(low, "past few months") || strings.Contains(low, "last few months"):
		return refUnixNano - 140*day, refUnixNano, true
	case strings.Contains(low, "since the start of the year") || strings.Contains(low, "since the beginning of the year"):
		rt := time.Unix(0, refUnixNano).UTC()
		jan1 := time.Date(rt.Year(), 1, 1, 0, 0, 0, 0, time.UTC).UnixNano()
		return jan1, refUnixNano, true
	}
	// Match numeric "N days/weeks/months ago" or "il y a N jours/semaines/mois".
	fields := strings.FieldsFunc(low, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	wordNums := map[string]int{
		"two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
		"deux": 2, "trois": 3, "quatre": 4, "cinq": 5, "sept": 7, "huit": 8, "neuf": 9, "dix": 10,
	}
	for i := 0; i+1 < len(fields); i++ {
		n, err := strconv.Atoi(fields[i])
		if err != nil {
			n = wordNums[fields[i]]
		}
		if n <= 0 || n > 120 {
			continue
		}
		unit := fields[i+1]
		hasAgo := i+2 < len(fields) && (fields[i+2] == "ago" || fields[i+2] == "last" || fields[i+2] == "past")
		hasIlYA := i >= 1 && (fields[i-1] == "a" || fields[i-1] == "past" || fields[i-1] == "last")
		if !hasAgo && !hasIlYA {
			continue
		}
		switch unit {
		case "day", "days", "jour", "jours":
			d := int64(n) * day
			return refUnixNano - d - 4*day, refUnixNano - max(d-4*day, 0), true
		case "week", "weeks", "semaine", "semaines":
			d := int64(n*7) * day
			return refUnixNano - d - 7*day, refUnixNano, true
		case "month", "months", "mois":
			d := int64(n*31) * day
			return refUnixNano - d - 15*day, refUnixNano, true
		}
	}
	return 0, 0, false
}

func applyRelativeTemporalBoost(query string, fused []Hit, units []unitEntry, allow func(doc int) bool) []Hit {
	return applyRelativeTemporalBoostAt(query, fused, units, 0, allow)
}

func applyRelativeTemporalBoostAt(query string, fused []Hit, units []unitEntry, refUnixNano int64, allow func(doc int) bool) []Hit {
	if len(fused) == 0 || len(units) == 0 {
		return fused
	}
	refTime := refUnixNano
	if refTime <= 0 {
		for i := len(units) - 1; i >= 0; i-- {
			if allow != nil && !allow(i) {
				continue
			}
			if units[i].time > refTime {
				refTime = units[i].time
			}
		}
	}
	lo, hi, ok := detectRelativeTimeWindow(query, refTime)
	if !ok {
		return fused
	}
	changed := false
	for i := range fused {
		d := fused[i].Doc
		if d >= 0 && d < len(units) {
			ts := units[d].time
			if ts >= lo && ts <= hi {
				fused[i].Score *= 1.18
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
