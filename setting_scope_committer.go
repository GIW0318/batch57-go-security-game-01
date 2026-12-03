package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidKey          = errors.New("invalid setting key")
	ErrInvalidScope        = errors.New("invalid setting scope")
	ErrSettingExists       = errors.New("setting already defined")
	ErrSettingNotFound     = errors.New("setting not found")
	ErrDependencyNotFound  = errors.New("dependency setting not found")
	ErrDependencyCycle     = errors.New("dependency cycle")
	ErrDependencyCondition = errors.New("dependency condition not met")
	ErrNoPending           = errors.New("no pending setting in scope")
	ErrBadSnapshot         = errors.New("malformed settings snapshot")
)

// Setting scopes.
const (
	ScopeGlobal  = "global"
	ScopeProfile = "profile"
	ScopeMatch   = "match"
)

const snapshotVersion = 1

// Dependency is one setting key together with a minimum value.
type Dependency struct {
	Key string
	Min int
}

// Setting is one declared setting with its applied and pending values.
type Setting struct {
	Key          string
	Scope        string
	Deps         []Dependency
	AppliedValue int
	PendingValue int
	HasPending   bool
}

// CommitReport is the outcome of one scope commit or rollback.
type CommitReport struct {
	Scope      string
	Applied    []string
	NoOp       bool
	RolledBack bool
	Reason     string
}

// Explanation describes the current values of one setting.
type Explanation struct {
	Key          string
	Scope        string
	AppliedValue int
	PendingValue int
	HasPending   bool
	BlockedBy    string
}

// SettingScopeCommitter owns settings, dependencies and commit waves.
type SettingScopeCommitter struct {
	mu       sync.Mutex
	settings map[string]*Setting
}

type snapshotData struct {
	Version  int               `json:"version"`
	Settings []snapshotSetting `json:"settings"`
}

type snapshotSetting struct {
	Key          string       `json:"key"`
	Scope        string       `json:"scope"`
	Deps         []Dependency `json:"deps"`
	AppliedValue int          `json:"applied_value"`
	PendingValue int          `json:"pending_value"`
	HasPending   bool         `json:"has_pending"`
}

// NewSettingScopeCommitter builds an empty committer.
func NewSettingScopeCommitter() *SettingScopeCommitter {
	return &SettingScopeCommitter{settings: make(map[string]*Setting)}
}

// Define declares one setting in one scope with its dependencies.
func (c *SettingScopeCommitter) Define(key, scope string, deps []Dependency) (Setting, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return Setting{}, ErrInvalidKey
	}
	if !validScope(scope) {
		return Setting{}, ErrInvalidScope
	}
	c.ensureSettings()
	if _, ok := c.settings[key]; ok {
		return Setting{}, ErrSettingExists
	}

	setting := &Setting{
		Key:   key,
		Scope: scope,
		Deps:  cloneDependencies(deps),
	}
	c.settings[key] = setting
	return cloneSetting(setting), nil
}

// SetPending writes the pending value of one setting.
func (c *SettingScopeCommitter) SetPending(key string, value int) (Setting, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	setting, ok := c.settings[key]
	if !ok {
		return Setting{}, ErrSettingNotFound
	}
	setting.PendingValue = value
	setting.HasPending = true
	return cloneSetting(setting), nil
}

// ClearPending drops the pending value of one setting.
func (c *SettingScopeCommitter) ClearPending(key string) (Setting, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	setting, ok := c.settings[key]
	if !ok {
		return Setting{}, ErrSettingNotFound
	}
	setting.PendingValue = 0
	setting.HasPending = false
	return cloneSetting(setting), nil
}

