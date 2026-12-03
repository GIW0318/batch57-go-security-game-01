package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

type roomState struct {
	id    string
	seats map[string]*Seat
}

// MatchRoomSeatGuard owns room seats and their confirmation windows.
type MatchRoomSeatGuard struct {
	cfg   SeatGuardConfig
	mu    sync.Mutex
	tick  int
	rooms map[string]*roomState
}

// NewMatchRoomSeatGuard builds an empty module with the given limits.
func NewMatchRoomSeatGuard(cfg SeatGuardConfig) *MatchRoomSeatGuard {
	return &MatchRoomSeatGuard{cfg: cfg, rooms: make(map[string]*roomState)}
}

// Config returns the limits the module was built with.
func (g *MatchRoomSeatGuard) Config() SeatGuardConfig {
	return g.cfg
}

// SetTick moves the module clock forward.
func (g *MatchRoomSeatGuard) SetTick(tick int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if tick < g.tick {
		return ErrTickRegression
	}
	g.tick = tick
	return nil
}

// Tick returns the current module tick.
func (g *MatchRoomSeatGuard) Tick() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tick
}

func activeSeats(room *roomState) int {
	count := 0
	for _, seat := range room.seats {
		if seat.State == SeatReserved || seat.State == SeatConfirmed {
			count++
		}
	}
	return count
}

func roomReady(room *roomState, limit int) bool {
	active := activeSeats(room)
	if active != limit {
		return false
	}
	for _, seat := range room.seats {
		if seat.State == SeatReserved {
			return false
		}
	}
	return true
}

// ReserveSeat reserves one seat for a player in a room.
func (g *MatchRoomSeatGuard) ReserveSeat(roomID, playerID, matchID string) (Seat, error) {
	if strings.TrimSpace(roomID) == "" {
		return Seat{}, ErrInvalidRoom
	}
	if strings.TrimSpace(playerID) == "" {
		return Seat{}, ErrInvalidPlayer
	}
	if strings.TrimSpace(matchID) == "" {
		return Seat{}, ErrInvalidMatch
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	room, ok := g.rooms[roomID]
	if !ok {
		if len(g.rooms) >= g.cfg.MaxRooms {
			return Seat{}, ErrRoomLimit
		}
		room = &roomState{id: roomID, seats: make(map[string]*Seat)}
		g.rooms[roomID] = room
	}
	if existing, ok := room.seats[playerID]; ok {
		switch existing.State {
		case SeatReserved, SeatConfirmed:
			return Seat{}, ErrSeatExists
		default:
			return Seat{}, ErrSeatState
		}
	}
	if roomReady(room, g.cfg.MaxSeatsPerRoom) {
		return Seat{}, ErrRoomReady
	}
	if activeSeats(room) >= g.cfg.MaxSeatsPerRoom {
		return Seat{}, ErrRoomFull
	}
	seat := &Seat{
		RoomID:       roomID,
		PlayerID:     playerID,
		MatchID:      matchID,
		State:        SeatReserved,
		ReservedTick: g.tick,
		DeadlineTick: g.tick + g.cfg.ConfirmWindowTicks,
	}
	room.seats[playerID] = seat
	return *seat, nil
}

// ConfirmSeat moves one reserved seat into the confirmed state.
func (g *MatchRoomSeatGuard) ConfirmSeat(roomID, playerID string) (Seat, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	room, ok := g.rooms[roomID]
	if !ok {
		return Seat{}, ErrSeatNotFound
	}
	seat, ok := room.seats[playerID]
	if !ok {
		return Seat{}, ErrSeatNotFound
	}
	switch seat.State {
	case SeatConfirmed:
		return *seat, nil
	case SeatReserved:
		if g.tick >= seat.DeadlineTick {
			seat.State = SeatLapsed
			return *seat, ErrSeatLapsed
		}
		seat.State = SeatConfirmed
		return *seat, nil
	default:
		return *seat, ErrSeatState
	}
}

// DeclineSeat declines one reserved seat.
func (g *MatchRoomSeatGuard) DeclineSeat(roomID, playerID string) (Seat, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	room, ok := g.rooms[roomID]
	if !ok {
		return Seat{}, ErrSeatNotFound
	}
	seat, ok := room.seats[playerID]
	if !ok {
		return Seat{}, ErrSeatNotFound
	}
	switch seat.State {
	case SeatReserved:
		seat.State = SeatDeclined
		return *seat, nil
	case SeatDeclined:
		return *seat, nil
	default:
		return *seat, ErrSeatState
	}
}

// SeatOf returns one seat record.
func (g *MatchRoomSeatGuard) SeatOf(roomID, playerID string) (Seat, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	room, ok := g.rooms[roomID]
	if !ok {
		return Seat{}, false
	}
	seat, ok := room.seats[playerID]
	if !ok {
		return Seat{}, false
	}
	return *seat, true
}

// RoomState returns the derived view of one room.
func (g *MatchRoomSeatGuard) RoomState(roomID string) (Room, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	room, ok := g.rooms[roomID]
	if !ok {
		return Room{}, false
	}
	view := Room{
		RoomID:    roomID,
		SeatLimit: g.cfg.MaxSeatsPerRoom,
		Seats:     make([]Seat, 0, len(room.seats)),
	}
	for _, seat := range room.seats {
		view.Seats = append(view.Seats, *seat)
		if seat.State == SeatConfirmed {
			view.ConfirmedCount++
		}
	}
	sort.Slice(view.Seats, func(i, j int) bool {
		return view.Seats[i].PlayerID < view.Seats[j].PlayerID
	})
	if roomReady(room, g.cfg.MaxSeatsPerRoom) {
		view.State = RoomReady
	} else {
		view.State = RoomFilling
	}
	return view, true
}

// SweepExpired lapses every reserved seat whose window already closed.
func (g *MatchRoomSeatGuard) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	lapsed := 0
	for _, room := range g.rooms {
		for _, seat := range room.seats {
			if seat.State == SeatReserved && g.tick >= seat.DeadlineTick {
				seat.State = SeatLapsed
				lapsed++
			}
		}
	}
	return lapsed
}

