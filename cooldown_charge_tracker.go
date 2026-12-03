package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidSkill  = errors.New("invalid skill")
	ErrSkillExists   = errors.New("skill already registered")
	ErrSkillNotFound = errors.New("skill not found")
	ErrSkillLimit    = errors.New("skill limit reached")
	ErrChargeLimit   = errors.New("charge count outside limit")
	ErrRecoverRange  = errors.New("recover ticks outside range")
	ErrNoCharge      = errors.New("no charge available")
	ErrCooldownRange = errors.New("cooldown reduction outside limit")
	ErrInvalidTicks  = errors.New("invalid tick count")
	ErrInvalidScene  = errors.New("invalid scene")
	ErrBadSnapshot   = errors.New("malformed charge snapshot")
)

// ChargeConfig carries the hard limits of the tracker.
type ChargeConfig struct {
	MaxSkills           int
	MaxCharges          int
	MinRecoverTicks     int
	MaxRecoverTicks     int
	MaxReductionPercent int
}

// SkillCharge is one skill and its charge bookkeeping.
type SkillCharge struct {
	SkillID          string
	MaxCharges       int
	Charges          int
	BaseRecoverTicks int
	RecoverStep      int
	Progress         int
	ReductionPercent int
	KeepAcrossScenes bool
}

// CastReceipt reports one skill right after a cast.
type CastReceipt struct {
	SkillID  string
	Charges  int
	Progress int
}

// TickChange reports one skill after a tick advance.
type TickChange struct {
	SkillID  string
	Charges  int
	Progress int
}

// SceneChange reports one skill after a scene switch.
type SceneChange struct {
	SkillID  string
	SceneID  string
	Charges  int
	Progress int
	Carried  bool
}

type snapshotFile struct {
	Config ChargeConfig  `json:"config"`
	Skills []SkillCharge `json:"skills"`
}

// CooldownChargeTracker owns skill charge layers and per-tick recovery progress.
type CooldownChargeTracker struct {
	cfg    ChargeConfig
	mu     sync.Mutex
	skills map[string]SkillCharge
}

// NewCooldownChargeTracker builds an empty tracker with the given limits.
func NewCooldownChargeTracker(cfg ChargeConfig) *CooldownChargeTracker {
	return &CooldownChargeTracker{
		cfg:    cfg,
		skills: make(map[string]SkillCharge),
	}
}

// Config returns the limits the tracker was built with.
func (t *CooldownChargeTracker) Config() ChargeConfig {
	return t.cfg
}

// recoverStep is the single formula converting base ticks and cumulative
// reduction into the ticks required to recover one charge.
func recoverStep(baseRecoverTicks, reductionPercent, minRecoverTicks int) int {
	step := (baseRecoverTicks*(100-reductionPercent) + 99) / 100
	if step < minRecoverTicks {
		return minRecoverTicks
	}
	return step
}

// settle consumes whole recover steps from the accumulated progress. The
// caller must hold t.mu. Progress is discarded once the skill is full.
func settle(skill *SkillCharge) {
	for skill.Charges < skill.MaxCharges && skill.Progress >= skill.RecoverStep {
		skill.Progress -= skill.RecoverStep
		skill.Charges++
	}
	if skill.Charges >= skill.MaxCharges {
		skill.Progress = 0
	}
}

