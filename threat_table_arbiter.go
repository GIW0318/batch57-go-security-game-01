package task

import (
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidEnemy   = errors.New("invalid enemy")
	ErrEnemyExists    = errors.New("enemy already present")
	ErrEnemyNotFound  = errors.New("enemy not found")
	ErrEnemyLimit     = errors.New("enemy limit reached")
	ErrInvalidPlayer  = errors.New("invalid player")
	ErrPlayerNotFound = errors.New("player not in threat table")
	ErrPlayerDead     = errors.New("player already dead")
	ErrPlayerLimit    = errors.New("player limit reached")
	ErrInvalidAmount  = errors.New("invalid threat amount")
	ErrInvalidTicks   = errors.New("invalid tick count")
	ErrTauntActive    = errors.New("taunt already active")
	ErrTauntDuration  = errors.New("taunt duration outside range")
	ErrBadSnapshot    = errors.New("malformed threat snapshot")
)

// Target selection reasons.
const (
	TargetReasonInitial      = "initial"
	TargetReasonCurrent      = "current"
	TargetReasonKept         = "kept"
	TargetReasonExceeded     = "threat_exceeded"
	TargetReasonWithin       = "within_threshold"
	TargetReasonTauntApplied = "taunt_applied"
	TargetReasonTauntLocked  = "taunt_locked"
	TargetReasonTauntExpired = "taunt_expired"
	TargetReasonTargetDead   = "target_dead"
)

// ThreatConfig carries the switch threshold and the hard limits.
type ThreatConfig struct {
	SwitchPercent      int
	MaxPlayersPerEnemy int
	MaxEnemies         int
	MaxTauntTicks      int
	MaxThreatPerPlayer int64
}

// EnemyState is the summary of one enemy and its current target.
type EnemyState struct {
	ID          string
	PlayerCount int
	TargetID    string
	Tick        int
}

// ThreatRecord is the accumulated threat of one player against one enemy.
type ThreatRecord struct {
	EnemyID  string
	PlayerID string
	Threat   int64
	Dead     bool
}

// TauntState is the forced-target window of one enemy.
type TauntState struct {
	EnemyID     string
	PlayerID    string
	StartTick   int
	ExpiresTick int
	Active      bool
}

// TargetChoice is the effective target together with the reason it holds.
type TargetChoice struct {
	EnemyID  string
	PlayerID string
	Reason   string
	Tick     int
}

// TargetChange is one recorded target transition.
type TargetChange struct {
	EnemyID string
	From    string
	To      string
	Reason  string
	Tick    int
}

const (
	snapshotMagic   = "gsb/batch57-go-game-dev-20/threat-table-arbiter"
	snapshotVersion = 1
)

// playerState is the mutable per-player record inside one enemy table.
type playerState struct {
	playerID string
	threat   int64
	dead     bool
}

// tauntWindow is the forced-target window of one enemy.
type tauntWindow struct {
	playerID    string
	startTick   int
	expiresTick int
	active      bool
}

// enemyTable owns one enemy's players, current target, taunt window and
// ordered transition history.
type enemyTable struct {
	id          string
	players     map[string]*playerState
	playerOrder []string
	target      string
	taunt       *tauntWindow
	history     []TargetChange
}

// ThreatTableArbiter owns per-enemy threat tables, taunt windows and target
// transitions driven by an explicit tick counter.
type ThreatTableArbiter struct {
	cfg        ThreatConfig
	mu         sync.Mutex
	tick       int
	enemies    map[string]*enemyTable
	enemyOrder []string
}

// NewThreatTableArbiter builds an empty arbiter with the given limits.
func NewThreatTableArbiter(cfg ThreatConfig) *ThreatTableArbiter {
	return &ThreatTableArbiter{
		cfg:     cfg,
		enemies: make(map[string]*enemyTable),
	}
}

// Config returns the limits the arbiter was built with.
func (a *ThreatTableArbiter) Config() ThreatConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func isBlankIdentifier(id string) bool {
	return strings.TrimSpace(id) == ""
}

