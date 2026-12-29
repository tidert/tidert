package recall

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

// TestSingleSession_50CompactionsComprehensiveSemanticEval simulates a months-long
// single coding/product session (1,500+ turns, 50 compactions, 50x32KB noisy bash/build
// logs) on disk and evaluates all 8 cognitive memory capabilities under a strict 4,000-byte
// per-turn recall budget with zero bytes of passage text held in Go heap RAM:
//  1. Zero-word-overlap bilingual semantic paraphrases (FR <-> EN & hypernyms)
//  2. Forward Conversational Dyad Coupling (question turn T -> keyword-free reply T+1)
//  3. Backward Conversational Dyad Coupling (concrete user noun T-1 <- category reply T)
//  4. Micro-Gap Episode Stitching (T and T+2 sandwiching pronoun-only answer T+1)
//  5. Temporal Knowledge-Update Supersession (newer decision outranks superseded early one)
//  6. Multi-Clause Sub-Query Decomposition (two distant hops retrieved together)
//  7. Bilingual Calendar & ISO Date Temporal Grounding ("samedi en avril" -> 2026-04-18 Sat)
//  8. Zero-Bloat Phatic & Procedural Silence Gate (0 bytes on "ca va", "continue", "relance")
func TestSingleSession_50CompactionsComprehensiveSemanticEval(t *testing.T) {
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

	sid := "single-session-50-compactions-eval"
	ctx := context.Background()
	clock := time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)

	appendAt := func(ts time.Time, ev sessionstore.Event) uint64 {
		ev.SessionID = sid
		ev.AppID = "tidecode"
		ev.UserID = "u-eval"
		ev.TsUnixNano = ts.UnixNano()
		seq, err := bus.AppendDurable(ctx, ev)
		if err != nil {
			t.Fatalf("AppendDurable: %v", err)
		}
		return seq
	}
	appendMsgAt := func(ts time.Time, role, text string) uint64 {
		evType := sessionstore.EventAssistantMessage
		if role == "user" {
			evType = sessionstore.EventUserMessage
		}
		return appendAt(ts, sessionstore.Event{
			Type:    evType,
			Message: &sessionstore.MessagePayload{Role: role, Content: text},
		})
	}
	appendMsg := func(role, text string) uint64 {
		clock = clock.Add(15 * time.Minute)
		return appendMsgAt(clock, role, text)
	}

	// --- Seed early ground-truth episodes (Epoch 1, before Compaction #1..#50) ---

	// 1. Forward Dyad (stimulus T -> keyword-free reply T+1):
	appendMsg("user", "Quel port TCP et quelle signature HMAC avons-nous retenus pour le webhook Wave en production ?")
	appendMsg("assistant", "9443 et whsec_99a8b7c6, actives ce matin.")

	// 2. Backward Dyad (concrete user entity T-1 <- general category reply T):
	appendMsg("user", "J'ai bascule sur Meilisearch v1.11 avec quantification int8.")
	appendMsg("assistant", "Excellent choix de moteur de recherche documentaire plein texte pour la latence.")

	// 3. Micro-Gap Episode Stitching (T and T+2 sandwiching pronoun-only T+1):
	appendMsg("user", "On vient de mesurer la bascule automatique entre Redis Sentinel et le cluster Valkey.")
	appendMsg("assistant", "Elle tient en 14 millisecondes sans perdre une seule transaction.")
	appendMsg("user", "Parfait, le basculement Valkey respecte notre SLA.")

	// 4. Multi-Hop Hop A (early migration lock):
	appendMsg("user", "Attention: la migration Drizzle ORM s'est bloquee sur le verrou advisory lock 44109.")
	appendMsg("assistant", "Note, advisory lock 44109 identifie sur le schema principal.")

	// 5. Temporal Knowledge-Update (OLD decision at Epoch 1, to be superseded at Epoch 37):
	seqOldDaemonPort := appendMsg("user", "Configuration initiale: le demon interne ecoute sur le port interne 8085.")
	appendMsg("assistant", "Port interne du demon fixe a 8085.")

	// 6. Hypernym category statement ("bought a smoker" -> queried as "kitchen appliance"):
	appendMsg("user", "Pause perso: je me suis offert un Offset Smoker en acier pour le jardin.")
	appendMsg("assistant", "Super equipement pour fumer la viande doucement le week-end.")

	// 7. Specific Saturday in April event (2026-04-18 is a Saturday!):
	satApril := time.Date(2026, 4, 18, 14, 20, 0, 0, time.UTC)
	appendMsgAt(satApril, "user", "Deploiement canari valide sur la region Frankfurt fra-02 avec zero erreur 502.")
	appendMsgAt(satApril.Add(time.Minute), "assistant", "Region Frankfurt fra-02 confirmee stable.")

	// 8. True 2-Hop Indirect Bridge (Hop 1 mentions bridge "passerelle-kestrel", Hop 2 reveals its upstream host "helsinki-edge-09" with zero words from the query!):
	appendMsg("user", "Depuis 4 mois tout le trafic monetaire critique transite par notre relais interne passerelle-kestrel.")
	appendMsg("assistant", "Relais passerelle-kestrel enregistre.")

	clock = time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)

	// --- Run 50 compactions across 1,500+ distractor turns + 50x32KB noisy tool outputs ---
	distractorTopics := []string{
		"optimizing React virtualized list row height cache in diff viewer",
		"validating WebSocket heartbeat reconnect jitter in desktop client",
		"cleaning TypeScript union narrowing in terminal ANSI parser",
		"auditing CSS custom properties for high-contrast light palette",
		"refactoring Go context cancellation propagation in worker pool",
	}

	var seqNewDaemonPort uint64
	var lastCutoff uint64

	for comp := 1; comp <= 50; comp++ {
		for step := 0; step < 30; step++ {
			topic := distractorTopics[(comp+step)%len(distractorTopics)]
			appendMsg("user", fmt.Sprintf("Iteration %d.%d: continue %s and run checks", comp, step, topic))
			lastSeq := appendMsg("assistant", fmt.Sprintf("Finished %s in iteration %d.%d, all checks green.", topic, comp, step))

			if step == 12 {
				clock = clock.Add(time.Minute)
				noisyTool := strings.Repeat(fmt.Sprintf("[epoch-%02d] building target package ok\n", comp), 900)
				appendAt(clock, sessionstore.Event{
					Type: sessionstore.EventToolResult,
					Tool: &sessionstore.ToolPayload{
						CallID: fmt.Sprintf("tool-%d-%d", comp, step),
						Name:   "bash.run",
						Status: "completed",
						Parts:  []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: noisyTool}},
					},
				})
			}

			// Inject Multi-Hop Hop B at Compaction #32:
			if comp == 32 && step == 20 {
				appendMsg("user", "Le redeploiement global des Cloudflare Workers est fixe a mercredi 03h30 UTC.")
				appendMsg("assistant", "Fenetre Cloudflare Workers enregistree pour mercredi 03h30 UTC.")
				// Hop 2 of the indirect bridge ("passerelle-kestrel" -> "helsinki-edge-09", sharing ZERO words with "trafic monetaire critique depuis 4 mois"!):
				appendMsg("user", "Note topologie: le noeud passerelle-kestrel est heberge physiquement sur helsinki-edge-09.")
				appendMsg("assistant", "Topologie passerelle-kestrel sur helsinki-edge-09 notee.")
			}

			// Inject Knowledge-Update Supersession at Compaction #37 (replaces port 8085 with 18920):
			if comp == 37 && step == 20 {
				seqNewDaemonPort = appendMsg("user", "Changement definitif: le demon interne ecoute desormais sur le port interne 18920 (8085 abandonne).")
				appendMsg("assistant", "Migration effectuee: port interne du demon mis a jour sur 18920.")
			}

			if step == 29 {
				clock = clock.Add(time.Minute)
				lastCutoff = lastSeq - 4
				summary := fmt.Sprintf("Context checkpoint\n\n<recap>\n## KEY FACTS\n- Epoch %d completed %s.\n</recap>", comp, topic)
				appendAt(clock, sessionstore.Event{
					Type: sessionstore.EventContextCompacted,
					CtxCompact: &sessionstore.ContextCompactPayload{
						CutoffSeq:       lastCutoff,
						Strategy:        "summarize",
						Summary:         summary,
						MessagesDropped: 28,
					},
				})
			}
		}
	}

	// Active window messages (in view: seq > lastCutoff) to verify SearchBefore excludes in-view self-matches!
	minViewSeq := lastCutoff + 1
	appendMsg("user", "Active turn in view: preparing final release checklist.")
	appendMsg("assistant", "Checklist ready.")

	if err := bus.FlushSession(ctx, sid); err != nil {
		t.Fatalf("FlushSession: %v", err)
	}

	s := DefaultSettings()
	s.Dir = paths.SessionDir
	s.MaxToolParts = 16
	mem := NewMemory(bus, s)
	mem.Warm(sid)

	if ram := mem.InlineTextBytesForTest(sid); ram != 0 {
		t.Fatalf("disk-backed Memory retained %d bytes of passage strings in Go heap RAM, want 0", ram)
	}

	units, _, ready := mem.Stats(sid)
	if !ready || units < 3000 {
		t.Fatalf("expected >= 3000 indexed disk units, got units=%d ready=%v", units, ready)
	}

	// Helper simulating strict 4,000-byte per-turn recall budget (< ~1,000 tokens, zero context bloat).
	const strictRecallBudgetBytes = 4000
	searchUnderBudget := func(query string) (string, []Result, int, time.Duration) {
		start := time.Now()
		hits, ok := mem.SearchBefore(sid, query, 16, minViewSeq)
		dur := time.Since(start)
		if !ok {
			t.Fatalf("memory not ready for %q", query)
		}
		room := strictRecallBudgetBytes
		var b strings.Builder
		var kept []Result
		usedBytes := 0
		for _, h := range hits {
			cost := len(h.Text) + 28
			if cost > room {
				continue
			}
			room -= cost
			usedBytes += cost
			kept = append(kept, h)
			b.WriteString(h.Text)
			b.WriteByte('\n')
			if len(kept) >= 10 {
				break
			}
		}
		return b.String(), kept, usedBytes, dur
	}

	evalCases := []struct {
		name       string
		query      string
		wantPieces []string
	}{
		{
			name:       "1_forward_dyad_reply_without_keywords",
			query:      "Quel port TCP et quelle signature HMAC avaient ete retenus pour le webhook Wave en production ?",
			wantPieces: []string{"9443", "whsec_99a8b7c6"},
		},
		{
			name:       "2_backward_dyad_user_entity_from_category_reply",
			query:      "Quel moteur de recherche documentaire plein texte avons-nous choisi pour la latence ?",
			wantPieces: []string{"Meilisearch v1.11"},
		},
		{
			name:       "3_micro_gap_pronoun_stitching",
			query:      "En combien de temps tient la bascule automatique entre Redis Sentinel et le cluster Valkey ?",
			wantPieces: []string{"14 millisecondes"},
		},
		{
			name:       "4_multi_clause_distant_two_hop_decomposition",
			query:      "Sur quel verrou la migration Drizzle ORM s'etait-elle bloquee avant que le redeploiement des Cloudflare Workers soit planifie ?",
			wantPieces: []string{"44109", "mercredi 03h30 UTC"},
		},
		{
			name:       "5_cross_language_hypernym_concept",
			query:      "What kitchen cooking appliance did I buy for the backyard?",
			wantPieces: []string{"Offset Smoker"},
		},
		{
			name:       "6_bilingual_calendar_weekday_and_iso_month",
			query:      "Quelle region avait ete validee lors du deploiement canari un samedi en avril ?",
			wantPieces: []string{"Frankfurt fra-02"},
		},
		{
			name:       "6b_true_two_hop_indirect_entity_bridge",
			query:      "Sur quelle machine physique tourne le relais qui porte le trafic monetaire critique depuis 4 mois ?",
			wantPieces: []string{"passerelle-kestrel", "helsinki-edge-09"},
		},
	}

	totalBytesUsed := 0
	for _, tc := range evalCases {
		block, kept, used, dur := searchUnderBudget(tc.query)
		totalBytesUsed += used
		if dur > 25*time.Millisecond {
			t.Errorf("[%s] query took %v, want <= 25ms", tc.name, dur)
		}
		for _, want := range tc.wantPieces {
			if !strings.Contains(block, want) {
				t.Fatalf("[%s] MISSED %q under 4KB budget (kept=%d, bytes=%d, dur=%v):\n%s",
					tc.name, want, len(kept), used, dur, block)
			}
		}
		t.Logf("[%s] PASS in %v (%d passages, %d bytes <= 4000B)", tc.name, dur, len(kept), used)
	}

	// 7. Temporal Knowledge-Update Supersession: updated port 18920 (Compaction #37) MUST rank strictly ahead of old port 8085 (Compaction #1).
	_, portHits, _, portDur := searchUnderBudget("Sur quel port interne ecoute le demon interne ?")
	rankNew, rankOld := -1, -1
	for i, h := range portHits {
		if h.Seq == seqNewDaemonPort && rankNew < 0 {
			rankNew = i
		}
		if h.Seq == seqOldDaemonPort && rankOld < 0 {
			rankOld = i
		}
	}
	if rankNew < 0 || (rankOld >= 0 && rankNew > rankOld) {
		t.Fatalf("[7_temporal_knowledge_update] expected updated port 18920 (seq=%d, rank=%d) ahead of superseded 8085 (seq=%d, rank=%d)",
			seqNewDaemonPort, rankNew, seqOldDaemonPort, rankOld)
	}
	t.Logf("[7_temporal_knowledge_update] PASS in %v: latest decision seq=%d ranked #%d (ahead of old seq=%d rank=%d)",
		portDur, seqNewDaemonPort, rankNew+1, seqOldDaemonPort, rankOld+1)

	// 8. Zero-Bloat Phatic & Procedural Silence Gate: 12 everyday acknowledgments/commands MUST inject 0 bytes!
	silentTurns := []string{
		"ca va",
		"ça va ??",
		"oui proprement",
		"oui fais ça proprement stp",
		"ah d'accord propre",
		"ok merci",
		"oui oui",
		"parfait super",
		"bonjour",
		"continue",
		"relance",
		"corrige ça proprement",
	}
	for _, msg := range silentTurns {
		hits, ok := mem.SearchBefore(sid, msg, 10, minViewSeq)
		if !ok {
			t.Fatalf("memory not ready on %q", msg)
		}
		if len(hits) != 0 {
			t.Fatalf("[8_zero_bloat_silence_gate] phatic/procedural turn %q injected %d hits, want 0", msg, len(hits))
		}
	}
	// Bare rare entity without question mark still recalls cleanly:
	if eh, _ := mem.SearchBefore(sid, "Meilisearch", 5, minViewSeq); len(eh) == 0 {
		t.Fatalf("[8_zero_bloat_silence_gate] bare rare entity 'Meilisearch' should recall, got 0 hits")
	}
	t.Logf("[8_zero_bloat_silence_gate] PASS: 12/12 procedural/phatic messages injected 0 bytes; mean active recall footprint=%d bytes",
		totalBytesUsed/len(evalCases))
}

