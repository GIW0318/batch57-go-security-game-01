package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidPlayer     = errors.New("invalid player")
	ErrPlayerLimit       = errors.New("player limit reached")
	ErrInvalidScore      = errors.New("score outside allowed range")
	ErrInvalidTick       = errors.New("invalid tick")
	ErrTickMismatch      = errors.New("freeze tick does not match current tick")
	ErrInvalidSnapshotID = errors.New("invalid snapshot id")
	ErrSnapshotExists    = errors.New("snapshot already exists")
	ErrSnapshotLimit     = errors.New("snapshot limit reached")
	ErrSnapshotNotFound  = errors.New("snapshot not found")
	ErrNotRanked         = errors.New("player not ranked in snapshot")
	ErrAlreadyClaimed    = errors.New("reward already claimed")
	ErrWindowClosed      = errors.New("claim window closed")
	ErrWindowOpen        = errors.New("claim window still open")
	ErrConfig            = errors.New("invalid reward configuration")
	ErrBadSnapshot       = errors.New("malformed board snapshot")
)

// Snapshot states.
const (
	BoardClaiming = "claiming"
	BoardSettled  = "settled"
	BoardExpired  = "expired"
)

// RewardRule maps a closed rank interval ending at MaxRank to coins.
type RewardRule struct {
	MaxRank int
	Coins   int64
}

// BoardConfig carries the hard limits of the board.
type BoardConfig struct {
	MaxPlayers       int
	MaxSnapshots     int
	MaxScore         int64
	ClaimWindowTicks int64
	Rewards          []RewardRule
}

// BoardEntry is one player on the current board.
type BoardEntry struct {
	PlayerID    string
	Score       int64
	Submissions int
	UpdatedTick int64
}

// RankInfo is one frozen rank row.
type RankInfo struct {
	PlayerID string
	Score    int64
	Rank     int
	Tied     int
}

// Reward is the computed reward of one player in one snapshot.
type Reward struct {
	PlayerID   string
	SnapshotID string
	Rank       int
	Coins      int64
}

// ClaimRecord is one successful claim.
type ClaimRecord struct {
	PlayerID    string
	SnapshotID  string
	Rank        int
	Coins       int64
	ClaimedTick int64
	State       string
}

// BoardSnapshot is one frozen settlement snapshot.
type BoardSnapshot struct {
	ID            string
	Tick          int64
	State         string
	WindowEndTick int64
	Entries       []RankInfo
	Claims        int
	Expired       int
}

// BoardAuditEvent is one audit trail entry.
type BoardAuditEvent struct {
	Seq        int
	Action     string
	SnapshotID string
	Detail     string
}

// BoardSnapshotFreezer freezes settlement snapshots and administers rewards.
type BoardSnapshotFreezer struct {
	mu        sync.Mutex
	cfg       BoardConfig
	seq       int
	tick      int64
	players   map[string]*playerRecord
	snapshots map[string]*snapshotRecord
	audit     []BoardAuditEvent
}

type playerRecord struct {
	playerID    string
	score       int64
	submissions int
	updatedTick int64
}

type snapshotRecord struct {
	id            string
	tick          int64
	state         string
	windowEndTick int64
	entries       []RankInfo
	byPlayer      map[string]RankInfo
	rewards       map[string]int64
	claims        map[string]ClaimRecord
	expired       int
}

// NewBoardSnapshotFreezer builds an empty board with the given limits.
func NewBoardSnapshotFreezer(cfg BoardConfig) *BoardSnapshotFreezer {
	return &BoardSnapshotFreezer{
		cfg:       cloneConfig(cfg),
		players:   make(map[string]*playerRecord),
		snapshots: make(map[string]*snapshotRecord),
	}
}

// Config returns the limits and reward rules the board was built with.
func (b *BoardSnapshotFreezer) Config() BoardConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cloneConfig(b.cfg)
}

// SetTick moves the logical tick of the board.
func (b *BoardSnapshotFreezer) SetTick(tick int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if tick < 0 {
		return ErrInvalidTick
	}
	b.tick = tick
	return nil
}