// topLivingLocked returns the living player with the highest accumulated
// threat. Ties are resolved by ascending player ID so repeated queries and
// replays always agree. The caller must hold a.mu.
func (e *enemyTable) topLivingLocked() string {
	topID := ""
	topThreat := int64(0)
	found := false
	for _, playerID := range e.playerOrder {
		player := e.players[playerID]
		if player.dead {
			continue
		}
		if !found || player.threat > topThreat ||
			(player.threat == topThreat && playerID < topID) {
			topID = playerID
			topThreat = player.threat
			found = true
		}
	}
	return topID
}

// reachesSwitchThreshold reports whether challenger threat reaches at least
// percent percent of the current target's threat:
// challenger*100 >= current*percent. The products are evaluated with big
// integers so large configured limits cannot overflow.
func reachesSwitchThreshold(challengerThreat, currentThreat int64, percent int) bool {
	left := new(big.Int).Mul(big.NewInt(challengerThreat), big.NewInt(100))
	right := new(big.Int).Mul(big.NewInt(currentThreat), big.NewInt(int64(percent)))
	return left.Cmp(right) >= 0
}

// AddEnemy registers one enemy.
func (a *ThreatTableArbiter) AddEnemy(enemyID string) (EnemyState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlankIdentifier(enemyID) {
		return EnemyState{}, ErrInvalidEnemy
	}
	if _, exists := a.enemies[enemyID]; exists {
		return EnemyState{}, ErrEnemyExists
	}
	if len(a.enemies) >= a.cfg.MaxEnemies {
		return EnemyState{}, ErrEnemyLimit
	}

	a.enemies[enemyID] = &enemyTable{
		id:      enemyID,
		players: make(map[string]*playerState),
		history: make([]TargetChange, 0),
	}
	a.enemyOrder = append(a.enemyOrder, enemyID)

	return EnemyState{
		ID:          enemyID,
		PlayerCount: 0,
		TargetID:    "",
		Tick:        a.tick,
	}, nil
}

// AddThreat accumulates threat of one player against one enemy.
func (a *ThreatTableArbiter) AddThreat(enemyID, playerID string, amount int64) (ThreatRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlankIdentifier(playerID) {
		return ThreatRecord{}, ErrInvalidPlayer
	}
	if amount <= 0 {
		return ThreatRecord{}, ErrInvalidAmount
	}
	enemy, ok := a.enemies[enemyID]
	if !ok {
		return ThreatRecord{}, ErrEnemyNotFound
	}

	player, exists := enemy.players[playerID]
	if exists {
		if player.dead {
			return ThreatRecord{}, ErrPlayerDead
		}
	} else {
		if len(enemy.players) >= a.cfg.MaxPlayersPerEnemy {
			return ThreatRecord{}, ErrPlayerLimit
		}
		player = &playerState{playerID: playerID}
		enemy.players[playerID] = player
		enemy.playerOrder = append(enemy.playerOrder, playerID)
	}

	player.threat += amount
	if player.threat > a.cfg.MaxThreatPerPlayer {
		player.threat = a.cfg.MaxThreatPerPlayer
	}

	return ThreatRecord{
		EnemyID:  enemyID,
		PlayerID: playerID,
		Threat:   player.threat,
		Dead:     false,
	}, nil
}

// Taunt forces the target of one enemy for a fixed number of ticks.
func (a *ThreatTableArbiter) Taunt(enemyID, playerID string, durationTicks int) (TauntState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlankIdentifier(playerID) {
		return TauntState{}, ErrInvalidPlayer
	}
	enemy, ok := a.enemies[enemyID]
	if !ok {
		return TauntState{}, ErrEnemyNotFound
	}
	player, ok := enemy.players[playerID]
	if !ok {
		return TauntState{}, ErrPlayerNotFound
	}
	if player.dead {
		return TauntState{}, ErrPlayerDead
	}
	if durationTicks < 1 || durationTicks > a.cfg.MaxTauntTicks {
		return TauntState{}, ErrTauntDuration
	}
	if enemy.taunt != nil && enemy.taunt.active {
		return TauntState{}, ErrTauntActive
	}

	startTick := a.tick
	expiresTick := startTick + durationTicks
	enemy.taunt = &tauntWindow{
		playerID:    playerID,
		startTick:   startTick,
		expiresTick: expiresTick,
		active:      true,
	}

	from := enemy.target
	enemy.target = playerID
	enemy.history = append(enemy.history, TargetChange{
		EnemyID: enemyID,
		From:    from,
		To:      playerID,
		Reason:  TargetReasonTauntApplied,
		Tick:    a.tick,
	})

	return TauntState{
		EnemyID:     enemyID,
		PlayerID:    playerID,
		StartTick:   startTick,
		ExpiresTick: expiresTick,
		Active:      true,
	}, nil
}