type evalSliceSource []sessionstore.Message

func (s evalSliceSource) Transcript(string) ([]sessionstore.Message, error) { return s, nil }

func TestSingleSession_MultiPartySpeakerAttributionGrounding(t *testing.T) {
	sid := "multi-party-speaker-attribution"
	var msgs []sessionstore.Message
	var seq uint64
	addTurn := func(text string) uint64 {
		seq++
		msgs = append(msgs, sessionstore.Message{Seq: seq, Role: "user", Content: text})
		return seq
	}

	// Simulate a multi-party team transcript where Bob frequently addresses Alice in short
	// vocative backchannels ("Thanks Alice!", "Awesome Alice, what activities did you try?")
	// that would normally receive higher BM25 length-normalized scores for "Alice" than
	// Alice's own longer first-person factual self-disclosures.
	goldCamping := addTurn("[2026-03-02 10:00 Mon] Alice: Last weekend I went camping in the Pyrenees mountains with my kids and practiced classical violin by the lake.")
	addTurn("[2026-03-02 10:01 Mon] Bob: Wow Alice, that sounds super fun!")
	for i := 0; i < 18; i++ {
		addTurn(fmt.Sprintf("[2026-03-%02d 11:00 Tue] Bob: Hey Alice, quick sync on ticket #%d?", (i%20)+3, 100+i))
		addTurn(fmt.Sprintf("[2026-03-%02d 11:02 Tue] Alice: Ticket #%d reviewed and merged into staging branch.", (i%20)+3, 100+i))
	}
	goldPottery := addTurn("[2026-04-05 16:00 Sun] Alice: Outside work I also started a ceramic pottery workshop and Saturday morning swimming.")
	addTurn("[2026-04-05 16:02 Sun] Bob: Nice Alice! Glad you enjoy those activities.")

	mem := NewMemory(evalSliceSource(msgs), DefaultSettings())
	mem.Warm(sid)

	hits, ok := mem.Search(sid, "What activities does Alice partake in?", 4)
	if !ok || len(hits) == 0 {
		t.Fatalf("expected recall hits, got ok=%v len=%d", ok, len(hits))
	}
	foundCamp, foundPot := false, false
	for _, h := range hits {
		if h.Seq == goldCamping {
			foundCamp = true
		}
		if h.Seq == goldPottery {
			foundPot = true
		}
	}
	if !foundCamp || !foundPot {
		t.Fatalf("expected both of Alice's first-person activity turns (seq=%d, seq=%d) in top 4 ahead of Bob's short vocative mentions, got %+v",
			goldCamping, goldPottery, hits)
	}
}

