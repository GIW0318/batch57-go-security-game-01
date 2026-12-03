package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Configuration, registration and identity errors.
var (
	ErrBadConfig         = errors.New("invalid pin config")
	ErrInvalidPath       = errors.New("invalid path")
	ErrPathExists        = errors.New("path already registered")
	ErrPathLimit         = errors.New("path count over limit")
	ErrInvalidMeta       = errors.New("invalid file metadata")
	ErrPathNotRegistered = errors.New("path not registered")
	ErrPathQuarantined   = errors.New("path quarantined")
	ErrBaselineMismatch  = errors.New("opened object differs from registered identity")
	ErrIdentityMismatch  = errors.New("opened object replaced between open and recheck")
	ErrHandleNotFound    = errors.New("handle not found")
	ErrHandleClosed      = errors.New("handle closed")
	ErrQuarantineActive  = errors.New("quarantine still active")
	ErrTickOrder         = errors.New("tick must increase")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// Path states.
const (
	PathNormal      = "normal"
	PathQuarantined = "quarantined"
)

// Handle states.
const (
	HandleOpen   = "open"
	HandleClosed = "closed"
)

const (
	quarantineReasonBaseline = "opened object identity differs from registered identity"
	quarantineReasonReplace  = "path identity changed between open and post-open recheck"
	quarantineReasonRecheck  = "recheck metadata differs from the opened handle identity"
)

// PinConfig carries the hard limits of one pin owner.
type PinConfig struct {
	MaxPaths        int
	QuarantineTicks int64
}

// FileMeta is the identity of one file object on disk.
type FileMeta struct {
	Device uint64
	Inode  uint64
	Owner  string
	Mode   uint32
	Size   int64
}

// OpenHandle is one accepted open of a sensitive file.
type OpenHandle struct {
	ID       string
	Path     string
	Meta     FileMeta
	OpenedAt int64
	State    string
}

// PathState reports whether one registered path is usable.
type PathState struct {
	Path            string
	State           string
	QuarantineUntil int64
	Reason          string
}

// OpenResult reports the outcome of one open or recheck.
type OpenResult struct {
	Path            string
	Accepted        bool
	HandleID        string
	Differences     []string
	QuarantineUntil int64
}

// identityKey identifies one file object by its (device, inode) pair.
// Quarantine accounting is keyed by object identity so that every path
// reaching the same object shares a single quarantine record.
type identityKey struct {
	Device uint64
	Inode  uint64
}

// quarantineRecord is the ledger entry for one quarantined object.
type quarantineRecord struct {
	Until  int64
	Reason string
}

// pathEntry holds the registered identity and the most recent difference
// list observed for one path.
type pathEntry struct {
	meta        FileMeta
	differences []string
}

// CredentialOpenPin opens sensitive files and rechecks the opened object's
// identity against the path metadata before handing out a usable handle.
//
// The quarantine gate, the baseline comparison, the post-open recheck and
// the handle/quarantine bookkeeping all run inside one mutex-held critical
// section for Open and Recheck, so a check can never be separated from the
// use of the opened object.
type CredentialOpenPin struct {
	mu          sync.Mutex
	cfg         PinConfig
	tick        int64
	paths       map[string]*pathEntry
	quarantines map[identityKey]*quarantineRecord
	handles     map[string]*OpenHandle
	nextSeq     int
}

// NewCredentialOpenPin builds an empty pin owner with the given limits.
func NewCredentialOpenPin(cfg PinConfig) *CredentialOpenPin {
	return &CredentialOpenPin{
		cfg:         cfg,
		paths:       make(map[string]*pathEntry),
		quarantines: make(map[identityKey]*quarantineRecord),
		handles:     make(map[string]*OpenHandle),
	}
}

// Config returns the limits the owner was built with.
func (p *CredentialOpenPin) Config() PinConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// SetTick advances the logical tick used for quarantine deadlines. The tick
// must be non-negative and strictly monotonic.
func (p *CredentialOpenPin) SetTick(tick int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if tick < 0 || tick <= p.tick {
		return ErrTickOrder
	}
	p.tick = tick
	return nil
}

// Tick returns the current logical tick.
func (p *CredentialOpenPin) Tick() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tick
}