// AdvanceTick moves the tick counter one tick at a time and expires finished
// taunt windows at their own expiry tick. Every expiry reselects the top
// living threat exactly once and is returned as a TargetChange.
func (a *ThreatTableArbiter) AdvanceTick(ticks int) ([]TargetChange, error) {
	if ticks < 0 {
		return nil, ErrInvalidTicks
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	changes := make([]TargetChange, 0)
	for step := 0; step < ticks; step++ {
		a.tick++
		for _, enemyID := range a.enemyOrder {
			enemy := a.enemies[enemyID]
			if change, ok := expireTauntDueLocked(enemy, a.tick); ok {
				changes = append(changes, change)
			}
		}
	}
	return changes, nil
}

// expireTauntDueLocked closes a taunt window whose expiry tick has been
// reached and reselects the highest living threat once. The caller holds
// a.mu.
func expireTauntDueLocked(enemy *enemyTable, tick int) (TargetChange, bool) {
	window := enemy.taunt
	if window == nil || !window.active || tick < window.expiresTick {
		return TargetChange{}, false
	}

	window.active = false
	to := enemy.topLivingLocked()
	from := enemy.target
	enemy.target = to

	change := TargetChange{
		EnemyID: enemy.id,
		From:    from,
		To:      to,
		Reason:  TargetReasonTauntExpired,
		Tick:    tick,
	}
	enemy.history = append(enemy.history, change)
	return change, true
}

// TopTarget returns the effective target of one enemy.
func (a *ThreatTableArbiter) TopTarget(enemyID string) (TargetChoice, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	enemy, ok := a.enemies[enemyID]
	if !ok {
		return TargetChoice{}, false
	}
	if window := enemy.taunt; window != nil && window.active {
		return TargetChoice{
			EnemyID:  enemyID,
			PlayerID: window.playerID,
			Reason:   TargetReasonTauntLocked,
			Tick:     a.tick,
		}, true
	}
	if enemy.target == "" {
		return TargetChoice{}, false
	}
	return TargetChoice{
		EnemyID:  enemyID,
		PlayerID: enemy.target,
		Reason:   TargetReasonCurrent,
		Tick:     a.tick,
	}, true
}

// SwitchIfOver re-evaluates the target against the switch threshold.
func (a *ThreatTableArbiter) SwitchIfOver(enemyID string) (TargetChoice, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	enemy, ok := a.enemies[enemyID]
	if !ok {
		return TargetChoice{}, ErrEnemyNotFound
	}

	// An active taunt locks the target to the taunter: no threshold
	// comparison and no history record while the window is in force.
	if window := enemy.taunt; window != nil && window.active {
		return TargetChoice{
			EnemyID:  enemyID,
			PlayerID: window.playerID,
			Reason:   TargetReasonTauntLocked,
			Tick:     a.tick,
		}, nil
	}

	topID := enemy.topLivingLocked()
	if topID == "" {
		return TargetChoice{EnemyID: enemyID, Tick: a.tick}, ErrPlayerNotFound
	}

	current, targetKnown := enemy.players[enemy.target]
	if enemy.target == "" || !targetKnown || current.dead {
		from := enemy.target
		enemy.target = topID
		enemy.history = append(enemy.history, TargetChange{
			EnemyID: enemyID,
			From:    from,
			To:      topID,
			Reason:  TargetReasonInitial,
			Tick:    a.tick,
		})
		return TargetChoice{
			EnemyID:  enemyID,
			PlayerID: topID,
			Reason:   TargetReasonInitial,
			Tick:     a.tick,
		}, nil
	}

	if topID == enemy.target {
		return TargetChoice{
			EnemyID:  enemyID,
			PlayerID: enemy.target,
			Reason:   TargetReasonKept,
			Tick:     a.tick,
		}, nil
	}

	if reachesSwitchThreshold(enemy.players[topID].threat, current.threat, a.cfg.SwitchPercent) {
		from := enemy.target
		enemy.target = topID
		enemy.history = append(enemy.history, TargetChange{
			EnemyID: enemyID,
			From:    from,
			To:      topID,
			Reason:  TargetReasonExceeded,
			Tick:    a.tick,
		})
		return TargetChoice{
			EnemyID:  enemyID,
			PlayerID: topID,
			Reason:   TargetReasonExceeded,
			Tick:     a.tick,
		}, nil
	}

	return TargetChoice{
		EnemyID:  enemyID,
		PlayerID: enemy.target,
		Reason:   TargetReasonWithin,
		Tick:     a.tick,
	}, nil
}

// ClearOnDeath zeroes the threat of a dead player, marks the record dead and
// clears the target when the deceased player was holding it.
func (a *ThreatTableArbiter) ClearOnDeath(enemyID, playerID string) (ThreatRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlankIdentifier(playerID) {
		return ThreatRecord{}, ErrInvalidPlayer
	}
	enemy, ok := a.enemies[enemyID]
	if !ok {
		return ThreatRecord{}, ErrEnemyNotFound
	}
	player, ok := enemy.players[playerID]
	if !ok {
		return ThreatRecord{}, ErrPlayerNotFound
	}
	if player.dead {
		return ThreatRecord{}, ErrPlayerDead
	}

	player.dead = true
	player.threat = 0

	// The taunter's death invalidates the forced window immediately so the
	// dead player never keeps target priority.
	if window := enemy.taunt; window != nil && window.active && window.playerID == playerID {
		window.active = false
	}

	if enemy.target == playerID {
		enemy.target = ""
		enemy.history = append(enemy.history, TargetChange{
			EnemyID: enemyID,
			From:    playerID,
			To:      "",
			Reason:  TargetReasonTargetDead,
			Tick:    a.tick,
		})
	}

	return ThreatRecord{
		EnemyID:  enemyID,
		PlayerID: playerID,
		Threat:   0,
		Dead:     true,
	}, nil
}

// ThreatOf returns the threat record of one player, including dead records.
func (a *ThreatTableArbiter) ThreatOf(enemyID, playerID string) (ThreatRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	enemy, ok := a.enemies[enemyID]
	if !ok {
		return ThreatRecord{}, false
	}
	player, ok := enemy.players[playerID]
	if !ok {
		return ThreatRecord{}, false
	}
	return ThreatRecord{
		EnemyID:  enemyID,
		PlayerID: playerID,
		Threat:   player.threat,
		Dead:     player.dead,
	}, true
}

// ThreatTable lists the living players of one enemy by descending threat;
// equal threats are ordered by ascending player ID.
func (a *ThreatTableArbiter) ThreatTable(enemyID string) []ThreatRecord {
	a.mu.Lock()
	defer a.mu.Unlock()

	enemy, ok := a.enemies[enemyID]
	if !ok {
		return []ThreatRecord{}
	}

	records := make([]ThreatRecord, 0, len(enemy.players))
	for _, playerID := range enemy.playerOrder {
		player := enemy.players[playerID]
		if player.dead {
			continue
		}
		records = append(records, ThreatRecord{
			EnemyID:  enemyID,
			PlayerID: playerID,
			Threat:   player.threat,
			Dead:     false,
		})
	}

	sort.SliceStable(records, func(i, j int) bool {
		if records[i].Threat != records[j].Threat {
			return records[i].Threat > records[j].Threat
		}
		return records[i].PlayerID < records[j].PlayerID
	})
	return records
}

// TauntOf returns the taunt window of one enemy, including expired windows.
func (a *ThreatTableArbiter) TauntOf(enemyID string) (TauntState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	enemy, ok := a.enemies[enemyID]
	if !ok || enemy.taunt == nil {
		return TauntState{}, false
	}
	window := enemy.taunt
	return TauntState{
		EnemyID:     enemyID,
		PlayerID:    window.playerID,
		StartTick:   window.startTick,
		ExpiresTick: window.expiresTick,
		Active:      window.active,
	}, true
}

// TargetHistory lists the recorded target transitions of one enemy in
// tick/occurrence order.
func (a *ThreatTableArbiter) TargetHistory(enemyID string) []TargetChange {
	a.mu.Lock()
	defer a.mu.Unlock()

	enemy, ok := a.enemies[enemyID]
	if !ok {
		return []TargetChange{}
	}
	history := make([]TargetChange, len(enemy.history))
	copy(history, enemy.history)
	return history
}

// CurrentTick returns the current tick of the arbiter.
func (a *ThreatTableArbiter) CurrentTick() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tick
}

