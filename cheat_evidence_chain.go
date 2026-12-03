package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
)

var (
	ErrInvalidEvidence = errors.New("invalid evidence entry")
	ErrFrameOrder      = errors.New("frame order violation")
	ErrEntryLimit      = errors.New("evidence entry limit reached")
	ErrEntryNotFound   = errors.New("evidence entry not found")
	ErrSealed          = errors.New("evidence chain already sealed")
	ErrNotSealed       = errors.New("evidence chain not sealed")
	ErrBadSnapshot     = errors.New("malformed evidence snapshot")
)

// EvidenceRootDigest is the predecessor digest bound by the first entry.
const EvidenceRootDigest = "0000000000000000000000000000000000000000000000000000000000000000"

// SnapshotFormat identifies the export format understood by Restore.
const SnapshotFormat = "cheat-evidence-chain/v1"

// AppealBranch marks records living on the independent appeal branch.
const AppealBranch = "appeal"

// Chain states.
const (
	ChainCollecting = "collecting"
	ChainSealed     = "sealed"
	ChainAppealed   = "appealed"
)

// Verification failure reasons.
const (
	ReasonChainDigestMismatch = "chain_digest_mismatch"
	ReasonPrevLinkMismatch    = "prev_link_mismatch"
)

// EvidenceConfig carries the hard limits of the chain.
type EvidenceConfig struct {
	MaxEntries        int
	MaxInputDigestLen int
}

// EvidenceEntry is one suspicious event registered at a logical frame.
type EvidenceEntry struct {
	Index       int
	EntryID     string
	Frame       uint64
	InputDigest string
	PrevDigest  string
	ChainDigest string
}

// AppealEntry is one appeal branch record bound to a sealed entry.
type AppealEntry struct {
	Index      int
	AppealID   string
	EntryID    string
	NoteDigest string
	Branch     string
}

// ChainVerification reports the first inconsistent link of the chain.
type ChainVerification struct {
	OK            bool
	Checked       int
	BrokenIndex   int
	BrokenEntryID string
	BrokenReason  string
	Expected      string
	Actual        string
	Gaps          []uint64
}

// ChainSnapshot is the full exported content of the chain.
type ChainSnapshot struct {
	Format    string
	State     string
	NextIndex int
	Entries   []EvidenceEntry
	Appeals   []AppealEntry
}

// CheatEvidenceChain appends frame ordered evidence entries, links each digest
// to its predecessor and freezes the chain once sealed.
type CheatEvidenceChain struct {
	cfg       EvidenceConfig
	mu        sync.Mutex
	state     string
	nextIndex int
	entries   []EvidenceEntry
	appeals   []AppealEntry
	entryByID map[string]int
}

// NewCheatEvidenceChain builds an empty collecting chain.
func NewCheatEvidenceChain(cfg EvidenceConfig) *CheatEvidenceChain {
	return &CheatEvidenceChain{
		cfg:       cfg,
		state:     ChainCollecting,
		nextIndex: 1,
		entryByID: map[string]int{},
	}
}

// Config returns the limits the chain was built with.
func (c *CheatEvidenceChain) Config() EvidenceConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// State returns the current chain state.
func (c *CheatEvidenceChain) State() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// AppendEvidence appends one entry at the given logical frame.
func (c *CheatEvidenceChain) AppendEvidence(frame uint64, inputDigest string) (EvidenceEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.state != ChainCollecting {
		return EvidenceEntry{}, ErrSealed
	}
	if frame < 1 || inputDigest == "" || (c.cfg.MaxInputDigestLen > 0 && len(inputDigest) > c.cfg.MaxInputDigestLen) {
		return EvidenceEntry{}, ErrInvalidEvidence
	}
	if len(c.entries) > 0 && frame < c.entries[len(c.entries)-1].Frame {
		return EvidenceEntry{}, ErrFrameOrder
	}
	if c.cfg.MaxEntries > 0 && len(c.entries) >= c.cfg.MaxEntries {
		return EvidenceEntry{}, ErrEntryLimit
	}

	prevDigest := EvidenceRootDigest
	if len(c.entries) > 0 {
		prevDigest = c.entries[len(c.entries)-1].ChainDigest
	}
	chainDigest, err := c.compute(prevDigest, frame, inputDigest)
	if err != nil {
		return EvidenceEntry{}, err
	}

	entry := EvidenceEntry{
		Index:       c.nextIndex,
		EntryID:     fmt.Sprintf("ev-%d", c.nextIndex),
		Frame:       frame,
		InputDigest: inputDigest,
		PrevDigest:  prevDigest,
		ChainDigest: chainDigest,
	}
	c.entries = append(c.entries, entry)
	c.entryByID[entry.EntryID] = entry.Index
	c.nextIndex++
	return entry, nil
}

