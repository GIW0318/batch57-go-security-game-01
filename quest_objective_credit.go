package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidQuest      = errors.New("invalid quest")
	ErrQuestExists       = errors.New("quest already exists")
	ErrQuestNotFound     = errors.New("quest not found")
	ErrQuestSubmitted    = errors.New("quest already submitted")
	ErrQuestLimit        = errors.New("quest limit reached")
	ErrInvalidObjective  = errors.New("invalid objective")
	ErrObjectiveExists   = errors.New("objective already exists")
	ErrObjectiveNotFound = errors.New("objective not found")
	ErrObjectiveLimit    = errors.New("objective limit reached")
	ErrInvalidCredit     = errors.New("invalid credit event")
	ErrAmountRange       = errors.New("credit amount out of range")
	ErrBadSnapshot       = errors.New("malformed credit snapshot")
)

const (
	ObjectiveActive = "active"
	ObjectiveCapped = "capped"
	ObjectiveFrozen = "frozen"
)

const (
	QuestOpen      = "open"
	QuestSubmitted = "submitted"
)

const (
	CreditApplied        = "applied"
	CreditDuplicate      = "duplicate"
	CreditFrozen         = "frozen"
	CreditFull           = "full"
	CreditOutOfOrder     = "out_of_order"
	CreditQuestSubmitted = "quest_submitted"
)

type CreditConfig struct {
	MaxQuests             int
	MaxObjectivesPerQuest int
	MaxAmountPerEvent     int64
}

type ObjectiveState struct {
	ID          string
	QuestID     string
	Cap         int64
	Count       int64
	State       string
	FrozenFrame uint64
	LastFrame   uint64
}

type CreditResult struct {
	ObjectiveID string
	EventID     string
	Applied     int64
	Discarded   int64
	Accepted    bool
	Code        string
}

type QuestProgress struct {
	QuestID    string
	State      string
	Objectives []ObjectiveState
}

type questRecord struct {
	id    string
	state string
}

type objectiveRecord struct {
	state ObjectiveState
	dup   map[string]CreditResult
}

type QuestObjectiveCredit struct {
	cfg        CreditConfig
	mu         sync.Mutex
	quests     map[string]*questRecord
	objectives map[string]*objectiveRecord
	order      map[string][]string
}

func NewQuestObjectiveCredit(cfg CreditConfig) *QuestObjectiveCredit {
	return &QuestObjectiveCredit{
		cfg:        cfg,
		quests:     make(map[string]*questRecord),
		objectives: make(map[string]*objectiveRecord),
		order:      make(map[string][]string),
	}
}

func (q *QuestObjectiveCredit) Config() CreditConfig {
	return q.cfg
}

func (q *QuestObjectiveCredit) RegisterQuest(questID string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	questID = strings.TrimSpace(questID)
	if questID == "" {
		return ErrInvalidQuest
	}
	if _, ok := q.quests[questID]; ok {
		return ErrQuestExists
	}
	if len(q.quests) >= q.cfg.MaxQuests {
		return ErrQuestLimit
	}
	q.quests[questID] = &questRecord{id: questID, state: QuestOpen}
	return nil
}

func (q *QuestObjectiveCredit) RegisterObjective(objectiveID, questID string, cap int64) (ObjectiveState, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.registerObjectiveLocked(objectiveID, questID, cap)
}

func (q *QuestObjectiveCredit) registerObjectiveLocked(objectiveID, questID string, cap int64) (ObjectiveState, error) {
	objectiveID = strings.TrimSpace(objectiveID)
	questID = strings.TrimSpace(questID)
	if objectiveID == "" || cap <= 0 {
		return ObjectiveState{}, ErrInvalidObjective
	}
	quest := q.quests[questID]
	if quest == nil {
		return ObjectiveState{}, ErrQuestNotFound
	}
	if quest.state == QuestSubmitted {
		return ObjectiveState{}, ErrQuestSubmitted
	}
	if _, ok := q.objectives[objectiveID]; ok {
		return ObjectiveState{}, ErrObjectiveExists
	}
	if len(q.order[questID]) >= q.cfg.MaxObjectivesPerQuest {
		return ObjectiveState{}, ErrObjectiveLimit
	}
	state := ObjectiveState{
		ID:      objectiveID,
		QuestID: questID,
		Cap:     cap,
		State:   ObjectiveActive,
	}
	q.objectives[objectiveID] = &objectiveRecord{state: state, dup: make(map[string]CreditResult)}
	q.order[questID] = append(q.order[questID], objectiveID)
	return state, nil
}

