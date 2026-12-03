package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors returned by the resetter; callers should use errors.Is.
var (
	ErrInvalidSeason  = errors.New("invalid season")
	ErrSeasonExists   = errors.New("season already exists")
	ErrSeasonLimit    = errors.New("season limit reached")
	ErrSeasonNotFound = errors.New("season not found")
	ErrSeasonClosed   = errors.New("season closed")
	ErrNotClosed      = errors.New("season not closed")
	ErrNotFrozen      = errors.New("board not frozen")
	ErrInvalidPlayer  = errors.New("invalid player")
	ErrPlayerNotFound = errors.New("player not found")
	ErrInvalidScore   = errors.New("invalid score")
	ErrPlayerLimit    = errors.New("player limit reached")
	ErrTickRegression = errors.New("tick went backwards")
	ErrSeasonState    = errors.New("season state conflict")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

// Season states.
const (
	SeasonActive = "active"
	SeasonClosed = "closed"
	SeasonReset  = "reset"
)

const snapshotFormatVersion = 1

// SeasonConfig carries the hard limits of the resetter.
type SeasonConfig struct {
	FloorScore int64
	MaxPlayers int
	MaxSeasons int
}

// SeasonRecord is one season and its switch bookkeeping.
type SeasonRecord struct {
	SeasonID     string
	State        string
	PlayerCount  int
	SnapshotID   string
	CreatedTick  int64
	ClosedTick   int64
	NextSeasonID string
}

// ScoreRecord is one player score inside an active season.
type ScoreRecord struct {
	SeasonID string
	PlayerID string
	Score    int64
}

// BoardRow is one ranked row of a frozen board.
type BoardRow struct {
	Rank     int
	PlayerID string
	Score    int64
}

// BoardSnapshot is the frozen board of one season.
type BoardSnapshot struct {
	SeasonID   string
	SnapshotID string
	Tick       int64
	Rows       []BoardRow
}

// CarryResult is the soft reset conversion of one player.
type CarryResult struct {
	SeasonID      string
	PlayerID      string
	PreviousScore int64
	NextScore     int64
}

// season is the mutable internal aggregate behind one SeasonRecord.
type season struct {
	record    SeasonRecord
	scores    map[string]int64
	writeTick int64
	tickSet   bool
	snapshot  *BoardSnapshot
}

// SeasonBoardResetter owns seasons, frozen boards and soft reset conversion.
type SeasonBoardResetter struct {
	cfg     SeasonConfig
	mu      sync.Mutex
	seasons map[string]*season
	snapSeq int64
}

// NewSeasonBoardResetter builds an empty resetter with the given limits.
func NewSeasonBoardResetter(cfg SeasonConfig) *SeasonBoardResetter {
	return &SeasonBoardResetter{
		cfg:     cfg,
		seasons: make(map[string]*season),
	}
}

// Config returns the limits the resetter was built with.
func (r *SeasonBoardResetter) Config() SeasonConfig {
	return r.cfg
}

// OpenSeason creates one active season.
func (r *SeasonBoardResetter) OpenSeason(seasonID string, tick int64) (SeasonRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(seasonID)
	if id == "" {
		return SeasonRecord{}, ErrInvalidSeason
	}
	if _, exists := r.seasons[id]; exists {
		return SeasonRecord{}, ErrSeasonExists
	}
	if len(r.seasons) >= r.cfg.MaxSeasons {
		return SeasonRecord{}, ErrSeasonLimit
	}

	current := &season{
		record: SeasonRecord{
			SeasonID:    id,
			State:       SeasonActive,
			CreatedTick: tick,
		},
		scores: make(map[string]int64),
	}
	r.seasons[id] = current
	return current.record, nil
}

// SubmitScore writes the score of one player into an active season.
func (r *SeasonBoardResetter) SubmitScore(seasonID, playerID string, score int64, tick int64) (ScoreRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(seasonID)
	current, ok := r.seasons[id]
	if !ok {
		return ScoreRecord{}, ErrSeasonNotFound
	}
	if current.record.State != SeasonActive {
		return ScoreRecord{}, ErrSeasonClosed
	}

	player := strings.TrimSpace(playerID)
	if player == "" {
		return ScoreRecord{}, ErrInvalidPlayer
	}
	if score < 0 {
		return ScoreRecord{}, ErrInvalidScore
	}
	if current.tickSet && tick < current.writeTick {
		return ScoreRecord{}, ErrTickRegression
	}
	if _, known := current.scores[player]; !known && len(current.scores) >= r.cfg.MaxPlayers {
		return ScoreRecord{}, ErrPlayerLimit
	}

	current.scores[player] = score
	current.writeTick = tick
	current.tickSet = true
	current.record.PlayerCount = len(current.scores)

	return ScoreRecord{SeasonID: id, PlayerID: player, Score: score}, nil
}

// CloseSeason closes one active season for further score writes.
func (r *SeasonBoardResetter) CloseSeason(seasonID string, tick int64) (SeasonRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(seasonID)
	current, ok := r.seasons[id]
	if !ok {
		return SeasonRecord{}, ErrSeasonNotFound
	}

	switch current.record.State {
	case SeasonActive:
		// The close commit happens exactly once; the tick is recorded here.
		current.record.State = SeasonClosed
		current.record.ClosedTick = tick
		return current.record, nil
	case SeasonClosed:
		// Repeat close is idempotent: same record and same ClosedTick.
		return current.record, nil
	case SeasonReset:
		return SeasonRecord{}, ErrSeasonClosed
	default:
		return SeasonRecord{}, ErrSeasonState
	}
}

// FreezeBoard freezes the ranked board of a closed season.
func (r *SeasonBoardResetter) FreezeBoard(seasonID string, tick int64) (BoardSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(seasonID)
	current, ok := r.seasons[id]
	if !ok {
		return BoardSnapshot{}, ErrSeasonNotFound
	}
	if current.snapshot != nil {
		// Repeat freeze returns the same snapshot and never recomputes.
		return cloneSnapshot(current.snapshot), nil
	}
	if current.record.State != SeasonClosed {
		return BoardSnapshot{}, ErrNotClosed
	}

	rows := rankedRowsFromScores(current.scores)
	r.snapSeq++
	snapshot := &BoardSnapshot{
		SeasonID:   id,
		SnapshotID: fmt.Sprintf("snapshot-%d", r.snapSeq),
		Tick:       tick,
		Rows:       rows,
	}
	current.snapshot = snapshot
	current.record.SnapshotID = snapshot.SnapshotID
	current.record.PlayerCount = len(rows)

	return cloneSnapshot(snapshot), nil
}

// CarryScore converts one frozen score into its next season initial score.
func (r *SeasonBoardResetter) CarryScore(seasonID, playerID string) (CarryResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(seasonID)
	current, ok := r.seasons[id]
	if !ok {
		return CarryResult{}, ErrSeasonNotFound
	}
	if current.snapshot == nil {
		return CarryResult{}, ErrNotFrozen
	}

	player := strings.TrimSpace(playerID)
	for _, row := range current.snapshot.Rows {
		if row.PlayerID == player {
			return CarryResult{
				SeasonID:      id,
				PlayerID:      row.PlayerID,
				PreviousScore: row.Score,
				NextScore:     convertScore(r.cfg.FloorScore, row.Score),
			}, nil
		}
	}
	return CarryResult{}, ErrPlayerNotFound
}

// RankTies returns the ranked rows of a frozen board.
func (r *SeasonBoardResetter) RankTies(seasonID string) ([]BoardRow, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(seasonID)
	current, ok := r.seasons[id]
	if !ok {
		return nil, ErrSeasonNotFound
	}
	if current.snapshot == nil {
		return nil, ErrNotFrozen
	}
	return cloneRows(current.snapshot.Rows), nil
}

// ResetSeason creates the next season from a frozen board.
func (r *SeasonBoardResetter) ResetSeason(seasonID, nextSeasonID string, tick int64) (SeasonRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	oldID := strings.TrimSpace(seasonID)
	nextID := strings.TrimSpace(nextSeasonID)
	if oldID == "" || nextID == "" || nextID == oldID {
		return SeasonRecord{}, ErrInvalidSeason
	}

	old, ok := r.seasons[oldID]
	if !ok {
		return SeasonRecord{}, ErrSeasonNotFound
	}

	if old.record.State == SeasonReset {
		if old.record.NextSeasonID == nextID {
			// Idempotent replay of the same reset: return the existing next
			// season without converting any score a second time.
			next := r.seasons[nextID]
			if next == nil {
				return SeasonRecord{}, ErrSeasonState
			}
			return next.record, nil
		}
		return SeasonRecord{}, ErrSeasonState
	}

	if old.record.State != SeasonClosed {
		return SeasonRecord{}, ErrSeasonState
	}
	if old.snapshot == nil {
		return SeasonRecord{}, ErrNotFrozen
	}
	if _, exists := r.seasons[nextID]; exists {
		return SeasonRecord{}, ErrSeasonExists
	}
	if len(r.seasons) >= r.cfg.MaxSeasons {
		return SeasonRecord{}, ErrSeasonLimit
	}

	// The reset commit builds the new season solely from the immutable frozen
	// rows. The old season scores and snapshot are never modified.
	next := &season{
		record: SeasonRecord{
			SeasonID:    nextID,
			State:       SeasonActive,
			PlayerCount: len(old.snapshot.Rows),
			CreatedTick: tick,
		},
		scores: make(map[string]int64, len(old.snapshot.Rows)),
	}
	for _, row := range old.snapshot.Rows {
		next.scores[row.PlayerID] = convertScore(r.cfg.FloorScore, row.Score)
	}

	r.seasons[nextID] = next
	old.record.State = SeasonReset
	old.record.NextSeasonID = nextID

	return next.record, nil
}

// SeasonView returns one season record.
func (r *SeasonBoardResetter) SeasonView(seasonID string) (SeasonRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(seasonID)
	current, ok := r.seasons[id]
	if !ok {
		return SeasonRecord{}, false
	}
	return current.record, true
}

// snapshotEnvelope is the exported representation of the whole resetter.
type snapshotEnvelope struct {
	Version int                 `json:"version"`
	Seq     int64               `json:"seq"`
	Seasons []seasonSnapshotDTO `json:"seasons"`
}

type seasonSnapshotDTO struct {
	Record    SeasonRecord     `json:"record"`
	Scores    map[string]int64 `json:"scores"`
	WriteTick int64            `json:"write_tick"`
	TickSet   bool             `json:"tick_set"`
	Snapshot  *BoardSnapshot   `json:"snapshot"`
}

// Snapshot exports seasons, scores, frozen rows and the old/new links.
func (r *SeasonBoardResetter) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ids := make([]string, 0, len(r.seasons))
	for id := range r.seasons {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	envelope := snapshotEnvelope{
		Version: snapshotFormatVersion,
		Seq:     r.snapSeq,
		Seasons: make([]seasonSnapshotDTO, 0, len(ids)),
	}
	for _, id := range ids {
		current := r.seasons[id]
		dto := seasonSnapshotDTO{
			Record:    current.record,
			Scores:    make(map[string]int64, len(current.scores)),
			WriteTick: current.writeTick,
			TickSet:   current.tickSet,
		}
		for player, score := range current.scores {
			dto.Scores[player] = score
		}
		if current.snapshot != nil {
			snapshotCopy := cloneSnapshot(current.snapshot)
			dto.Snapshot = &snapshotCopy
		}
		envelope.Seasons = append(envelope.Seasons, dto)
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode season board snapshot: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot after fully validating it. The live state is only
// replaced once the payload is known-good, so a corrupt payload returns
// ErrBadSnapshot and leaves the existing content untouched.
func (r *SeasonBoardResetter) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || envelope.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	loaded := make(map[string]*season, len(envelope.Seasons))
	for _, dto := range envelope.Seasons {
		record := dto.Record
		id := strings.TrimSpace(record.SeasonID)
		if id == "" || id != record.SeasonID {
			return ErrBadSnapshot
		}
		if _, duplicate := loaded[id]; duplicate {
			return ErrBadSnapshot
		}
		switch record.State {
		case SeasonActive, SeasonClosed, SeasonReset:
		default:
			return ErrBadSnapshot
		}
		if dto.Scores == nil || record.PlayerCount != len(dto.Scores) {
			return ErrBadSnapshot
		}

		current := &season{
			record:    record,
			scores:    make(map[string]int64, len(dto.Scores)),
			writeTick: dto.WriteTick,
			tickSet:   dto.TickSet,
		}
		for player, score := range dto.Scores {
			canonical := strings.TrimSpace(player)
			if canonical == "" || canonical != player || score < 0 {
				return ErrBadSnapshot
			}
			current.scores[canonical] = score
		}

		if dto.Snapshot != nil {
			snapshot := dto.Snapshot
			if snapshot.SeasonID != id || snapshot.SnapshotID == "" {
				return ErrBadSnapshot
			}
			// Frozen row count must equal the player count at close time.
			if len(snapshot.Rows) != len(current.scores) {
				return ErrBadSnapshot
			}
			expected := rankedRowsFromScores(current.scores)
			if !sameRows(snapshot.Rows, expected) {
				return ErrBadSnapshot
			}
			if record.SnapshotID != snapshot.SnapshotID {
				return ErrBadSnapshot
			}
			current.snapshot = snapshot
		} else if record.SnapshotID != "" {
			return ErrBadSnapshot
		}

		if record.State == SeasonReset {
			if record.NextSeasonID == "" || strings.TrimSpace(record.NextSeasonID) != record.NextSeasonID {
				return ErrBadSnapshot
			}
		} else if record.NextSeasonID != "" {
			return ErrBadSnapshot
		}

		loaded[id] = current
	}

	for _, current := range loaded {
		if current.record.State == SeasonReset {
			if _, linked := loaded[current.record.NextSeasonID]; !linked {
				return ErrBadSnapshot
			}
		}
	}

	r.seasons = loaded
	r.snapSeq = envelope.Seq
	return nil
}

// convertScore applies the single mandated soft-reset formula: when the
// previous score is above the floor, the new initial score is the floor plus
// half of the excess, rounded down; otherwise it is the floor itself.
func convertScore(floorScore, previousScore int64) int64 {
	if previousScore > floorScore {
		return floorScore + (previousScore-floorScore)/2
	}
	return floorScore
}

// rankedRows orders rows by score descending and player ID ascending and
// assigns competition ranks: equal scores share the rank equal to the number
// of players with a strictly higher score plus one. The player ID is the
// stable tie key, so output never depends on map iteration order.
func rankedRows(rows []BoardRow) []BoardRow {
	ordered := cloneRows(rows)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Score != ordered[j].Score {
			return ordered[i].Score > ordered[j].Score
		}
		return ordered[i].PlayerID < ordered[j].PlayerID
	})
	for i := range ordered {
		higher := 0
		for _, row := range ordered {
			if row.Score > ordered[i].Score {
				higher++
			}
		}
		ordered[i].Rank = higher + 1
	}
	return ordered
}

func rankedRowsFromScores(scores map[string]int64) []BoardRow {
	rows := make([]BoardRow, 0, len(scores))
	for playerID, score := range scores {
		rows = append(rows, BoardRow{PlayerID: playerID, Score: score})
	}
	return rankedRows(rows)
}

func cloneRows(rows []BoardRow) []BoardRow {
	copied := make([]BoardRow, len(rows))
	copy(copied, rows)
	return copied
}

func cloneSnapshot(snapshot *BoardSnapshot) BoardSnapshot {
	copied := *snapshot
	copied.Rows = cloneRows(snapshot.Rows)
	return copied
}

func sameRows(got, want []BoardRow) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