// snapshotFile is the versioned, self-describing wire format of an arbiter.
type snapshotFile struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	Tick    int             `json:"tick"`
	Config  ThreatConfig    `json:"config"`
	Enemies []snapshotEnemy `json:"enemies"`
}

type snapshotEnemy struct {
	ID      string           `json:"id"`
	Target  string           `json:"target"`
	Players []snapshotPlayer `json:"players"`
	Taunt   *snapshotTaunt   `json:"taunt,omitempty"`
	History []TargetChange   `json:"history"`
}

type snapshotPlayer struct {
	PlayerID string `json:"player_id"`
	Threat   int64  `json:"threat"`
	Dead     bool   `json:"dead"`
}

type snapshotTaunt struct {
	PlayerID    string `json:"player_id"`
	StartTick   int    `json:"start_tick"`
	ExpiresTick int    `json:"expires_tick"`
	Active      bool   `json:"active"`
}

type snapshotState struct {
	cfg        ThreatConfig
	tick       int
	enemies    map[string]*enemyTable
	enemyOrder []string
}

// Snapshot exports enemies, threat values, current targets, taunt windows,
// transition history, the tick counter and the configured limits.
func (a *ThreatTableArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	file := snapshotFile{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Tick:    a.tick,
		Config:  a.cfg,
		Enemies: make([]snapshotEnemy, 0, len(a.enemyOrder)),
	}

	for _, enemyID := range a.enemyOrder {
		enemy := a.enemies[enemyID]
		enemySnap := snapshotEnemy{
			ID:      enemy.id,
			Target:  enemy.target,
			Players: make([]snapshotPlayer, 0, len(enemy.playerOrder)),
			History: append([]TargetChange(nil), enemy.history...),
		}
		for _, playerID := range enemy.playerOrder {
			player := enemy.players[playerID]
			enemySnap.Players = append(enemySnap.Players, snapshotPlayer{
				PlayerID: player.playerID,
				Threat:   player.threat,
				Dead:     player.dead,
			})
		}
		if enemy.taunt != nil {
			enemySnap.Taunt = &snapshotTaunt{
				PlayerID:    enemy.taunt.playerID,
				StartTick:   enemy.taunt.startTick,
				ExpiresTick: enemy.taunt.expiresTick,
				Active:      enemy.taunt.active,
			}
		}
		file.Enemies = append(file.Enemies, enemySnap)
	}

	return json.Marshal(file)
}

