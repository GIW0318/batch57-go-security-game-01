package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidCheck   = errors.New("invalid ready check")
	ErrCheckExists    = errors.New("ready check already exists")
	ErrCheckNotFound  = errors.New("ready check not found")
	ErrCheckPending   = errors.New("party already has an open check")
	ErrCheckLimit     = errors.New("ready check limit reached")
	ErrCooldown       = errors.New("party is still in cooldown")
	ErrInvalidMember  = errors.New("invalid check member")
	ErrMemberLimit    = errors.New("check member limit reached")
	ErrNotMember      = errors.New("player is not in the check")
	ErrAlreadyReplied = errors.New("player already replied")
	ErrCheckClosed    = errors.New("ready check already closed")
	ErrWindowOpen     = errors.New("window is still open with pending replies")
	ErrWindowElapsed  = errors.New("reply arrived after the window ended")
	ErrBadSnapshot    = errors.New("malformed ready check snapshot")
)

// Check states.
const (
	CheckChecking = "checking"
	CheckPassed   = "passed"
	CheckFailed   = "failed"
)

// Conclusion codes written when a check closes.
const (
	ConclusionPassed   = "passed"
	ConclusionDeclined = "declined"
	ConclusionAbsent   = "absent"
)

// ReadyCheckConfig carries the fixed limits of the module.
type ReadyCheckConfig struct {
	MaxPlayers    int
	WindowTicks   int64
	CooldownTicks int64
	MaxChecks     int
}

// ReadyReply is one player's answer inside the window.
type ReadyReply struct {
	PlayerID string
	Ready    bool
	Tick     int64
}

// ReadyCheck is the record of one ready check.
type ReadyCheck struct {
	CheckID        string
	PartyID        string
	State          string
	Roster         []string
	Replies        []ReadyReply
	WindowEndTick  int64
	CloseTick      int64
	Absent         []string
	ConclusionCode string
	LateReplies    int
}

// ReadyCheckGate owns ready checks, windows and per-party cooldowns.
type ReadyCheckGate struct {
	cfg ReadyCheckConfig
}

// NewReadyCheckGate builds an empty module with the given limits.
func NewReadyCheckGate(cfg ReadyCheckConfig) *ReadyCheckGate {
	return &ReadyCheckGate{cfg: cfg}
}

// Config returns the limits the module was built with.
func (g *ReadyCheckGate) Config() ReadyCheckConfig {
	return g.cfg
}

// StartCheck opens one check with a fixed roster and tick window.
func (g *ReadyCheckGate) StartCheck(checkID, partyID string, roster []string, atTick int64) (ReadyCheck, error) {
	return ReadyCheck{}, errNotImplemented
}

// ReplyReady records one positive reply.
func (g *ReadyCheckGate) ReplyReady(checkID, playerID string, atTick int64) (ReadyCheck, error) {
	return ReadyCheck{}, errNotImplemented
}

// ReplyDecline records one negative reply.
func (g *ReadyCheckGate) ReplyDecline(checkID, playerID string, atTick int64) (ReadyCheck, error) {
	return ReadyCheck{}, errNotImplemented
}

// CloseWindow writes the conclusion once and starts the party cooldown.
func (g *ReadyCheckGate) CloseWindow(checkID string, atTick int64) (ReadyCheck, error) {
	return ReadyCheck{}, errNotImplemented
}

// AbsentList returns the sorted absent players of a closed check.
func (g *ReadyCheckGate) AbsentList(checkID string) []string {
	return nil
}

// CooldownOf reports the remaining cooldown ticks of one party.
func (g *ReadyCheckGate) CooldownOf(partyID string, atTick int64) int64 {
	return 0
}

// CheckOf returns one check record.
func (g *ReadyCheckGate) CheckOf(checkID string) (ReadyCheck, bool) {
	return ReadyCheck{}, false
}

// RemoveMember drops one player from an open check.
func (g *ReadyCheckGate) RemoveMember(checkID, playerID string) (ReadyCheck, error) {
	return ReadyCheck{}, errNotImplemented
}

// Snapshot exports checks, rosters and cooldowns.
func (g *ReadyCheckGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *ReadyCheckGate) Restore(data []byte) error {
	return errNotImplemented
}