// SubmitScore records one score submission and keeps the best score.
func (b *BoardSnapshotFreezer) SubmitScore(playerID string, score int64) (BoardEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if strings.TrimSpace(playerID) == "" {
		return BoardEntry{}, ErrInvalidPlayer
	}
	if score < 0 || score > b.cfg.MaxScore {
		return BoardEntry{}, ErrInvalidScore
	}
	player, exists := b.players[playerID]
	if !exists {
		if len(b.players) >= b.cfg.MaxPlayers {
			return BoardEntry{}, ErrPlayerLimit
		}
		player = &playerRecord{playerID: playerID, score: score}
		b.players[playerID] = player
	}
	player.submissions++
	player.updatedTick = b.tick
	if score > player.score {
		player.score = score
	}
	return boardEntryOf(player), nil
}

// Board returns the current board in deterministic order.
func (b *BoardSnapshotFreezer) Board() []BoardEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]BoardEntry, 0, len(b.players))
	for _, player := range b.players {
		out = append(out, boardEntryOf(player))
	}
	sortBoardEntries(out)
	return out
}

// FreezeAt freezes the current board into a settlement snapshot.
func (b *BoardSnapshotFreezer) FreezeAt(snapshotID string, tick int64) (BoardSnapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if tick != b.tick {
		return BoardSnapshot{}, ErrTickMismatch
	}
	if strings.TrimSpace(snapshotID) == "" {
		return BoardSnapshot{}, ErrInvalidSnapshotID
	}
	if _, exists := b.snapshots[snapshotID]; exists {
		return BoardSnapshot{}, ErrSnapshotExists
	}
	if len(b.snapshots) >= b.cfg.MaxSnapshots {
		return BoardSnapshot{}, ErrSnapshotLimit
	}
	if !validRewardRules(b.cfg.Rewards) {
		return BoardSnapshot{}, ErrConfig
	}

	current := make([]BoardEntry, 0, len(b.players))
	for _, player := range b.players {
		current = append(current, boardEntryOf(player))
	}
	sortBoardEntries(current)
	entries := rankBoardEntries(current)
	windowEnd := tick + b.cfg.ClaimWindowTicks
	rewards := make(map[string]int64)
	for _, entry := range entries {
		if coins, ok := rewardForRank(b.cfg.Rewards, entry.Rank, entry.Tied); ok {
			rewards[entry.PlayerID] = coins
		}
	}
	snapshot := &snapshotRecord{
		id:            snapshotID,
		tick:          tick,
		state:         BoardClaiming,
		windowEndTick: windowEnd,
		entries:       entries,
		byPlayer:      make(map[string]RankInfo, len(entries)),
		rewards:       rewards,
		claims:        make(map[string]ClaimRecord),
	}
	for _, entry := range entries {
		snapshot.byPlayer[entry.PlayerID] = entry
	}
	b.snapshots[snapshotID] = snapshot
	b.recordAudit("freeze", snapshotID, fmt.Sprintf("tick=%d entries=%d window_end=%d", tick, len(entries), windowEnd))
	return publicSnapshot(snapshot), nil
}

// SnapshotOf returns one frozen snapshot.
func (b *BoardSnapshotFreezer) SnapshotOf(snapshotID string) (BoardSnapshot, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	snapshot, ok := b.snapshots[snapshotID]
	if !ok {
		return BoardSnapshot{}, false
	}
	return publicSnapshot(snapshot), true
}

// RankOf returns one frozen rank row.
func (b *BoardSnapshotFreezer) RankOf(snapshotID, playerID string) (RankInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	snapshot, ok := b.snapshots[snapshotID]
	if !ok {
		return RankInfo{}, false
	}
	info, ok := snapshot.byPlayer[playerID]
	return info, ok
}

// RewardOf computes the reward of one player from the frozen snapshot.
func (b *BoardSnapshotFreezer) RewardOf(snapshotID, playerID string) (Reward, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	snapshot, ok := b.snapshots[snapshotID]
	if !ok {
		return Reward{}, ErrSnapshotNotFound
	}
	info, ok := snapshot.byPlayer[playerID]
	if !ok {
		return Reward{}, ErrNotRanked
	}
	return Reward{
		PlayerID:   playerID,
		SnapshotID: snapshotID,
		Rank:       info.Rank,
		Coins:      snapshot.rewards[playerID],
	}, nil
}

