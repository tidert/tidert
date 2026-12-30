package recall

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

const (
	segmentFilename = "recall.seg"
	vectorFilename  = "recall.vec"

	segmentMagic = "TDRC\x01\x00\x00\x00"
	vectorMagic  = "TDRV\x01"

	// Record layout: [crc32:4][seq:8][time:8][part:2][role:1][flags:1][textLen:4][text...]
	segmentRecHeaderSize = 28
	maxSegmentTextBytes  = 4 << 20 // 4 MiB sanity guard
)

const (
	roleCodeUser uint8 = iota + 1
	roleCodeAssistant
	roleCodeTool
	roleCodeEpisode
	roleCodeOther
)

func encodeRole(role string) uint8 {
	switch role {
	case "user":
		return roleCodeUser
	case "assistant":
		return roleCodeAssistant
	case "tool":
		return roleCodeTool
	case "episode":
		return roleCodeEpisode
	default:
		return roleCodeOther
	}
}

func decodeRole(code uint8) string {
	switch code {
	case roleCodeUser:
		return "user"
	case roleCodeAssistant:
		return "assistant"
	case roleCodeTool:
		return "tool"
	case roleCodeEpisode:
		return "episode"
	default:
		return "other"
	}
}

func roleWeight(code uint8) float64 {
	switch code {
	case roleCodeUser:
		return 1.04
	case roleCodeTool:
		return 1.00
	case roleCodeAssistant:
		return 0.97
	case roleCodeEpisode:
		return 0.94
	default:
		return 1.0
	}
}

type segmentRecord struct {
	seq        uint64
	time       int64
	part       uint16
	role       uint8
	textOffset int64
	textLen    uint32
	text       string
}

// diskSegment stores recall passage bodies in an append-only, CRC32-verified
// binary segment file on disk so in-memory metadata stays ~32 bytes per unit
// (zero passage strings held in Go heap RAM) and restarts resume incrementally.
type diskSegment struct {
	mu   sync.Mutex
	path string
	f    *os.File
	end  int64
}

func openDiskSegment(dir string, onReplay func(rec segmentRecord)) (*diskSegment, error) {
	if dir == "" {
		return nil, errors.New("recall: empty segment dir")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, segmentFilename)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	ds := &diskSegment{path: path, f: f}
	if info.Size() == 0 {
		if _, err := f.Write([]byte(segmentMagic)); err != nil {
			_ = f.Close()
			return nil, err
		}
		ds.end = int64(len(segmentMagic))
		return ds, nil
	}

	var magic [8]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil || string(magic[:]) != segmentMagic {
		// Unrecognized or corrupt header: reset cleanly and rebuild from journal.
		if err := f.Truncate(0); err != nil {
			_ = f.Close()
			return nil, err
		}
		if _, err := f.WriteAt([]byte(segmentMagic), 0); err != nil {
			_ = f.Close()
			return nil, err
		}
		ds.end = int64(len(segmentMagic))
		return ds, nil
	}

	pos := int64(len(segmentMagic))
	var hdr [segmentRecHeaderSize]byte
	var buf []byte
	for pos < info.Size() {
		if _, err := f.ReadAt(hdr[:], pos); err != nil {
			break
		}
		wantCRC := binary.LittleEndian.Uint32(hdr[0:4])
		seq := binary.LittleEndian.Uint64(hdr[4:12])
		ts := int64(binary.LittleEndian.Uint64(hdr[12:20]))
		part := binary.LittleEndian.Uint16(hdr[20:22])
		role := hdr[22]
		tlen := binary.LittleEndian.Uint32(hdr[24:28])
		if tlen > maxSegmentTextBytes || pos+segmentRecHeaderSize+int64(tlen) > info.Size() {
			break
		}
		if cap(buf) < int(tlen) {
			buf = make([]byte, tlen)
		}
		payload := buf[:tlen]
		textOff := pos + segmentRecHeaderSize
		if _, err := f.ReadAt(payload, textOff); err != nil {
			break
		}
		h := crc32.NewIEEE()
		_, _ = h.Write(hdr[4:28])
		_, _ = h.Write(payload)
		if h.Sum32() != wantCRC {
			break
		}
		if onReplay != nil {
			onReplay(segmentRecord{
				seq:        seq,
				time:       ts,
				part:       part,
				role:       role,
				textOffset: textOff,
				textLen:    tlen,
				text:       string(payload),
			})
		}
		pos = textOff + int64(tlen)
	}
	if pos < info.Size() {
		_ = f.Truncate(pos)
	}
	ds.end = pos
	return ds, nil
}

