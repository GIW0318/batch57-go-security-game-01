// Command demo reproduces the audit-sealer delivery scenario: a sequence
// jump leaves explicit gap placeholders, the jumped segment is sealed with a
// digest chain, and late replays land in the new segment carrying their
// origin segment id. It prints the before/after unified sequence aligned
// row-by-row with the sealed segment digests.
package main

import (
	"fmt"
	"os"
	"text/tabwriter"

	task "gsb/batch57-go-safety-sys-19"
)

func config() task.SealerConfig {
	return task.SealerConfig{
		MaxSegments:         8,
		MaxEventsPerSegment: 8,
		MaxSeqJump:          4,
		SigningKey:          "audit-demo-key",
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "demo failed: %v\n", err)
		os.Exit(1)
	}
}

func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12] + "…"
	}
	return d
}

func main() {
	s := task.NewAuditSegmentSealer(config())

	// ---- Phase 1: jump inside seg-1; gaps must be explicit ----------
	seg1Open, err := s.OpenSegment()
	must(err)
	fmt.Printf(" opened %s (index=%d, state=%s)\n", seg1Open.ID, seg1Open.Index, seg1Open.State)

	_, err = s.AppendEvent(1, "event-1-boot")
	must(err)
	_, err = s.AppendEvent(4, "event-4-jump") // 1 -> 4 skips 2,3
	must(err)

	fmt.Println("\n=== 跳跃后即时统一序列（缺口显式占位） ===")
	printSequence(s.Sequence())
	fmt.Println(" gap marks:", formatGaps(s.Gaps()))

	// ---- Phase 2: seal seg-1, digest computed once in write order ----
	seg1, err := s.SealSegment()
	must(err)
	fmt.Printf("\n=== 封存 seg-1 ===\n")
	printSegmentDigest(seg1, s.EventsOf("seg-1"))

	// ---- Phase 3: new segment + late replays with origin -----------
	seg2Open, err := s.OpenSegment()
	must(err)
	fmt.Printf("\n opened %s (index=%d, state=%s)\n", seg2Open.ID, seg2Open.Index, seg2Open.State)

	_, err = s.AppendEvent(5, "event-5-current") // regular stream in seg-2
	must(err)
	late2, err := s.AppendEvent(2, "event-2-late-replay")
	must(err)
	late3, err := s.AppendEvent(3, "event-3-late-replay")
	must(err)

	seg2, err := s.SealSegment()
	must(err)
	printSegmentDigest(seg2, s.EventsOf("seg-2"))

	fmt.Println("\n=== 补发后缺口清单（原注记保留，标记已填补） ===")
	printGapsTable(s.Gaps())

	fmt.Println("\n=== 最终统一序列（编号升序，同一编号仅一项） ===")
	printSequence(s.Sequence())

	// ---- Delivery layout: two columns aligned by sequence number ----
	fmt.Println("\n=== 交付对照：跳跃前后统一序列逐行对齐 ===")
	printAlignment(s)

	fmt.Println("\n=== 封存段摘要链（并排） ===")
	printChainTable(s)

	// ---- Verification of the guarantees shown above -----------------
	verify(s, seg1, seg2, late2, late3)

	// Determinism: a second instance with the same operation sequence.
	other := buildClone()
	headA, _ := s.ChainHead()
	headB, ok := other.ChainHead()
	if !ok || headA != headB {
		fmt.Fprintf(os.Stderr, "determinism mismatch: %+v vs %+v\n", headA, headB)
		os.Exit(1)
	}

	// Snapshot/Restore preserves the signed head.
	data, err := s.Snapshot()
	must(err)
	restored := task.NewAuditSegmentSealer(config())
	must(restored.Restore(data))
	headR, ok := restored.ChainHead()
	if !ok || headR != headA {
		fmt.Fprintf(os.Stderr, "restore head mismatch: %+v vs %+v\n", headR, headA)
		os.Exit(1)
	}

	fmt.Println("\nDEMO OK: gaps explicit, late replays relocated with origin,")
	fmt.Println("          sealed digests stable, chain/signature deterministic, snapshot restores.")
}

