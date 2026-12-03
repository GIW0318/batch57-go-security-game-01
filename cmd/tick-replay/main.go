package main

import (
	"errors"
	"fmt"
	"os"

	lockstep "gsb/batch57-go-game-dev-01"
)

var replayConfig = lockstep.LockstepConfig{
	MaxPlayers:    8,
	MaxTicks:      32,
	MaxLateInputs: 16,
}

type command struct {
	playerID string
	seq      uint64
	digest   string
}

type frameScript struct {
	accepted []command
	late     []command
}

type replayRow struct {
	frame        uint64
	applied      int
	accepted     int
	bufferedLate int
	digest       string
}

func scenario() []frameScript {
	return []frameScript{
		{
			accepted: []command{
				{playerID: "p2", seq: 2, digest: "move:right"},
				{playerID: "p1", seq: 1, digest: "move:left"},
			},
			late: []command{
				{playerID: "p2", seq: 9, digest: "late:rewrite-right"},
				{playerID: "p9", seq: 1, digest: "late:ghost-player"},
			},
		},
		{
			late: []command{
				{playerID: "p1", seq: 2, digest: "late:empty-frame"},
			},
		},
		{
			accepted: []command{
				{playerID: "p3", seq: 1, digest: "jump"},
				{playerID: "p1", seq: 3, digest: "crouch"},
				{playerID: "p2", seq: 1, digest: "shield"},
			},
		},
		{
			late: []command{
				{playerID: "p5", seq: 7, digest: "late:empty-checkpoint-slot"},
			},
		},
		{
			accepted: []command{
				{playerID: "p1", seq: 2, digest: "attack"},
				{playerID: "p4", seq: 1, digest: "heal"},
			},
			late: []command{
				{playerID: "p1", seq: 99, digest: "late:stale-attack"},
			},
		},
		{
			accepted: []command{
				{playerID: "p2", seq: 4, digest: "ultimate"},
				{playerID: "p3", seq: 2, digest: "buff"},
			},
		},
	}
}

func inputFor(frame uint64, item command) lockstep.PlayerInput {
	return lockstep.PlayerInput{
		Frame:    frame,
		PlayerID: item.playerID,
		Seq:      item.seq,
		Digest:   item.digest,
	}
}

func mustRun(err error, context string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", context, err)
		os.Exit(1)
	}
}

func mustSubmit(engine *lockstep.TickInputLockstep, input lockstep.PlayerInput) lockstep.InputReceipt {
	receipt, err := engine.SubmitInput(input)
	mustRun(err, fmt.Sprintf("submit frame=%d player=%s seq=%d", input.Frame, input.PlayerID, input.Seq))
	return receipt
}

func printRow(prefix string, row replayRow) {
	fmt.Printf("%s frame=%02d applied_count=%d accepted=%d buffered_late=%d digest=%s\n",
		prefix, row.frame, row.applied, row.accepted, row.bufferedLate, row.digest)
}

func runLateReplay(scripts []frameScript) []replayRow {
	fmt.Println("=== Replay 1: full run with post-seal late inputs ===")
	engine := lockstep.NewTickInputLockstep(replayConfig)
	rows := make([]replayRow, 0, len(scripts))

	for index, script := range scripts {
		frame := uint64(index + 1)
		slot, err := engine.OpenTick(frame)
		mustRun(err, fmt.Sprintf("open frame %d", frame))
		if slot.Status != lockstep.SlotReceiving {
			fmt.Fprintf(os.Stderr, "frame %d opened as %q\n", frame, slot.Status)
			os.Exit(1)
		}

		for _, item := range script.accepted {
			receipt := mustSubmit(engine, inputFor(frame, item))
			if !receipt.Accepted || receipt.Code != lockstep.CodeAccepted {
				fmt.Fprintf(os.Stderr, "accepted submission rejected: %+v\n", receipt)
				os.Exit(1)
			}
		}

		sealed, err := engine.SealTick(frame)
		mustRun(err, fmt.Sprintf("seal frame %d", frame))
		if sealed.Status != lockstep.SlotSealed {
			fmt.Fprintf(os.Stderr, "frame %d sealed status=%q\n", frame, sealed.Status)
			os.Exit(1)
		}

		for _, item := range script.late {
			receipt := mustSubmit(engine, inputFor(frame, item))
			if !receipt.Late || receipt.Code != lockstep.CodeLateBuffered {
				fmt.Fprintf(os.Stderr, "late submission not buffered: %+v\n", receipt)
				os.Exit(1)
			}
		}

		result, err := engine.ApplySealed(frame)
		mustRun(err, fmt.Sprintf("apply frame %d", frame))
		current, ok := engine.SlotOf(frame)
		if !ok {
			fmt.Fprintf(os.Stderr, "slot %d disappeared after apply\n", frame)
			os.Exit(1)
		}
		row := replayRow{
			frame:        result.Frame,
			applied:      result.AppliedCount,
			accepted:     current.AcceptedCount,
			bufferedLate: current.LateCount,
			digest:       result.StateDigest,
		}
		rows = append(rows, row)
		printRow("[late-run]", row)
	}

	checkpoint, err := engine.Checkpoint()
	mustRun(err, "late-run checkpoint")
	fmt.Printf("[late-run-checkpoint] version=%d applied_frame=%d applied_count=%d opened_frame=%d frozen=%v divergences=%d\n",
		checkpoint.Version, checkpoint.AppliedFrame, checkpoint.AppliedCount, checkpoint.OpenedFrame,
		checkpoint.Frozen, len(checkpoint.Divergences))
	for _, divergence := range checkpoint.Divergences {
		fmt.Printf("  divergence frame=%02d player=%s accepted=%q late=%q\n",
			divergence.Frame, divergence.PlayerID, divergence.AcceptedDigest, divergence.LateDigest)
	}
	return rows
}