func (ds *diskSegment) appendRecord(seq uint64, ts int64, part int, role uint8, text string) (int64, uint32, error) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if ds.f == nil {
		return 0, 0, errors.New("recall: segment closed")
	}
	raw := []byte(text)
	if len(raw) > maxSegmentTextBytes {
		raw = raw[:maxSegmentTextBytes]
	}
	tlen := uint32(len(raw))
	p16 := uint16(min(max(part, 0), math.MaxUint16))
	var hdr [segmentRecHeaderSize]byte
	binary.LittleEndian.PutUint64(hdr[4:12], seq)
	binary.LittleEndian.PutUint64(hdr[12:20], uint64(ts))
	binary.LittleEndian.PutUint16(hdr[20:22], p16)
	hdr[22] = role
	hdr[23] = 0
	binary.LittleEndian.PutUint32(hdr[24:28], tlen)

	h := crc32.NewIEEE()
	_, _ = h.Write(hdr[4:28])
	_, _ = h.Write(raw)
	binary.LittleEndian.PutUint32(hdr[0:4], h.Sum32())

	buf := make([]byte, segmentRecHeaderSize+len(raw))
	copy(buf[:segmentRecHeaderSize], hdr[:])
	copy(buf[segmentRecHeaderSize:], raw)

	if _, err := ds.f.WriteAt(buf, ds.end); err != nil {
		return 0, 0, err
	}
	textOff := ds.end + segmentRecHeaderSize
	ds.end += int64(len(buf))
	return textOff, tlen, nil
}

func (ds *diskSegment) readText(offset int64, length uint32) string {
	if ds == nil || length == 0 {
		return ""
	}
	ds.mu.Lock()
	f := ds.f
	ds.mu.Unlock()
	if f == nil {
		return ""
	}
	buf := make([]byte, length)
	if _, err := f.ReadAt(buf, offset); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	return string(buf)
}

func (ds *diskSegment) close() {
	if ds == nil {
		return
	}
	ds.mu.Lock()
	if ds.f != nil {
		_ = ds.f.Close()
		ds.f = nil
	}
	ds.mu.Unlock()
}

// diskVectors persists L2-normalized int8-quantized dense vectors on disk
// (1 byte per dimension, pointer-free flat slice in RAM so Go GC overhead is 0).
type diskVectors struct {
	mu      sync.RWMutex
	dir     string
	path    string
	f       *os.File
	end     int64
	dim     int
	unitIDs []uint32
	hasUnit map[uint32]struct{}
	data    []int8
}

const vectorHeaderSize = 8 // "TDRV\x01" (5) + dim (2) + reserved (1)

func openDiskVectors(dir string) *diskVectors {
	dv := &diskVectors{dir: dir, hasUnit: map[uint32]struct{}{}}
	if dir == "" {
		return dv
	}
	dv.path = filepath.Join(dir, vectorFilename)
	f, err := os.OpenFile(dv.path, os.O_RDWR, 0o644)
	if err != nil {
		return dv
	}
	info, err := f.Stat()
	if err != nil || info.Size() < vectorHeaderSize {
		_ = f.Close()
		return dv
	}
	var hdr [vectorHeaderSize]byte
	if _, err := f.ReadAt(hdr[:], 0); err != nil || string(hdr[:5]) != vectorMagic {
		_ = f.Close()
		return dv
	}
	dim := int(binary.LittleEndian.Uint16(hdr[5:7]))
	if dim <= 0 || dim > 4096 {
		_ = f.Close()
		return dv
	}
	dv.dim = dim
	dv.f = f
	recSize := int64(4 + dim)
	validCount := (info.Size() - vectorHeaderSize) / recSize
	pos := int64(vectorHeaderSize)
	raw := make([]byte, recSize)
	dv.unitIDs = make([]uint32, 0, validCount)
	dv.data = make([]int8, 0, int(validCount)*dim)
	for i := int64(0); i < validCount; i++ {
		if _, err := f.ReadAt(raw, pos); err != nil {
			break
		}
		uid := binary.LittleEndian.Uint32(raw[:4])
		dv.unitIDs = append(dv.unitIDs, uid)
		dv.hasUnit[uid] = struct{}{}
		for j := 0; j < dim; j++ {
			dv.data = append(dv.data, int8(raw[4+j]))
		}
		pos += recSize
	}
	if pos < info.Size() {
		_ = f.Truncate(pos)
	}
	dv.end = pos
	return dv
}

func quantizeInt8(vec []float32) ([]int8, bool) {
	if len(vec) == 0 {
		return nil, false
	}
	var sumSq float64
	for _, v := range vec {
		sumSq += float64(v) * float64(v)
	}
	if sumSq <= 1e-12 {
		return nil, false
	}
	invNorm := 127.0 / math.Sqrt(sumSq)
	out := make([]int8, len(vec))
	for i, v := range vec {
		q := math.Round(float64(v) * invNorm)
		if q > 127 {
			q = 127
		} else if q < -127 {
			q = -127
		}
		out[i] = int8(q)
	}
	return out, true
}

func (dv *diskVectors) has(unitID uint32) bool {
	dv.mu.RLock()
	_, ok := dv.hasUnit[unitID]
	dv.mu.RUnlock()
	return ok
}

func (dv *diskVectors) count() int {
	dv.mu.RLock()
	n := len(dv.unitIDs)
	dv.mu.RUnlock()
	return n
}