func buildClone() *task.AuditSegmentSealer {
	s := task.NewAuditSegmentSealer(config())
	_, _ = s.OpenSegment()
	_, _ = s.AppendEvent(1, "event-1-boot")
	_, _ = s.AppendEvent(4, "event-4-jump")
	_, _ = s.SealSegment()
	_, _ = s.OpenSegment()
	_, _ = s.AppendEvent(5, "event-5-current")
	_, _ = s.AppendEvent(2, "event-2-late-replay")
	_, _ = s.AppendEvent(3, "event-3-late-replay")
	_, _ = s.SealSegment()
	return s
}

func printSequence(entries []task.SequenceEntry) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "seq\tkind\t存储段\t迟到\t来源段\t注记")
	for _, e := range entries {
		origin := e.OriginSegmentID
		if origin == "" {
			origin = "-"
		}
		note := e.Note
		if note == "" {
			note = "-"
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%v\t%s\t%s\n", e.Seq, e.Kind, dash(e.SegmentID), e.Late, origin, note)
	}
	w.Flush()
}

func printGapsTable(gaps []task.GapMark) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "seq\tnote\tfilled")
	for _, g := range gaps {
		fmt.Fprintf(w, "%d\t%s\t%v\n", g.Seq, g.Note, g.Filled)
	}
	w.Flush()
}

func printSegmentDigest(info task.SegmentInfo, events []task.EventRecord) {
	fmt.Printf(" segment %s: state=%s index=%d count=%d late=%d range=[%d,%d]\n",
		info.ID, info.State, info.Index, info.EventCount, info.LateCount, info.FirstSeq, info.LastSeq)
	fmt.Printf("   prevDigest = %q\n", info.PrevDigest)
	fmt.Printf("   digest     = %s\n", info.Digest)
	fmt.Print("   write order: ")
	for i, e := range events {
		if i > 0 {
			fmt.Print(" -> ")
		}
		fmt.Printf("{seq=%d payload=%q late=%v origin=%q}", e.Seq, e.Payload, e.Late, e.OriginSegmentID)
	}
	fmt.Println()
}

