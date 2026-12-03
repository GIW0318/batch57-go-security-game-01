package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

const rotationSnapshotVersion = 1

// Errors reported by the rotation record.
var (
	ErrInvalidPlayer   = errors.New("invalid player")
	ErrPlayerExists    = errors.New("player already joined")
	ErrPlayerNotFound  = errors.New("player not found")
	ErrPlayerLimit     = errors.New("player limit reached")
	ErrPlayerState     = errors.New("player state conflict")
	ErrInvalidRound    = errors.New("invalid round")
	ErrRoundExists     = errors.New("round already exists")
	ErrRoundNotFound   = errors.New("round not found")
	ErrRoundState      = errors.New("round state conflict")
	ErrRoundLimit      = errors.New("round limit reached")
	ErrRoundNoPlayers  = errors.New("no active player in round")
	ErrInvalidItem     = errors.New("invalid item")
	ErrBudgetExhausted = errors.New("round guarantee budget exhausted")
	ErrBadSnapshot     = errors.New("malformed rotation snapshot")
)

// Player states.
const (
	PlayerActive    = "active"
	PlayerSuspended = "suspended"
)

// Round states.
const (
	RoundOpen      = "open"
	RoundAssigning = "assigning"
	RoundClosed    = "closed"
)

// Grant statuses.
const (
	GrantGranted        = "granted"
	GrantAlreadyCounted = "already_counted"
	GrantVacant         = "vacant"
)

// RotationConfig carries the hard limits of the rotation record.
type RotationConfig struct {
	MaxPlayers         int
	MaxRounds          int
	GuaranteesPerRound int
}

// Player is one roster entry and its guarantee bookkeeping.
type Player struct {
	ID             string
	JoinOrder      int
	State          string
	GuaranteeCount int
}

// Grant is one guarantee slot decision inside a round.
type Grant struct {
	RoundID  string
	ItemID   string
	PlayerID string
	Status   string
	Seq      int
}

// Round is one loot round and the grants it already handed out.
type Round struct {
	ID         string
	State      string
	StartStep  uint64
	Grants     []Grant
	GrantedIDs []string
}

// RotationState is the derived cursor view of one round.
type RotationState struct {
	RoundID      string
	State        string
	Step         uint64
	NextPlayerID string
	Grants       int
	Remaining    int
}

// LootGuaranteeRotation owns the roster, the rounds and the rotation cursor.
type LootGuaranteeRotation struct {
	cfg RotationConfig
	mu  sync.Mutex

	players    map[string]*Player
	roster     []string
	rounds     map[string]*Round
	roundOrder []string
	step       uint64
	nextOrder  int
}

type rotationSnapshot struct {
	Version   int            `json:"version"`
	Config    RotationConfig `json:"config"`
	Players   []Player       `json:"players"`
	Roster    []string       `json:"roster"`
	Rounds    []Round        `json:"rounds"`
	Step      uint64         `json:"step"`
	NextOrder int            `json:"nextOrder"`
}

// NewLootGuaranteeRotation builds an empty rotation record with the given limits.
func NewLootGuaranteeRotation(cfg RotationConfig) *LootGuaranteeRotation {
	return &LootGuaranteeRotation{
		cfg:     cfg,
		players: make(map[string]*Player),
		rounds:  make(map[string]*Round),
	}
}

// Config returns the limits the record was built with.
func (r *LootGuaranteeRotation) Config() RotationConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Join appends one player to the roster in call order.
func (r *LootGuaranteeRotation) Join(playerID string) (Player, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(playerID) {
		return Player{}, ErrInvalidPlayer
	}
	if _, exists := r.players[playerID]; exists {
		return Player{}, ErrPlayerExists
	}
	if r.cfg.MaxPlayers >= 0 && len(r.players) >= r.cfg.MaxPlayers {
		return Player{}, ErrPlayerLimit
	}

	r.nextOrder++
	player := &Player{
		ID:        playerID,
		JoinOrder: r.nextOrder,
		State:     PlayerActive,
	}
	r.players[playerID] = player
	r.roster = append(r.roster, playerID)
	return *player, nil
}