// Commit applies all pending values of one scope atomically.
func (c *SettingScopeCommitter) Commit(scope string) (CommitReport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validScope(scope) {
		return CommitReport{Scope: scope, Reason: ErrInvalidScope.Error()}, ErrInvalidScope
	}

	pendingKeys := c.pendingKeys(scope)
	if len(pendingKeys) == 0 {
		return CommitReport{Scope: scope, Reason: ErrNoPending.Error()}, ErrNoPending
	}

	if c.hasDependencyCycle() {
		return CommitReport{
			Scope:      scope,
			Applied:    []string{},
			RolledBack: true,
			Reason:     ErrDependencyCycle.Error(),
		}, ErrDependencyCycle
	}

	order, err := c.topologicalOrder(scope, pendingKeys)
	if err != nil {
		return CommitReport{
			Scope:      scope,
			Applied:    []string{},
			RolledBack: true,
			Reason:     err.Error(),
		}, err
	}

	pendingInScope := make(map[string]*Setting, len(pendingKeys))
	for _, key := range pendingKeys {
		pendingInScope[key] = c.settings[key]
	}

	applied := make([]string, 0, len(pendingKeys))
	for _, key := range order {
		setting := c.settings[key]
		for _, dep := range setting.Deps {
			depSetting, ok := c.settings[dep.Key]
			if !ok {
				return c.commitFailureReport(scope, ErrDependencyNotFound), ErrDependencyNotFound
			}

			value := depSetting.AppliedValue
			if depSetting.Scope == scope {
				if pending, ok := pendingInScope[dep.Key]; ok && pending.HasPending {
					value = pending.PendingValue
				}
			}
			if value < dep.Min {
				return c.commitFailureReport(scope, ErrDependencyCondition), ErrDependencyCondition
			}
		}

		if setting.PendingValue != setting.AppliedValue {
			applied = append(applied, key)
		}
	}

	for _, key := range pendingKeys {
		setting := c.settings[key]
		setting.AppliedValue = setting.PendingValue
		setting.PendingValue = 0
		setting.HasPending = false
	}

	return CommitReport{
		Scope:   scope,
		Applied: applied,
		NoOp:    len(applied) == 0,
	}, nil
}

// Rollback drops all pending values of one scope.
func (c *SettingScopeCommitter) Rollback(scope string) (CommitReport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validScope(scope) {
		return CommitReport{Scope: scope, Reason: ErrInvalidScope.Error()}, ErrInvalidScope
	}

	pendingKeys := c.pendingKeys(scope)
	if len(pendingKeys) == 0 {
		return CommitReport{Scope: scope, Reason: ErrNoPending.Error()}, ErrNoPending
	}

	for _, key := range pendingKeys {
		setting := c.settings[key]
		setting.PendingValue = 0
		setting.HasPending = false
	}

	return CommitReport{
		Scope:      scope,
		Applied:    pendingKeys,
		RolledBack: true,
	}, nil
}

// Applied returns the applied value of one setting.
func (c *SettingScopeCommitter) Applied(key string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	setting, ok := c.settings[key]
	if !ok {
		return 0, false
	}
	return setting.AppliedValue, true
}

// Pending returns the pending value of one setting.
func (c *SettingScopeCommitter) Pending(key string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	setting, ok := c.settings[key]
	if !ok || !setting.HasPending {
		return 0, false
	}
	return setting.PendingValue, true
}

// SettingState returns one setting record.
func (c *SettingScopeCommitter) SettingState(key string) (Setting, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	setting, ok := c.settings[key]
	if !ok {
		return Setting{}, false
	}
	return cloneSetting(setting), true
}

