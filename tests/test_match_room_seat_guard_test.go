package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-05"
)

func newSeatGuard() *impl.MatchRoomSeatGuard {
	return impl.NewMatchRoomSeatGuard(impl.SeatGuardConfig{
		MaxRooms:           4,
		MaxSeatsPerRoom:    3,
		ConfirmWindowTicks: 3,
	})
}

func reserveSeat(t *testing.T, g *impl.MatchRoomSeatGuard, roomID, playerID, matchID string) impl.Seat {
	t.Helper()
	seat, err := g.ReserveSeat(roomID, playerID, matchID)
	if err != nil {
		t.Fatalf("ReserveSeat(%q, %q, %q) failed: %v", roomID, playerID, matchID, err)
	}
	return seat
}

func confirmSeat(t *testing.T, g *impl.MatchRoomSeatGuard, roomID, playerID string) impl.Seat {
	t.Helper()
	seat, err := g.ConfirmSeat(roomID, playerID)
	if err != nil {
		t.Fatalf("ConfirmSeat(%q, %q) failed: %v", roomID, playerID, err)
	}
	return seat
}

func TestReserveSeatCreatesRoom(t *testing.T) {
	g := newSeatGuard()
	seat := reserveSeat(t, g, "room-1", "p1", "match-1")
	if seat.State != impl.SeatReserved || seat.RoomID != "room-1" || seat.PlayerID != "p1" || seat.MatchID != "match-1" {
		t.Fatalf("reserved seat = %+v, want reserved seat bound to room, player and match", seat)
	}
	if seat.ReservedTick != 0 || seat.DeadlineTick != 3 {
		t.Fatalf("seat ticks = %d..%d, want 0..3", seat.ReservedTick, seat.DeadlineTick)
	}
	room, ok := g.RoomState("room-1")
	if !ok {
		t.Fatalf("RoomState(room-1) not found")
	}
	if room.State != impl.RoomFilling || room.SeatLimit != 3 || room.ConfirmedCount != 0 || len(room.Seats) != 1 {
		t.Fatalf("room = %+v, want filling with one seat and limit 3", room)
	}
	if got := g.Tick(); got != 0 {
		t.Fatalf("Tick() = %d, want 0", got)
	}
	if got := g.Config(); got.MaxRooms != 4 || got.MaxSeatsPerRoom != 3 || got.ConfirmWindowTicks != 3 {
		t.Fatalf("Config() = %+v, want the built limits", got)
	}
}

func TestReserveSeatValidation(t *testing.T) {
	g := newSeatGuard()
	if _, err := g.ReserveSeat(" ", "p1", "match-1"); !errors.Is(err, impl.ErrInvalidRoom) {
		t.Fatalf("blank room error = %v, want ErrInvalidRoom", err)
	}
	if _, err := g.ReserveSeat("room-1", " ", "match-1"); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := g.ReserveSeat("room-1", "p1", " "); !errors.Is(err, impl.ErrInvalidMatch) {
		t.Fatalf("blank match error = %v, want ErrInvalidMatch", err)
	}
	reserveSeat(t, g, "room-1", "p1", "match-1")
	if _, err := g.ReserveSeat("room-1", "p1", "match-2"); !errors.Is(err, impl.ErrSeatExists) {
		t.Fatalf("duplicate seat error = %v, want ErrSeatExists", err)
	}
	oneRoom := impl.NewMatchRoomSeatGuard(impl.SeatGuardConfig{MaxRooms: 1, MaxSeatsPerRoom: 2, ConfirmWindowTicks: 3})
	reserveSeat(t, oneRoom, "room-1", "p1", "match-1")
	if _, err := oneRoom.ReserveSeat("room-2", "p2", "match-1"); !errors.Is(err, impl.ErrRoomLimit) {
		t.Fatalf("room limit error = %v, want ErrRoomLimit", err)
	}
	oneSeat := impl.NewMatchRoomSeatGuard(impl.SeatGuardConfig{MaxRooms: 2, MaxSeatsPerRoom: 1, ConfirmWindowTicks: 3})
	reserveSeat(t, oneSeat, "room-1", "p1", "match-1")
	if _, err := oneSeat.ReserveSeat("room-1", "p2", "match-1"); !errors.Is(err, impl.ErrRoomFull) {
		t.Fatalf("room full error = %v, want ErrRoomFull", err)
	}
}

