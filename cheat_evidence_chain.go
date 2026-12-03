package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg EvidenceConfig
	mu  sync.Mutex
}

// NewCheatEvidenceChain builds an empty collecting chain.
func NewCheatEvidenceChain(cfg EvidenceConfig) *CheatEvidenceChain {
	return &CheatEvidenceChain{cfg: cfg}
}

// Config returns the limits the chain was built with.
func (c *CheatEvidenceChain) Config() EvidenceConfig {
	return c.cfg
}

// State returns the current chain state.
func (c *CheatEvidenceChain) State() string {
	return ""
}

// AppendEvidence appends one entry at the given logical frame.
func (c *CheatEvidenceChain) AppendEvidence(frame uint64, inputDigest string) (EvidenceEntry, error) {
	return EvidenceEntry{}, errNotImplemented
}

// EntryOf returns one evidence entry by identity.
func (c *CheatEvidenceChain) EntryOf(entryID string) (EvidenceEntry, bool) {
	return EvidenceEntry{}, false
}

// Entries lists every entry in chain order.
func (c *CheatEvidenceChain) Entries() []EvidenceEntry {
	return nil
}

// Appeals lists every appeal branch record in append order.
func (c *CheatEvidenceChain) Appeals() []AppealEntry {
	return nil
}

// LinkPrev returns the predecessor digest one entry binds.
func (c *CheatEvidenceChain) LinkPrev(entryID string) (string, error) {
	return "", errNotImplemented
}

// DigestOf returns the stored chain digest of one entry.
func (c *CheatEvidenceChain) DigestOf(entryID string) (string, bool) {
	return "", false
}

// ComputeDigest derives one chain digest from predecessor digest, frame and
// input digest.
func (c *CheatEvidenceChain) ComputeDigest(prevDigest string, frame uint64, inputDigest string) (string, error) {
	return "", errNotImplemented
}

// Seal freezes the chain and returns the reached state.
func (c *CheatEvidenceChain) Seal() (string, error) {
	return "", errNotImplemented
}

// VerifyChain re-walks the chain and reports the first inconsistent link.
func (c *CheatEvidenceChain) VerifyChain() ChainVerification {
	return ChainVerification{}
}

// Appeal appends one appeal branch record bound to a sealed entry.
func (c *CheatEvidenceChain) Appeal(entryID, noteDigest string) (AppealEntry, error) {
	return AppealEntry{}, errNotImplemented
}

// Snapshot exports the state, entries and appeal branches.
func (c *CheatEvidenceChain) Snapshot() ChainSnapshot {
	return ChainSnapshot{}
}

// Restore replaces the chain content from one snapshot.
func (c *CheatEvidenceChain) Restore(snap ChainSnapshot) error {
	return errNotImplemented
}