// ScopeKeys lists the setting keys of one scope by name.
func (c *SettingScopeCommitter) ScopeKeys(scope string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := make([]string, 0)
	if !validScope(scope) {
		return keys
	}
	for key, setting := range c.settings {
		if setting.Scope == scope {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// Explain returns the current values of one setting.
func (c *SettingScopeCommitter) Explain(key string) (Explanation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	setting, ok := c.settings[key]
	if !ok {
		return Explanation{}, ErrSettingNotFound
	}

	explanation := Explanation{
		Key:          setting.Key,
		Scope:        setting.Scope,
		AppliedValue: setting.AppliedValue,
		PendingValue: setting.PendingValue,
		HasPending:   setting.HasPending,
	}
	for _, dep := range setting.Deps {
		depSetting, ok := c.settings[dep.Key]
		if !ok {
			explanation.BlockedBy = dep.Key
			break
		}

		value := depSetting.AppliedValue
		if depSetting.Scope == setting.Scope && depSetting.HasPending {
			value = depSetting.PendingValue
		}
		if value < dep.Min {
			explanation.BlockedBy = dep.Key
			break
		}
	}
	return explanation, nil
}

// Snapshot exports settings and their values.
func (c *SettingScopeCommitter) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := c.settingKeysSorted()
	snapshot := snapshotData{
		Version:  snapshotVersion,
		Settings: make([]snapshotSetting, 0, len(keys)),
	}
	for _, key := range keys {
		setting := c.settings[key]
		snapshot.Settings = append(snapshot.Settings, snapshotSetting{
			Key:          setting.Key,
			Scope:        setting.Scope,
			Deps:         cloneDependencies(setting.Deps),
			AppliedValue: setting.AppliedValue,
			PendingValue: setting.PendingValue,
			HasPending:   setting.HasPending,
		})
	}
	return json.Marshal(snapshot)
}

// Restore loads a snapshot atomically.
func (c *SettingScopeCommitter) Restore(data []byte) error {
	var snapshot *snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot == nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	settings := make(map[string]*Setting, len(snapshot.Settings))
	for _, item := range snapshot.Settings {
		if strings.TrimSpace(item.Key) == "" || !validScope(item.Scope) {
			return ErrBadSnapshot
		}
		if _, ok := settings[item.Key]; ok {
			return ErrBadSnapshot
		}
		settings[item.Key] = &Setting{
			Key:          item.Key,
			Scope:        item.Scope,
			Deps:         cloneDependencies(item.Deps),
			AppliedValue: item.AppliedValue,
			PendingValue: item.PendingValue,
			HasPending:   item.HasPending,
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.settings = settings
	return nil
}

func (c *SettingScopeCommitter) ensureSettings() {
	if c.settings == nil {
		c.settings = make(map[string]*Setting)
	}
}

func (c *SettingScopeCommitter) pendingKeys(scope string) []string {
	keys := make([]string, 0)
	for key, setting := range c.settings {
		if setting.Scope == scope && setting.HasPending {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func (c *SettingScopeCommitter) settingKeysSorted() []string {
	keys := make([]string, 0, len(c.settings))
	for key := range c.settings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (c *SettingScopeCommitter) commitFailureReport(scope string, err error) CommitReport {
	return CommitReport{
		Scope:      scope,
		Applied:    []string{},
		RolledBack: true,
		Reason:     err.Error(),
	}
}

func (c *SettingScopeCommitter) hasDependencyCycle() bool {
	const (
		unvisited = iota
		visiting
		visited
	)
	colors := make(map[string]int, len(c.settings))

	var visit func(string) bool
	visit = func(key string) bool {
		switch colors[key] {
		case visiting:
			return true
		case visited:
			return false
		}

		colors[key] = visiting
		for _, dep := range c.settings[key].Deps {
			if _, ok := c.settings[dep.Key]; !ok {
				continue
			}
			if visit(dep.Key) {
				return true
			}
		}
		colors[key] = visited
		return false
	}

	for _, key := range c.settingKeysSorted() {
		if colors[key] == unvisited && visit(key) {
			return true
		}
	}
	return false
}

func (c *SettingScopeCommitter) topologicalOrder(scope string, pendingKeys []string) ([]string, error) {
	indegree := make(map[string]int, len(pendingKeys))
	outgoing := make(map[string][]string, len(pendingKeys))
	for _, key := range pendingKeys {
		indegree[key] = 0
	}

	for _, key := range pendingKeys {
		internalDependencies := make(map[string]struct{})
		for _, dep := range c.settings[key].Deps {
			depSetting, ok := c.settings[dep.Key]
			if !ok || depSetting.Scope != scope || !depSetting.HasPending {
				continue
			}
			if dep.Key == key {
				return nil, ErrDependencyCycle
			}
			internalDependencies[dep.Key] = struct{}{}
		}
		for depKey := range internalDependencies {
			indegree[key]++
			outgoing[depKey] = append(outgoing[depKey], key)
		}
	}

	ready := make([]string, 0)
	for _, key := range pendingKeys {
		if indegree[key] == 0 {
			ready = append(ready, key)
		}
	}
	sort.Strings(ready)

	order := make([]string, 0, len(pendingKeys))
	processed := make(map[string]struct{}, len(pendingKeys))
	for len(ready) > 0 {
		for _, key := range ready {
			order = append(order, key)
			processed[key] = struct{}{}
		}
		for _, key := range ready {
			for _, dependent := range outgoing[key] {
				indegree[dependent]--
			}
		}

		next := make([]string, 0)
		for _, key := range pendingKeys {
			if _, ok := processed[key]; ok {
				continue
			}
			if indegree[key] == 0 {
				next = append(next, key)
			}
		}
		sort.Strings(next)
		ready = next
	}

	if len(order) != len(pendingKeys) {
		return nil, ErrDependencyCycle
	}
	return order, nil
}

func validScope(scope string) bool {
	switch scope {
	case ScopeGlobal, ScopeProfile, ScopeMatch:
		return true
	default:
		return false
	}
}

func cloneSetting(setting *Setting) Setting {
	if setting == nil {
		return Setting{}
	}
	return Setting{
		Key:          setting.Key,
		Scope:        setting.Scope,
		Deps:         cloneDependencies(setting.Deps),
		AppliedValue: setting.AppliedValue,
		PendingValue: setting.PendingValue,
		HasPending:   setting.HasPending,
	}
}

func cloneDependencies(deps []Dependency) []Dependency {
	if deps == nil {
		return nil
	}
	result := make([]Dependency, len(deps))
	copy(result, deps)
	return result
}