func TestConfirmSeatIsIdempotent(t *testing.T) {
	g := newSeatGuard()
	reserveSeat(t, g, "room-1", "p1", "match-1")
	first := confirmSeat(t, g, "room-1", "p1")
	if first.State != impl.SeatConfirmed {
		t.Fatalf("confirmed seat = %+v, want confirmed", first)
	}
	second := confirmSeat(t, g, "room-1", "p1")
	if second.State != impl.SeatConfirmed || second.ReservedTick != first.ReservedTick {
		t.Fatalf("second confirmation = %+v, want same confirmed record", second)
	}
	room, ok := g.RoomState("room-1")
	if !ok {
		t.Fatalf("RoomState(room-1) not found")
	}
	if room.ConfirmedCount != 1 {
		t.Fatalf("confirmed count = %d, want 1", room.ConfirmedCount)
	}
}

func TestRoomBecomesReadyWhenAllConfirmed(t *testing.T) {
	g := newSeatGuard()
	for _, player := range []string{"p1", "p2", "p3"} {
		reserveSeat(t, g, "room-1", player, "match-1")
	}
	if room, _ := g.RoomState("room-1"); room.State != impl.RoomFilling {
		t.Fatalf("room before confirmations = %+v, want filling", room)
	}
	for _, player := range []string{"p1", "p2", "p3"} {
		confirmSeat(t, g, "room-1", player)
	}
	room, ok := g.RoomState("room-1")
	if !ok {
		t.Fatalf("RoomState(room-1) not found")
	}
	if room.State != impl.RoomReady || room.ConfirmedCount != 3 || len(room.Seats) != 3 {
		t.Fatalf("room = %+v, want ready with three confirmed seats", room)
	}
	for _, seat := range room.Seats {
		if seat.State != impl.SeatConfirmed {
			t.Fatalf("seat = %+v, want confirmed", seat)
		}
	}
}

func TestDeclineFreesSlotButNotForSamePlayer(t *testing.T) {
	g := impl.NewMatchRoomSeatGuard(impl.SeatGuardConfig{MaxRooms: 2, MaxSeatsPerRoom: 2, ConfirmWindowTicks: 5})
	reserveSeat(t, g, "room-1", "p1", "match-1")
	reserveSeat(t, g, "room-1", "p2", "match-1")
	declined, err := g.DeclineSeat("room-1", "p1")
	if err != nil {
		t.Fatalf("DeclineSeat(p1) failed: %v", err)
	}
	if declined.State != impl.SeatDeclined {
		t.Fatalf("declined seat = %+v, want declined", declined)
	}
	reserveSeat(t, g, "room-1", "p3", "match-1")
	if _, err := g.ReserveSeat("room-1", "p1", "match-2"); !errors.Is(err, impl.ErrSeatState) {
		t.Fatalf("re-reserve after decline error = %v, want ErrSeatState", err)
	}
	confirmSeat(t, g, "room-1", "p2")
	confirmSeat(t, g, "room-1", "p3")
	if room, _ := g.RoomState("room-1"); room.State != impl.RoomReady || room.ConfirmedCount != 2 {
		t.Fatalf("room after backfill = %+v, want ready with two confirmed seats", room)
	}
}

func TestConfirmAtDeadlineLapsesSeat(t *testing.T) {
	g := newSeatGuard()
	reserveSeat(t, g, "room-1", "p1", "match-1")
	if err := g.SetTick(3); err != nil {
		t.Fatalf("SetTick(3) failed: %v", err)
	}
	if _, err := g.ConfirmSeat("room-1", "p1"); !errors.Is(err, impl.ErrSeatLapsed) {
		t.Fatalf("confirm at deadline error = %v, want ErrSeatLapsed", err)
	}
	seat, ok := g.SeatOf("room-1", "p1")
	if !ok || seat.State != impl.SeatLapsed {
		t.Fatalf("seat at deadline = %+v, %v; want lapsed", seat, ok)
	}
	if room, _ := g.RoomState("room-1"); room.State != impl.RoomFilling {
		t.Fatalf("room after lapse = %+v, want filling", room)
	}
}