func (q *QuestObjectiveCredit) ReplaceObjective(questID, oldObjectiveID, newObjectiveID string, cap int64) (ObjectiveState, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	questID = strings.TrimSpace(questID)
	oldObjectiveID = strings.TrimSpace(oldObjectiveID)
	newObjectiveID = strings.TrimSpace(newObjectiveID)
	quest := q.quests[questID]
	if quest == nil {
		return ObjectiveState{}, ErrQuestNotFound
	}
	if quest.state == QuestSubmitted {
		return ObjectiveState{}, ErrQuestSubmitted
	}
	old := q.objectives[oldObjectiveID]
	if old == nil || old.state.QuestID != questID {
		return ObjectiveState{}, ErrObjectiveNotFound
	}
	if newObjectiveID == "" || cap <= 0 {
		return ObjectiveState{}, ErrInvalidObjective
	}
	if _, ok := q.objectives[newObjectiveID]; ok {
		return ObjectiveState{}, ErrObjectiveExists
	}
	if len(q.order[questID]) >= q.cfg.MaxObjectivesPerQuest {
		return ObjectiveState{}, ErrObjectiveLimit
	}
	old.state.State = ObjectiveFrozen
	state := ObjectiveState{
		ID:      newObjectiveID,
		QuestID: questID,
		Cap:     cap,
		State:   ObjectiveActive,
	}
	q.objectives[newObjectiveID] = &objectiveRecord{state: state, dup: make(map[string]CreditResult)}
	q.order[questID] = append(q.order[questID], newObjectiveID)
	return state, nil
}

func (q *QuestObjectiveCredit) FreezeObjective(objectiveID string, frame uint64) (ObjectiveState, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec := q.objectives[strings.TrimSpace(objectiveID)]
	if rec == nil {
		return ObjectiveState{}, ErrObjectiveNotFound
	}
	if rec.state.State == ObjectiveFrozen {
		return rec.state, nil
	}
	rec.state.State = ObjectiveFrozen
	rec.state.FrozenFrame = frame
	return rec.state, nil
}

func (q *QuestObjectiveCredit) Credit(eventID string, frame uint64, objectiveIDs []string, amount int64) ([]CreditResult, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	eventID = strings.TrimSpace(eventID)
	if eventID == "" || len(objectiveIDs) == 0 {
		return nil, ErrInvalidCredit
	}
	if amount <= 0 || amount > q.cfg.MaxAmountPerEvent {
		return nil, ErrAmountRange
	}
	seen := make(map[string]bool, len(objectiveIDs))
	targets := make([]string, 0, len(objectiveIDs))
	for _, objectiveID := range objectiveIDs {
		objectiveID = strings.TrimSpace(objectiveID)
		if objectiveID == "" || seen[objectiveID] {
			return nil, ErrInvalidCredit
		}
		seen[objectiveID] = true
		if q.objectives[objectiveID] == nil {
			return nil, ErrObjectiveNotFound
		}
		targets = append(targets, objectiveID)
	}
	results := make([]CreditResult, 0, len(targets))
	for _, objectiveID := range targets {
		rec := q.objectives[objectiveID]
		key := eventID + "|" + objectiveID
		if result, ok := rec.dup[key]; ok {
			results = append(results, result)
			continue
		}
		result := CreditResult{ObjectiveID: objectiveID, EventID: eventID}
		quest := q.quests[rec.state.QuestID]
		switch {
		case quest != nil && quest.state == QuestSubmitted:
			result.Code = CreditQuestSubmitted
			result.Discarded = amount
		case rec.state.State == ObjectiveFrozen:
			result.Code = CreditFrozen
			result.Discarded = amount
		case frame < rec.state.LastFrame:
			result.Code = CreditOutOfOrder
			result.Discarded = amount
		case rec.state.Count >= rec.state.Cap:
			result.Code = CreditFull
			result.Discarded = amount
		default:
			remaining := rec.state.Cap - rec.state.Count
			applied := amount
			if applied > remaining {
				applied = remaining
			}
			rec.state.Count += applied
			rec.state.LastFrame = frame
			if rec.state.Count >= rec.state.Cap {
				rec.state.State = ObjectiveCapped
			}
			result.Applied = applied
			result.Discarded = amount - applied
			result.Accepted = true
			result.Code = CreditApplied
		}
		rec.dup[key] = result
		results = append(results, result)
	}
	return results, nil
}

func (q *QuestObjectiveCredit) DedupeKey(eventID, objectiveID string) string {
	return strings.TrimSpace(eventID) + "|" + strings.TrimSpace(objectiveID)
}