// EntryOf returns one evidence entry by identity.
func (c *CheatEvidenceChain) EntryOf(entryID string) (EvidenceEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index, ok := c.entryByID[entryID]
	if !ok {
		return EvidenceEntry{}, false
	}
	return c.entries[index-1], true
}

// Entries lists every entry in chain order.
func (c *CheatEvidenceChain) Entries() []EvidenceEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]EvidenceEntry(nil), c.entries...)
}

// Appeals lists every appeal branch record in append order.
func (c *CheatEvidenceChain) Appeals() []AppealEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]AppealEntry(nil), c.appeals...)
}

// LinkPrev returns the predecessor digest one entry binds.
func (c *CheatEvidenceChain) LinkPrev(entryID string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index, ok := c.entryByID[entryID]
	if !ok {
		return "", ErrEntryNotFound
	}
	return c.entries[index-1].PrevDigest, nil
}

// DigestOf returns the stored chain digest of one entry.
func (c *CheatEvidenceChain) DigestOf(entryID string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index, ok := c.entryByID[entryID]
	if !ok {
		return "", false
	}
	return c.entries[index-1].ChainDigest, true
}

// ComputeDigest derives one chain digest from predecessor digest, frame and
// input digest.
func (c *CheatEvidenceChain) ComputeDigest(prevDigest string, frame uint64, inputDigest string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.compute(prevDigest, frame, inputDigest)
}

func (c *CheatEvidenceChain) compute(prevDigest string, frame uint64, inputDigest string) (string, error) {
	if !isHexDigest(prevDigest) || frame < 1 || inputDigest == "" ||
		(c.cfg.MaxInputDigestLen > 0 && len(inputDigest) > c.cfg.MaxInputDigestLen) {
		return "", ErrInvalidEvidence
	}
	h := sha256.New()
	fmt.Fprintf(h, "cheat-evidence-chain/v1\nprev=%s\nframe=%d\ninput=%s\n", prevDigest, frame, inputDigest)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Seal freezes the chain and returns the reached state.
func (c *CheatEvidenceChain) Seal() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != ChainCollecting {
		return "", ErrSealed
	}
	c.state = ChainSealed
	return c.state, nil
}

// VerifyChain re-walks the chain and reports the first inconsistent link.
func (c *CheatEvidenceChain) VerifyChain() ChainVerification {
	c.mu.Lock()
	defer c.mu.Unlock()

	verification := ChainVerification{OK: true}
	var gaps []uint64
	var prevFrame uint64

	for i, entry := range c.entries {
		verification.Checked = i + 1
		if i > 0 && entry.Frame > prevFrame+1 {
			gaps = append(gaps, entry.Frame)
		}
		prevFrame = entry.Frame

		expectedPrev := EvidenceRootDigest
		if i > 0 {
			expectedPrev = c.entries[i-1].ChainDigest
		}
		if entry.PrevDigest != expectedPrev {
			verification.OK = false
			verification.BrokenIndex = entry.Index
			verification.BrokenEntryID = entry.EntryID
			verification.BrokenReason = ReasonPrevLinkMismatch
			verification.Expected = expectedPrev
			verification.Actual = entry.PrevDigest
			verification.Gaps = gaps
			return verification
		}

		expectedDigest, err := c.compute(entry.PrevDigest, entry.Frame, entry.InputDigest)
		if err != nil || entry.ChainDigest != expectedDigest {
			verification.OK = false
			verification.BrokenIndex = entry.Index
			verification.BrokenEntryID = entry.EntryID
			verification.BrokenReason = ReasonChainDigestMismatch
			verification.Expected = expectedDigest
			verification.Actual = entry.ChainDigest
			verification.Gaps = gaps
			return verification
		}
	}

	verification.Gaps = gaps
	return verification
}