func printAlignment(s *task.AuditSegmentSealer) {
	// The "jump-time" view is reconstructed from the retained gap marks plus
	// the events of seg-1; the "final" view is the live unified sequence.
	final := s.Sequence()
	finalBySeq := map[uint64]task.SequenceEntry{}
	for _, e := range final {
		finalBySeq[e.Seq] = e
	}
	gapBySeq := map[uint64]task.GapMark{}
	for _, g := range s.Gaps() {
		gapBySeq[g.Seq] = g
	}
	seg1Events := s.EventsOf("seg-1")
	jumpTime := map[uint64]string{}
	for _, e := range seg1Events {
		jumpTime[e.Seq] = fmt.Sprintf("event@seg-1 %q", e.Payload)
	}
	for _, g := range s.Gaps() {
		if _, isEvent := jumpTime[g.Seq]; !isEvent && g.Seq <= 4 {
			jumpTime[g.Seq] = fmt.Sprintf("GAP 占位 note=%s", g.Note)
		}
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "seq\t跳跃后即时序列(seg-1)\t补发+封存后最终统一序列\t封存摘要归属")
	for seq := uint64(1); seq <= 5; seq++ {
		before := jumpTime[seq]
		if before == "" {
			before = "（尚未到达）"
		}
		after := "-"
		digestOwner := "-"
		if e, ok := finalBySeq[seq]; ok {
			if e.Kind == task.EntryGap {
				after = fmt.Sprintf("GAP note=%s", e.Note)
			} else {
				tag := "regular"
				if e.Late {
					tag = fmt.Sprintf("LATE origin=%s", e.OriginSegmentID)
				}
				payload := payloadOf(s, seq)
				after = fmt.Sprintf("event@%s [%s] %q", e.SegmentID, tag, payload)
				if info, ok := s.SegmentInfoOf(e.SegmentID); ok {
					digestOwner = fmt.Sprintf("%s digest=%s", e.SegmentID, shortDigest(info.Digest))
				}
			}
		} else if g, ok := gapBySeq[seq]; ok {
			after = fmt.Sprintf("GAP note=%s filled=%v", g.Note, g.Filled)
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\n", seq, before, after, digestOwner)
	}
	w.Flush()
}

func printChainTable(s *task.AuditSegmentSealer) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "segment\tstate\tevents(late)\tfirst..last\tdigest\tprevDigest")
	for _, info := range s.Segments() {
		fmt.Fprintf(w, "%s\t%s\t%d(%d)\t%d..%d\t%s\t%s\n",
			info.ID, info.State, info.EventCount, info.LateCount, info.FirstSeq, info.LastSeq,
			shortDigest(info.Digest), dash(info.PrevDigest))
	}
	w.Flush()
	head, ok := s.ChainHead()
	if !ok {
		fmt.Println(" chain head: <none>")
		return
	}
	fmt.Printf(" chain head: segment=%s\n", head.SegmentID)
	fmt.Printf("   digest    = %s\n", head.Digest)
	fmt.Printf("   prevDigest= %s\n", dash(head.PrevDigest))
	fmt.Printf("   signature = %s\n", head.Signature)
}

func payloadOf(s *task.AuditSegmentSealer, seq uint64) string {
	for _, seg := range s.Segments() {
		for _, e := range s.EventsOf(seg.ID) {
			if e.Seq == seq {
				return e.Payload
			}
		}
	}
	return ""
}

func formatGaps(gaps []task.GapMark) string {
	out := ""
	for i, g := range gaps {
		if i > 0 {
			out += ", "
		}
		out += fmt.Sprintf("{seq=%d note=%s filled=%v}", g.Seq, g.Note, g.Filled)
	}
	return out
}

func dash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

func verify(s *task.AuditSegmentSealer, seg1, seg2 task.SegmentInfo, late2, late3 task.EventRecord) {
	if len(s.Gaps()) != 2 {
		panic("expected two retained gap marks")
	}
	for _, g := range s.Gaps() {
		if !g.Filled || g.Note != task.GapNoteUnobserved {
			panic(fmt.Sprintf("gap mark wrong: %+v", g))
		}
	}
	if !late2.Late || late2.SegmentID != "seg-2" || late2.OriginSegmentID != "seg-1" {
		panic(fmt.Sprintf("late2 wrong: %+v", late2))
	}
	if !late3.Late || late3.SegmentID != "seg-2" || late3.OriginSegmentID != "seg-1" {
		panic(fmt.Sprintf("late3 wrong: %+v", late3))
	}
	info1, _ := s.SegmentInfoOf("seg-1")
	if info1.Digest != seg1.Digest || info1.EventCount != 2 || info1.LateCount != 0 {
		panic("sealed seg-1 was modified by late replays")
	}
	info2, _ := s.SegmentInfoOf("seg-2")
	if info2.Digest != seg2.Digest || info2.PrevDigest != seg1.Digest || info2.EventCount != 3 || info2.LateCount != 2 {
		panic(fmt.Sprintf("seg-2 info wrong: %+v", info2))
	}
	entries := s.Sequence()
	if len(entries) != 5 {
		panic(fmt.Sprintf("final sequence length = %d, want 5", len(entries)))
	}
	for i, e := range entries {
		if e.Seq != uint64(i+1) || e.Kind != task.EntryEvent {
			panic(fmt.Sprintf("sequence row %d wrong: %+v", i, e))
		}
	}
}