// SuspendPlayer takes one player out of the active ring but keeps its counts.
func (r *LootGuaranteeRotation) SuspendPlayer(playerID string) (Player, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, ok := r.players[playerID]
	if !ok {
		return Player{}, ErrPlayerNotFound
	}
	if player.State == PlayerSuspended {
		return Player{}, ErrPlayerState
	}
	player.State = PlayerSuspended
	return *player, nil
}

// ResumePlayer puts one suspended player back into the active ring.
func (r *LootGuaranteeRotation) ResumePlayer(playerID string) (Player, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, ok := r.players[playerID]
	if !ok {
		return Player{}, ErrPlayerNotFound
	}
	if player.State == PlayerActive {
		return Player{}, ErrPlayerState
	}
	player.State = PlayerActive
	return *player, nil
}

// OpenRound starts one round and pins the rotation step it began at.
func (r *LootGuaranteeRotation) OpenRound(roundID string) (Round, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(roundID) {
		return Round{}, ErrInvalidRound
	}
	if _, exists := r.rounds[roundID]; exists {
		return Round{}, ErrRoundExists
	}
	if !r.hasActivePlayerLocked() {
		return Round{}, ErrRoundNoPlayers
	}
	if r.cfg.MaxRounds >= 0 && len(r.rounds) >= r.cfg.MaxRounds {
		return Round{}, ErrRoundLimit
	}

	round := &Round{
		ID:        roundID,
		State:     RoundOpen,
		StartStep: r.step,
	}
	r.rounds[roundID] = round
	r.roundOrder = append(r.roundOrder, roundID)
	return cloneRound(round), nil
}

// AssignGuarantee hands the round slot at the cursor to the next eligible player.
func (r *LootGuaranteeRotation) AssignGuarantee(roundID, itemID string) (Grant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(roundID) {
		return Grant{}, ErrInvalidRound
	}
	round, ok := r.rounds[roundID]
	if !ok {
		return Grant{}, ErrRoundNotFound
	}
	if !validIdentifier(itemID) {
		return Grant{}, ErrInvalidItem
	}
	if round.State == RoundClosed {
		return Grant{}, ErrRoundState
	}

	if first, exists := firstGrantForItemLocked(round, itemID); exists {
		first.Status = GrantAlreadyCounted
		return first, nil
	}
	if r.cfg.GuaranteesPerRound >= 0 && len(round.Grants) >= r.cfg.GuaranteesPerRound {
		return Grant{}, ErrBudgetExhausted
	}

	nextPlayerID := r.nextEligiblePlayerLocked(round)
	if nextPlayerID == "" {
		if !r.hasActivePlayerLocked() {
			return Grant{RoundID: roundID, ItemID: itemID, Status: GrantVacant}, nil
		}
		return Grant{}, ErrBudgetExhausted
	}

	player := r.players[nextPlayerID]
	r.step++
	grant := Grant{
		RoundID:  roundID,
		ItemID:   itemID,
		PlayerID: nextPlayerID,
		Status:   GrantGranted,
		Seq:      len(round.Grants) + 1,
	}
	round.Grants = append(round.Grants, grant)
	round.GrantedIDs = append(round.GrantedIDs, itemID)
	round.State = RoundAssigning
	player.GuaranteeCount++
	return grant, nil
}

// AdvanceCursor moves the rotation step forward by one position without a grant.
func (r *LootGuaranteeRotation) AdvanceCursor(roundID string) (RotationState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(roundID) {
		return RotationState{}, ErrInvalidRound
	}
	round, ok := r.rounds[roundID]
	if !ok {
		return RotationState{}, ErrRoundNotFound
	}
	r.step++
	return r.stateLocked(round), nil
}

// CloseRound seals one round so no further grant can be handed out.
func (r *LootGuaranteeRotation) CloseRound(roundID string) (Round, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(roundID) {
		return Round{}, ErrInvalidRound
	}
	round, ok := r.rounds[roundID]
	if !ok {
		return Round{}, ErrRoundNotFound
	}
	if round.State == RoundClosed {
		return Round{}, ErrRoundState
	}
	round.State = RoundClosed
	return cloneRound(round), nil
}