func (dv *diskVectors) addBatch(unitIDs []uint32, vecs [][]float32) {
	if len(unitIDs) == 0 || len(unitIDs) != len(vecs) {
		return
	}
	dv.mu.Lock()
	defer dv.mu.Unlock()
	for i, uid := range unitIDs {
		if _, dup := dv.hasUnit[uid]; dup {
			continue
		}
		q, ok := quantizeInt8(vecs[i])
		if !ok {
			continue
		}
		if dv.dim == 0 {
			dv.dim = len(q)
			if dv.dir != "" && dv.f == nil {
				_ = os.MkdirAll(dv.dir, 0o755)
				if f, err := os.OpenFile(filepath.Join(dv.dir, vectorFilename), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644); err == nil {
					var hdr [vectorHeaderSize]byte
					copy(hdr[:5], vectorMagic)
					binary.LittleEndian.PutUint16(hdr[5:7], uint16(dv.dim))
					if _, werr := f.WriteAt(hdr[:], 0); werr == nil {
						dv.f = f
						dv.end = vectorHeaderSize
					} else {
						_ = f.Close()
					}
				}
			}
		}
		if len(q) != dv.dim {
			continue
		}
		dv.unitIDs = append(dv.unitIDs, uid)
		dv.hasUnit[uid] = struct{}{}
		dv.data = append(dv.data, q...)
		if dv.f != nil {
			rec := make([]byte, 4+dv.dim)
			binary.LittleEndian.PutUint32(rec[:4], uid)
			for j, b := range q {
				rec[4+j] = byte(b)
			}
			if _, err := dv.f.WriteAt(rec, dv.end); err == nil {
				dv.end += int64(len(rec))
			}
		}
	}
}

func (dv *diskVectors) unitVectorFloat32(docID int) []float32 {
	dv.mu.RLock()
	defer dv.mu.RUnlock()
	if dv.dim <= 0 || len(dv.unitIDs) == 0 {
		return nil
	}
	// Fast direct lookup when unitIDs are dense sequential [0..N-1], fallback to linear scan.
	idx := -1
	if docID >= 0 && docID < len(dv.unitIDs) && int(dv.unitIDs[docID]) == docID {
		idx = docID
	} else {
		for i, uid := range dv.unitIDs {
			if int(uid) == docID {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		return nil
	}
	base := idx * dv.dim
	row := dv.data[base : base+dv.dim]
	out := make([]float32, dv.dim)
	for j := 0; j < dv.dim; j++ {
		out[j] = float32(row[j]) / 127.0
	}
	return out
}

func (dv *diskVectors) search(queryVec []float32, maxUnit int, k int, allow func(doc int) bool) []Hit {
	q, ok := quantizeInt8(queryVec)
	if !ok || k <= 0 {
		return nil
	}
	dv.mu.RLock()
	defer dv.mu.RUnlock()
	if dv.dim == 0 || len(q) != dv.dim || len(dv.unitIDs) == 0 {
		return nil
	}
	dim := dv.dim
	type rawDot struct {
		doc int
		dot int32
	}
	cands := make([]rawDot, 0, len(dv.unitIDs))
	var sumDot int64
	var sumSq float64
	var countDot int64
	var maxDot int32 = math.MinInt32
	for idx, uid := range dv.unitIDs {
		if int(uid) >= maxUnit {
			continue
		}
		if allow != nil && !allow(int(uid)) {
			continue
		}
		base := idx * dim
		var dot int32
		row := dv.data[base : base+dim]
		for j := 0; j < dim; j++ {
			dot += int32(q[j]) * int32(row[j])
		}
		sumDot += int64(dot)
		sumSq += float64(dot) * float64(dot)
		countDot++
		if dot > maxDot {
			maxDot = dot
		}
		cands = append(cands, rawDot{doc: int(uid), dot: dot})
	}
	if len(cands) == 0 || countDot == 0 {
		return nil
	}
	// Distribution-aware anisotropy centering & Z-score calibration:
	// works across high-anisotropy encoders (e5-base, mean cos ~0.75) and lower-background
	// encoders (BGE-M3 / OpenAI, mean cos ~0.18..0.43) without hardcoded cosine cutoffs.
	meanF := float64(sumDot) / float64(countDot)
	variance := max(sumSq/float64(countDot)-meanF*meanF, 1.0)
	stdF := math.Sqrt(variance)
	baseline := int32(0)
	if countDot >= 6 && meanF > 0 {
		baseline = int32(meanF)
	}
	maxExcess := maxDot - baseline
	if maxExcess <= 250 {
		return nil
	}
	// Retain candidates at least +0.55 sigma above session mean (and >= 18% of peak excess)
	// so multi-hop / multi-session secondary episodes are never prematurely truncated.
	sigmaFloor := int32(max(0.55*stdF, float64(maxExcess)*0.18))
	hits := make([]Hit, 0, min(k, len(cands)))
	for _, c := range cands {
		excess := c.dot - baseline
		if excess < sigmaFloor || excess <= 0 {
			continue
		}
		score := float64(excess) / (127.0 * 127.0)
		hits = append(hits, Hit{Doc: c.doc, Score: score})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Doc > hits[j].Doc
	})
	limit := min(k, 160)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func (dv *diskVectors) close() {
	if dv == nil {
		return
	}
	dv.mu.Lock()
	if dv.f != nil {
		_ = dv.f.Close()
		dv.f = nil
	}
	dv.mu.Unlock()
}
