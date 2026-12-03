package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

var (
	ErrInvalidConfig    = errors.New("invalid audit config")
	ErrInvalidCategory  = errors.New("invalid category")
	ErrCategoryExists   = errors.New("category already registered")
	ErrCategoryNotFound = errors.New("category not found")
	ErrQuotaRange       = errors.New("category quota out of range")
	ErrQuotaExceeded    = errors.New("category quotas exceed normal capacity")
	ErrBufferFull       = errors.New("audit buffer full")
	ErrDropReserveFull  = errors.New("drop reserve exhausted")
	ErrInvalidRecord    = errors.New("invalid record id")
	ErrBadSnapshot      = errors.New("malformed audit snapshot")
)

// AuditConfig carries the total buffer capacity and the independent budget
// reserved for drop marks.
type AuditConfig struct {
	Capacity    int
	DropReserve int
}

// CategoryQuota describes one audit category, its reserved floor, its current
// occupancy, its eviction priority and whether its records may be evicted.
type CategoryQuota struct {
	Name      string
	Reserved  int
	Used      int
	Priority  int
	Droppable bool
}

// AuditRecord is one accepted record in the buffer.
type AuditRecord struct {
	Seq      uint64
	RecordID string
	Category string
	Payload  string
}

// DropMark explains one eviction and covers the evicted sequence range.
type DropMark struct {
	Seq      uint64
	Category string
	From     uint64
	To       uint64
	Count    int
}

// WriteResult is the outcome of one submission.
type WriteResult struct {
	RecordID  string
	Category  string
	Seq       uint64
	Written   bool
	DropSeq   uint64
	DropFrom  uint64
	DropTo    uint64
	DropCount int
}

// AuditStats is a consistent view of the buffer counters.
type AuditStats struct {
	Capacity    int
	NormalLimit int
	DropReserve int
	Used        int
	DropUsed    int
	Dropped     int
	Marks       int
	LastSeq     uint64
	Categories  int
}

// AuditBacklogOverflow owns category quotas, buffered audit records and the
// drop marks that explain every eviction.
type AuditBacklogOverflow struct {
	cfg        AuditConfig
	mu         sync.Mutex
	categories map[string]*CategoryQuota
	records    map[uint64]AuditRecord
	marks      []DropMark
	accepted   map[string]WriteResult
	used       int
	dropped    int
	lastSeq    uint64
}

// NewAuditBacklogOverflow builds an empty audit buffer with the given limits.
func NewAuditBacklogOverflow(cfg AuditConfig) *AuditBacklogOverflow {
	return &AuditBacklogOverflow{
		cfg:        cfg,
		categories: make(map[string]*CategoryQuota),
		records:    make(map[uint64]AuditRecord),
		accepted:   make(map[string]WriteResult),
	}
}

func (a *AuditBacklogOverflow) validConfig() bool {
	return a.cfg.Capacity > 0 && a.cfg.DropReserve >= 1 && a.cfg.DropReserve < a.cfg.Capacity
}

func (a *AuditBacklogOverflow) normalLimit() int {
	return a.cfg.Capacity - a.cfg.DropReserve
}

func (a *AuditBacklogOverflow) reservedSum() int {
	sum := 0
	for _, c := range a.categories {
		sum += c.Reserved
	}
	return sum
}

// Config returns the limits the buffer was built with.
func (a *AuditBacklogOverflow) Config() AuditConfig {
	return a.cfg
}

// RegisterCategory adds one category with a reserved floor and a priority.
func (a *AuditBacklogOverflow) RegisterCategory(name string, reserved, priority int, droppable bool) (CategoryQuota, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.validConfig() {
		return CategoryQuota{}, ErrInvalidConfig
	}
	if strings.TrimSpace(name) == "" {
		return CategoryQuota{}, ErrInvalidCategory
	}
	if reserved < 0 || priority < 0 {
		return CategoryQuota{}, ErrQuotaRange
	}
	if _, ok := a.categories[name]; ok {
		return CategoryQuota{}, ErrCategoryExists
	}
	if a.reservedSum()+reserved > a.normalLimit() {
		return CategoryQuota{}, ErrQuotaExceeded
	}
	quota := &CategoryQuota{Name: name, Reserved: reserved, Priority: priority, Droppable: droppable}
	a.categories[name] = quota
	return *quota, nil
}

