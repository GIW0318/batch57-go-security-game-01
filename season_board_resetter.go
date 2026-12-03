package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// SeasonBoardResetter owns seasons, frozen boards and soft reset conversion.
type SeasonBoardResetter struct {
	cfg SeasonConfig
	mu  sync.Mutex
}

// NewSeasonBoardResetter builds an empty resetter with the given limits.
func NewSeasonBoardResetter(cfg SeasonConfig) *SeasonBoardResetter {
	return &SeasonBoardResetter{cfg: cfg}
}

// Config returns the limits the resetter was built with.
func (r *SeasonBoardResetter) Config() SeasonConfig {
	return r.cfg
}

// OpenSeason creates one active season.
func (r *SeasonBoardResetter) OpenSeason(seasonID string, tick int64) (SeasonRecord, error) {
	return SeasonRecord{}, errNotImplemented
}

// SubmitScore writes the score of one player into an active season.
func (r *SeasonBoardResetter) SubmitScore(seasonID, playerID string, score int64, tick int64) (ScoreRecord, error) {
	return ScoreRecord{}, errNotImplemented
}

// CloseSeason closes one active season for further score writes.
func (r *SeasonBoardResetter) CloseSeason(seasonID string, tick int64) (SeasonRecord, error) {
	return SeasonRecord{}, errNotImplemented
}

// FreezeBoard freezes the ranked board of a closed season.
func (r *SeasonBoardResetter) FreezeBoard(seasonID string, tick int64) (BoardSnapshot, error) {
	return BoardSnapshot{}, errNotImplemented
}

// CarryScore converts one frozen score into its next season initial score.
func (r *SeasonBoardResetter) CarryScore(seasonID, playerID string) (CarryResult, error) {
	return CarryResult{}, errNotImplemented
}

// RankTies returns the ranked rows of a frozen board.
func (r *SeasonBoardResetter) RankTies(seasonID string) ([]BoardRow, error) {
	return nil, errNotImplemented
}

// ResetSeason creates the next season from a frozen board.
func (r *SeasonBoardResetter) ResetSeason(seasonID, nextSeasonID string, tick int64) (SeasonRecord, error) {
	return SeasonRecord{}, errNotImplemented
}

// SeasonView returns one season record.
func (r *SeasonBoardResetter) SeasonView(seasonID string) (SeasonRecord, bool) {
	return SeasonRecord{}, false
}

// Snapshot exports seasons, scores and frozen boards.
func (r *SeasonBoardResetter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (r *SeasonBoardResetter) Restore(data []byte) error {
	return errNotImplemented
}