// Claim awards one player once per snapshot while the window is open.
func (b *BoardSnapshotFreezer) Claim(snapshotID, playerID string) (ClaimRecord, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	snapshot, ok := b.snapshots[snapshotID]
	if !ok {
		return ClaimRecord{}, ErrSnapshotNotFound
	}
	if _, already := snapshot.claims[playerID]; already {
		return ClaimRecord{}, ErrAlreadyClaimed
	}
	info, ranked := snapshot.byPlayer[playerID]
	if !ranked {
		return ClaimRecord{}, ErrNotRanked
	}
	if snapshot.state != BoardClaiming || b.tick >= snapshot.windowEndTick {
		return ClaimRecord{}, ErrWindowClosed
	}

	record := ClaimRecord{
		PlayerID:    playerID,
		SnapshotID:  snapshotID,
		Rank:        info.Rank,
		Coins:       snapshot.rewards[playerID],
		ClaimedTick: b.tick,
		State:       "claimed",
	}
	snapshot.claims[playerID] = record
	if rewardsComplete(snapshot) {
		snapshot.state = BoardSettled
	}
	b.recordAudit("claim", snapshotID, fmt.Sprintf("player=%s rank=%d coins=%d tick=%d", playerID, record.Rank, record.Coins, record.ClaimedTick))
	return record, nil
}

// ClaimState returns the claim record of one player in one snapshot.
func (b *BoardSnapshotFreezer) ClaimState(snapshotID, playerID string) (ClaimRecord, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	snapshot, ok := b.snapshots[snapshotID]
	if !ok {
		return ClaimRecord{}, false
	}
	record, ok := snapshot.claims[playerID]
	return record, ok
}

// ExpireWindow closes one snapshot window and returns the unclaimed count.
func (b *BoardSnapshotFreezer) ExpireWindow(snapshotID string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	snapshot, ok := b.snapshots[snapshotID]
	if !ok {
		return 0, ErrSnapshotNotFound
	}
	if snapshot.state == BoardExpired || snapshot.state == BoardSettled {
		return 0, nil
	}
	if b.tick < snapshot.windowEndTick {
		return 0, ErrWindowOpen
	}
	unclaimed := 0
	for playerID := range snapshot.rewards {
		if _, claimed := snapshot.claims[playerID]; !claimed {
			unclaimed++
		}
	}
	snapshot.state = BoardExpired
	snapshot.expired = unclaimed
	b.recordAudit("expire", snapshotID, fmt.Sprintf("unclaimed=%d tick=%d", unclaimed, b.tick))
	return unclaimed, nil
}

// Audit returns the audit trail in sequence order.
func (b *BoardSnapshotFreezer) Audit() []BoardAuditEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]BoardAuditEvent, len(b.audit))
	copy(out, b.audit)
	return out
}

// Snapshot exports the current board, frozen snapshots and claims.
func (b *BoardSnapshotFreezer) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	payload := storedBoard{
		Format:    boardSnapshotFormat,
		Config:    cloneConfig(b.cfg),
		Tick:      b.tick,
		Seq:       b.seq,
		Players:   make([]BoardEntry, 0, len(b.players)),
		Snapshots: make([]storedSnapshot, 0, len(b.snapshots)),
		Audit:     make([]BoardAuditEvent, len(b.audit)),
	}
	for _, player := range b.players {
		payload.Players = append(payload.Players, boardEntryOf(player))
	}
	sort.Slice(payload.Players, func(i, j int) bool {
		return payload.Players[i].PlayerID < payload.Players[j].PlayerID
	})
	for _, snapshot := range b.snapshots {
		stored := storedSnapshot{
			ID:            snapshot.id,
			Tick:          snapshot.tick,
			State:         snapshot.state,
			WindowEndTick: snapshot.windowEndTick,
			Entries:       cloneRankEntries(snapshot.entries),
			Rewards:       make(map[string]int64, len(snapshot.rewards)),
			Claims:        make([]ClaimRecord, 0, len(snapshot.claims)),
			Expired:       snapshot.expired,
		}
		for playerID, coins := range snapshot.rewards {
			stored.Rewards[playerID] = coins
		}
		for _, record := range snapshot.claims {
			stored.Claims = append(stored.Claims, record)
		}
		sort.Slice(stored.Claims, func(i, j int) bool {
			return stored.Claims[i].PlayerID < stored.Claims[j].PlayerID
		})
		payload.Snapshots = append(payload.Snapshots, stored)
	}
	sort.Slice(payload.Snapshots, func(i, j int) bool {
		return payload.Snapshots[i].ID < payload.Snapshots[j].ID
	})
	copy(payload.Audit, b.audit)
	checksum, err := checksumOf(payload)
	if err != nil {
		return nil, err
	}
	payload.Checksum = checksum
	return json.Marshal(payload)
}

