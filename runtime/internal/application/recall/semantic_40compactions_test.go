package recall

import (
	"context"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

type semanticMockEmbedder struct {
	embedCalls atomic.Int32
}

func (e *semanticMockEmbedder) EmbedRecall(_ context.Context, _ string, texts []string) ([][]float32, error) {
	e.embedCalls.Add(int32(len(texts)))
	out := make([][]float32, len(texts))
	for i, tx := range texts {
		low := strings.ToLower(tx)
		vec := make([]float32, 32)
		// Dimension 0-1: canine dietary intolerance axis ("volaille" <-> "canin/poulet")
		if strings.Contains(low, "volaille") || strings.Contains(low, "poulet") || strings.Contains(low, "canin") || strings.Contains(low, "pistache") {
			vec[0] = 0.95
			vec[1] = 0.30
		} else if strings.Contains(low, "nvme") || strings.Contains(low, "stockage") || strings.Contains(low, "materiel") {
			vec[2] = 0.95
			vec[3] = 0.25
		} else {
			// Deterministic pseudo-random bipolar projection across dims 4..31 so unrelated texts are near-orthogonal.
			h := fnv.New64a()
			_, _ = h.Write([]byte(low))
			sum := h.Sum64()
			for d := 4; d < 32; d++ {
				if (sum>>(uint(d)%60))&1 == 1 {
					vec[d] = 0.18
				} else {
					vec[d] = -0.18
				}
			}
		}
		out[i] = vec
	}
	return out, nil
}

func TestSemanticMemory_45CompactionsMonthsLongSessionZeroWordOverlapAndZeroRAMStrings(t *testing.T) {
	// Guard unitEntry RAM footprint: metadata per indexed passage must stay compact.
	if sz := unsafe.Sizeof(unitEntry{}); sz > 64 {
		t.Fatalf("unitEntry in-RAM struct grew to %d bytes, want <= 64 bytes", sz)
	}

	root := t.TempDir()
	paths := sessionstore.NewPaths(root)
	flusher, err := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths:         paths,
		FlushInterval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewDiskFlusher: %v", err)
	}
	if err := flusher.Start(); err != nil {
		t.Fatalf("flusher.Start: %v", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = flusher.Stop(sctx)
	}()

	bus, err := sessionstore.NewBus(sessionstore.BusConfig{Paths: paths, Flusher: flusher})
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	if err := bus.Start(context.Background()); err != nil {
		t.Fatalf("bus.Start: %v", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = bus.Stop(sctx)
	}()

	sid := "months-long-45-compactions"
	ctx := context.Background()
	baseTs := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	seqClock := 0
	appendEv := func(ev sessionstore.Event) uint64 {
		seqClock++
		ev.SessionID = sid
		ev.AppID = "tidecode"
		ev.UserID = "u-paul"
		ev.TsUnixNano = baseTs.Add(time.Duration(seqClock) * time.Hour).UnixNano()
		seq, err := bus.AppendDurable(ctx, ev)
		if err != nil {
			t.Fatalf("AppendDurable: %v", err)
		}
		return seq
	}

	// Day 1-5 foundational facts written in Month 1 (before Compactions #1..#45):
	seqDisk := appendEv(sessionstore.Event{
		Type:    sessionstore.EventUserMessage,
		Message: &sessionstore.MessagePayload{Role: "user", Content: "Diagnostic initial Linux: /dev/nvme0n1p2 468G, seulement 10G free (98%)."},
	})
	seqBilling := appendEv(sessionstore.Event{
		Type:    sessionstore.EventUserMessage,
		Message: &sessionstore.MessagePayload{Role: "user", Content: "Facturation validee a 15 000 XAF via Orange Money pour l'offre Pro."},
	})
	seqEmail := appendEv(sessionstore.Event{
		Type:    sessionstore.EventUserMessage,
		Message: &sessionstore.MessagePayload{Role: "user", Content: "Responsable infrastructure: paul.mbathe@nzela.ai"},
	})
	seqAuth := appendEv(sessionstore.Event{
		Type:    sessionstore.EventUserMessage,
		Message: &sessionstore.MessagePayload{Role: "user", Content: "Le démon a été créé et configuré sur 127.0.0.1:18920 avec Bearer sk_live_demo99."},
	})
	seqDense := appendEv(sessionstore.Event{
		Type:    sessionstore.EventUserMessage,
		Message: &sessionstore.MessagePayload{Role: "user", Content: "Note perso: Pistache ne digere absolument pas la volaille."},
	})

	// Simulate 45 consecutive compactions across 3 months (1,125+ messages + huge 40KB noisy bash tool dumps),
	// where each new rolling summary overwrites the previous one so early facts vanish from the live recap.
	topics := []string{
		"refactoring CSS grid alignment on marketing landing page",
		"updating OAuth redirect callback timeout handling",
		"tuning Vite bundle chunk splitting for syntax highlighter",
		"reviewing TypeScript strict null checks in workspace tree",
		"polishing SVG wave animation keyframes for dark theme",
	}
	var episode4Seq uint64
	for comp := 1; comp <= 45; comp++ {
		for turn := 0; turn < 24; turn++ {
			topic := topics[(comp+turn)%len(topics)]
			appendEv(sessionstore.Event{
				Type:    sessionstore.EventUserMessage,
				Message: &sessionstore.MessagePayload{Role: "user", Content: fmt.Sprintf("Sprint %d step %d: continue %s", comp, turn, topic)},
			})
			lastMsgSeq := appendEv(sessionstore.Event{
				Type:    sessionstore.EventAssistantMessage,
				Message: &sessionstore.MessagePayload{Role: "assistant", Content: fmt.Sprintf("Completed %s in sprint %d step %d.", topic, comp, turn)},
			})
			if turn == 10 {
				// Inject a massive 40KB noisy tool output in every compaction epoch to stress RAM & BM25 noise resistance.
				noisyLog := strings.Repeat(fmt.Sprintf("[build-%02d] compiling module chunk ok\n", comp), 1000)
				appendEv(sessionstore.Event{
					Type: sessionstore.EventToolResult,
					Tool: &sessionstore.ToolPayload{
						CallID: fmt.Sprintf("call-%d-%d", comp, turn),
						Name:   "bash.run",
						Status: "completed",
						Parts:  []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: noisyLog}},
					},
				})
			}
			if turn == 23 {
				summary := fmt.Sprintf("Context checkpoint\n\n<recap>\n## KEY FACTS\n- Sprint %d completed %s.\n</recap>", comp, topic)
				if comp == 4 {
					// Compaction #4 distilled a unique architectural insight that is overwritten by Compactions #5..#45!
					summary = "Context checkpoint\n\n<recap>\n## KEY FACTS\n- Architecture collaborative Colanode: mutations Yjs CRDT encodees sur Y.Map 'object' (jamais 'root').\n</recap>"
				}
				cSeq := appendEv(sessionstore.Event{
					Type: sessionstore.EventContextCompacted,
					CtxCompact: &sessionstore.ContextCompactPayload{
						CutoffSeq:       lastMsgSeq - 2,
						Strategy:        "summarize",
						Summary:         summary,
						MessagesDropped: 22,
					},
				})
				if comp == 4 {
					episode4Seq = cSeq
				}
			}
		}
	}
	if err := bus.FlushSession(ctx, sid); err != nil {
		t.Fatalf("FlushSession: %v", err)
	}

	embedder := &semanticMockEmbedder{}
	makeSettings := func(emb Embedder) Settings {
		s := DefaultSettings()
		s.Dir = paths.SessionDir
		s.Embedder = emb
		s.MaxToolParts = 12
		return s
	}

	mem := NewMemory(bus, makeSettings(embedder))
	startWarm := time.Now()
	mem.Warm(sid)
	warmDur := time.Since(startWarm)

	// Wait for background vector embedding to finish persisting recall.vec.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(paths.SessionDir(sid), vectorFilename)); err == nil {
			units, _, _ := mem.Stats(sid)
			sm := mem.session(sid, false)
			if sm != nil && sm.vecs != nil && sm.vecs.count() >= units {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 1. ZERO in-RAM passage strings when disk-backed!
	if ramBytes := mem.InlineTextBytesForTest(sid); ramBytes != 0 {
		t.Fatalf("disk-backed Memory retained %d bytes of passage strings in Go heap RAM, want 0", ramBytes)
	}

	assertFoundInTop := func(m *Memory, label, query string, wantSeq uint64, wantSubstr string, topK int) {
		t.Helper()
		qStart := time.Now()
		hits, ready := m.Search(sid, query, topK)
		qDur := time.Since(qStart)
		if !ready {
			t.Fatalf("[%s] memory not ready", label)
		}
		for rank, h := range hits {
			if (wantSeq == 0 || h.Seq == wantSeq) && strings.Contains(strings.ToLower(h.Text), strings.ToLower(wantSubstr)) {
				t.Logf("[%s] HIT at rank #%d/%d in %v (seq=%d role=%s)", label, rank+1, topK, qDur, h.Seq, h.Role)
				return
			}
		}
		var got []string
		for i, h := range hits {
			got = append(got, fmt.Sprintf("#%d seq=%d role=%s %.90q", i+1, h.Seq, h.Role, h.Text))
		}
		t.Fatalf("[%s] query %q missed seq=%d (%q) in top %d after 45 compactions:\n%s",
			label, query, wantSeq, wantSubstr, topK, strings.Join(got, "\n"))
	}

	// 2. Zero-word-overlap semantic concept queries after 45 compactions:
	assertFoundInTop(mem, "hardware-storage-paraphrase",
		"Avons-nous assez d'espace materiel sur l'ordinateur pour compiler ?",
		seqDisk, "nvme0n1p2", 5)

	assertFoundInTop(mem, "billing-mobile-paraphrase",
		"Quel etait le tarif convenu et le moyen de reglement mobile ?",
		seqBilling, "15 000 xaf", 5)

	assertFoundInTop(mem, "email-contact-paraphrase",
		"A quelle adresse courriel envoyer les alertes ?",
		seqEmail, "paul.mbathe@nzela.ai", 5)

	assertFoundInTop(mem, "french-diacritics-and-stemming",
		"comment s authentifier sur le point d acces reseau local cree",
		seqAuth, "127.0.0.1:18920", 5)

	// 3. Consolidated Episodic Memory Card from Compaction #4 (overwritten 41 times in rolling recap!):
	assertFoundInTop(mem, "consolidated-compaction-episode-4",
		"Quelle architecture Yjs avait ete retenue pour Colanode ?",
		episode4Seq, "y.map 'object'", 5)

	// 4. Dense int8 neural vector semantic match with zero shared tokens/concepts:
	assertFoundInTop(mem, "dense-int8-neural-vector",
		"regime canin sans poulet",
		seqDense, "pistache", 5)

	// 5. Close Memory completely (simulating tided restart) and reload from recall.seg + recall.vec on disk:
	callsBeforeRestart := embedder.embedCalls.Load()
	mem.Forget(sid)

	memReloaded := NewMemory(bus, makeSettings(embedder))
	reloadStart := time.Now()
	memReloaded.Warm(sid)
	reloadDur := time.Since(reloadStart)
	t.Logf("cold build=%v, disk reload=%v (1,100+ turns + 45 compactions + 45x40KB tool logs)", warmDur, reloadDur)

	if ramBytes := memReloaded.InlineTextBytesForTest(sid); ramBytes != 0 {
		t.Fatalf("reloaded disk-backed Memory retained %d bytes in RAM, want 0", ramBytes)
	}
	// Reloaded recall.vec already holds all passage vectors on disk: only the 1 query vector should be embedded!
	assertFoundInTop(memReloaded, "post-restart-dense-vector",
		"regime canin sans poulet",
		seqDense, "pistache", 5)
	assertFoundInTop(memReloaded, "post-restart-semantic-concept",
		"Avons-nous assez d'espace materiel sur l'ordinateur ?",
		seqDisk, "10g free", 5)

	if deltaCalls := embedder.embedCalls.Load() - callsBeforeRestart; deltaCalls > 2 {
		t.Fatalf("expected persisted recall.vec to avoid re-embedding passages on restart, got %d new embed calls", deltaCalls)
	}
}

func TestSemanticMemory_CompoundDomainsHeadersAndMultiPartCoherence(t *testing.T) {
	root := t.TempDir()
	paths := sessionstore.NewPaths(root)
	flusher, err := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths:         paths,
		FlushInterval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewDiskFlusher: %v", err)
	}
	if err := flusher.Start(); err != nil {
		t.Fatalf("flusher.Start: %v", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = flusher.Stop(sctx)
	}()

	bus, err := sessionstore.NewBus(sessionstore.BusConfig{Paths: paths, Flusher: flusher})
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	if err := bus.Start(context.Background()); err != nil {
		t.Fatalf("bus.Start: %v", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = bus.Stop(sctx)
	}()

	sid := "compound-and-coherence"
	ctx := context.Background()
	appendMsg := func(role, text string) uint64 {
		seq, err := bus.AppendDurable(ctx, sessionstore.Event{
			SessionID: sid,
			AppID:     "tidecode",
			UserID:    "u-paul",
			Type: func() sessionstore.EventType {
				if role == "user" {
					return sessionstore.EventUserMessage
				}
				return sessionstore.EventAssistantMessage
			}(),
			Message: &sessionstore.MessagePayload{Role: role, Content: text},
		})
		if err != nil {
			t.Fatalf("AppendDurable: %v", err)
		}
		return seq
	}

	seqNzela := appendMsg("assistant", strings.Join([]string{
		"Voila ce qu'il y a sur nzela.dev :",
		"Positionnement : AI gateway for developers and apps in Africa. Paid in Mobile Money.",
		"C'est une plateforme d'inference unifiee pensee pour l'Afrique, facturee en monnaie locale.",
		"Deux produits, un portefeuille partage :",
		"- Nzela API (api.nzela.dev/v1) : passerelle d'inference basse latence avec attribution X-Title pour le suivi de depense par application.",
		"- Nzela Code (code.nzela.dev) : l'agent de codage branche sur le meme Nzela ID et le meme solde prepaye.",
	}, "\n\n"))

	// Multi-part (>800 bytes) digitorn.ai message: slogans in Part 0, table + Sarah in Part 1.
	digitornPart0 := strings.Join([]string{
		"Voila ce qu'il y a sur digitorn.ai :",
		"## Digitorn - The workspace for AI agents",
		"Positionnement : pas un chatbot, une equipe d'agents IA qui travaille tous les jours dans vos outils B2B.",
		"Slogan : \"One person. A team of AI agents. One workspace.\" / \"You approve, it delivers.\"",
		strings.Repeat("Contexte produit detaille sur l'organisation quotidienne des missions B2B. ", 6),
	}, "\n\n")
	digitornPart1 := strings.Join([]string{
		"Le pitch anti-assistant (tableau comparatif de la page) :",
		"| Critere | Un assistant IA | Une equipe Digitorn |",
		"| Demarrage | Attend votre message | Demarre chaque matin |",
		"| Memoire | Oublie hier | Se souvient de tout |",
		"| Action | Vous copiez-collez | Agit dans vos outils |",
		"Agents presentes : Sarah (service client, trie les e-mails et prepare les reponses) et Clara (point du matin).",
	}, "\n")
	seqDigitorn := appendMsg("assistant", digitornPart0+"\n\n"+digitornPart1)

	// Multi-part (>800 bytes) tidert.com message: hero phrase in Part 0, stack summary in Part 1.
	tidertPart0 := strings.Join([]string{
		"J'ai ouvert et lu la page d'accueil de tidert.com :",
		"## TideRT - The open-source agent backend",
		"Positionnement : \"A framework gives you the loop. Production needs the rest.\"",
		strings.Repeat("Architecture detaillee du runtime auto-heberge avec sessions durables et observabilite. ", 6),
	}, "\n\n")
	tidertPart1 := "Briques : Gateway OpenAI-compatible, observabilite par tour, approbations humaines durables, manifeste app.yaml Apache-2.0."
	seqTidert := appendMsg("assistant", tidertPart0+"\n\n"+tidertPart1)

	// Flood with 500 distractor turns mentioning "tidert", "com", "title", and "phrase" separately
	// so split tokenization without compound "tidert.com" / "x-title" would drown the real hits.
	for i := 0; i < 500; i++ {
		appendMsg("user", fmt.Sprintf("Sprint %d: check tidert runtime module com adapter and update page title phrase %d", i, i))
		appendMsg("assistant", fmt.Sprintf("Verified tidert package com handler and title layout phrase in iteration %d.", i))
	}

	if err := bus.FlushSession(ctx, sid); err != nil {
		t.Fatalf("FlushSession: %v", err)
	}

	s := DefaultSettings()
	s.Dir = paths.SessionDir
	mem := NewMemory(bus, s)
	mem.Warm(sid)

	// 1. Compound domain tidert.com cuts straight through 1,000 "tidert" + "com" distractors.
	hitsTidert, ok := mem.Search(sid, "Quelle etait la phrase d'accroche exacte en anglais sur la page d'accueil de tidert.com ?", 6)
	if !ok || len(hitsTidert) == 0 {
		t.Fatalf("tidert.com search returned no hits")
	}
	foundTidertHero := false
	for i := 0; i < min(3, len(hitsTidert)); i++ {
		if hitsTidert[i].Seq == seqTidert && strings.Contains(hitsTidert[i].Text, "A framework gives you the loop. Production needs the rest.") {
			foundTidertHero = true
			break
		}
	}
	if !foundTidertHero {
		t.Fatalf("expected tidert.com hero tagline in top 3 amidst 1,000 tidert/com distractors, got: %+v", hitsTidert)
	}

	// 2. Multi-part coherence: querying digitorn.ai slogans + comparison table + Sarah returns BOTH Part 0 and Part 1!
	hitsDigitorn, ok := mem.Search(sid, "Sur digitorn.ai, quels etaient ses deux slogans en anglais, son tableau comparatif anti-assistant, et le prenom de l'agent Sarah ?", 6)
	if !ok {
		t.Fatalf("digitorn.ai search not ready")
	}
	sawSlogans, sawSarah := false, false
	for _, h := range hitsDigitorn {
		if h.Seq != seqDigitorn {
			continue
		}
		if strings.Contains(h.Text, "One person. A team of AI agents. One workspace.") {
			sawSlogans = true
		}
		if strings.Contains(h.Text, "Sarah") {
			sawSarah = true
		}
	}
	if !sawSlogans || !sawSarah {
		t.Fatalf("expected coherent neighbor expansion to return both Part 0 (slogans=%v) and Part 1 (Sarah=%v), got: %+v",
			sawSlogans, sawSarah, hitsDigitorn)
	}

	// 3. Compound hyphenated header X-Title + nzela.dev.
	hitsHeader, _ := mem.Search(sid, "Sur nzela.dev, quel header HTTP servait au suivi de depense par application ?", 4)
	foundHeader := false
	for _, h := range hitsHeader {
		if h.Seq == seqNzela && strings.Contains(h.Text, "X-Title") {
			foundHeader = true
			break
		}
	}
	if !foundHeader {
		t.Fatalf("expected X-Title passage from nzela.dev, got: %+v", hitsHeader)
	}

	// 4. Zero-brand semantic query in French retrieves the shared wallet / Mobile Money passage.
	hitsWallet, _ := mem.Search(sid, "Plateforme africaine facturee par paiement mobile : comment partageait-elle le solde entre sa passerelle d'inference et son outil de code ?", 4)
	foundWallet := false
	for _, h := range hitsWallet {
		if h.Seq == seqNzela && strings.Contains(h.Text, "portefeuille partage") {
			foundWallet = true
			break
		}
	}
	if !foundWallet {
		t.Fatalf("expected zero-brand semantic query to retrieve seq=%d shared wallet passage, got: %+v", seqNzela, hitsWallet)
	}
}