// State derives the cursor view of one round without mutating it.
func (r *LootGuaranteeRotation) State(roundID string) (RotationState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	round, ok := r.rounds[roundID]
	if !ok {
		return RotationState{}, false
	}
	return r.stateLocked(round), true
}

// PlayerOf returns one roster entry.
func (r *LootGuaranteeRotation) PlayerOf(playerID string) (Player, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, ok := r.players[playerID]
	if !ok {
		return Player{}, false
	}
	return *player, true
}

// RoundOf returns one round record.
func (r *LootGuaranteeRotation) RoundOf(roundID string) (Round, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	round, ok := r.rounds[roundID]
	if !ok {
		return Round{}, false
	}
	return cloneRound(round), true
}

// Snapshot exports the roster, rounds and cursor as JSON.
func (r *LootGuaranteeRotation) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := rotationSnapshot{
		Version:   rotationSnapshotVersion,
		Config:    r.cfg,
		Roster:    append([]string(nil), r.roster...),
		Step:      r.step,
		NextOrder: r.nextOrder,
	}
	snapshot.Players = make([]Player, 0, len(r.roster))
	for _, playerID := range r.roster {
		player, ok := r.players[playerID]
		if !ok {
			return nil, ErrBadSnapshot
		}
		snapshot.Players = append(snapshot.Players, *player)
	}
	snapshot.Rounds = make([]Round, 0, len(r.roundOrder))
	for _, roundID := range r.roundOrder {
		round, ok := r.rounds[roundID]
		if !ok {
			return nil, ErrBadSnapshot
		}
		snapshot.Rounds = append(snapshot.Rounds, cloneRound(round))
	}
	return json.Marshal(snapshot)
}