// Restore validates a snapshot and atomically replaces the arbiter state.
// Any validation failure returns ErrBadSnapshot and leaves the receiver
// untouched.
func (a *ThreatTableArbiter) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	a.cfg = state.cfg
	a.tick = state.tick
	a.enemies = state.enemies
	a.enemyOrder = state.enemyOrder
	a.mu.Unlock()
	return nil
}

// decodeSnapshot parses and fully validates a snapshot into fresh state. It
// never touches the receiving arbiter.
func decodeSnapshot(data []byte) (*snapshotState, error) {
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file.Magic != snapshotMagic || file.Version != snapshotVersion {
		return nil, errors.New("threat snapshot magic or version mismatch")
	}
	if file.Tick < 0 {
		return nil, errors.New("threat snapshot tick out of range")
	}
	if file.Config.MaxEnemies > 0 && len(file.Enemies) > file.Config.MaxEnemies {
		return nil, errors.New("threat snapshot enemy limit exceeded")
	}

	state := &snapshotState{
		cfg:        file.Config,
		tick:       file.Tick,
		enemies:    make(map[string]*enemyTable),
		enemyOrder: make([]string, 0, len(file.Enemies)),
	}
	seenEnemies := make(map[string]struct{}, len(file.Enemies))

	for _, enemySnap := range file.Enemies {
		if isBlankIdentifier(enemySnap.ID) {
			return nil, errors.New("threat snapshot contains blank enemy")
		}
		if _, duplicate := seenEnemies[enemySnap.ID]; duplicate {
			return nil, errors.New("threat snapshot contains duplicate enemy")
		}
		seenEnemies[enemySnap.ID] = struct{}{}

		enemy := &enemyTable{
			id:      enemySnap.ID,
			players: make(map[string]*playerState),
			history: make([]TargetChange, 0, len(enemySnap.History)),
		}
		seenPlayers := make(map[string]struct{}, len(enemySnap.Players))

		for _, playerSnap := range enemySnap.Players {
			if isBlankIdentifier(playerSnap.PlayerID) {
				return nil, errors.New("threat snapshot contains blank player")
			}
			if _, duplicate := seenPlayers[playerSnap.PlayerID]; duplicate {
				return nil, errors.New("threat snapshot contains duplicate player")
			}
			seenPlayers[playerSnap.PlayerID] = struct{}{}
			if playerSnap.Threat < 0 {
				return nil, errors.New("threat snapshot negative threat")
			}
			if file.Config.MaxThreatPerPlayer > 0 && playerSnap.Threat > file.Config.MaxThreatPerPlayer {
				return nil, errors.New("threat snapshot threat above configured limit")
			}
			enemy.players[playerSnap.PlayerID] = &playerState{
				playerID: playerSnap.PlayerID,
				threat:   playerSnap.Threat,
				dead:     playerSnap.Dead,
			}
			enemy.playerOrder = append(enemy.playerOrder, playerSnap.PlayerID)
		}
		if file.Config.MaxPlayersPerEnemy > 0 && len(enemy.playerOrder) > file.Config.MaxPlayersPerEnemy {
			return nil, errors.New("threat snapshot player limit exceeded")
		}

		if enemySnap.Target != "" {
			target, ok := enemy.players[enemySnap.Target]
			if !ok || target.dead {
				return nil, errors.New("threat snapshot target reference invalid")
			}
			enemy.target = enemySnap.Target
		}

		if enemySnap.Taunt != nil {
			tauntSnap := enemySnap.Taunt
			taunter, ok := enemy.players[tauntSnap.PlayerID]
			if !ok {
				return nil, errors.New("threat snapshot taunt reference invalid")
			}
			if tauntSnap.StartTick < 0 || tauntSnap.ExpiresTick <= tauntSnap.StartTick {
				return nil, errors.New("threat snapshot taunt window invalid")
			}
			if file.Config.MaxTauntTicks > 0 &&
				tauntSnap.ExpiresTick-tauntSnap.StartTick > file.Config.MaxTauntTicks {
				return nil, errors.New("threat snapshot taunt duration out of range")
			}
			if tauntSnap.Active && (taunter.dead || file.Tick >= tauntSnap.ExpiresTick) {
				return nil, errors.New("threat snapshot active taunt inconsistent with tick")
			}
			enemy.taunt = &tauntWindow{
				playerID:    tauntSnap.PlayerID,
				startTick:   tauntSnap.StartTick,
				expiresTick: tauntSnap.ExpiresTick,
				active:      tauntSnap.Active,
			}
		}

		previousTick := -1
		for _, change := range enemySnap.History {
			if change.EnemyID != enemySnap.ID {
				return nil, errors.New("threat snapshot history enemy mismatch")
			}
			if change.Tick < previousTick {
				return nil, errors.New("threat snapshot history order invalid")
			}
			previousTick = change.Tick
			if !isKnownReason(change.Reason) {
				return nil, errors.New("threat snapshot history reason invalid")
			}
			if change.From != "" {
				if _, ok := enemy.players[change.From]; !ok {
					return nil, errors.New("threat snapshot history from reference invalid")
				}
			}
			if change.To != "" {
				if _, ok := enemy.players[change.To]; !ok {
					return nil, errors.New("threat snapshot history to reference invalid")
				}
			}
			enemy.history = append(enemy.history, change)
		}

		state.enemies[enemySnap.ID] = enemy
		state.enemyOrder = append(state.enemyOrder, enemySnap.ID)
	}

	return state, nil
}

func isKnownReason(reason string) bool {
	switch reason {
	case TargetReasonInitial,
		TargetReasonCurrent,
		TargetReasonKept,
		TargetReasonExceeded,
		TargetReasonWithin,
		TargetReasonTauntApplied,
		TargetReasonTauntLocked,
		TargetReasonTauntExpired,
		TargetReasonTargetDead:
		return true
	default:
		return false
	}
}
