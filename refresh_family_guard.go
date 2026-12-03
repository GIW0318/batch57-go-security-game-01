package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks behaviour that the package does not provide yet.
var errNotImplemented = errors.New("not implemented")

// Guard error codes.
var (
	ErrInvalidSubject  = errors.New("invalid subject")
	ErrInvalidToken    = errors.New("invalid refresh token")
	ErrTokenExists     = errors.New("refresh token already issued")
	ErrFamilyLimit     = errors.New("active family limit reached for subject")
	ErrFamilyNotFound  = errors.New("refresh family not found")
	ErrTokenUnknown    = errors.New("refresh token unknown")
	ErrFamilyRevoked   = errors.New("refresh family revoked")
	ErrGenerationLimit = errors.New("generation limit reached for family")
	ErrTokenConsumed   = errors.New("refresh token already consumed")
	ErrInvalidReason   = errors.New("invalid revocation reason")
	ErrBadSnapshot     = errors.New("malformed refresh family snapshot")
)

// Family states.
const (
	FamilyActive  = "active"
	FamilyRevoked = "revoked"
)

// Generation states.
const (
	GenerationCurrent  = "current"
	GenerationConsumed = "consumed"
)

// Revocation reasons.
const (
	ReasonReusedGeneration = "reused_generation"
)

// GuardConfig carries the generation and active family budgets.
type GuardConfig struct {
	MaxGenerationsPerFamily     int `json:"max_generations_per_family"`
	MaxActiveFamiliesPerSubject int `json:"max_active_families_per_subject"`
}

// Family is one refresh token family rooted at one subject.
type Family struct {
	ID                string `json:"id"`
	SubjectID         string `json:"subject_id"`
	State             string `json:"state"`
	CurrentGeneration int    `json:"current_generation"`
	RevokeReason      string `json:"revoke_reason"`
	RevokeSeq         int    `json:"revoke_seq"`
	CreatedSeq        int    `json:"created_seq"`
}

// Generation is one refresh token in a family chain.
type Generation struct {
	FamilyID    string `json:"family_id"`
	Number      int    `json:"number"`
	Token       string `json:"token"`
	State       string `json:"state"`
	ConsumedSeq int    `json:"consumed_seq"`
	Usable      bool   `json:"usable"`
}

// RefreshResult reports one successful rotation.
type RefreshResult struct {
	Family        Family `json:"family"`
	Token         string `json:"token"`
	Generation    int    `json:"generation"`
	PreviousToken string `json:"previous_token"`
}

// RefreshFamilyGuard owns refresh families, their generation chains and tokens.
type RefreshFamilyGuard struct {
	cfg GuardConfig
	mu  sync.Mutex
}

// NewRefreshFamilyGuard builds an empty guard with the given limits.
func NewRefreshFamilyGuard(cfg GuardConfig) *RefreshFamilyGuard {
	return &RefreshFamilyGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *RefreshFamilyGuard) Config() GuardConfig {
	return g.cfg
}

// StartFamily creates one active family with its first current generation.
func (g *RefreshFamilyGuard) StartFamily(subjectID, token string) (Family, error) {
	return Family{}, errNotImplemented
}

// Refresh rotates the current generation and returns the next token.
func (g *RefreshFamilyGuard) Refresh(token string) (RefreshResult, error) {
	return RefreshResult{}, errNotImplemented
}

// RevokeFamily revokes one whole family and all of its generations.
func (g *RefreshFamilyGuard) RevokeFamily(familyID, reason string) (Family, error) {
	return Family{}, errNotImplemented
}

// FamilyStatus returns one family record.
func (g *RefreshFamilyGuard) FamilyStatus(familyID string) (Family, bool) {
	return Family{}, false
}

// Chain lists the generations of one family in number order.
func (g *RefreshFamilyGuard) Chain(familyID string) ([]Generation, error) {
	return nil, errNotImplemented
}

// ActiveFamilies counts the active families of one subject.
func (g *RefreshFamilyGuard) ActiveFamilies(subjectID string) int {
	return 0
}

// MarkUsed consumes the current token without issuing a successor.
func (g *RefreshFamilyGuard) MarkUsed(token string) (Generation, error) {
	return Generation{}, errNotImplemented
}

// TokenStatus returns one generation record resolved by its token.
func (g *RefreshFamilyGuard) TokenStatus(token string) (Generation, bool) {
	return Generation{}, false
}

// SweepExpired drops families idle for at least idleSeqs logical steps.
func (g *RefreshFamilyGuard) SweepExpired(idleSeqs int) int {
	return 0
}

// Snapshot exports families, generation chains, tokens and the logical sequence.
func (g *RefreshFamilyGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot atomically.
func (g *RefreshFamilyGuard) Restore(data []byte) error {
	return errNotImplemented
}
