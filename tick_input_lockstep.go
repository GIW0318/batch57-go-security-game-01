package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"sort"
	"strings"
	"sync"
)

const checkpointVersion = 1

var (
	ErrInvalidInput  = errors.New("invalid player input")
	ErrTickExists    = errors.New("tick slot already opened")
	ErrFrameOrder    = errors.New("frame order violation")
	ErrTickNotFound  = errors.New("tick slot not found")
	ErrTickState     = errors.New("tick slot state conflict")
	ErrTickApplied   = errors.New("tick already applied")
	ErrPlayerLimit   = errors.New("player limit reached for tick")
	ErrTickLimit     = errors.New("tick limit reached")
	ErrDiverged      = errors.New("lockstep diverged and frozen")
	ErrBadCheckpoint = errors.New("malformed checkpoint")
)

const (
	SlotReceiving = "receiving"
	SlotSealed    = "sealed"
	SlotApplied   = "applied"
)

const (
	CodeAccepted     = "accepted"
	CodeDuplicate    = "duplicate"
	CodeLateBuffered = "late_buffered"
	CodeLateDropped  = "late_dropped"
)

type LockstepConfig struct {
	MaxPlayers    int
	MaxTicks      int
	MaxLateInputs int
}

type PlayerInput struct {
	Frame    uint64
	PlayerID string
	Seq      uint64
	Digest   string
}

type InputReceipt struct {
	Frame    uint64
	PlayerID string
	Seq      uint64
	Accepted bool
	Late     bool
	Code     string
}

type TickSlot struct {
	Frame           uint64
	Status          string
	AcceptedPlayers []string
	AcceptedCount   int
	LateCount       int
}

type TickResult struct {
	Frame        uint64
	AppliedCount int
	StateDigest  string
	Diverged     bool
}

type Divergence struct {
	Frame          uint64
	PlayerID       string
	AcceptedDigest string
	LateDigest     string
}

type SlotCheckpoint struct {
	Frame  uint64
	Status string
	Inputs []PlayerInput
}

type Checkpoint struct {
	Version      int
	AppliedFrame uint64
	AppliedCount int
	StateDigest  string
	OpenedFrame  uint64
	Slots        []SlotCheckpoint
	Late         []PlayerInput
	Divergences  []Divergence
	Frozen       bool
}

type tickSlot struct {
	frame            uint64
	status           string
	accepted         []PlayerInput
	acceptedByPlayer map[string]PlayerInput
	lateCount        int
}

type divergenceKey struct {
	frame          uint64
	playerID       string
	acceptedDigest string
	lateDigest     string
}

type restoredSnapshot struct {
	slots          map[uint64]*tickSlot
	frames         []uint64
	openedThrough  uint64
	appliedThrough uint64
	appliedCount   int
	digest         string
	late           []PlayerInput
	divergences    []Divergence
	frozen         bool
}

type TickInputLockstep struct {
	cfg            LockstepConfig
	mu             sync.Mutex
	slots          map[uint64]*tickSlot
	frames         []uint64
	openedThrough  uint64
	appliedThrough uint64
	appliedCount   int
	digest         string
	late           []PlayerInput
	divergences    []Divergence
	frozen         bool
}

func NewTickInputLockstep(cfg LockstepConfig) *TickInputLockstep {
	return &TickInputLockstep{
		cfg:   cfg,
		slots: make(map[uint64]*tickSlot),
	}
}

func (l *TickInputLockstep) Config() LockstepConfig {
	return l.cfg
}

func (l *TickInputLockstep) ensureInitializedLocked() {
	if l.slots == nil {
		l.slots = make(map[uint64]*tickSlot)
	}
}

func newTickSlot(frame uint64) *tickSlot {
	return &tickSlot{
		frame:            frame,
		status:           SlotReceiving,
		acceptedByPlayer: make(map[string]PlayerInput),
	}
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

func clonePlayerInputs(inputs []PlayerInput) []PlayerInput {
	return append(make([]PlayerInput, 0, len(inputs)), inputs...)
}

func sortedAcceptedInputs(inputs []PlayerInput) []PlayerInput {
	out := clonePlayerInputs(inputs)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PlayerID != out[j].PlayerID {
			return out[i].PlayerID < out[j].PlayerID
		}
		return out[i].Seq < out[j].Seq
	})
	return out
}