func (q *QuestObjectiveCredit) CapOf(objectiveID string) (int64, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec := q.objectives[strings.TrimSpace(objectiveID)]
	if rec == nil {
		return 0, false
	}
	return rec.state.Cap, true
}

func (q *QuestObjectiveCredit) ProgressOf(objectiveID string) (ObjectiveState, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec := q.objectives[strings.TrimSpace(objectiveID)]
	if rec == nil {
		return ObjectiveState{}, false
	}
	return rec.state, true
}

func (q *QuestObjectiveCredit) ObjectivesOf(questID string) []ObjectiveState {
	q.mu.Lock()
	defer q.mu.Unlock()
	ids := append([]string(nil), q.order[strings.TrimSpace(questID)]...)
	sort.Strings(ids)
	out := make([]ObjectiveState, 0, len(ids))
	for _, id := range ids {
		out = append(out, q.objectives[id].state)
	}
	return out
}

func (q *QuestObjectiveCredit) SubmitQuest(questID string) (QuestProgress, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	questID = strings.TrimSpace(questID)
	quest := q.quests[questID]
	if quest == nil {
		return QuestProgress{}, ErrQuestNotFound
	}
	quest.state = QuestSubmitted
	return q.progressLocked(questID), nil
}

func (q *QuestObjectiveCredit) progressLocked(questID string) QuestProgress {
	ids := append([]string(nil), q.order[questID]...)
	sort.Strings(ids)
	progress := QuestProgress{QuestID: questID, State: q.quests[questID].state, Objectives: make([]ObjectiveState, 0, len(ids))}
	for _, id := range ids {
		progress.Objectives = append(progress.Objectives, q.objectives[id].state)
	}
	return progress
}

type questSnapshot struct {
	ID    string
	State string
}

type creditSnapshot struct {
	Config     CreditConfig
	Quests     []questSnapshot
	Objectives []ObjectiveState
	Dup        map[string]CreditResult
}

func (q *QuestObjectiveCredit) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	snap := creditSnapshot{Config: q.cfg, Dup: make(map[string]CreditResult)}
	for _, quest := range q.quests {
		snap.Quests = append(snap.Quests, questSnapshot{ID: quest.id, State: quest.state})
	}
	sort.Slice(snap.Quests, func(i, j int) bool { return snap.Quests[i].ID < snap.Quests[j].ID })
	for id, rec := range q.objectives {
		snap.Objectives = append(snap.Objectives, rec.state)
		for key, result := range rec.dup {
			snap.Dup[id+"#"+key] = result
		}
	}
	sort.Slice(snap.Objectives, func(i, j int) bool { return snap.Objectives[i].ID < snap.Objectives[j].ID })
	return json.Marshal(snap)
}

func (q *QuestObjectiveCredit) Restore(data []byte) error {
	var snap creditSnapshot
	if len(data) == 0 || json.Unmarshal(data, &snap) != nil {
		return ErrBadSnapshot
	}
	quests := make(map[string]*questRecord)
	for _, quest := range snap.Quests {
		if quest.ID == "" || (quest.State != QuestOpen && quest.State != QuestSubmitted) {
			return ErrBadSnapshot
		}
		if _, ok := quests[quest.ID]; ok {
			return ErrBadSnapshot
		}
		quests[quest.ID] = &questRecord{id: quest.ID, state: quest.State}
	}
	objectives := make(map[string]*objectiveRecord)
	order := make(map[string][]string)
	for _, state := range snap.Objectives {
		if state.ID == "" || state.Cap <= 0 || state.Count < 0 || state.Count > state.Cap {
			return ErrBadSnapshot
		}
		if state.State != ObjectiveActive && state.State != ObjectiveCapped && state.State != ObjectiveFrozen {
			return ErrBadSnapshot
		}
		if quests[state.QuestID] == nil {
			return ErrBadSnapshot
		}
		if _, ok := objectives[state.ID]; ok {
			return ErrBadSnapshot
		}
		objectives[state.ID] = &objectiveRecord{state: state, dup: make(map[string]CreditResult)}
		order[state.QuestID] = append(order[state.QuestID], state.ID)
	}
	for key, result := range snap.Dup {
		parts := strings.SplitN(key, "#", 2)
		if len(parts) != 2 {
			return ErrBadSnapshot
		}
		rec := objectives[parts[0]]
		if rec == nil {
			return ErrBadSnapshot
		}
		rec.dup[parts[1]] = result
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cfg = snap.Config
	q.quests = quests
	q.objectives = objectives
	q.order = order
	return nil
}