// SetQuota changes the reserved floor of an existing category.
func (a *AuditBacklogOverflow) SetQuota(name string, reserved int) (CategoryQuota, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.validConfig() {
		return CategoryQuota{}, ErrInvalidConfig
	}
	quota, ok := a.categories[name]
	if !ok {
		return CategoryQuota{}, ErrCategoryNotFound
	}
	if reserved < 0 {
		return CategoryQuota{}, ErrQuotaRange
	}
	if a.reservedSum()-quota.Reserved+reserved > a.normalLimit() {
		return CategoryQuota{}, ErrQuotaExceeded
	}
	quota.Reserved = reserved
	return *quota, nil
}

// Write accepts one audit record, evicting at most one record when full.
func (a *AuditBacklogOverflow) Write(category, recordID, payload string) (WriteResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.validConfig() {
		return WriteResult{}, ErrInvalidConfig
	}
	if strings.TrimSpace(recordID) == "" {
		return WriteResult{}, ErrInvalidRecord
	}
	if prev, ok := a.accepted[recordID]; ok {
		return prev, nil
	}
	quota, ok := a.categories[category]
	if !ok {
		return WriteResult{}, ErrCategoryNotFound
	}

	result := WriteResult{RecordID: recordID, Category: category, Written: true}
	if a.used >= a.normalLimit() {
		victim, found := a.evictionCandidate()
		if !found {
			return WriteResult{}, ErrBufferFull
		}
		if len(a.marks) >= a.cfg.DropReserve {
			return WriteResult{}, ErrDropReserveFull
		}
		delete(a.records, victim.Seq)
		a.categories[victim.Category].Used--
		a.used--
		a.dropped++

		result.Seq = a.lastSeq + 1
		result.DropSeq = a.lastSeq + 2
		result.DropFrom = victim.Seq
		result.DropTo = victim.Seq
		result.DropCount = 1
		a.marks = append(a.marks, DropMark{
			Seq:      result.DropSeq,
			Category: victim.Category,
			From:     victim.Seq,
			To:       victim.Seq,
			Count:    1,
		})
		a.lastSeq += 2
	} else {
		result.Seq = a.lastSeq + 1
		a.lastSeq++
	}

	a.records[result.Seq] = AuditRecord{Seq: result.Seq, RecordID: recordID, Category: category, Payload: payload}
	quota.Used++
	a.used++
	a.accepted[recordID] = result
	return result, nil
}

// evictionCandidate picks the buffered record to evict: the lowest priority
// number among droppable categories used above their reserved floor, then the
// oldest sequence number.
func (a *AuditBacklogOverflow) evictionCandidate() (AuditRecord, bool) {
	var best AuditRecord
	found := false
	bestPriority := 0
	for _, record := range a.records {
		quota := a.categories[record.Category]
		if quota == nil || !quota.Droppable || quota.Used <= quota.Reserved {
			continue
		}
		if !found || quota.Priority < bestPriority || (quota.Priority == bestPriority && record.Seq < best.Seq) {
			best = record
			bestPriority = quota.Priority
			found = true
		}
	}
	return best, found
}

// Full reports whether the normal record budget is exhausted.
func (a *AuditBacklogOverflow) Full() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used >= a.normalLimit()
}

// Dropped returns the number of evicted records.
func (a *AuditBacklogOverflow) Dropped() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dropped
}

// DropMarks lists every drop mark in ascending sequence order.
func (a *AuditBacklogOverflow) DropMarks() []DropMark {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]DropMark, len(a.marks))
	copy(out, a.marks)
	return out
}

// RecordOf returns one buffered record by sequence number.
func (a *AuditBacklogOverflow) RecordOf(seq uint64) (AuditRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, ok := a.records[seq]
	return record, ok
}

// Usage returns one category quota record.
func (a *AuditBacklogOverflow) Usage(name string) (CategoryQuota, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	quota, ok := a.categories[name]
	if !ok {
		return CategoryQuota{}, false
	}
	return *quota, true
}

// Stats returns the current counters.
func (a *AuditBacklogOverflow) Stats() AuditStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return AuditStats{
		Capacity:    a.cfg.Capacity,
		NormalLimit: a.normalLimit(),
		DropReserve: a.cfg.DropReserve,
		Used:        a.used,
		DropUsed:    len(a.marks),
		Dropped:     a.dropped,
		Marks:       len(a.marks),
		LastSeq:     a.lastSeq,
		Categories:  len(a.categories),
	}
}

// LastSeq returns the last allocated sequence number.
func (a *AuditBacklogOverflow) LastSeq() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastSeq
}