// Restore loads a snapshot atomically.
func (b *BoardSnapshotFreezer) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	payload, err := decodeStoredBoard(data)
	if err != nil {
		return ErrBadSnapshot
	}
	cfg := cloneConfig(payload.Config)
	if !validStoredConfig(cfg) || payload.Tick < 0 || payload.Seq < 0 {
		return ErrBadSnapshot
	}
	if len(payload.Players) > cfg.MaxPlayers {
		return ErrBadSnapshot
	}

	players := make(map[string]*playerRecord, len(payload.Players))
	for _, entry := range payload.Players {
		if strings.TrimSpace(entry.PlayerID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := players[entry.PlayerID]; exists {
			return ErrBadSnapshot
		}
		if entry.Score < 0 || entry.Score > cfg.MaxScore || entry.Submissions <= 0 || entry.UpdatedTick < 0 {
			return ErrBadSnapshot
		}
		players[entry.PlayerID] = &playerRecord{
			playerID:    entry.PlayerID,
			score:       entry.Score,
			submissions: entry.Submissions,
			updatedTick: entry.UpdatedTick,
		}
	}

	if len(payload.Snapshots) > cfg.MaxSnapshots {
		return ErrBadSnapshot
	}
	if len(payload.Snapshots) > 0 && !validRewardRules(cfg.Rewards) {
		return ErrBadSnapshot
	}
	snapshots := make(map[string]*snapshotRecord, len(payload.Snapshots))
	for _, stored := range payload.Snapshots {
		if strings.TrimSpace(stored.ID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := snapshots[stored.ID]; exists {
			return ErrBadSnapshot
		}
		snapshot, valid := validateStoredSnapshot(stored, cfg)
		if !valid {
			return ErrBadSnapshot
		}
		snapshots[stored.ID] = snapshot
	}

	if payload.Seq != len(payload.Audit) {
		return ErrBadSnapshot
	}
	audit := make([]BoardAuditEvent, len(payload.Audit))
	for i, event := range payload.Audit {
		if event.Seq != i+1 || event.Action == "" || event.SnapshotID == "" {
			return ErrBadSnapshot
		}
		switch event.Action {
		case "freeze", "claim", "expire":
		default:
			return ErrBadSnapshot
		}
		if _, exists := snapshots[event.SnapshotID]; !exists {
			return ErrBadSnapshot
		}
		audit[i] = event
	}

	b.cfg = cfg
	b.tick = payload.Tick
	b.seq = payload.Seq
	b.players = players
	b.snapshots = snapshots
	b.audit = audit
	return nil
}

func cloneConfig(cfg BoardConfig) BoardConfig {
	out := cfg
	if cfg.Rewards != nil {
		out.Rewards = make([]RewardRule, len(cfg.Rewards))
		copy(out.Rewards, cfg.Rewards)
	}
	return out
}

func boardEntryOf(player *playerRecord) BoardEntry {
	return BoardEntry{
		PlayerID:    player.playerID,
		Score:       player.score,
		Submissions: player.submissions,
		UpdatedTick: player.updatedTick,
	}
}

func sortBoardEntries(entries []BoardEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Score != entries[j].Score {
			return entries[i].Score > entries[j].Score
		}
		return entries[i].PlayerID < entries[j].PlayerID
	})
}