// Register records the expected identity of one sensitive path.
func (p *CredentialOpenPin) Register(path string, meta FileMeta) error {
	if strings.TrimSpace(path) == "" {
		return ErrInvalidPath
	}
	if meta.Device == 0 || meta.Inode == 0 || strings.TrimSpace(meta.Owner) == "" {
		return ErrInvalidMeta
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.paths[path]; exists {
		return ErrPathExists
	}
	if len(p.paths) >= p.cfg.MaxPaths {
		return ErrPathLimit
	}
	p.paths[path] = &pathEntry{meta: meta}
	return nil
}

// Open opens one path and completes both identity rechecks in the same
// critical section: the opened object is compared with the registered
// identity first, then the freshly re-read path metadata is compared with
// the opened object. Any mismatch rejects the call without a usable handle
// and immediately quarantines the object.
func (p *CredentialOpenPin) Open(path string, opened, current FileMeta) (OpenResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.paths[path]
	if !ok {
		return OpenResult{Path: path}, ErrPathNotRegistered
	}
	key := identityKeyOf(entry.meta)

	if record, active := p.activeQuarantineLocked(key); active {
		return OpenResult{Path: path, QuarantineUntil: record.Until}, ErrPathQuarantined
	}

	baselineDiffs := identityDifferences(entry.meta, opened)
	if len(baselineDiffs) > 0 {
		until := p.imposeQuarantineLocked(key, quarantineReasonBaseline)
		entry.differences = baselineDiffs
		return OpenResult{
			Path:            path,
			Differences:     baselineDiffs,
			QuarantineUntil: until,
		}, ErrBaselineMismatch
	}

	recheckDiffs := identityDifferences(opened, current)
	if len(recheckDiffs) > 0 {
		until := p.imposeQuarantineLocked(key, quarantineReasonReplace)
		entry.differences = recheckDiffs
		return OpenResult{
			Path:            path,
			Differences:     recheckDiffs,
			QuarantineUntil: until,
		}, ErrIdentityMismatch
	}

	handle := p.createHandleLocked(path, opened)
	return OpenResult{
		Path:        path,
		Accepted:    true,
		HandleID:    handle.ID,
		Differences: []string{},
	}, nil
}

// Recheck re-reads one path's metadata against a live handle. A mismatch
// closes the handle immediately and quarantines the handle's object.
func (p *CredentialOpenPin) Recheck(handleID string, pathMeta FileMeta) (OpenResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	handle, ok := p.handles[handleID]
	if !ok {
		return OpenResult{}, ErrHandleNotFound
	}
	if handle.State == HandleClosed {
		return OpenResult{Path: handle.Path}, ErrHandleClosed
	}

	diffs := identityDifferences(handle.Meta, pathMeta)
	if len(diffs) > 0 {
		handle.State = HandleClosed
		key := identityKeyOf(handle.Meta)
		if entry := p.paths[handle.Path]; entry != nil {
			key = identityKeyOf(entry.meta)
			entry.differences = diffs
		}
		until := p.imposeQuarantineLocked(key, quarantineReasonRecheck)
		return OpenResult{
			Path:            handle.Path,
			Differences:     diffs,
			QuarantineUntil: until,
		}, ErrIdentityMismatch
	}

	return OpenResult{
		Path:        handle.Path,
		Accepted:    true,
		HandleID:    handle.ID,
		Differences: []string{},
	}, nil
}

// Close closes one open handle. Closing an already closed handle is an
// error, and an unknown handle is not found.
func (p *CredentialOpenPin) Close(handleID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	handle, ok := p.handles[handleID]
	if !ok {
		return ErrHandleNotFound
	}
	if handle.State == HandleClosed {
		return ErrHandleClosed
	}
	handle.State = HandleClosed
	return nil
}

// HandleOf returns one handle record as a value copy.
func (p *CredentialOpenPin) HandleOf(handleID string) (OpenHandle, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	handle, ok := p.handles[handleID]
	if !ok {
		return OpenHandle{}, false
	}
	return *handle, true
}

// PathStateOf reports the usability of one registered path.
func (p *CredentialOpenPin) PathStateOf(path string) (PathState, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.paths[path]
	if !ok {
		return PathState{}, false
	}
	state := PathState{Path: path, State: PathNormal}
	if record, ok := p.quarantines[identityKeyOf(entry.meta)]; ok {
		state.State = PathQuarantined
		state.QuarantineUntil = record.Until
		state.Reason = record.Reason
	}
	return state, true
}

// Differences returns the identity differences recorded for one path.
func (p *CredentialOpenPin) Differences(path string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.paths[path]
	if !ok || len(entry.differences) == 0 {
		return nil
	}
	diffs := make([]string, len(entry.differences))
	copy(diffs, entry.differences)
	return diffs
}

// Release clears one path's object quarantine only after the deadline has
// been reached. Before the deadline the quarantine is retained and
// ErrQuarantineActive is returned.
func (p *CredentialOpenPin) Release(path string) (PathState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.paths[path]
	if !ok {
		return PathState{}, ErrPathNotRegistered
	}
	key := identityKeyOf(entry.meta)
	record, ok := p.quarantines[key]
	if !ok {
		return PathState{Path: path, State: PathNormal}, nil
	}

	state := PathState{
		Path:            path,
		State:           PathQuarantined,
		QuarantineUntil: record.Until,
		Reason:          record.Reason,
	}
	if p.tick < record.Until {
		return state, ErrQuarantineActive
	}
	delete(p.quarantines, key)
	return PathState{Path: path, State: PathNormal}, nil
}

// snapshotPayload is the versioned, self-describing snapshot format.
type snapshotPayload struct {
	Version     int                  `json:"Version"`
	Config      PinConfig            `json:"Config"`
	Tick        int64                `json:"Tick"`
	Paths       []snapshotPath       `json:"Paths"`
	Quarantines []snapshotQuarantine `json:"Quarantines"`
	Handles     []OpenHandle         `json:"Handles"`
	NextSeq     int                  `json:"NextSeq"`
}

type snapshotPath struct {
	Path        string   `json:"Path"`
	Meta        FileMeta `json:"Meta"`
	Differences []string `json:"Differences"`
}

type snapshotQuarantine struct {
	Device uint64 `json:"Device"`
	Inode  uint64 `json:"Inode"`
	Until  int64  `json:"Until"`
	Reason string `json:"Reason"`
}

// Snapshot exports path identities, handle states, quarantine deadlines,
// difference records and the logical tick.
func (p *CredentialOpenPin) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	payload := snapshotPayload{
		Version:     1,
		Config:      p.cfg,
		Tick:        p.tick,
		NextSeq:     p.nextSeq,
		Paths:       make([]snapshotPath, 0, len(p.paths)),
		Quarantines: make([]snapshotQuarantine, 0, len(p.quarantines)),
		Handles:     make([]OpenHandle, 0, len(p.handles)),
	}
	for path, entry := range p.paths {
		payload.Paths = append(payload.Paths, snapshotPath{
			Path:        path,
			Meta:        entry.meta,
			Differences: append([]string(nil), entry.differences...),
		})
	}
	for key, record := range p.quarantines {
		payload.Quarantines = append(payload.Quarantines, snapshotQuarantine{
			Device: key.Device,
			Inode:  key.Inode,
			Until:  record.Until,
			Reason: record.Reason,
		})
	}
	for _, handle := range p.handles {
		payload.Handles = append(payload.Handles, *handle)
	}
	return json.Marshal(payload)
}

