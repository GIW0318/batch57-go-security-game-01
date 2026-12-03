package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidConfig = errors.New("invalid marker config")
	ErrInvalidTarget = errors.New("invalid target id")
	ErrInvalidSource = errors.New("invalid marker source")
	ErrInvalidKind   = errors.New("invalid marker kind")
	ErrMatchRange    = errors.New("remaining matches out of range")
	ErrTargetBlocked = errors.New("target is blocked")
	ErrBlockLimit    = errors.New("block limit reached")
	ErrMarkerLimit   = errors.New("marker limit reached")
	ErrBadSnapshot   = errors.New("malformed marker snapshot")
)

// Marker kinds.
const (
	MarkerWatch = "watch"
	MarkerAvoid = "avoid"
	MarkerBlock = "block"
)

// MarkerConfig carries the per-kind entry limits.
type MarkerConfig struct {
	WatchLimit int
	AvoidLimit int
	BlockLimit int
}

// Marker is one entry in the player marker registry.
type Marker struct {
	TargetID         string
	Kind             string
	Source           string
	CreatedMatch     uint64
	RemainingMatches int
}

// MarkerQuota is the quota view of one marker kind.
type MarkerQuota struct {
	Kind      string
	Limit     int
	Used      int
	Remaining int
}

// MarkerExplanation explains the effective marker of one target.
type MarkerExplanation struct {
	TargetID  string
	Effective string
	Reason    string
	Entries   []Marker
}

// MatchResult reports one match advance and how many entries expired.
type MatchResult struct {
	Match   uint64
	Expired int
}

// PlayerMarkerRegistry owns watch, avoid and block markers together with their
// per-kind limits and match-based expiry.
type PlayerMarkerRegistry struct {
	cfg MarkerConfig
	mu  sync.Mutex
}

// NewPlayerMarkerRegistry builds an empty registry with the given limits.
func NewPlayerMarkerRegistry(cfg MarkerConfig) *PlayerMarkerRegistry {
	return &PlayerMarkerRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *PlayerMarkerRegistry) Config() MarkerConfig {
	return r.cfg
}

// Mark adds a watch or avoid marker for one target.
func (r *PlayerMarkerRegistry) Mark(targetID, kind, source string, matches int) (Marker, error) {
	return Marker{}, errNotImplemented
}

// Block replaces all other markers of one target with a block marker.
func (r *PlayerMarkerRegistry) Block(targetID, source string, matches int) (Marker, error) {
	return Marker{}, errNotImplemented
}

// Unmark removes a watch or avoid marker of one target.
func (r *PlayerMarkerRegistry) Unmark(targetID, kind string) (bool, error) {
	return false, errNotImplemented
}

// Unblock removes the block marker of one target.
func (r *PlayerMarkerRegistry) Unblock(targetID string) (bool, error) {
	return false, errNotImplemented
}

// Effective returns the effective marker kind of one target.
func (r *PlayerMarkerRegistry) Effective(targetID string) (string, bool) {
	return "", false
}

// AdvanceMatch moves to the next match and decrements remaining matches.
func (r *PlayerMarkerRegistry) AdvanceMatch() (MatchResult, error) {
	return MatchResult{}, errNotImplemented
}

// Quota returns the quota view of one marker kind.
func (r *PlayerMarkerRegistry) Quota(kind string) (MarkerQuota, error) {
	return MarkerQuota{}, errNotImplemented
}

// Quotas returns all quota views in watch, avoid, block order.
func (r *PlayerMarkerRegistry) Quotas() []MarkerQuota {
	return nil
}

// Explain returns the effective marker and entries of one target.
func (r *PlayerMarkerRegistry) Explain(targetID string) (MarkerExplanation, bool) {
	return MarkerExplanation{}, false
}

// MarkerOf returns one marker entry of a target and kind.
func (r *PlayerMarkerRegistry) MarkerOf(targetID, kind string) (Marker, bool) {
	return Marker{}, false
}

// MatchNumber returns the current match number.
func (r *PlayerMarkerRegistry) MatchNumber() uint64 {
	return 0
}

// Snapshot exports the config, match number and all entries.
func (r *PlayerMarkerRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (r *PlayerMarkerRegistry) Restore(data []byte) error {
	return errNotImplemented
}
