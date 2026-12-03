package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	cfg         ReadyCheckConfig
	mu          sync.Mutex
	checks      map[string]*ReadyCheck
	partyOpen   map[string]string
	cooldownEnd map[string]int64
}

// NewReadyCheckGate builds an empty module with the given limits.
func NewReadyCheckGate(cfg ReadyCheckConfig) *ReadyCheckGate {
	return &ReadyCheckGate{
		cfg:         cfg,
		checks:      make(map[string]*ReadyCheck),
		partyOpen:   make(map[string]string),
		cooldownEnd: make(map[string]int64),
	}
}

// Config returns the limits the module was built with.
func (g *ReadyCheckGate) Config() ReadyCheckConfig {
	return g.cfg
}

func cloneReadyCheck(check *ReadyCheck) ReadyCheck {
	copy := *check
	copy.Roster = append([]string(nil), check.Roster...)
	copy.Replies = append([]ReadyReply(nil), check.Replies...)
	copy.Absent = append([]string(nil), check.Absent...)
	return copy
}

func isBlankID(value string) bool {
	return strings.TrimSpace(value) == ""
}

func rosterIndex(roster []string, playerID string) int {
	for index, member := range roster {
		if member == playerID {
			return index
		}
	}
	return -1
}

func normalizeRoster(roster []string, maxPlayers int) ([]string, error) {
	if len(roster) == 0 {
		return nil, ErrInvalidMember
	}
	if len(roster) > maxPlayers {
		return nil, ErrMemberLimit
	}
	members := make([]string, 0, len(roster))
	seen := make(map[string]struct{}, len(roster))
	for _, member := range roster {
		if isBlankID(member) {
			return nil, ErrInvalidMember
		}
		if _, duplicated := seen[member]; duplicated {
			return nil, ErrInvalidMember
		}
		seen[member] = struct{}{}
		members = append(members, member)
	}
	return members, nil
}

// StartCheck opens one check with a fixed roster and tick window.
func (g *ReadyCheckGate) StartCheck(checkID, partyID string, roster []string, atTick int64) (ReadyCheck, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlankID(checkID) || isBlankID(partyID) {
		return ReadyCheck{}, ErrInvalidCheck
	}
	members, err := normalizeRoster(roster, g.cfg.MaxPlayers)
	if err != nil {
		return ReadyCheck{}, err
	}
	if _, exists := g.checks[checkID]; exists {
		return ReadyCheck{}, ErrCheckExists
	}
	if openCheckID := g.partyOpen[partyID]; openCheckID != "" {
		return ReadyCheck{}, ErrCheckPending
	}
	if cooldownEnd, active := g.cooldownEnd[partyID]; active && atTick < cooldownEnd {
		return ReadyCheck{}, ErrCooldown
	}
	if len(g.checks) >= g.cfg.MaxChecks {
		return ReadyCheck{}, ErrCheckLimit
	}

	check := &ReadyCheck{
		CheckID:       checkID,
		PartyID:       partyID,
		State:         CheckChecking,
		Roster:        members,
		Replies:       []ReadyReply{},
		WindowEndTick: atTick + g.cfg.WindowTicks,
		Absent:        []string{},
	}
	g.checks[checkID] = check
	g.partyOpen[partyID] = checkID
	return cloneReadyCheck(check), nil
}

// ReplyReady records one positive reply.
func (g *ReadyCheckGate) ReplyReady(checkID, playerID string, atTick int64) (ReadyCheck, error) {
	return g.recordReply(checkID, playerID, atTick, true)
}

// ReplyDecline records one negative reply.
func (g *ReadyCheckGate) ReplyDecline(checkID, playerID string, atTick int64) (ReadyCheck, error) {
	return g.recordReply(checkID, playerID, atTick, false)
}

func (g *ReadyCheckGate) recordReply(checkID, playerID string, atTick int64, ready bool) (ReadyCheck, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	check, ok := g.checks[checkID]
	if !ok {
		return ReadyCheck{}, ErrCheckNotFound
	}
	if check.State != CheckChecking {
		return ReadyCheck{}, ErrCheckClosed
	}
	if rosterIndex(check.Roster, playerID) < 0 {
		return ReadyCheck{}, ErrNotMember
	}
	for _, reply := range check.Replies {
		if reply.PlayerID == playerID {
			return ReadyCheck{}, ErrAlreadyReplied
		}
	}
	if atTick >= check.WindowEndTick {
		check.LateReplies++
		return ReadyCheck{}, ErrWindowElapsed
	}

	check.Replies = append(check.Replies, ReadyReply{
		PlayerID: playerID,
		Ready:    ready,
		Tick:     atTick,
	})
	return cloneReadyCheck(check), nil
}

