package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Error codes returned by the room seat guard module.
var (
	ErrInvalidRoom    = errors.New("invalid room")
	ErrInvalidPlayer  = errors.New("invalid player")
	ErrInvalidMatch   = errors.New("invalid match")
	ErrSeatExists     = errors.New("seat already reserved")
	ErrSeatNotFound   = errors.New("seat not found")
	ErrSeatState      = errors.New("seat state conflict")
	ErrSeatLapsed     = errors.New("seat confirmation window lapsed")
	ErrRoomFull       = errors.New("room seat limit reached")
	ErrRoomReady      = errors.New("room already ready")
	ErrRoomLimit      = errors.New("room limit reached")
	ErrTickRegression = errors.New("tick regression")
	ErrBadSnapshot    = errors.New("malformed room snapshot")
)

// Seat states.
const (
	SeatReserved  = "reserved"
	SeatConfirmed = "confirmed"
	SeatDeclined  = "declined"
	SeatLapsed    = "lapsed"
)

// Room states.
const (
	RoomFilling = "filling"
	RoomReady   = "ready"
)

// SeatGuardConfig carries the hard limits of the module.
type SeatGuardConfig struct {
	MaxRooms           int
	MaxSeatsPerRoom    int
	ConfirmWindowTicks int
}

// Seat is one reserved place of a player inside a room.
type Seat struct {
	RoomID       string
	PlayerID     string
	MatchID      string
	State        string
	ReservedTick int
	DeadlineTick int
}

// Room is the derived view of one room.
type Room struct {
	RoomID         string
	State          string
	SeatLimit      int
	ConfirmedCount int
	Seats          []Seat
}

// MatchRoomSeatGuard owns room seats and their confirmation windows.
type MatchRoomSeatGuard struct {
	cfg SeatGuardConfig
	mu  sync.Mutex
}

// NewMatchRoomSeatGuard builds an empty module with the given limits.
func NewMatchRoomSeatGuard(cfg SeatGuardConfig) *MatchRoomSeatGuard {
	return &MatchRoomSeatGuard{cfg: cfg}
}

// Config returns the limits the module was built with.
func (g *MatchRoomSeatGuard) Config() SeatGuardConfig {
	return g.cfg
}

// SetTick moves the module clock forward.
func (g *MatchRoomSeatGuard) SetTick(tick int) error {
	return errNotImplemented
}

// Tick returns the current module tick.
func (g *MatchRoomSeatGuard) Tick() int {
	return 0
}

// ReserveSeat reserves one seat for a player in a room.
func (g *MatchRoomSeatGuard) ReserveSeat(roomID, playerID, matchID string) (Seat, error) {
	return Seat{}, errNotImplemented
}

// ConfirmSeat moves one reserved seat into the confirmed state.
func (g *MatchRoomSeatGuard) ConfirmSeat(roomID, playerID string) (Seat, error) {
	return Seat{}, errNotImplemented
}

// DeclineSeat declines one reserved seat.
func (g *MatchRoomSeatGuard) DeclineSeat(roomID, playerID string) (Seat, error) {
	return Seat{}, errNotImplemented
}

// SeatOf returns one seat record.
func (g *MatchRoomSeatGuard) SeatOf(roomID, playerID string) (Seat, bool) {
	return Seat{}, false
}

// RoomState returns the derived view of one room.
func (g *MatchRoomSeatGuard) RoomState(roomID string) (Room, bool) {
	return Room{}, false
}

// SweepExpired lapses every reserved seat whose window already closed.
func (g *MatchRoomSeatGuard) SweepExpired() int {
	return 0
}

// Snapshot exports rooms, seats and the module clock.
func (g *MatchRoomSeatGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *MatchRoomSeatGuard) Restore(data []byte) error {
	return errNotImplemented
}