func TestSingleSession_V2CoEpisodicPPRPragmaticsAndCrossSpeakerCoupling(t *testing.T) {
	t.Run("multi_bridge_co_episodic_ppr", func(t *testing.T) {
		sid := "v2-ppr-multi-bridge"
		var msgs []sessionstore.Message
		var seq uint64
		add := func(role, text string) uint64 {
			seq++
			msgs = append(msgs, sessionstore.Message{Seq: seq, Role: role, Content: text})
			return seq
		}

		hop1 := add("user", "[2026-02-03 10:00 Tue] Our mobile checkout fallback workflow depends on internal relay talonmesh and arbiter quorumbeacon.")
		add("assistant", "[2026-02-03 10:01 Tue] Understood, documented that architecture.")
		for i := 0; i < 20; i++ {
			add("user", fmt.Sprintf("[2026-02-%02d 14:00 Wed] Routine CI build #%d completed cleanly on staging runner.", (i%20)+4, i+1))
			add("assistant", fmt.Sprintf("[2026-02-%02d 14:01 Wed] Green status recorded for pipeline #%d.", (i%20)+4, i+1))
		}
		// Single-bridge distractor mentioning only talonmesh without quorumbeacon.
		add("user", "[2026-03-01 09:00 Sun] Rotated log retention metrics on talonmesh telemetry exporter.")
		// True Hop-2 target: shares ZERO query words ("mobile", "checkout", "fallback", "cluster", "hosts"),
		// connected exclusively by co-activating both non-query bridge entities ("talonmesh" + "quorumbeacon").
		hop2 := add("user", "[2026-03-12 16:30 Thu] Provisioned talonmesh alongside quorumbeacon on bare-metal node lisbon-metal-04.")

		mem := NewMemory(evalSliceSource(msgs), DefaultSettings())
		mem.Warm(sid)

		hits, ok := mem.Search(sid, "Which cluster node hosts our mobile checkout fallback workflow?", 4)
		if !ok || len(hits) == 0 {
			t.Fatalf("expected recall hits, got ok=%v len=%d", ok, len(hits))
		}
		foundHop1, foundHop2 := false, false
		for _, h := range hits {
			if h.Seq == hop1 {
				foundHop1 = true
			}
			if h.Seq == hop2 && strings.Contains(h.Text, "lisbon-metal-04") {
				foundHop2 = true
			}
		}
		if !foundHop1 || !foundHop2 {
			t.Fatalf("expected CoEpisodicPPR to surface both Hop-1 (seq=%d) and zero-overlap multi-bridge Hop-2 (seq=%d), got %+v",
				hop1, hop2, hits)
		}
	})

	t.Run("pragmatic_intent_polarity_and_same_episode_user_continuation", func(t *testing.T) {
		sid := "v2-pragmatic-polarity"
		var msgs []sessionstore.Message
		var seq uint64
		addTs := func(role string, ts time.Time, text string) uint64 {
			seq++
			msgs = append(msgs, sessionstore.Message{
				Seq:        seq,
				Role:       role,
				TsUnixNano: ts.UTC().UnixNano(),
				Content:    text,
			})
			return seq
		}

		ep1 := time.Date(2026, 3, 10, 18, 0, 0, 0, time.UTC)
		userGear := addTs("user", ep1, "I started shooting street photography on a Fujifilm X-T5 with a 35mm prime lens.")
		addTs("assistant", ep1, "Photography tips and camera lens guide: when planning a photography outing with a prime camera lens, "+
			"consider aperture settings, shutter speed, ISO balance, street photography composition, rule of thirds, "+
			"leading lines, lens hood usage, and extra camera batteries for extended photography sessions in the city.")
		// Same-episode sibling user preference with zero mention of "photography":
		userLight := addTs("user", ep1, "Also I strongly prefer moody blue-hour twilight over harsh midday sun or studio strobes.")
		addTs("assistant", ep1, "Noted, blue-hour ambient contrast works well.")

		for i := 0; i < 14; i++ {
			ts := ep1.Add(time.Duration(i+1) * 24 * time.Hour)
			addTs("user", ts, fmt.Sprintf("Checked backend deployment health metric #%d.", i+1))
			addTs("assistant", ts, fmt.Sprintf("Metric #%d is within nominal latency bounds.", i+1))
		}

		epTripod := ep1.Add(20 * 24 * time.Hour)
		addTs("user", epTripod, "I need a lightweight travel tripod for hiking.")
		asstTripod := addTs("assistant", epTripod, "For hiking stability, I recommend the Peak Design Carbon Travel Tripod.")

		mem := NewMemory(evalSliceSource(msgs), DefaultSettings())
		mem.Warm(sid)

		// 1. Personalized advice query must prioritize concise user self-disclosures + same-episode sibling turn
		// ahead of verbose assistant photography tutorials.
		adviceHits, ok := mem.Search(sid, "Can you recommend any tips for my next photography outing?", 3)
		if !ok || len(adviceHits) < 2 {
			t.Fatalf("expected advice recall hits, got ok=%v len=%d", ok, len(adviceHits))
		}
		if adviceHits[0].Seq != userGear {
			t.Fatalf("expected user self-disclosure (seq=%d) at rank 1 for personalized advice query, got seq=%d (%s)",
				userGear, adviceHits[0].Seq, adviceHits[0].Role)
		}
		foundSibling := false
		for _, h := range adviceHits {
			if h.Seq == userLight {
				foundSibling = true
			}
		}
		if !foundSibling {
			t.Fatalf("expected same-episode sibling user preference (seq=%d) in top 3, got %+v", userLight, adviceHits)
		}

		// 2. Assistant-target query ("did you recommend") must invert polarity and rank the assistant turn #1.
		asstHits, ok := mem.Search(sid, "Which travel tripod did you recommend to me for hiking?", 2)
		if !ok || len(asstHits) == 0 {
			t.Fatalf("expected assistant-target hits, got ok=%v len=%d", ok, len(asstHits))
		}
		if asstHits[0].Seq != asstTripod {
			t.Fatalf("expected assistant recommendation (seq=%d) at rank 1 for assistantTarget query, got seq=%d (%s)",
				asstTripod, asstHits[0].Seq, asstHits[0].Text)
		}
	})

	t.Run("cross_speaker_stimulus_reaction_coupling", func(t *testing.T) {
		sid := "v2-cross-speaker-dyad"
		var msgs []sessionstore.Message
		var seq uint64
		add := func(text string) uint64 {
			seq++
			msgs = append(msgs, sessionstore.Message{Seq: seq, Role: "user", Content: text})
			return seq
		}

		for i := 0; i < 10; i++ {
			add(fmt.Sprintf("[2026-05-%02d 10:00 Mon] Clara: Morning standup update #%d.", i+1, i+1))
			add(fmt.Sprintf("[2026-05-%02d 10:01 Mon] David: Sounds good Clara, thanks for update #%d.", i+1, i+1))
		}
		// Clara's stimulus turn omits "watercolor" and "Marseille harbor"; David's reaction names them.
		claraStimulus := add("[2026-05-14 17:20 Thu] Clara: Take a look at what I just finished framing in my studio this afternoon!")
		davidReaction := add("[2026-05-14 17:21 Thu] David: What a luminous watercolor painting of the Marseille harbor!")

		mem := NewMemory(evalSliceSource(msgs), DefaultSettings())
		mem.Warm(sid)

		hits, ok := mem.Search(sid, "What did Clara finish framing in her studio, the Marseille harbor watercolor?", 4)
		if !ok || len(hits) == 0 {
			t.Fatalf("expected cross-speaker hits, got ok=%v len=%d", ok, len(hits))
		}
		foundClara, foundDavid := false, false
		for _, h := range hits {
			if h.Seq == claraStimulus {
				foundClara = true
			}
			if h.Seq == davidReaction {
				foundDavid = true
			}
		}
		if !foundClara || !foundDavid {
			t.Fatalf("expected cross-speaker coupling to retrieve both Clara's stimulus (seq=%d) and David's reaction (seq=%d), got %+v",
				claraStimulus, davidReaction, hits)
		}
	})
}