type snapshotCategory struct {
	Name      string `json:"name"`
	Reserved  int    `json:"reserved"`
	Used      int    `json:"used"`
	Priority  int    `json:"priority"`
	Droppable bool   `json:"droppable"`
}

type snapshot struct {
	Config     AuditConfig            `json:"config"`
	Categories []snapshotCategory     `json:"categories"`
	Records    []AuditRecord          `json:"records"`
	Marks      []DropMark             `json:"marks"`
	Accepted   map[string]WriteResult `json:"accepted"`
	Used       int                    `json:"used"`
	Dropped    int                    `json:"dropped"`
	LastSeq    uint64                 `json:"last_seq"`
}

// Snapshot exports quotas, records, drop marks and accepted submissions.
func (a *AuditBacklogOverflow) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := snapshot{
		Config:   a.cfg,
		Records:  make([]AuditRecord, 0, len(a.records)),
		Marks:    append([]DropMark(nil), a.marks...),
		Accepted: make(map[string]WriteResult, len(a.accepted)),
		Used:     a.used,
		Dropped:  a.dropped,
		LastSeq:  a.lastSeq,
	}
	for _, quota := range a.categories {
		snap.Categories = append(snap.Categories, snapshotCategory{
			Name:      quota.Name,
			Reserved:  quota.Reserved,
			Used:      quota.Used,
			Priority:  quota.Priority,
			Droppable: quota.Droppable,
		})
	}
	for _, record := range a.records {
		snap.Records = append(snap.Records, record)
	}
	for id, result := range a.accepted {
		snap.Accepted[id] = result
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (a *AuditBacklogOverflow) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Config.Capacity <= 0 || snap.Config.DropReserve < 1 || snap.Config.DropReserve >= snap.Config.Capacity {
		return ErrBadSnapshot
	}
	normalLimit := snap.Config.Capacity - snap.Config.DropReserve
	categories := make(map[string]*CategoryQuota, len(snap.Categories))
	reservedSum := 0
	for _, entry := range snap.Categories {
		if strings.TrimSpace(entry.Name) == "" || entry.Reserved < 0 || entry.Used < 0 || entry.Priority < 0 {
			return ErrBadSnapshot
		}
		if _, dup := categories[entry.Name]; dup {
			return ErrBadSnapshot
		}
		reservedSum += entry.Reserved
		if reservedSum > normalLimit {
			return ErrBadSnapshot
		}
		categories[entry.Name] = &CategoryQuota{
			Name:      entry.Name,
			Reserved:  entry.Reserved,
			Priority:  entry.Priority,
			Droppable: entry.Droppable,
		}
	}
	records := make(map[uint64]AuditRecord, len(snap.Records))
	used := 0
	var maxSeq uint64
	for _, record := range snap.Records {
		if record.Seq == 0 || strings.TrimSpace(record.RecordID) == "" {
			return ErrBadSnapshot
		}
		quota, ok := categories[record.Category]
		if !ok {
			return ErrBadSnapshot
		}
		if _, dup := records[record.Seq]; dup {
			return ErrBadSnapshot
		}
		records[record.Seq] = record
		quota.Used++
		used++
		if record.Seq > maxSeq {
			maxSeq = record.Seq
		}
	}
	if used != snap.Used || used > normalLimit {
		return ErrBadSnapshot
	}
	dropped := 0
	for _, mark := range snap.Marks {
		if mark.Seq == 0 || mark.From == 0 || mark.From > mark.To || mark.Count < 1 {
			return ErrBadSnapshot
		}
		if _, ok := categories[mark.Category]; !ok {
			return ErrBadSnapshot
		}
		dropped += mark.Count
		if mark.Seq > maxSeq {
			maxSeq = mark.Seq
		}
	}
	if len(snap.Marks) > snap.Config.DropReserve || dropped != snap.Dropped {
		return ErrBadSnapshot
	}
	if snap.LastSeq < maxSeq {
		return ErrBadSnapshot
	}
	accepted := make(map[string]WriteResult, len(snap.Accepted))
	for id, result := range snap.Accepted {
		if strings.TrimSpace(id) == "" {
			return ErrBadSnapshot
		}
		accepted[id] = result
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.categories = categories
	a.records = records
	a.marks = append([]DropMark(nil), snap.Marks...)
	a.accepted = accepted
	a.used = used
	a.dropped = dropped
	a.lastSeq = snap.LastSeq
	if a.lastSeq < maxSeq {
		a.lastSeq = maxSeq
	}
	return nil
}