func sortedSkillIDs(skills map[string]SkillCharge) []string {
	ids := make([]string, 0, len(skills))
	for id := range skills {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// RegisterSkill adds one chargeable skill.
func (t *CooldownChargeTracker) RegisterSkill(skillID string, maxCharges, baseRecoverTicks int, keepAcrossScenes bool) (SkillCharge, error) {
	id := strings.TrimSpace(skillID)
	if id == "" {
		return SkillCharge{}, ErrInvalidSkill
	}
	if maxCharges < 1 || maxCharges > t.cfg.MaxCharges {
		return SkillCharge{}, ErrChargeLimit
	}
	if baseRecoverTicks < t.cfg.MinRecoverTicks || baseRecoverTicks > t.cfg.MaxRecoverTicks {
		return SkillCharge{}, ErrRecoverRange
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if _, exists := t.skills[id]; exists {
		return SkillCharge{}, ErrSkillExists
	}
	if len(t.skills) >= t.cfg.MaxSkills {
		return SkillCharge{}, ErrSkillLimit
	}

	skill := SkillCharge{
		SkillID:          id,
		MaxCharges:       maxCharges,
		Charges:          maxCharges,
		BaseRecoverTicks: baseRecoverTicks,
		RecoverStep:      baseRecoverTicks,
		Progress:         0,
		ReductionPercent: 0,
		KeepAcrossScenes: keepAcrossScenes,
	}
	t.skills[id] = skill
	return skill, nil
}

// Cast spends one charge of a skill.
func (t *CooldownChargeTracker) Cast(skillID string) (CastReceipt, error) {
	id := strings.TrimSpace(skillID)

	t.mu.Lock()
	defer t.mu.Unlock()

	skill, ok := t.skills[id]
	if !ok {
		return CastReceipt{}, ErrSkillNotFound
	}
	if skill.Charges <= 0 {
		return CastReceipt{}, ErrNoCharge
	}
	skill.Charges--
	t.skills[id] = skill
	return CastReceipt{
		SkillID:  id,
		Charges:  skill.Charges,
		Progress: skill.Progress,
	}, nil
}

// AdvanceTick moves the logical clock forward and settles recovery.
func (t *CooldownChargeTracker) AdvanceTick(ticks int) ([]TickChange, error) {
	if ticks <= 0 {
		return nil, ErrInvalidTicks
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	ids := sortedSkillIDs(t.skills)
	changes := make([]TickChange, 0, len(ids))
	for _, id := range ids {
		skill := t.skills[id]
		if skill.Charges < skill.MaxCharges {
			skill.Progress += ticks
			settle(&skill)
			t.skills[id] = skill
		}
		changes = append(changes, TickChange{
			SkillID:  id,
			Charges:  skill.Charges,
			Progress: skill.Progress,
		})
	}
	return changes, nil
}

// ChargeOf reports the current charge layers of one skill.
func (t *CooldownChargeTracker) ChargeOf(skillID string) (int, bool) {
	id := strings.TrimSpace(skillID)

	t.mu.Lock()
	defer t.mu.Unlock()

	skill, ok := t.skills[id]
	if !ok {
		return 0, false
	}
	return skill.Charges, true
}

// ProgressOf reports the accumulated recovery ticks of one skill.
func (t *CooldownChargeTracker) ProgressOf(skillID string) (int, bool) {
	id := strings.TrimSpace(skillID)

	t.mu.Lock()
	defer t.mu.Unlock()

	skill, ok := t.skills[id]
	if !ok {
		return 0, false
	}
	return skill.Progress, true
}

// ReduceCooldown adds cooldown reduction to one skill and re-settles progress.
func (t *CooldownChargeTracker) ReduceCooldown(skillID string, percent int) (SkillCharge, error) {
	id := strings.TrimSpace(skillID)

	t.mu.Lock()
	defer t.mu.Unlock()

	skill, ok := t.skills[id]
	if !ok {
		return SkillCharge{}, ErrSkillNotFound
	}
	if percent < 0 || skill.ReductionPercent+percent > t.cfg.MaxReductionPercent {
		return SkillCharge{}, ErrCooldownRange
	}

	skill.ReductionPercent += percent
	skill.RecoverStep = recoverStep(skill.BaseRecoverTicks, skill.ReductionPercent, t.cfg.MinRecoverTicks)
	settle(&skill)
	t.skills[id] = skill
	return skill, nil
}

// SceneSwitch applies keep or reset rules to every skill.
func (t *CooldownChargeTracker) SceneSwitch(sceneID string) ([]SceneChange, error) {
	id := strings.TrimSpace(sceneID)
	if id == "" {
		return nil, ErrInvalidScene
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	ids := sortedSkillIDs(t.skills)
	changes := make([]SceneChange, 0, len(ids))
	for _, skillID := range ids {
		skill := t.skills[skillID]
		if !skill.KeepAcrossScenes {
			skill.Charges = skill.MaxCharges
			skill.Progress = 0
			t.skills[skillID] = skill
		}
		changes = append(changes, SceneChange{
			SkillID:  skillID,
			SceneID:  id,
			Charges:  skill.Charges,
			Progress: skill.Progress,
			Carried:  skill.KeepAcrossScenes,
		})
	}
	return changes, nil
}

// SkillStateOf returns one skill record.
func (t *CooldownChargeTracker) SkillStateOf(skillID string) (SkillCharge, bool) {
	id := strings.TrimSpace(skillID)

	t.mu.Lock()
	defer t.mu.Unlock()

	skill, ok := t.skills[id]
	return skill, ok
}

// Snapshot exports every skill record.
func (t *CooldownChargeTracker) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snap := snapshotFile{
		Config: t.cfg,
		Skills: make([]SkillCharge, 0, len(t.skills)),
	}
	for _, id := range sortedSkillIDs(t.skills) {
		snap.Skills = append(snap.Skills, t.skills[id])
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (t *CooldownChargeTracker) Restore(data []byte) error {
	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if snap.Config != t.cfg {
		return ErrBadSnapshot
	}
	if len(snap.Skills) > t.cfg.MaxSkills {
		return ErrBadSnapshot
	}

	restored := make(map[string]SkillCharge, len(snap.Skills))
	for _, skill := range snap.Skills {
		id := strings.TrimSpace(skill.SkillID)
		if id == "" {
			return ErrBadSnapshot
		}
		if _, duplicated := restored[id]; duplicated {
			return ErrBadSnapshot
		}
		if skill.MaxCharges < 1 || skill.MaxCharges > t.cfg.MaxCharges {
			return ErrBadSnapshot
		}
		if skill.Charges < 0 || skill.Charges > skill.MaxCharges {
			return ErrBadSnapshot
		}
		if skill.BaseRecoverTicks < t.cfg.MinRecoverTicks || skill.BaseRecoverTicks > t.cfg.MaxRecoverTicks {
			return ErrBadSnapshot
		}
		if skill.ReductionPercent < 0 || skill.ReductionPercent > t.cfg.MaxReductionPercent {
			return ErrBadSnapshot
		}
		if skill.RecoverStep != recoverStep(skill.BaseRecoverTicks, skill.ReductionPercent, t.cfg.MinRecoverTicks) {
			return ErrBadSnapshot
		}
		if skill.Progress < 0 {
			return ErrBadSnapshot
		}
		if skill.Charges == skill.MaxCharges {
			if skill.Progress != 0 {
				return ErrBadSnapshot
			}
		} else if skill.Progress >= skill.RecoverStep {
			return ErrBadSnapshot
		}
		skill.SkillID = id
		restored[id] = skill
	}

	t.skills = restored
	return nil
}