func sortedLateInputs(inputs []PlayerInput) []PlayerInput {
	out := clonePlayerInputs(inputs)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Seq != out[j].Seq {
			return out[i].Seq < out[j].Seq
		}
		if out[i].PlayerID != out[j].PlayerID {
			return out[i].PlayerID < out[j].PlayerID
		}
		return out[i].Frame < out[j].Frame
	})
	return out
}

func sortedDivergences(divergences []Divergence) []Divergence {
	out := append(make([]Divergence, 0, len(divergences)), divergences...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Frame != out[j].Frame {
			return out[i].Frame < out[j].Frame
		}
		if out[i].PlayerID != out[j].PlayerID {
			return out[i].PlayerID < out[j].PlayerID
		}
		if out[i].LateDigest != out[j].LateDigest {
			return out[i].LateDigest < out[j].LateDigest
		}
		return out[i].AcceptedDigest < out[j].AcceptedDigest
	})
	return out
}

func writeUint64(h hash.Hash, value uint64) {
	var buffer [8]byte
	binary.BigEndian.PutUint64(buffer[:], value)
	_, _ = h.Write(buffer[:])
}

func writeLengthPrefixed(h hash.Hash, value string) {
	writeUint64(h, uint64(len(value)))
	_, _ = h.Write([]byte(value))
}

