package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidContainer  = errors.New("invalid container id")
	ErrInvalidAccount    = errors.New("invalid account id")
	ErrContainerNotFound = errors.New("container not found")
	ErrContextNotFound   = errors.New("context not found")
	ErrContextClosed     = errors.New("context is closed")
	ErrContextLimit      = errors.New("context limit reached")
	ErrInvalidSession    = errors.New("invalid session id")
	ErrSessionExists     = errors.New("session already registered")
	ErrSessionLimit      = errors.New("session limit reached")
	ErrInvalidCacheKey   = errors.New("invalid cache key")
	ErrCacheLimit        = errors.New("cache entry limit reached")
	ErrKeyNotFound       = errors.New("cache key not found")
	ErrBadSnapshot       = errors.New("malformed switcher snapshot")
)

// Context states.
const (
	ContextCurrent    = "current"
	ContextBackground = "background"
	ContextClosed     = "closed"
)

const snapshotFormatVersion = 1

// SwitcherConfig carries the hard limits of the module.
type SwitcherConfig struct {
	MaxContextsPerContainer   int
	MaxSessionsPerContext     int
	MaxCacheEntriesPerContext int
}

// ContextRecord is one account context inside a browser container.
type ContextRecord struct {
	ContextID    string `json:"context_id"`
	ContainerID  string `json:"container_id"`
	AccountID    string `json:"account_id"`
	State        string `json:"state"`
	SessionCount int    `json:"session_count"`
	CacheEntries int    `json:"cache_entries"`
	LastSeq      uint64 `json:"last_seq"`
}

// RequestTicket captures the context that issued one request.
type RequestTicket struct {
	ContextID string
	AccountID string
	Seq       uint64
}

// CacheEntry is one value stored under a context-scoped key.
type CacheEntry struct {
	ContextID string
	Key       string
	Value     string
}

type AccountSwitcher struct {
	mu         sync.Mutex
	cfg        SwitcherConfig
	nextID     uint64
	containers map[string]*containerState
}

type containerState struct {
	currentContextID string
	contexts         map[string]*contextState
	activeAccounts   map[string]string
}

type contextState struct {
	record   ContextRecord
	sessions map[string]struct{}
	cache    map[string]CacheEntry
}

type snapshotData struct {
	Version       int                     `json:"version"`
	NextContextID uint64                  `json:"next_context_id"`
	Containers    []containerSnapshotData `json:"containers"`
}

type containerSnapshotData struct {
	ID               string                `json:"id"`
	CurrentContextID string                `json:"current_context_id"`
	Contexts         []contextSnapshotData `json:"contexts"`
}

type contextSnapshotData struct {
	Record   ContextRecord       `json:"record"`
	Sessions []string            `json:"sessions"`
	Cache    []cacheSnapshotData `json:"cache"`
}

type cacheSnapshotData struct {
	ContextID string `json:"context_id"`
	Key       string `json:"key"`
	Value     string `json:"value"`
}

// NewAccountSwitcher builds an empty module with the given limits.
func NewAccountSwitcher(cfg SwitcherConfig) *AccountSwitcher {
	return &AccountSwitcher{
		cfg:        cfg,
		containers: make(map[string]*containerState),
	}
}

// Config returns the limits the module was built with.
func (w *AccountSwitcher) Config() SwitcherConfig {
	return w.cfg
}