// Appeal appends one appeal branch record bound to a sealed entry.
func (c *CheatEvidenceChain) Appeal(entryID, noteDigest string) (AppealEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.state == ChainCollecting {
		return AppealEntry{}, ErrNotSealed
	}
	if _, ok := c.entryByID[entryID]; !ok {
		return AppealEntry{}, ErrEntryNotFound
	}
	if noteDigest == "" {
		return AppealEntry{}, ErrInvalidEvidence
	}

	appeal := AppealEntry{
		Index:      len(c.appeals) + 1,
		AppealID:   fmt.Sprintf("appeal-%d", len(c.appeals)+1),
		EntryID:    entryID,
		NoteDigest: noteDigest,
		Branch:     AppealBranch,
	}
	c.appeals = append(c.appeals, appeal)
	c.state = ChainAppealed
	return appeal, nil
}

// Snapshot exports the state, entries and appeal branches.
func (c *CheatEvidenceChain) Snapshot() ChainSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ChainSnapshot{
		Format:    SnapshotFormat,
		State:     c.state,
		NextIndex: c.nextIndex,
		Entries:   append([]EvidenceEntry(nil), c.entries...),
		Appeals:   append([]AppealEntry(nil), c.appeals...),
	}
}

// Restore replaces the chain content from one snapshot.
func (c *CheatEvidenceChain) Restore(snap ChainSnapshot) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if snap.Format != SnapshotFormat {
		return ErrBadSnapshot
	}
	switch snap.State {
	case ChainCollecting, ChainSealed, ChainAppealed:
	default:
		return ErrBadSnapshot
	}
	if snap.NextIndex != len(snap.Entries)+1 {
		return ErrBadSnapshot
	}

	entries := append([]EvidenceEntry(nil), snap.Entries...)
	entryByID := make(map[string]int, len(entries))
	var lastFrame uint64
	for i, entry := range entries {
		if entry.Index != i+1 || entry.EntryID == "" {
			return ErrBadSnapshot
		}
		if _, exists := entryByID[entry.EntryID]; exists {
			return ErrBadSnapshot
		}
		if i > 0 && entry.Frame < lastFrame {
			return ErrBadSnapshot
		}
		lastFrame = entry.Frame
		if entry.Frame < 1 || entry.InputDigest == "" ||
			!isHexDigest(entry.PrevDigest) || !isHexDigest(entry.ChainDigest) {
			return ErrBadSnapshot
		}
		entryByID[entry.EntryID] = entry.Index
	}

	appeals := append([]AppealEntry(nil), snap.Appeals...)
	appealIDs := make(map[string]struct{}, len(appeals))
	for i, appeal := range appeals {
		if appeal.Index != i+1 || appeal.AppealID == "" || appeal.NoteDigest == "" ||
			appeal.Branch != AppealBranch {
			return ErrBadSnapshot
		}
		if _, exists := appealIDs[appeal.AppealID]; exists {
			return ErrBadSnapshot
		}
		appealIDs[appeal.AppealID] = struct{}{}
		if _, ok := entryByID[appeal.EntryID]; !ok {
			return ErrBadSnapshot
		}
	}
	switch {
	case len(appeals) > 0 && snap.State != ChainAppealed:
		return ErrBadSnapshot
	case snap.State == ChainAppealed && len(appeals) == 0:
		return ErrBadSnapshot
	}

	c.state = snap.State
	c.nextIndex = snap.NextIndex
	c.entries = entries
	c.appeals = appeals
	c.entryByID = entryByID
	return nil
}

func isHexDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
		default:
			return false
		}
	}
	return true
}