// Restore loads a snapshot atomically: the payload is decoded and fully
// validated into fresh state first, and the live state is swapped only when
// everything is valid. Any malformed payload returns ErrBadSnapshot and
// leaves the current state untouched. Handle states are restored exactly as
// recorded; no handle is upgraded to open.
func (p *CredentialOpenPin) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotPayload(payload); err != nil {
		return ErrBadSnapshot
	}

	newPaths := make(map[string]*pathEntry, len(payload.Paths))
	for _, item := range payload.Paths {
		if _, duplicate := newPaths[item.Path]; duplicate {
			return ErrBadSnapshot
		}
		newPaths[item.Path] = &pathEntry{
			meta:        item.Meta,
			differences: append([]string(nil), item.Differences...),
		}
	}

	newQuarantines := make(map[identityKey]*quarantineRecord, len(payload.Quarantines))
	for _, item := range payload.Quarantines {
		key := identityKey{Device: item.Device, Inode: item.Inode}
		if _, duplicate := newQuarantines[key]; duplicate {
			return ErrBadSnapshot
		}
		newQuarantines[key] = &quarantineRecord{Until: item.Until, Reason: item.Reason}
	}

	newHandles := make(map[string]*OpenHandle, len(payload.Handles))
	for _, handle := range payload.Handles {
		if handle.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := newHandles[handle.ID]; duplicate {
			return ErrBadSnapshot
		}
		if handle.State != HandleOpen && handle.State != HandleClosed {
			return ErrBadSnapshot
		}
		restored := handle
		newHandles[handle.ID] = &restored
	}

	p.mu.Lock()
	p.cfg = payload.Config
	p.tick = payload.Tick
	p.paths = newPaths
	p.quarantines = newQuarantines
	p.handles = newHandles
	p.nextSeq = payload.NextSeq
	p.mu.Unlock()
	return nil
}