func TestSweepExpiredOnlyLapsesReservedSeats(t *testing.T) {
	g := newSeatGuard()
	reserveSeat(t, g, "room-1", "p1", "match-1")
	if err := g.SetTick(2); err != nil {
		t.Fatalf("SetTick(2) failed: %v", err)
	}
	reserveSeat(t, g, "room-1", "p2", "match-1")
	if err := g.SetTick(4); err != nil {
		t.Fatalf("SetTick(4) failed: %v", err)
	}
	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("sweep count = %d, want 1", got)
	}
	if seat, ok := g.SeatOf("room-1", "p1"); !ok || seat.State != impl.SeatLapsed {
		t.Fatalf("p1 seat = %+v, %v; want lapsed", seat, ok)
	}
	if seat, ok := g.SeatOf("room-1", "p2"); !ok || seat.State != impl.SeatReserved {
		t.Fatalf("p2 seat = %+v, %v; want still reserved", seat, ok)
	}
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("second sweep count = %d, want 0", got)
	}
	room, ok := g.RoomState("room-1")
	if !ok || room.State != impl.RoomFilling || len(room.Seats) != 2 {
		t.Fatalf("room after sweep = %+v, %v; want filling with both records", room, ok)
	}
	confirmSeat(t, g, "room-1", "p2")
}

func TestSeatStateRejections(t *testing.T) {
	g := newSeatGuard()
	reserveSeat(t, g, "room-1", "p1", "match-1")
	confirmSeat(t, g, "room-1", "p1")
	if _, err := g.DeclineSeat("room-1", "p1"); !errors.Is(err, impl.ErrSeatState) {
		t.Fatalf("decline confirmed error = %v, want ErrSeatState", err)
	}
	reserveSeat(t, g, "room-1", "p2", "match-1")
	if _, err := g.DeclineSeat("room-1", "p2"); err != nil {
		t.Fatalf("DeclineSeat(p2) failed: %v", err)
	}
	if _, err := g.ConfirmSeat("room-1", "p2"); !errors.Is(err, impl.ErrSeatState) {
		t.Fatalf("confirm declined error = %v, want ErrSeatState", err)
	}
	if _, err := g.ConfirmSeat("room-1", "p9"); !errors.Is(err, impl.ErrSeatNotFound) {
		t.Fatalf("confirm missing seat error = %v, want ErrSeatNotFound", err)
	}
	if _, ok := g.SeatOf("room-1", "p9"); ok {
		t.Fatalf("SeatOf(p9) found, want false")
	}
}

func TestReserveAfterRoomReadyRejected(t *testing.T) {
	g := impl.NewMatchRoomSeatGuard(impl.SeatGuardConfig{MaxRooms: 2, MaxSeatsPerRoom: 2, ConfirmWindowTicks: 5})
	reserveSeat(t, g, "room-1", "p1", "match-1")
	reserveSeat(t, g, "room-1", "p2", "match-1")
	confirmSeat(t, g, "room-1", "p1")
	confirmSeat(t, g, "room-1", "p2")
	if _, err := g.ReserveSeat("room-1", "p3", "match-1"); !errors.Is(err, impl.ErrRoomReady) {
		t.Fatalf("reserve on ready room error = %v, want ErrRoomReady", err)
	}
	room, ok := g.RoomState("room-1")
	if !ok || room.State != impl.RoomReady || len(room.Seats) != 2 || room.ConfirmedCount != 2 {
		t.Fatalf("room after rejected reserve = %+v, %v; want unchanged ready room", room, ok)
	}
}

func TestUnknownRoomLookups(t *testing.T) {
	g := newSeatGuard()
	reserveSeat(t, g, "room-1", "p1", "match-1")
	if _, ok := g.RoomState("room-missing"); ok {
		t.Fatalf("RoomState(room-missing) found, want false")
	}
	if _, ok := g.SeatOf("room-missing", "p1"); ok {
		t.Fatalf("SeatOf(room-missing, p1) found, want false")
	}
	room, ok := g.RoomState("room-1")
	if !ok || room.RoomID != "room-1" {
		t.Fatalf("RoomState(room-1) = %+v, %v; want room-1", room, ok)
	}
}

func TestTickRegressionRejected(t *testing.T) {
	g := newSeatGuard()
	if err := g.SetTick(5); err != nil {
		t.Fatalf("SetTick(5) failed: %v", err)
	}
	if err := g.SetTick(4); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("SetTick(4) error = %v, want ErrTickRegression", err)
	}
	if got := g.Tick(); got != 5 {
		t.Fatalf("Tick() = %d, want 5", got)
	}
	seat := reserveSeat(t, g, "room-1", "p1", "match-1")
	if seat.ReservedTick != 5 || seat.DeadlineTick != 8 {
		t.Fatalf("seat ticks = %d..%d, want 5..8", seat.ReservedTick, seat.DeadlineTick)
	}
}