type snapshotSeat struct {
	RoomID       string `json:"room_id"`
	PlayerID     string `json:"player_id"`
	MatchID      string `json:"match_id"`
	State        string `json:"state"`
	ReservedTick int    `json:"reserved_tick"`
	DeadlineTick int    `json:"deadline_tick"`
}

type snapshotRoom struct {
	RoomID string         `json:"room_id"`
	Seats  []snapshotSeat `json:"seats"`
}

type snapshot struct {
	Tick  int            `json:"tick"`
	Rooms []snapshotRoom `json:"rooms"`
}

// Snapshot exports rooms, seats and the module clock.
func (g *MatchRoomSeatGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := snapshot{Tick: g.tick, Rooms: make([]snapshotRoom, 0, len(g.rooms))}
	roomIDs := make([]string, 0, len(g.rooms))
	for roomID := range g.rooms {
		roomIDs = append(roomIDs, roomID)
	}
	sort.Strings(roomIDs)
	for _, roomID := range roomIDs {
		room := g.rooms[roomID]
		snapRoom := snapshotRoom{RoomID: roomID, Seats: make([]snapshotSeat, 0, len(room.seats))}
		playerIDs := make([]string, 0, len(room.seats))
		for playerID := range room.seats {
			playerIDs = append(playerIDs, playerID)
		}
		sort.Strings(playerIDs)
		for _, playerID := range playerIDs {
			seat := room.seats[playerID]
			snapRoom.Seats = append(snapRoom.Seats, snapshotSeat{
				RoomID:       seat.RoomID,
				PlayerID:     seat.PlayerID,
				MatchID:      seat.MatchID,
				State:        seat.State,
				ReservedTick: seat.ReservedTick,
				DeadlineTick: seat.DeadlineTick,
			})
		}
		snap.Rooms = append(snap.Rooms, snapRoom)
	}
	return json.Marshal(snap)
}

func validSeatState(state string) bool {
	switch state {
	case SeatReserved, SeatConfirmed, SeatDeclined, SeatLapsed:
		return true
	}
	return false
}

// Restore loads a snapshot atomically.
func (g *MatchRoomSeatGuard) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	rooms := make(map[string]*roomState, len(snap.Rooms))
	for _, snapRoom := range snap.Rooms {
		if strings.TrimSpace(snapRoom.RoomID) == "" {
			return ErrBadSnapshot
		}
		if _, dup := rooms[snapRoom.RoomID]; dup {
			return ErrBadSnapshot
		}
		room := &roomState{id: snapRoom.RoomID, seats: make(map[string]*Seat, len(snapRoom.Seats))}
		for _, snapSeat := range snapRoom.Seats {
			if strings.TrimSpace(snapSeat.PlayerID) == "" || strings.TrimSpace(snapSeat.MatchID) == "" {
				return ErrBadSnapshot
			}
			if snapSeat.RoomID != snapRoom.RoomID || !validSeatState(snapSeat.State) {
				return ErrBadSnapshot
			}
			if _, dup := room.seats[snapSeat.PlayerID]; dup {
				return ErrBadSnapshot
			}
			seat := &Seat{
				RoomID:       snapSeat.RoomID,
				PlayerID:     snapSeat.PlayerID,
				MatchID:      snapSeat.MatchID,
				State:        snapSeat.State,
				ReservedTick: snapSeat.ReservedTick,
				DeadlineTick: snapSeat.DeadlineTick,
			}
			room.seats[snapSeat.PlayerID] = seat
		}
		rooms[snapRoom.RoomID] = room
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tick = snap.Tick
	g.rooms = rooms
	return nil
}