func validateSnapshotPayload(payload snapshotPayload) error {
	if payload.Version != 0 && payload.Version != 1 {
		return errors.New("unsupported snapshot version")
	}
	for _, item := range payload.Paths {
		if strings.TrimSpace(item.Path) == "" {
			return errors.New("snapshot path is empty")
		}
		if item.Meta.Device == 0 || item.Meta.Inode == 0 || strings.TrimSpace(item.Meta.Owner) == "" {
			return errors.New("snapshot path identity is invalid")
		}
	}
	for _, item := range payload.Quarantines {
		if item.Device == 0 || item.Inode == 0 {
			return errors.New("snapshot quarantine identity is invalid")
		}
	}
	return nil
}

// identityKeyOf derives the object identity key from file metadata.
func identityKeyOf(meta FileMeta) identityKey {
	return identityKey{Device: meta.Device, Inode: meta.Inode}
}

// activeQuarantineLocked returns the record for key when its deadline has not
// been reached yet. The caller must hold p.mu.
func (p *CredentialOpenPin) activeQuarantineLocked(key identityKey) (*quarantineRecord, bool) {
	record, ok := p.quarantines[key]
	if !ok {
		return nil, false
	}
	if p.tick >= record.Until {
		return record, false
	}
	return record, true
}

// imposeQuarantineLocked records one object-level quarantine with the
// deadline derived from the current logical tick. Repeated failures for the
// same object share one ledger record instead of creating per-path entries.
// The caller must hold p.mu.
func (p *CredentialOpenPin) imposeQuarantineLocked(key identityKey, reason string) int64 {
	until := p.tick + p.cfg.QuarantineTicks
	if record, exists := p.quarantines[key]; exists {
		record.Until = until
		record.Reason = reason
	} else {
		p.quarantines[key] = &quarantineRecord{Until: until, Reason: reason}
	}
	return until
}

// createHandleLocked allocates and stores a new open handle. The caller must
// hold p.mu.
func (p *CredentialOpenPin) createHandleLocked(path string, meta FileMeta) *OpenHandle {
	p.nextSeq++
	handle := &OpenHandle{
		ID:       fmt.Sprintf("credential-handle-%d", p.nextSeq),
		Path:     path,
		Meta:     meta,
		OpenedAt: p.tick,
		State:    HandleOpen,
	}
	p.handles[handle.ID] = handle
	return handle
}

// identityDifferences compares two identities across the five covered fields
// in the fixed order: device, inode, owner, mode, size.
func identityDifferences(want, got FileMeta) []string {
	diffs := make([]string, 0, 5)
	if want.Device != got.Device {
		diffs = append(diffs, "device")
	}
	if want.Inode != got.Inode {
		diffs = append(diffs, "inode")
	}
	if want.Owner != got.Owner {
		diffs = append(diffs, "owner")
	}
	if want.Mode != got.Mode {
		diffs = append(diffs, "mode")
	}
	if want.Size != got.Size {
		diffs = append(diffs, "size")
	}
	return diffs
}