func foldTickDigest(previous string, inputs []PlayerInput) string {
	h := sha256.New()
	writeLengthPrefixed(h, "gsb/batch57-go-game-dev-01/tick-input-lockstep/v1")
	writeLengthPrefixed(h, previous)
	writeUint64(h, uint64(len(inputs)))
	for _, input := range inputs {
		writeUint64(h, input.Frame)
		writeLengthPrefixed(h, input.PlayerID)
		writeUint64(h, input.Seq)
		writeLengthPrefixed(h, input.Digest)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *tickSlot) view() TickSlot {
	ordered := sortedAcceptedInputs(s.accepted)
	players := make([]string, 0, len(ordered))
	for _, input := range ordered {
		players = append(players, input.PlayerID)
	}
	return TickSlot{
		Frame:           s.frame,
		Status:          s.status,
		AcceptedPlayers: players,
		AcceptedCount:   len(s.accepted),
		LateCount:       s.lateCount,
	}
}

func (l *TickInputLockstep) OpenTick(frame uint64) (TickSlot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	if _, exists := l.slots[frame]; exists {
		return TickSlot{}, ErrTickExists
	}
	if frame != l.openedThrough+1 {
		return TickSlot{}, ErrFrameOrder
	}
	if l.cfg.MaxTicks > 0 && len(l.frames) >= l.cfg.MaxTicks {
		return TickSlot{}, ErrTickLimit
	}

	slot := newTickSlot(frame)
	l.slots[frame] = slot
	l.frames = append(l.frames, frame)
	l.openedThrough = frame
	return slot.view(), nil
}

func (l *TickInputLockstep) SubmitInput(input PlayerInput) (InputReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	if !validIdentifier(input.PlayerID) || !validIdentifier(input.Digest) {
		return InputReceipt{}, ErrInvalidInput
	}

	slot, exists := l.slots[input.Frame]
	if !exists {
		return InputReceipt{}, ErrTickNotFound
	}

	receipt := InputReceipt{
		Frame:    input.Frame,
		PlayerID: input.PlayerID,
		Seq:      input.Seq,
	}

	if slot.status == SlotReceiving {
		if _, duplicate := slot.acceptedByPlayer[input.PlayerID]; duplicate {
			receipt.Code = CodeDuplicate
			return receipt, nil
		}
		if l.cfg.MaxPlayers > 0 && len(slot.accepted) >= l.cfg.MaxPlayers {
			return InputReceipt{}, ErrPlayerLimit
		}

		slot.accepted = append(slot.accepted, input)
		slot.acceptedByPlayer[input.PlayerID] = input
		receipt.Accepted = true
		receipt.Code = CodeAccepted
		return receipt, nil
	}

	receipt.Late = true
	if l.cfg.MaxLateInputs > 0 && len(l.late) >= l.cfg.MaxLateInputs {
		receipt.Code = CodeLateDropped
		return receipt, nil
	}

	l.late = append(l.late, input)
	slot.lateCount++
	receipt.Code = CodeLateBuffered
	return receipt, nil
}

func (l *TickInputLockstep) SealTick(frame uint64) (TickSlot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	slot, exists := l.slots[frame]
	if !exists {
		return TickSlot{}, ErrTickNotFound
	}

	switch slot.status {
	case SlotReceiving:
		slot.status = SlotSealed
	case SlotSealed:
	case SlotApplied:
		return TickSlot{}, ErrTickState
	default:
		return TickSlot{}, ErrTickState
	}
	return slot.view(), nil
}

func (l *TickInputLockstep) ApplySealed(frame uint64) (TickResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.frozen {
		return TickResult{}, ErrDiverged
	}

	slot, exists := l.slots[frame]
	if !exists {
		return TickResult{}, ErrTickNotFound
	}

	if slot.status == SlotApplied {
		return TickResult{}, ErrTickApplied
	}
	if slot.status == SlotReceiving {
		return TickResult{}, ErrTickState
	}
	if frame != uint64(l.appliedCount)+1 {
		return TickResult{}, ErrFrameOrder
	}

	l.digest = foldTickDigest(l.digest, sortedAcceptedInputs(slot.accepted))
	l.appliedCount++
	l.appliedThrough = frame
	slot.status = SlotApplied

	return TickResult{
		Frame:        frame,
		AppliedCount: l.appliedCount,
		StateDigest:  l.digest,
	}, nil
}

func divergenceKeyOf(divergence Divergence) divergenceKey {
	return divergenceKey{
		frame:          divergence.Frame,
		playerID:       divergence.PlayerID,
		acceptedDigest: divergence.AcceptedDigest,
		lateDigest:     divergence.LateDigest,
	}
}

func (l *TickInputLockstep) reconcileDivergencesLocked() {
	seen := make(map[divergenceKey]struct{}, len(l.divergences))
	for _, divergence := range l.divergences {
		seen[divergenceKeyOf(divergence)] = struct{}{}
	}

	for _, lateInput := range l.late {
		slot, exists := l.slots[lateInput.Frame]
		if !exists {
			continue
		}

		accepted, hasAccepted := slot.acceptedByPlayer[lateInput.PlayerID]
		acceptedDigest := ""
		if hasAccepted {
			acceptedDigest = accepted.Digest
			if accepted.Digest == lateInput.Digest {
				continue
			}
		}

		divergence := Divergence{
			Frame:          lateInput.Frame,
			PlayerID:       lateInput.PlayerID,
			AcceptedDigest: acceptedDigest,
			LateDigest:     lateInput.Digest,
		}
		key := divergenceKeyOf(divergence)
		if _, recorded := seen[key]; recorded {
			continue
		}
		seen[key] = struct{}{}
		l.divergences = append(l.divergences, divergence)
	}

	if len(l.divergences) > 0 {
		l.frozen = true
	}
}

func (l *TickInputLockstep) Checkpoint() (Checkpoint, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()
	l.reconcileDivergencesLocked()

	cp := Checkpoint{
		Version:      checkpointVersion,
		AppliedFrame: l.appliedThrough,
		AppliedCount: l.appliedCount,
		StateDigest:  l.digest,
		OpenedFrame:  l.openedThrough,
		Frozen:       l.frozen,
	}

	for _, frame := range l.frames {
		slot := l.slots[frame]
		cp.Slots = append(cp.Slots, SlotCheckpoint{
			Frame:  slot.frame,
			Status: slot.status,
			Inputs: sortedAcceptedInputs(slot.accepted),
		})
	}
	cp.Late = sortedLateInputs(l.late)
	cp.Divergences = sortedDivergences(l.divergences)
	return cp, nil
}

func parseCheckpoint(cp Checkpoint) (restoredSnapshot, error) {
	if cp.Version != checkpointVersion {
		return restoredSnapshot{}, ErrBadCheckpoint
	}
	if cp.AppliedCount < 0 || uint64(cp.AppliedCount) != cp.AppliedFrame {
		return restoredSnapshot{}, ErrBadCheckpoint
	}
	if cp.OpenedFrame < cp.AppliedFrame {
		return restoredSnapshot{}, ErrBadCheckpoint
	}
	if uint64(len(cp.Slots)) != cp.OpenedFrame {
		return restoredSnapshot{}, ErrBadCheckpoint
	}
	if cp.AppliedFrame == 0 {
		if cp.StateDigest != "" || cp.AppliedCount != 0 {
			return restoredSnapshot{}, ErrBadCheckpoint
		}
	} else if !validIdentifier(cp.StateDigest) {
		return restoredSnapshot{}, ErrBadCheckpoint
	}

	state := restoredSnapshot{
		slots:  map[uint64]*tickSlot{},
		frames: make([]uint64, 0, len(cp.Slots)),
		late:   sortedLateInputs(cp.Late),
	}

	for index, slotCheckpoint := range cp.Slots {
		frame := uint64(index + 1)
		if slotCheckpoint.Frame != frame {
			return restoredSnapshot{}, ErrBadCheckpoint
		}
		switch slotCheckpoint.Status {
		case SlotReceiving, SlotSealed, SlotApplied:
		default:
			return restoredSnapshot{}, ErrBadCheckpoint
		}
		if frame <= cp.AppliedFrame && slotCheckpoint.Status != SlotApplied {
			return restoredSnapshot{}, ErrBadCheckpoint
		}
		if frame > cp.AppliedFrame && slotCheckpoint.Status == SlotApplied {
			return restoredSnapshot{}, ErrBadCheckpoint
		}

		inputs := sortedAcceptedInputs(slotCheckpoint.Inputs)
		players := make(map[string]struct{}, len(inputs))
		for _, input := range inputs {
			if input.Frame != frame || !validIdentifier(input.PlayerID) || !validIdentifier(input.Digest) {
				return restoredSnapshot{}, ErrBadCheckpoint
			}
			if _, duplicate := players[input.PlayerID]; duplicate {
				return restoredSnapshot{}, ErrBadCheckpoint
			}
			players[input.PlayerID] = struct{}{}
		}

		slot := newTickSlot(frame)
		slot.status = slotCheckpoint.Status
		slot.accepted = inputs
		for _, input := range inputs {
			slot.acceptedByPlayer[input.PlayerID] = input
		}
		state.slots[frame] = slot
		state.frames = append(state.frames, frame)
	}

	lateCounts := make(map[uint64]int)
	for _, lateInput := range state.late {
		slot, exists := state.slots[lateInput.Frame]
		if !exists || !validIdentifier(lateInput.PlayerID) || !validIdentifier(lateInput.Digest) {
			return restoredSnapshot{}, ErrBadCheckpoint
		}
		lateCounts[lateInput.Frame]++
		slot.lateCount = lateCounts[lateInput.Frame]
	}

	state.divergences = sortedDivergences(cp.Divergences)
	for _, divergence := range state.divergences {
		if _, exists := state.slots[divergence.Frame]; !exists {
			return restoredSnapshot{}, ErrBadCheckpoint
		}
		if !validIdentifier(divergence.PlayerID) || !validIdentifier(divergence.LateDigest) {
			return restoredSnapshot{}, ErrBadCheckpoint
		}
	}

	digest := ""
	for frame := uint64(1); frame <= cp.AppliedFrame; frame++ {
		digest = foldTickDigest(digest, state.slots[frame].accepted)
	}
	if digest != cp.StateDigest {
		return restoredSnapshot{}, ErrBadCheckpoint
	}

	state.openedThrough = cp.OpenedFrame
	state.appliedThrough = cp.AppliedFrame
	state.appliedCount = cp.AppliedCount
	state.digest = cp.StateDigest
	state.frozen = cp.Frozen || len(state.divergences) > 0
	return state, nil
}

func (l *TickInputLockstep) Restore(cp Checkpoint) error {
	state, err := parseCheckpoint(cp)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()
	l.slots = state.slots
	l.frames = state.frames
	l.openedThrough = state.openedThrough
	l.appliedThrough = state.appliedThrough
	l.appliedCount = state.appliedCount
	l.digest = state.digest
	l.late = state.late
	l.divergences = state.divergences
	l.frozen = state.frozen
	return nil
}

func (l *TickInputLockstep) DivergenceReport() []Divergence {
	l.mu.Lock()
	defer l.mu.Unlock()
	return sortedDivergences(l.divergences)
}

func (l *TickInputLockstep) PendingLate(frame uint64) []PlayerInput {
	l.mu.Lock()
	defer l.mu.Unlock()
	pending := make([]PlayerInput, 0)
	for _, input := range l.late {
		if input.Frame == frame {
			pending = append(pending, input)
		}
	}
	return sortedLateInputs(pending)
}

func (l *TickInputLockstep) SlotOf(frame uint64) (TickSlot, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	slot, exists := l.slots[frame]
	if !exists {
		return TickSlot{}, false
	}
	return slot.view(), true
}

func (l *TickInputLockstep) Digest() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.digest
}

func (l *TickInputLockstep) AppliedFrames() []uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	frames := make([]uint64, 0, l.appliedCount)
	for frame := uint64(1); frame <= uint64(l.appliedCount); frame++ {
		frames = append(frames, frame)
	}
	return frames
}