// CloseWindow writes the conclusion once and starts the party cooldown.
func (g *ReadyCheckGate) CloseWindow(checkID string, atTick int64) (ReadyCheck, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	check, ok := g.checks[checkID]
	if !ok {
		return ReadyCheck{}, ErrCheckNotFound
	}
	if check.State != CheckChecking {
		return ReadyCheck{}, ErrCheckClosed
	}

	replied := make(map[string]struct{}, len(check.Replies))
	declined := false
	for _, reply := range check.Replies {
		replied[reply.PlayerID] = struct{}{}
		if !reply.Ready {
			declined = true
		}
	}

	pendingCount := 0
	for _, member := range check.Roster {
		if _, answered := replied[member]; !answered {
			pendingCount++
		}
	}
	if pendingCount > 0 && atTick < check.WindowEndTick {
		return ReadyCheck{}, ErrWindowOpen
	}

	absent := make([]string, 0, pendingCount)
	for _, member := range check.Roster {
		if _, answered := replied[member]; !answered {
			absent = append(absent, member)
		}
	}
	sort.Strings(absent)

	check.CloseTick = atTick
	check.Absent = absent
	switch {
	case declined:
		check.State = CheckFailed
		check.ConclusionCode = ConclusionDeclined
	case len(absent) > 0:
		check.State = CheckFailed
		check.ConclusionCode = ConclusionAbsent
	default:
		check.State = CheckPassed
		check.ConclusionCode = ConclusionPassed
	}

	delete(g.partyOpen, check.PartyID)
	g.cooldownEnd[check.PartyID] = atTick + g.cfg.CooldownTicks

	return cloneReadyCheck(check), nil
}

// AbsentList returns the sorted absent players of a closed check.
func (g *ReadyCheckGate) AbsentList(checkID string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	check, ok := g.checks[checkID]
	if !ok {
		return nil
	}
	if check.State == CheckChecking {
		return []string{}
	}
	absent := make([]string, len(check.Absent))
	copy(absent, check.Absent)
	return absent
}

// CooldownOf reports the remaining cooldown ticks of one party.
func (g *ReadyCheckGate) CooldownOf(partyID string, atTick int64) int64 {
	g.mu.Lock()
	defer g.mu.Unlock()

	endTick, ok := g.cooldownEnd[partyID]
	if !ok || atTick >= endTick {
		return 0
	}
	return endTick - atTick
}

// CheckOf returns one check record.
func (g *ReadyCheckGate) CheckOf(checkID string) (ReadyCheck, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	check, ok := g.checks[checkID]
	if !ok {
		return ReadyCheck{}, false
	}
	return cloneReadyCheck(check), true
}

// RemoveMember drops one player from an open check together with its reply.
func (g *ReadyCheckGate) RemoveMember(checkID, playerID string) (ReadyCheck, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	check, ok := g.checks[checkID]
	if !ok {
		return ReadyCheck{}, ErrCheckNotFound
	}
	if check.State != CheckChecking {
		return ReadyCheck{}, ErrCheckClosed
	}
	index := rosterIndex(check.Roster, playerID)
	if index < 0 {
		return ReadyCheck{}, ErrNotMember
	}

	check.Roster = append(check.Roster[:index], check.Roster[index+1:]...)
	filteredReplies := check.Replies[:0]
	for _, reply := range check.Replies {
		if reply.PlayerID != playerID {
			filteredReplies = append(filteredReplies, reply)
		}
	}
	check.Replies = filteredReplies

	return cloneReadyCheck(check), nil
}

const snapshotVersion = 1

type snapshotPayload struct {
	Version   int              `json:"version"`
	Checks    []ReadyCheck     `json:"checks"`
	Cooldowns map[string]int64 `json:"cooldowns"`
}

// Snapshot exports checks, rosters, replies, conclusions, absent lists and cooldowns.
func (g *ReadyCheckGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	payload := snapshotPayload{
		Version:   snapshotVersion,
		Checks:    make([]ReadyCheck, 0, len(g.checks)),
		Cooldowns: make(map[string]int64, len(g.cooldownEnd)),
	}
	for _, check := range g.checks {
		payload.Checks = append(payload.Checks, cloneReadyCheck(check))
	}
	sort.Slice(payload.Checks, func(i, j int) bool {
		return payload.Checks[i].CheckID < payload.Checks[j].CheckID
	})
	for partyID, endTick := range g.cooldownEnd {
		payload.Cooldowns[partyID] = endTick
	}
	g.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot and replaces the gate state atomically.
func (g *ReadyCheckGate) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	checks := make(map[string]*ReadyCheck, len(payload.Checks))
	partyOpen := make(map[string]string)
	for i := range payload.Checks {
		record := payload.Checks[i]
		if isBlankID(record.CheckID) || isBlankID(record.PartyID) {
			return ErrBadSnapshot
		}
		switch record.State {
		case CheckChecking, CheckPassed, CheckFailed:
		default:
			return ErrBadSnapshot
		}
		if _, duplicated := checks[record.CheckID]; duplicated {
			return ErrBadSnapshot
		}
		if record.State == CheckChecking {
			if existing := partyOpen[record.PartyID]; existing != "" && existing != record.CheckID {
				return ErrBadSnapshot
			}
			partyOpen[record.PartyID] = record.CheckID
		}

		record.Roster = append([]string(nil), record.Roster...)
		record.Replies = append([]ReadyReply(nil), record.Replies...)
		record.Absent = append([]string(nil), record.Absent...)
		checks[record.CheckID] = &record
	}

	cooldowns := make(map[string]int64, len(payload.Cooldowns))
	for partyID, endTick := range payload.Cooldowns {
		if isBlankID(partyID) {
			return ErrBadSnapshot
		}
		cooldowns[partyID] = endTick
	}

	g.mu.Lock()
	g.checks = checks
	g.partyOpen = partyOpen
	g.cooldownEnd = cooldowns
	g.mu.Unlock()
	return nil
}