// Restore loads a snapshot without leaving a half applied state behind.
func (r *LootGuaranteeRotation) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot rotationSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != rotationSnapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Config.MaxPlayers >= 0 && len(snapshot.Players) > snapshot.Config.MaxPlayers {
		return ErrBadSnapshot
	}
	if snapshot.Config.MaxRounds >= 0 && len(snapshot.Rounds) > snapshot.Config.MaxRounds {
		return ErrBadSnapshot
	}

	players := make(map[string]*Player, len(snapshot.Players))
	orderedPlayers := make([]string, 0, len(snapshot.Players))
	for index := range snapshot.Players {
		player := snapshot.Players[index]
		if !validIdentifier(player.ID) || player.JoinOrder != index+1 {
			return ErrBadSnapshot
		}
		if player.State != PlayerActive && player.State != PlayerSuspended {
			return ErrBadSnapshot
		}
		if player.GuaranteeCount < 0 {
			return ErrBadSnapshot
		}
		if _, exists := players[player.ID]; exists {
			return ErrBadSnapshot
		}
		copied := player
		players[player.ID] = &copied
		orderedPlayers = append(orderedPlayers, player.ID)
	}
	if len(snapshot.Roster) != len(orderedPlayers) {
		return ErrBadSnapshot
	}
	for index, playerID := range snapshot.Roster {
		if playerID != orderedPlayers[index] {
			return ErrBadSnapshot
		}
	}
	if snapshot.NextOrder != len(players) {
		return ErrBadSnapshot
	}

	rounds := make(map[string]*Round, len(snapshot.Rounds))
	roundOrder := make([]string, 0, len(snapshot.Rounds))
	for index := range snapshot.Rounds {
		round := snapshot.Rounds[index]
		if !validIdentifier(round.ID) || round.StartStep > snapshot.Step {
			return ErrBadSnapshot
		}
		if _, exists := rounds[round.ID]; exists {
			return ErrBadSnapshot
		}
		switch round.State {
		case RoundOpen:
			if len(round.Grants) != 0 {
				return ErrBadSnapshot
			}
		case RoundAssigning:
			if len(round.Grants) == 0 {
				return ErrBadSnapshot
			}
		case RoundClosed:
		default:
			return ErrBadSnapshot
		}
		if snapshot.Config.GuaranteesPerRound >= 0 && len(round.Grants) > snapshot.Config.GuaranteesPerRound {
			return ErrBadSnapshot
		}

		awarded := make(map[string]bool)
		grantedItems := make(map[string]bool)
		expectedGrantedIDs := make([]string, 0, len(round.Grants))
		for grantIndex := range round.Grants {
			grant := round.Grants[grantIndex]
			if grant.RoundID != round.ID || !validIdentifier(grant.ItemID) || grant.Status != GrantGranted {
				return ErrBadSnapshot
			}
			if _, exists := players[grant.PlayerID]; !exists || awarded[grant.PlayerID] {
				return ErrBadSnapshot
			}
			if grantedItems[grant.ItemID] || grant.Seq != grantIndex+1 {
				return ErrBadSnapshot
			}
			awarded[grant.PlayerID] = true
			grantedItems[grant.ItemID] = true
			expectedGrantedIDs = append(expectedGrantedIDs, grant.ItemID)
		}
		if len(round.GrantedIDs) != len(expectedGrantedIDs) {
			return ErrBadSnapshot
		}
		for grantIndex, itemID := range round.GrantedIDs {
			if itemID != expectedGrantedIDs[grantIndex] {
				return ErrBadSnapshot
			}
		}

		copied := round
		copied.Grants = append([]Grant(nil), round.Grants...)
		copied.GrantedIDs = append([]string(nil), round.GrantedIDs...)
		rounds[round.ID] = &copied
		roundOrder = append(roundOrder, round.ID)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = snapshot.Config
	r.players = players
	r.roster = append([]string(nil), snapshot.Roster...)
	r.rounds = rounds
	r.roundOrder = roundOrder
	r.step = snapshot.Step
	r.nextOrder = snapshot.NextOrder
	return nil
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

func cloneRound(round *Round) Round {
	copied := *round
	copied.Grants = append([]Grant(nil), round.Grants...)
	copied.GrantedIDs = append([]string(nil), round.GrantedIDs...)
	return copied
}

func (r *LootGuaranteeRotation) hasActivePlayerLocked() bool {
	for _, playerID := range r.roster {
		player, ok := r.players[playerID]
		if ok && player.State == PlayerActive {
			return true
		}
	}
	return false
}

func (r *LootGuaranteeRotation) awardedPlayersLocked(round *Round) map[string]bool {
	awarded := make(map[string]bool, len(round.Grants))
	for _, grant := range round.Grants {
		if grant.Status == GrantGranted && grant.PlayerID != "" {
			awarded[grant.PlayerID] = true
		}
	}
	return awarded
}

func (r *LootGuaranteeRotation) nextEligiblePlayerLocked(round *Round) string {
	if len(r.roster) == 0 {
		return ""
	}
	awarded := r.awardedPlayersLocked(round)
	start := int(r.step % uint64(len(r.roster)))
	for offset := 0; offset < len(r.roster); offset++ {
		playerID := r.roster[(start+offset)%len(r.roster)]
		player, ok := r.players[playerID]
		if !ok || player.State != PlayerActive || awarded[playerID] {
			continue
		}
		return playerID
	}
	return ""
}

func firstGrantForItemLocked(round *Round, itemID string) (Grant, bool) {
	for _, grant := range round.Grants {
		if grant.ItemID == itemID {
			return grant, true
		}
	}
	return Grant{}, false
}

func (r *LootGuaranteeRotation) stateLocked(round *Round) RotationState {
	granted := 0
	for _, grant := range round.Grants {
		if grant.Status == GrantGranted {
			granted++
		}
	}
	remaining := r.cfg.GuaranteesPerRound - granted
	if remaining < 0 {
		remaining = 0
	}
	nextPlayerID := ""
	if remaining > 0 {
		nextPlayerID = r.nextEligiblePlayerLocked(round)
	}
	return RotationState{
		RoundID:      round.ID,
		State:        round.State,
		Step:         r.step,
		NextPlayerID: nextPlayerID,
		Grants:       granted,
		Remaining:    remaining,
	}
}