func rankBoardEntries(board []BoardEntry) []RankInfo {
	entries := make([]RankInfo, 0, len(board))
	for i := 0; i < len(board); {
		j := i + 1
		for j < len(board) && board[j].Score == board[i].Score {
			j++
		}
		rank := i + 1
		tied := j - i
		for k := i; k < j; k++ {
			entries = append(entries, RankInfo{
				PlayerID: board[k].PlayerID,
				Score:    board[k].Score,
				Rank:     rank,
				Tied:     tied,
			})
		}
		i = j
	}
	return entries
}

func cloneRankEntries(entries []RankInfo) []RankInfo {
	out := make([]RankInfo, len(entries))
	copy(out, entries)
	return out
}

func validRewardRules(rules []RewardRule) bool {
	if len(rules) == 0 {
		return false
	}
	previousMax := 0
	for _, rule := range rules {
		if rule.MaxRank < 1 || rule.MaxRank <= previousMax || rule.Coins < 0 {
			return false
		}
		previousMax = rule.MaxRank
	}
	return true
}

func rewardForRank(rules []RewardRule, rank, tied int) (int64, bool) {
	if tied <= 0 {
		return 0, false
	}
	for _, rule := range rules {
		if rank <= rule.MaxRank {
			coins := rule.Coins / int64(tied)
			if rule.Coins%int64(tied) != 0 {
				coins++
			}
			return coins, true
		}
	}
	return 0, false
}

func rewardsComplete(snapshot *snapshotRecord) bool {
	if len(snapshot.rewards) == 0 {
		return false
	}
	for playerID := range snapshot.rewards {
		if _, claimed := snapshot.claims[playerID]; !claimed {
			return false
		}
	}
	return true
}

func (b *BoardSnapshotFreezer) recordAudit(action, snapshotID, detail string) {
	b.seq++
	b.audit = append(b.audit, BoardAuditEvent{
		Seq:        b.seq,
		Action:     action,
		SnapshotID: snapshotID,
		Detail:     detail,
	})
}

func publicSnapshot(snapshot *snapshotRecord) BoardSnapshot {
	return BoardSnapshot{
		ID:            snapshot.id,
		Tick:          snapshot.tick,
		State:         snapshot.state,
		WindowEndTick: snapshot.windowEndTick,
		Entries:       cloneRankEntries(snapshot.entries),
		Claims:        len(snapshot.claims),
		Expired:       snapshot.expired,
	}
}

const boardSnapshotFormat = 1

type storedBoard struct {
	Format    int               `json:"format"`
	Config    BoardConfig       `json:"config"`
	Tick      int64             `json:"tick"`
	Seq       int               `json:"seq"`
	Players   []BoardEntry      `json:"players"`
	Snapshots []storedSnapshot  `json:"snapshots"`
	Audit     []BoardAuditEvent `json:"audit"`
	Checksum  string            `json:"checksum"`
}

type storedSnapshot struct {
	ID            string           `json:"id"`
	Tick          int64            `json:"tick"`
	State         string           `json:"state"`
	WindowEndTick int64            `json:"window_end_tick"`
	Entries       []RankInfo       `json:"entries"`
	Rewards       map[string]int64 `json:"rewards"`
	Claims        []ClaimRecord    `json:"claims"`
	Expired       int              `json:"expired"`
}

func decodeStoredBoard(data []byte) (storedBoard, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return storedBoard{}, ErrBadSnapshot
	}
	for _, name := range []string{"format", "config", "tick", "seq", "players", "snapshots", "audit", "checksum"} {
		if _, present := fields[name]; !present {
			return storedBoard{}, ErrBadSnapshot
		}
	}
	var payload storedBoard
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return storedBoard{}, ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return storedBoard{}, ErrBadSnapshot
	}
	if payload.Format != boardSnapshotFormat {
		return storedBoard{}, ErrBadSnapshot
	}
	provided := payload.Checksum
	expected, err := checksumOf(payload)
	if err != nil || provided == "" || provided != expected {
		return storedBoard{}, ErrBadSnapshot
	}
	return payload, nil
}