func TestConcurrentConfirmSingleRecord(t *testing.T) {
	g := newSeatGuard()
	reserveSeat(t, g, "room-1", "p1", "match-1")
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.ConfirmSeat("room-1", "p1")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ConfirmSeat failed: %v", err)
		}
	}
	room, ok := g.RoomState("room-1")
	if !ok || room.ConfirmedCount != 1 || len(room.Seats) != 1 {
		t.Fatalf("room after concurrent confirmations = %+v, %v; want exactly one confirmed seat", room, ok)
	}
	if room.Seats[0].State != impl.SeatConfirmed {
		t.Fatalf("seat state = %q, want confirmed", room.Seats[0].State)
	}
}

func TestConfirmedSeatSurvivesSweep(t *testing.T) {
	g := impl.NewMatchRoomSeatGuard(impl.SeatGuardConfig{MaxRooms: 2, MaxSeatsPerRoom: 2, ConfirmWindowTicks: 3})
	reserveSeat(t, g, "room-1", "p1", "match-1")
	reserveSeat(t, g, "room-1", "p2", "match-1")
	confirmSeat(t, g, "room-1", "p1")
	confirmSeat(t, g, "room-1", "p2")
	if err := g.SetTick(100); err != nil {
		t.Fatalf("SetTick(100) failed: %v", err)
	}
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("sweep count = %d, want 0 for confirmed seats", got)
	}
	room, ok := g.RoomState("room-1")
	if !ok || room.State != impl.RoomReady || room.ConfirmedCount != 2 {
		t.Fatalf("room after sweep = %+v, %v; want ready with two confirmed seats", room, ok)
	}
}

func TestSnapshotRestoreKeepsSeats(t *testing.T) {
	g := newSeatGuard()
	reserveSeat(t, g, "room-1", "p1", "match-1")
	reserveSeat(t, g, "room-1", "p2", "match-1")
	reserveSeat(t, g, "room-1", "p3", "match-1")
	confirmSeat(t, g, "room-1", "p1")
	if _, err := g.DeclineSeat("room-1", "p2"); err != nil {
		t.Fatalf("DeclineSeat(p2) failed: %v", err)
	}
	if err := g.SetTick(2); err != nil {
		t.Fatalf("SetTick(2) failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSeatGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Tick(); got != 2 {
		t.Fatalf("restored tick = %d, want 2", got)
	}
	room, ok := restored.RoomState("room-1")
	if !ok || len(room.Seats) != 3 || room.ConfirmedCount != 1 {
		t.Fatalf("restored room = %+v, %v; want three seats with one confirmed", room, ok)
	}
	if seat, ok := restored.SeatOf("room-1", "p2"); !ok || seat.State != impl.SeatDeclined {
		t.Fatalf("restored p2 seat = %+v, %v; want declined", seat, ok)
	}
	confirmSeat(t, restored, "room-1", "p3")
	if room, _ := restored.RoomState("room-1"); room.ConfirmedCount != 2 || room.State != impl.RoomFilling {
		t.Fatalf("restored room after confirm = %+v, want filling with two confirmed seats", room)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.SeatOf("room-1", "p1"); !ok {
		t.Fatalf("seat lost after bad restore, want kept")
	}
}

func TestRoomSeatListing(t *testing.T) {
	g := newSeatGuard()
	reserveSeat(t, g, "room-1", "p2", "match-1")
	reserveSeat(t, g, "room-1", "p1", "match-1")
	reserveSeat(t, g, "room-1", "p3", "match-1")
	if _, err := g.DeclineSeat("room-1", "p2"); err != nil {
		t.Fatalf("DeclineSeat(p2) failed: %v", err)
	}
	room, ok := g.RoomState("room-1")
	if !ok {
		t.Fatalf("RoomState(room-1) not found")
	}
	if len(room.Seats) != 3 {
		t.Fatalf("seats = %d, want 3", len(room.Seats))
	}
	wantPlayers := []string{"p1", "p2", "p3"}
	wantStates := []string{impl.SeatReserved, impl.SeatDeclined, impl.SeatReserved}
	for i, seat := range room.Seats {
		if seat.PlayerID != wantPlayers[i] || seat.State != wantStates[i] {
			t.Fatalf("seat %d = %+v, want %q %q", i, seat, wantPlayers[i], wantStates[i])
		}
	}
	if room.ConfirmedCount != 0 || room.State != impl.RoomFilling {
		t.Fatalf("room = %+v, want filling without confirmations", room)
	}
}
