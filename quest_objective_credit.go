package task

import (
	"errors"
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

// Objective states.
const (
	ObjectiveActive = "active"
	ObjectiveCapped = "capped"
	ObjectiveFrozen = "frozen"
)

// Quest states.
const (
	QuestOpen      = "open"
	QuestSubmitted = "submitted"
)

// Credit result codes.
const (
	CreditApplied        = "applied"
	CreditDuplicate      = "duplicate"
	CreditFrozen         = "frozen"
	CreditFull           = "full"
	CreditOutOfOrder     = "out_of_order"
	CreditQuestSubmitted = "quest_submitted"
)

// CreditConfig carries the hard limits of objective crediting.
type CreditConfig struct {
	MaxQuests             int
	MaxObjectivesPerQuest int
	MaxAmountPerEvent     int64
}

// ObjectiveState is one quest objective with its counter and cap.
type ObjectiveState struct {
	ID          string
	QuestID     string
	Cap         int64
	Count       int64
	State       string
	FrozenFrame uint64
	LastFrame   uint64
}

// CreditResult reports how one objective handled one event.
type CreditResult struct {
	ObjectiveID string
	EventID     string
	Applied     int64
	Discarded   int64
	Accepted    bool
	Code        string
}

// QuestProgress is the read-only snapshot returned when a quest is submitted.
type QuestProgress struct {
	QuestID    string
	State      string
	Objectives []ObjectiveState
}

// QuestObjectiveCredit owns quests, objectives and their credited counters.
type QuestObjectiveCredit struct {
	cfg CreditConfig
	mu  sync.Mutex
}

// NewQuestObjectiveCredit builds an empty module with the given limits.
func NewQuestObjectiveCredit(cfg CreditConfig) *QuestObjectiveCredit {
	return &QuestObjectiveCredit{cfg: cfg}
}

// Config returns the limits the module was built with.
func (q *QuestObjectiveCredit) Config() CreditConfig {
	return q.cfg
}

// RegisterQuest adds one open quest.
func (q *QuestObjectiveCredit) RegisterQuest(questID string) error {
	return errNotImplemented
}

// RegisterObjective adds one active objective to an open quest.
func (q *QuestObjectiveCredit) RegisterObjective(objectiveID, questID string, cap int64) (ObjectiveState, error) {
	return ObjectiveState{}, errNotImplemented
}

// ReplaceObjective freezes an old objective and adds a fresh one.
func (q *QuestObjectiveCredit) ReplaceObjective(questID, oldObjectiveID, newObjectiveID string, cap int64) (ObjectiveState, error) {
	return ObjectiveState{}, errNotImplemented
}

// FreezeObjective freezes one objective at its current count.
func (q *QuestObjectiveCredit) FreezeObjective(objectiveID string, frame uint64) (ObjectiveState, error) {
	return ObjectiveState{}, errNotImplemented
}

// Credit applies one event to a set of objectives.
func (q *QuestObjectiveCredit) Credit(eventID string, frame uint64, objectiveIDs []string, amount int64) ([]CreditResult, error) {
	return nil, errNotImplemented
}

// DedupeKey returns the stable dedupe key of one event and objective pair.
func (q *QuestObjectiveCredit) DedupeKey(eventID, objectiveID string) string {
	return ""
}

// CapOf returns the cap of one objective.
func (q *QuestObjectiveCredit) CapOf(objectiveID string) (int64, bool) {
	return 0, false
}

// ProgressOf returns one objective record.
func (q *QuestObjectiveCredit) ProgressOf(objectiveID string) (ObjectiveState, bool) {
	return ObjectiveState{}, false
}

// ObjectivesOf lists every objective of one quest by identifier.
func (q *QuestObjectiveCredit) ObjectivesOf(questID string) []ObjectiveState {
	return nil
}

// SubmitQuest reads the counters of one quest and locks further crediting.
func (q *QuestObjectiveCredit) SubmitQuest(questID string) (QuestProgress, error) {
	return QuestProgress{}, errNotImplemented
}

// Snapshot exports quests, objectives, counters and dedupe records.
func (q *QuestObjectiveCredit) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (q *QuestObjectiveCredit) Restore(data []byte) error {
	return errNotImplemented
}