func checksumOf(payload storedBoard) (string, error) {
	payload.Checksum = ""
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return fmt.Sprintf("%x", digest[:]), nil
}

func validStoredConfig(cfg BoardConfig) bool {
	return cfg.MaxPlayers >= 0 && cfg.MaxSnapshots >= 0 && cfg.MaxScore >= 0 && cfg.ClaimWindowTicks >= 0
}

func validateStoredSnapshot(stored storedSnapshot, cfg BoardConfig) (*snapshotRecord, bool) {
	if stored.Tick < 0 {
		return nil, false
	}
	if stored.State != BoardClaiming && stored.State != BoardSettled && stored.State != BoardExpired {
		return nil, false
	}
	if cfg.ClaimWindowTicks < 0 || stored.WindowEndTick != stored.Tick+cfg.ClaimWindowTicks {
		return nil, false
	}
	if stored.WindowEndTick < stored.Tick || len(stored.Entries) > cfg.MaxPlayers || stored.Expired < 0 {
		return nil, false
	}

	byPlayer := make(map[string]RankInfo, len(stored.Entries))
	for i := 0; i < len(stored.Entries); {
		j := i + 1
		for j < len(stored.Entries) && stored.Entries[j].Score == stored.Entries[i].Score {
			j++
		}
		rank := i + 1
		tied := j - i
		for k := i; k < j; k++ {
			entry := stored.Entries[k]
			if strings.TrimSpace(entry.PlayerID) == "" || entry.Score < 0 || entry.Score > cfg.MaxScore ||
				entry.Rank != rank || entry.Tied != tied {
				return nil, false
			}
			if k > i && stored.Entries[k-1].PlayerID > entry.PlayerID {
				return nil, false
			}
			if _, exists := byPlayer[entry.PlayerID]; exists {
				return nil, false
			}
			byPlayer[entry.PlayerID] = entry
		}
		i = j
	}
	for i := 1; i < len(stored.Entries); i++ {
		if stored.Entries[i-1].Score < stored.Entries[i].Score {
			return nil, false
		}
	}

	expectedRewards := make(map[string]int64)
	for _, entry := range stored.Entries {
		if coins, ok := rewardForRank(cfg.Rewards, entry.Rank, entry.Tied); ok {
			expectedRewards[entry.PlayerID] = coins
		}
	}
	if len(stored.Rewards) != len(expectedRewards) {
		return nil, false
	}
	for playerID, coins := range stored.Rewards {
		if expected, ok := expectedRewards[playerID]; !ok || expected != coins {
			return nil, false
		}
	}

	claims := make(map[string]ClaimRecord, len(stored.Claims))
	for _, record := range stored.Claims {
		if strings.TrimSpace(record.PlayerID) == "" {
			return nil, false
		}
		if _, exists := claims[record.PlayerID]; exists {
			return nil, false
		}
		info, ranked := byPlayer[record.PlayerID]
		if !ranked || record.SnapshotID != stored.ID || record.Rank != info.Rank ||
			record.Coins != expectedRewards[record.PlayerID] || record.State != "claimed" ||
			record.ClaimedTick < 0 || record.ClaimedTick >= stored.WindowEndTick {
			return nil, false
		}
		claims[record.PlayerID] = record
	}

	unclaimed := 0
	for playerID := range expectedRewards {
		if _, claimed := claims[playerID]; !claimed {
			unclaimed++
		}
	}
	switch stored.State {
	case BoardClaiming:
		if stored.Expired != 0 || (len(expectedRewards) > 0 && unclaimed == 0) {
			return nil, false
		}
	case BoardSettled:
		if stored.Expired != 0 || unclaimed != 0 {
			return nil, false
		}
	case BoardExpired:
		if stored.Expired != unclaimed {
			return nil, false
		}
	}

	return &snapshotRecord{
		id:            stored.ID,
		tick:          stored.Tick,
		state:         stored.State,
		windowEndTick: stored.WindowEndTick,
		entries:       cloneRankEntries(stored.Entries),
		byPlayer:      byPlayer,
		rewards:       expectedRewards,
		claims:        claims,
		expired:       stored.Expired,
	}, true
}