// OpenContext opens or reuses one account context in a container.
func (w *AccountSwitcher) OpenContext(containerID, accountID string) (ContextRecord, error) {
	containerID, err := normalizedIdentifier(containerID, ErrInvalidContainer)
	if err != nil {
		return ContextRecord{}, err
	}
	accountID, err = normalizedIdentifier(accountID, ErrInvalidAccount)
	if err != nil {
		return ContextRecord{}, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	container := w.containers[containerID]
	if container == nil {
		container = newContainerState()
		w.containers[containerID] = container
	}

	if contextID, ok := container.activeAccounts[accountID]; ok {
		if context := container.contexts[contextID]; context != nil && context.record.State != ContextClosed {
			return context.recordSnapshot(), nil
		}
		delete(container.activeAccounts, accountID)
	}

	if len(container.contexts) >= w.cfg.MaxContextsPerContainer {
		return ContextRecord{}, ErrContextLimit
	}

	w.nextID++
	contextID := fmt.Sprintf("ctx-%016d", w.nextID)
	state := ContextBackground
	if !container.hasOpenContext() {
		state = ContextCurrent
		container.currentContextID = contextID
	}

	context := &contextState{
		record: ContextRecord{
			ContextID:   contextID,
			ContainerID: containerID,
			AccountID:   accountID,
			State:       state,
		},
		sessions: make(map[string]struct{}),
		cache:    make(map[string]CacheEntry),
	}
	container.contexts[contextID] = context
	container.activeAccounts[accountID] = contextID

	return context.recordSnapshot(), nil
}

// SwitchCurrent makes one open context the current routing target.
func (w *AccountSwitcher) SwitchCurrent(containerID, contextID string) (ContextRecord, error) {
	containerID, err := normalizedIdentifier(containerID, ErrInvalidContainer)
	if err != nil {
		return ContextRecord{}, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	container, err := w.containerLocked(containerID)
	if err != nil {
		return ContextRecord{}, err
	}
	context, err := container.contextLocked(contextID)
	if err != nil {
		return ContextRecord{}, err
	}
	if context.record.State == ContextClosed {
		return ContextRecord{}, ErrContextClosed
	}

	if container.currentContextID == context.record.ContextID {
		return context.recordSnapshot(), nil
	}

	if current := container.contexts[container.currentContextID]; current != nil && current.record.State == ContextCurrent {
		current.record.State = ContextBackground
	}
	context.record.State = ContextCurrent
	container.currentContextID = context.record.ContextID

	return context.recordSnapshot(), nil
}

// CloseContext closes exactly one context and clears its sessions and cache.
func (w *AccountSwitcher) CloseContext(containerID, contextID string) (ContextRecord, error) {
	containerID, err := normalizedIdentifier(containerID, ErrInvalidContainer)
	if err != nil {
		return ContextRecord{}, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	container, err := w.containerLocked(containerID)
	if err != nil {
		return ContextRecord{}, err
	}
	context, err := container.contextLocked(contextID)
	if err != nil {
		return ContextRecord{}, err
	}
	if context.record.State == ContextClosed {
		return context.recordSnapshot(), ErrContextClosed
	}

	context.closeLocked()
	if container.activeAccounts[context.record.AccountID] == context.record.ContextID {
		delete(container.activeAccounts, context.record.AccountID)
	}
	if container.currentContextID == context.record.ContextID {
		container.currentContextID = ""
	}

	return context.recordSnapshot(), nil
}

// CloseAll closes every open context of one container.
func (w *AccountSwitcher) CloseAll(containerID string) (int, error) {
	containerID, err := normalizedIdentifier(containerID, ErrInvalidContainer)
	if err != nil {
		return 0, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	container, err := w.containerLocked(containerID)
	if err != nil {
		return 0, err
	}

	closedCount := 0
	for _, context := range container.contexts {
		if context.record.State == ContextClosed {
			continue
		}
		context.closeLocked()
		delete(container.activeAccounts, context.record.AccountID)
		closedCount++
	}
	container.currentContextID = ""

	return closedCount, nil
}

// CurrentContext returns the current context of one container.
func (w *AccountSwitcher) CurrentContext(containerID string) (ContextRecord, bool) {
	containerID = strings.TrimSpace(containerID)

	w.mu.Lock()
	defer w.mu.Unlock()

	container := w.containers[containerID]
	if container == nil || container.currentContextID == "" {
		return ContextRecord{}, false
	}
	context := container.contexts[container.currentContextID]
	if context == nil || context.record.State != ContextCurrent {
		return ContextRecord{}, false
	}
	return context.recordSnapshot(), true
}

// IssueSession registers one session inside a context.
func (w *AccountSwitcher) IssueSession(containerID, contextID, sessionID string) (ContextRecord, error) {
	containerID, err := normalizedIdentifier(containerID, ErrInvalidContainer)
	if err != nil {
		return ContextRecord{}, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ContextRecord{}, ErrInvalidSession
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	container, err := w.containerLocked(containerID)
	if err != nil {
		return ContextRecord{}, err
	}
	context, err := container.contextLocked(contextID)
	if err != nil {
		return ContextRecord{}, err
	}
	if context.record.State == ContextClosed {
		return ContextRecord{}, ErrContextClosed
	}

	if _, exists := context.sessions[sessionID]; exists {
		return context.recordSnapshot(), ErrSessionExists
	}
	if len(context.sessions) >= w.cfg.MaxSessionsPerContext {
		return context.recordSnapshot(), ErrSessionLimit
	}

	context.sessions[sessionID] = struct{}{}
	return context.recordSnapshot(), nil
}

// Sessions lists the sessions of one context ordered by id.
func (w *AccountSwitcher) Sessions(containerID, contextID string) []string {
	containerID = strings.TrimSpace(containerID)
	contextID = strings.TrimSpace(contextID)

	w.mu.Lock()
	defer w.mu.Unlock()

	container := w.containers[containerID]
	if container == nil {
		return []string{}
	}
	context := container.contexts[contextID]
	if context == nil {
		return []string{}
	}

	sessions := make([]string, 0, len(context.sessions))
	for sessionID := range context.sessions {
		sessions = append(sessions, sessionID)
	}
	sort.Strings(sessions)
	return sessions
}

// OpenRequest advances the per-context request sequence.
func (w *AccountSwitcher) OpenRequest(containerID, contextID string) (RequestTicket, error) {
	containerID, err := normalizedIdentifier(containerID, ErrInvalidContainer)
	if err != nil {
		return RequestTicket{}, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	container, err := w.containerLocked(containerID)
	if err != nil {
		return RequestTicket{}, err
	}
	context, err := container.contextLocked(contextID)
	if err != nil {
		return RequestTicket{}, err
	}
	if context.record.State == ContextClosed {
		return RequestTicket{}, ErrContextClosed
	}

	context.record.LastSeq++
	return RequestTicket{
		ContextID: context.record.ContextID,
		AccountID: context.record.AccountID,
		Seq:       context.record.LastSeq,
	}, nil
}

// PutCache stores one value in the context-scoped namespace.
func (w *AccountSwitcher) PutCache(containerID, contextID, key, value string) (CacheEntry, error) {
	containerID, err := normalizedIdentifier(containerID, ErrInvalidContainer)
	if err != nil {
		return CacheEntry{}, err
	}
	if strings.TrimSpace(key) == "" {
		return CacheEntry{}, ErrInvalidCacheKey
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	container, err := w.containerLocked(containerID)
	if err != nil {
		return CacheEntry{}, err
	}
	context, err := container.contextLocked(contextID)
	if err != nil {
		return CacheEntry{}, err
	}
	if context.record.State == ContextClosed {
		return CacheEntry{}, ErrContextClosed
	}

	if _, exists := context.cache[key]; !exists && len(context.cache) >= w.cfg.MaxCacheEntriesPerContext {
		return CacheEntry{}, ErrCacheLimit
	}

	entry := CacheEntry{
		ContextID: context.record.ContextID,
		Key:       key,
		Value:     value,
	}
	context.cache[key] = entry
	return entry, nil
}

// ReadCache reads one value from the context-scoped namespace.
func (w *AccountSwitcher) ReadCache(containerID, contextID, key string) (CacheEntry, error) {
	containerID, err := normalizedIdentifier(containerID, ErrInvalidContainer)
	if err != nil {
		return CacheEntry{}, err
	}
	if strings.TrimSpace(key) == "" {
		return CacheEntry{}, ErrInvalidCacheKey
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	container, err := w.containerLocked(containerID)
	if err != nil {
		return CacheEntry{}, err
	}
	context, err := container.contextLocked(contextID)
	if err != nil {
		return CacheEntry{}, err
	}
	if context.record.State == ContextClosed {
		return CacheEntry{}, ErrContextClosed
	}

	entry, ok := context.cache[key]
	if !ok {
		return CacheEntry{}, ErrKeyNotFound
	}
	return entry, nil
}

// Contexts lists every context of one container ordered by context id.
func (w *AccountSwitcher) Contexts(containerID string) []ContextRecord {
	containerID = strings.TrimSpace(containerID)

	w.mu.Lock()
	defer w.mu.Unlock()

	container := w.containers[containerID]
	if container == nil {
		return []ContextRecord{}
	}

	contextIDs := make([]string, 0, len(container.contexts))
	for contextID := range container.contexts {
		contextIDs = append(contextIDs, contextID)
	}
	sort.Strings(contextIDs)

	records := make([]ContextRecord, 0, len(contextIDs))
	for _, contextID := range contextIDs {
		records = append(records, container.contexts[contextID].recordSnapshot())
	}
	return records
}

// ContextOf returns one context record.
func (w *AccountSwitcher) ContextOf(containerID, contextID string) (ContextRecord, bool) {
	containerID = strings.TrimSpace(containerID)
	contextID = strings.TrimSpace(contextID)

	w.mu.Lock()
	defer w.mu.Unlock()

	container := w.containers[containerID]
	if container == nil {
		return ContextRecord{}, false
	}
	context := container.contexts[contextID]
	if context == nil {
		return ContextRecord{}, false
	}
	return context.recordSnapshot(), true
}

// Snapshot exports containers, contexts, current routing, sessions, cache and sequences.
func (w *AccountSwitcher) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	snapshot := snapshotData{
		Version:       snapshotFormatVersion,
		NextContextID: w.nextID,
		Containers:    make([]containerSnapshotData, 0, len(w.containers)),
	}

	containerIDs := make([]string, 0, len(w.containers))
	for containerID := range w.containers {
		containerIDs = append(containerIDs, containerID)
	}
	sort.Strings(containerIDs)

	for _, containerID := range containerIDs {
		container := w.containers[containerID]
		containerSnapshot := containerSnapshotData{
			ID:               containerID,
			CurrentContextID: container.currentContextID,
			Contexts:         make([]contextSnapshotData, 0, len(container.contexts)),
		}

		contextIDs := make([]string, 0, len(container.contexts))
		for contextID := range container.contexts {
			contextIDs = append(contextIDs, contextID)
		}
		sort.Strings(contextIDs)

		for _, contextID := range contextIDs {
			context := container.contexts[contextID]
			sessions := make([]string, 0, len(context.sessions))
			for sessionID := range context.sessions {
				sessions = append(sessions, sessionID)
			}
			sort.Strings(sessions)

			cacheEntries := make([]cacheSnapshotData, 0, len(context.cache))
			for _, entry := range context.cache {
				cacheEntries = append(cacheEntries, cacheSnapshotData{
					ContextID: entry.ContextID,
					Key:       entry.Key,
					Value:     entry.Value,
				})
			}
			sort.Slice(cacheEntries, func(i, j int) bool {
				return cacheEntries[i].Key < cacheEntries[j].Key
			})

			containerSnapshot.Contexts = append(containerSnapshot.Contexts, contextSnapshotData{
				Record:   context.recordSnapshot(),
				Sessions: sessions,
				Cache:    cacheEntries,
			})
		}

		snapshot.Containers = append(snapshot.Containers, containerSnapshot)
	}

	return json.Marshal(snapshot)
}

// Restore loads a validated snapshot and replaces the current state atomically.
func (w *AccountSwitcher) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	containers := make(map[string]*containerState, len(snapshot.Containers))
	for _, containerSnapshot := range snapshot.Containers {
		container := newContainerState()
		container.currentContextID = containerSnapshot.CurrentContextID

		for _, contextSnapshot := range containerSnapshot.Contexts {
			record := contextSnapshot.Record
			record.SessionCount = len(contextSnapshot.Sessions)
			record.CacheEntries = len(contextSnapshot.Cache)

			context := &contextState{
				record:   record,
				sessions: make(map[string]struct{}, len(contextSnapshot.Sessions)),
				cache:    make(map[string]CacheEntry, len(contextSnapshot.Cache)),
			}
			for _, sessionID := range contextSnapshot.Sessions {
				context.sessions[sessionID] = struct{}{}
			}
			for _, entry := range contextSnapshot.Cache {
				context.cache[entry.Key] = CacheEntry{
					ContextID: record.ContextID,
					Key:       entry.Key,
					Value:     entry.Value,
				}
			}

			container.contexts[record.ContextID] = context
			if record.State != ContextClosed {
				container.activeAccounts[record.AccountID] = record.ContextID
			}
		}

		containers[containerSnapshot.ID] = container
	}

	w.mu.Lock()
	w.containers = containers
	w.nextID = snapshot.NextContextID
	w.mu.Unlock()

	return nil
}

func newContainerState() *containerState {
	return &containerState{
		contexts:       make(map[string]*contextState),
		activeAccounts: make(map[string]string),
	}
}

func normalizedIdentifier(value string, sentinel error) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", sentinel
	}
	return value, nil
}

func (w *AccountSwitcher) containerLocked(containerID string) (*containerState, error) {
	container := w.containers[containerID]
	if container == nil {
		return nil, ErrContainerNotFound
	}
	return container, nil
}

func (c *containerState) contextLocked(contextID string) (*contextState, error) {
	contextID = strings.TrimSpace(contextID)
	context := c.contexts[contextID]
	if context == nil {
		return nil, ErrContextNotFound
	}
	return context, nil
}

func (c *containerState) hasOpenContext() bool {
	for _, context := range c.contexts {
		if context.record.State != ContextClosed {
			return true
		}
	}
	return false
}

func (c *contextState) closeLocked() {
	c.record.State = ContextClosed
	c.record.SessionCount = 0
	c.record.CacheEntries = 0
	c.sessions = make(map[string]struct{})
	c.cache = make(map[string]CacheEntry)
}

func (c *contextState) recordSnapshot() ContextRecord {
	record := c.record
	record.SessionCount = len(c.sessions)
	record.CacheEntries = len(c.cache)
	return record
}

func validateSnapshot(snapshot *snapshotData) error {
	if snapshot.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	containerIDs := make(map[string]struct{}, len(snapshot.Containers))
	for containerIndex := range snapshot.Containers {
		container := &snapshot.Containers[containerIndex]
		container.ID = strings.TrimSpace(container.ID)
		if container.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := containerIDs[container.ID]; exists {
			return ErrBadSnapshot
		}
		containerIDs[container.ID] = struct{}{}

		contextIDs := make(map[string]struct{}, len(container.Contexts))
		activeAccounts := make(map[string]string)
		currentCount := 0

		for contextIndex := range container.Contexts {
			contextSnapshot := &container.Contexts[contextIndex]
			record := &contextSnapshot.Record
			record.ContextID = strings.TrimSpace(record.ContextID)
			record.ContainerID = strings.TrimSpace(record.ContainerID)
			record.AccountID = strings.TrimSpace(record.AccountID)

			if record.ContextID == "" || record.ContainerID != container.ID || record.AccountID == "" {
				return ErrBadSnapshot
			}
			if _, exists := contextIDs[record.ContextID]; exists {
				return ErrBadSnapshot
			}
			contextIDs[record.ContextID] = struct{}{}

			switch record.State {
			case ContextCurrent:
				currentCount++
				if container.CurrentContextID != record.ContextID {
					return ErrBadSnapshot
				}
			case ContextBackground:
			case ContextClosed:
			default:
				return ErrBadSnapshot
			}

			sessionIDs := make(map[string]struct{}, len(contextSnapshot.Sessions))
			for sessionIndex := range contextSnapshot.Sessions {
				sessionID := strings.TrimSpace(contextSnapshot.Sessions[sessionIndex])
				if sessionID == "" {
					return ErrBadSnapshot
				}
				if _, exists := sessionIDs[sessionID]; exists {
					return ErrBadSnapshot
				}
				sessionIDs[sessionID] = struct{}{}
				contextSnapshot.Sessions[sessionIndex] = sessionID
			}

			cacheKeys := make(map[string]struct{}, len(contextSnapshot.Cache))
			for _, entry := range contextSnapshot.Cache {
				if entry.ContextID != record.ContextID || strings.TrimSpace(entry.Key) == "" {
					return ErrBadSnapshot
				}
				if _, exists := cacheKeys[entry.Key]; exists {
					return ErrBadSnapshot
				}
				cacheKeys[entry.Key] = struct{}{}
			}

			if record.State == ContextClosed && (len(contextSnapshot.Sessions) != 0 || len(contextSnapshot.Cache) != 0) {
				return ErrBadSnapshot
			}
			if record.State != ContextClosed {
				if _, exists := activeAccounts[record.AccountID]; exists {
					return ErrBadSnapshot
				}
				activeAccounts[record.AccountID] = record.ContextID
			}
		}

		if currentCount > 1 {
			return ErrBadSnapshot
		}
		if container.CurrentContextID == "" {
			if currentCount != 0 {
				return ErrBadSnapshot
			}
		} else {
			if currentCount != 1 {
				return ErrBadSnapshot
			}
			if _, exists := contextIDs[container.CurrentContextID]; !exists {
				return ErrBadSnapshot
			}
		}
	}

	return nil
}