func runCheckpointReplay(scripts []frameScript) []replayRow {
	fmt.Println()
	fmt.Println("=== Replay 2: checkpoint at frame 3, restore empty frame 4, resume ===")
	source := lockstep.NewTickInputLockstep(replayConfig)
	rows := make([]replayRow, 0, len(scripts))

	for index := 0; index < 3; index++ {
		frame := uint64(index + 1)
		script := scripts[index]
		if _, err := source.OpenTick(frame); err != nil {
			mustRun(err, fmt.Sprintf("checkpoint source open frame %d", frame))
		}
		for _, item := range script.accepted {
			receipt := mustSubmit(source, inputFor(frame, item))
			if !receipt.Accepted {
				fmt.Fprintf(os.Stderr, "checkpoint source accepted failed: %+v\n", receipt)
				os.Exit(1)
			}
		}
		if _, err := source.SealTick(frame); err != nil {
			mustRun(err, fmt.Sprintf("checkpoint source seal frame %d", frame))
		}
		result, err := source.ApplySealed(frame)
		mustRun(err, fmt.Sprintf("checkpoint source apply frame %d", frame))
		row := replayRow{
			frame:    result.Frame,
			applied:  result.AppliedCount,
			accepted: len(script.accepted),
			digest:   result.StateDigest,
		}
		rows = append(rows, row)
		printRow("[checkpoint-before]", row)
	}

	if _, err := source.OpenTick(4); err != nil {
		mustRun(err, "open empty checkpoint slot frame 4")
	}
	checkpoint, err := source.Checkpoint()
	mustRun(err, "create continuation checkpoint")
	if checkpoint.Version != 1 || checkpoint.AppliedFrame != 3 || checkpoint.AppliedCount != 3 ||
		checkpoint.OpenedFrame != 4 || len(checkpoint.Slots) != 4 || checkpoint.Frozen {
		fmt.Fprintf(os.Stderr, "unexpected continuation checkpoint: %+v\n", checkpoint)
		os.Exit(1)
	}
	if checkpoint.Slots[3].Frame != 4 || checkpoint.Slots[3].Status != lockstep.SlotReceiving ||
		len(checkpoint.Slots[3].Inputs) != 0 {
		fmt.Fprintf(os.Stderr, "empty frame 4 was not preserved: %+v\n", checkpoint.Slots[3])
		os.Exit(1)
	}
	fmt.Printf("[checkpoint] applied_frame=%d applied_count=%d opened_frame=%d digest=%s empty_slot=4:%s\n",
		checkpoint.AppliedFrame, checkpoint.AppliedCount, checkpoint.OpenedFrame,
		checkpoint.StateDigest, checkpoint.Slots[3].Status)

	resumed := lockstep.NewTickInputLockstep(replayConfig)
	if err := resumed.Restore(checkpoint); err != nil {
		mustRun(err, "restore continuation checkpoint")
	}
	appliedFrames := resumed.AppliedFrames()
	if len(appliedFrames) != 3 || appliedFrames[0] != 1 || appliedFrames[1] != 2 || appliedFrames[2] != 3 {
		fmt.Fprintf(os.Stderr, "restored applied frames = %v, want [1 2 3]\n", appliedFrames)
		os.Exit(1)
	}
	if resumed.Digest() != checkpoint.StateDigest {
		fmt.Fprintf(os.Stderr, "restored digest %s != checkpoint %s\n", resumed.Digest(), checkpoint.StateDigest)
		os.Exit(1)
	}
	if _, err := resumed.ApplySealed(1); !errors.Is(err, lockstep.ErrTickApplied) {
		fmt.Fprintf(os.Stderr, "re-apply restored frame 1 error = %v, want ErrTickApplied\n", err)
		os.Exit(1)
	}
	emptySlot, ok := resumed.SlotOf(4)
	if !ok || emptySlot.Status != lockstep.SlotReceiving || emptySlot.AcceptedCount != 0 {
		fmt.Fprintf(os.Stderr, "restored empty slot = %+v ok=%v\n", emptySlot, ok)
		os.Exit(1)
	}
	fmt.Printf("[restore] applied_frames=%v digest_match=true reapply_frame_1=%v empty_slot_4=%s\n",
		appliedFrames, lockstep.ErrTickApplied, emptySlot.Status)

	sealedFour, err := resumed.SealTick(4)
	mustRun(err, "seal restored empty frame 4")
	sealedFourAgain, err := resumed.SealTick(4)
	mustRun(err, "repeat seal restored frame 4")
	if sealedFour.Status != lockstep.SlotSealed || sealedFourAgain.Status != lockstep.SlotSealed {
		fmt.Fprintf(os.Stderr, "frame 4 seal states = %q / %q\n", sealedFour.Status, sealedFourAgain.Status)
		os.Exit(1)
	}
	for _, item := range scripts[3].late {
		receipt := mustSubmit(resumed, inputFor(4, item))
		if !receipt.Late || receipt.Code != lockstep.CodeLateBuffered {
			fmt.Fprintf(os.Stderr, "restored empty frame late submission failed: %+v\n", receipt)
			os.Exit(1)
		}
	}
	resultFour, err := resumed.ApplySealed(4)
	mustRun(err, "apply restored empty frame 4")
	currentFour, ok := resumed.SlotOf(4)
	if !ok {
		fmt.Fprintf(os.Stderr, "restored frame 4 slot missing after apply\n")
		os.Exit(1)
	}
	rows = append(rows, replayRow{
		frame:        resultFour.Frame,
		applied:      resultFour.AppliedCount,
		accepted:     currentFour.AcceptedCount,
		bufferedLate: currentFour.LateCount,
		digest:       resultFour.StateDigest,
	})
	printRow("[checkpoint-resume]", rows[len(rows)-1])

	for index := 4; index < len(scripts); index++ {
		frame := uint64(index + 1)
		script := scripts[index]
		if _, err := resumed.OpenTick(frame); err != nil {
			mustRun(err, fmt.Sprintf("resumed open frame %d", frame))
		}
		for _, item := range script.accepted {
			receipt := mustSubmit(resumed, inputFor(frame, item))
			if !receipt.Accepted {
				fmt.Fprintf(os.Stderr, "resumed accepted submission failed: %+v\n", receipt)
				os.Exit(1)
			}
		}
		if _, err := resumed.SealTick(frame); err != nil {
			mustRun(err, fmt.Sprintf("resumed seal frame %d", frame))
		}
		for _, item := range script.late {
			receipt := mustSubmit(resumed, inputFor(frame, item))
			if !receipt.Late || receipt.Code != lockstep.CodeLateBuffered {
				fmt.Fprintf(os.Stderr, "resumed late submission failed: %+v\n", receipt)
				os.Exit(1)
			}
		}
		result, err := resumed.ApplySealed(frame)
		mustRun(err, fmt.Sprintf("resumed apply frame %d", frame))
		current, _ := resumed.SlotOf(frame)
		row := replayRow{
			frame:        result.Frame,
			applied:      result.AppliedCount,
			accepted:     current.AcceptedCount,
			bufferedLate: current.LateCount,
			digest:       result.StateDigest,
		}
		rows = append(rows, row)
		printRow("[checkpoint-resume]", row)
	}

	return rows
}

func alignReplays(lateRows, checkpointRows []replayRow) {
	fmt.Println()
	fmt.Println("=== Frame-by-frame alignment ===")
	if len(lateRows) != len(checkpointRows) {
		fmt.Fprintf(os.Stderr, "row counts differ: late=%d checkpoint=%d\n", len(lateRows), len(checkpointRows))
		os.Exit(1)
	}
	for index := range lateRows {
		late := lateRows[index]
		checkpoint := checkpointRows[index]
		if late.frame != checkpoint.frame || late.applied != checkpoint.applied || late.digest != checkpoint.digest {
			fmt.Fprintf(os.Stderr, "misalignment at index %d:\nlate=%+v\ncheckpoint=%+v\n", index, late, checkpoint)
			os.Exit(1)
		}
		fmt.Printf("frame=%02d applied_count=%d digest=%s ALIGNED\n", late.frame, late.applied, late.digest)
	}
	fmt.Println("REPLAY_ALIGNMENT_OK")
}

func main() {
	scripts := scenario()
	lateRows := runLateReplay(scripts)
	checkpointRows := runCheckpointReplay(scripts)
	alignReplays(lateRows, checkpointRows)
}
