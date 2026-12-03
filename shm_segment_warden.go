package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

var (
	ErrInvalidNamespace   = errors.New("invalid namespace")
	ErrInvalidName        = errors.New("invalid segment name")
	ErrNameTooLong        = errors.New("segment name too long")
	ErrInvalidOwner       = errors.New("invalid owner")
	ErrModeRange          = errors.New("mode outside range")
	ErrSegmentExists      = errors.New("segment name already live")
	ErrSegmentNotFound    = errors.New("segment not found")
	ErrSegmentLimit       = errors.New("segment limit reached")
	ErrSegmentUnlinked    = errors.New("segment name unlinked")
	ErrSegmentDestroyed   = errors.New("segment destroyed")
	ErrStaleGeneration    = errors.New("stale segment generation")
	ErrGenerationLimit    = errors.New("generation limit reached")
	ErrInvalidPeer        = errors.New("invalid peer")
	ErrAttachmentLimit    = errors.New("attachment limit reached")
	ErrAttachmentNotFound = errors.New("attachment not found")
	ErrAttachmentReleased = errors.New("attachment already released")
	ErrBadSnapshot        = errors.New("malformed segment snapshot")
)

// Segment states.
const (
	SegmentLive      = "live"
	SegmentUnlinked  = "unlinked"
	SegmentDestroyed = "destroyed"
)

// Audit event kinds.
const (
	AuditCreated   = "created"
	AuditAttached  = "attached"
	AuditDetached  = "detached"
	AuditUnlinked  = "unlinked"
	AuditDestroyed = "destroyed"
)

const snapshotVersion = 1

// SegmentConfig carries the hard limits of the warden.
type SegmentConfig struct {
	MaxSegments         int
	MaxAttachPerSegment int
	MaxNameLength       int
	MaxGeneration       uint64
}

// Segment is one shared memory segment body with its generation.
type Segment struct {
	ID           string
	Namespace    string
	Name         string
	Owner        string
	Mode         int
	Generation   uint64
	State        string
	AttachCount  int
	CreatedSeq   uint64
	UnlinkedSeq  uint64
	DestroyedSeq uint64
}

// Attachment is one peer attached to a segment generation.
type Attachment struct {
	ID         string
	SegmentID  string
	Peer       string
	Generation uint64
	Active     bool
}

// Detachment reports the outcome of one separation.
type Detachment struct {
	AttachmentID string
	SegmentID    string
	Remaining    int
	Destroyed    bool
}

// AuditEvent is one ordered record of segment activity.
type AuditEvent struct {
	Seq       uint64
	Kind      string
	SegmentID string
	Peer      string
	Detail    string
}

type segmentName struct {
	namespace         string
	name              string
	currentGeneration uint64
	nextGeneration    uint64
	generations       map[uint64]*Segment
}

// ShmSegmentWarden owns named segments, generations and attachments.
type ShmSegmentWarden struct {
	cfg SegmentConfig
	mu  sync.Mutex

	segments         map[string]*Segment
	names            map[string]*segmentName
	attachments      map[string]*Attachment
	attachmentOrder  []*Attachment
	audit            []AuditEvent
	nextSeq          uint64
	nextSegmentID    uint64
	nextAttachmentID uint64
}

// NewShmSegmentWarden builds an empty warden with the given limits.
func NewShmSegmentWarden(cfg SegmentConfig) *ShmSegmentWarden {
	return &ShmSegmentWarden{
		cfg:         cfg,
		segments:    make(map[string]*Segment),
		names:       make(map[string]*segmentName),
		attachments: make(map[string]*Attachment),
	}
}

// Config returns the limits the warden was built with.
func (w *ShmSegmentWarden) Config() SegmentConfig {
	return w.cfg
}

// Create publishes one named segment generation.
func (w *ShmSegmentWarden) Create(namespace, name, owner string, mode int) (Segment, error) {
	namespace = strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)
	owner = strings.TrimSpace(owner)

	if namespace == "" {
		return Segment{}, ErrInvalidNamespace
	}
	if name == "" {
		return Segment{}, ErrInvalidName
	}
	if owner == "" {
		return Segment{}, ErrInvalidOwner
	}
	if utf8.RuneCountInString(name) > w.cfg.MaxNameLength {
		return Segment{}, ErrNameTooLong
	}
	if mode < 0 || mode > 0o777 {
		return Segment{}, ErrModeRange
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	key := nameKey(namespace, name)
	if existing, ok := w.names[key]; ok {
		if body := existing.generations[existing.currentGeneration]; body != nil && body.State == SegmentLive {
			return Segment{}, ErrSegmentExists
		}
	}

	if w.nonDestroyedSegmentsLocked() >= w.cfg.MaxSegments {
		return Segment{}, ErrSegmentLimit
	}

	nextGeneration := uint64(1)
	if existing, ok := w.names[key]; ok {
		if existing.nextGeneration > nextGeneration {
			nextGeneration = existing.nextGeneration
		}
		if existing.generations[nextGeneration] != nil {
			return Segment{}, ErrGenerationLimit
		}
	}
	if nextGeneration > w.cfg.MaxGeneration {
		return Segment{}, ErrGenerationLimit
	}

	segmentID := w.allocateSegmentIDLocked()
	seq := w.appendAuditLocked(AuditCreated, segmentID, "", fmt.Sprintf("generation=%d owner=%q mode=%#o", nextGeneration, owner, mode))
	body := &Segment{
		ID:         segmentID,
		Namespace:  namespace,
		Name:       name,
		Owner:      owner,
		Mode:       mode,
		Generation: nextGeneration,
		State:      SegmentLive,
		CreatedSeq: seq,
	}

	entry := w.names[key]
	if entry == nil {
		entry = &segmentName{
			namespace:      namespace,
			name:           name,
			nextGeneration: followingGeneration(nextGeneration),
			generations:    make(map[uint64]*Segment),
		}
		w.names[key] = entry
	} else {
		entry.nextGeneration = followingGeneration(nextGeneration)
	}
	entry.currentGeneration = nextGeneration
	entry.generations[nextGeneration] = body
	w.segments[segmentID] = body

	return *body, nil
}

// Attach attaches one peer to the current generation of a name.
func (w *ShmSegmentWarden) Attach(namespace, name, peer string) (Attachment, error) {
	namespace = strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	entry := w.names[nameKey(namespace, name)]
	if entry == nil {
		return Attachment{}, ErrSegmentNotFound
	}
	body := entry.generations[entry.currentGeneration]
	if body == nil || body.State == SegmentDestroyed {
		return Attachment{}, ErrSegmentNotFound
	}
	if body.State == SegmentUnlinked {
		return Attachment{}, ErrSegmentUnlinked
	}

	peer = strings.TrimSpace(peer)
	if peer == "" {
		return Attachment{}, ErrInvalidPeer
	}
	return w.attachToBodyLocked(body, peer, true)
}

// AttachGeneration attaches one peer to an explicit generation.
func (w *ShmSegmentWarden) AttachGeneration(namespace, name string, generation uint64, peer string) (Attachment, error) {
	namespace = strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	entry := w.names[nameKey(namespace, name)]
	if entry == nil {
		return Attachment{}, ErrSegmentNotFound
	}
	body := entry.generations[generation]
	if body == nil {
		return Attachment{}, ErrSegmentNotFound
	}
	if body.State == SegmentDestroyed {
		return Attachment{}, ErrSegmentDestroyed
	}
	if generation != entry.currentGeneration {
		return Attachment{}, ErrStaleGeneration
	}
	if body.State == SegmentUnlinked {
		return Attachment{}, ErrSegmentUnlinked
	}

	peer = strings.TrimSpace(peer)
	if peer == "" {
		return Attachment{}, ErrInvalidPeer
	}
	return w.attachToBodyLocked(body, peer, false)
}

func (w *ShmSegmentWarden) attachToBodyLocked(body *Segment, peer string, checkUnlinked bool) (Attachment, error) {
	if checkUnlinked {
		if body.State == SegmentUnlinked {
			return Attachment{}, ErrSegmentUnlinked
		}
		if body.State == SegmentDestroyed {
			return Attachment{}, ErrSegmentNotFound
		}
	} else {
		if body.State == SegmentDestroyed {
			return Attachment{}, ErrSegmentDestroyed
		}
		if body.State == SegmentUnlinked {
			return Attachment{}, ErrSegmentUnlinked
		}
	}

	if body.AttachCount >= w.cfg.MaxAttachPerSegment {
		return Attachment{}, ErrAttachmentLimit
	}

	attachmentID := w.allocateAttachmentIDLocked()
	attachment := &Attachment{
		ID:         attachmentID,
		SegmentID:  body.ID,
		Peer:       peer,
		Generation: body.Generation,
		Active:     true,
	}
	body.AttachCount++
	w.attachments[attachmentID] = attachment
	w.attachmentOrder = append(w.attachmentOrder, attachment)
	w.appendAuditLocked(AuditAttached, body.ID, peer, fmt.Sprintf("generation=%d", body.Generation))
	return *attachment, nil
}

// Detach releases one attachment and may destroy the segment body.
func (w *ShmSegmentWarden) Detach(attachmentID string) (Detachment, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	attachment := w.attachments[attachmentID]
	if attachment == nil {
		return Detachment{}, ErrAttachmentNotFound
	}
	if !attachment.Active {
		return Detachment{}, ErrAttachmentReleased
	}
	body := w.segments[attachment.SegmentID]
	if body == nil {
		return Detachment{}, ErrAttachmentNotFound
	}

	attachment.Active = false
	if body.AttachCount > 0 {
		body.AttachCount--
	}
	w.appendAuditLocked(AuditDetached, body.ID, attachment.Peer, fmt.Sprintf("generation=%d remaining=%d", body.Generation, body.AttachCount))

	destroyed := false
	if body.State == SegmentUnlinked && body.AttachCount == 0 {
		w.destroyLocked(body)
		destroyed = true
	}

	return Detachment{
		AttachmentID: attachment.ID,
		SegmentID:    body.ID,
		Remaining:    body.AttachCount,
		Destroyed:    destroyed,
	}, nil
}

// Unlink removes the directory entry and leaves a tombstone.
func (w *ShmSegmentWarden) Unlink(namespace, name string) (Segment, error) {
	namespace = strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	entry := w.names[nameKey(namespace, name)]
	if entry == nil {
		return Segment{}, ErrSegmentNotFound
	}
	body := entry.generations[entry.currentGeneration]
	if body == nil {
		return Segment{}, ErrSegmentNotFound
	}
	if body.State != SegmentLive {
		return *body, nil
	}

	body.State = SegmentUnlinked
	body.UnlinkedSeq = w.appendAuditLocked(AuditUnlinked, body.ID, "", fmt.Sprintf("generation=%d", body.Generation))
	if body.AttachCount == 0 {
		w.destroyLocked(body)
	}
	return *body, nil
}

func (w *ShmSegmentWarden) destroyLocked(body *Segment) {
	if body.State == SegmentDestroyed {
		return
	}
	body.State = SegmentDestroyed
	body.DestroyedSeq = w.appendAuditLocked(AuditDestroyed, body.ID, "", fmt.Sprintf("generation=%d", body.Generation))
}

// SegmentOf returns the current segment of one name.
func (w *ShmSegmentWarden) SegmentOf(namespace, name string) (Segment, bool) {
	namespace = strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	entry := w.names[nameKey(namespace, name)]
	if entry == nil {
		return Segment{}, false
	}
	body := entry.generations[entry.currentGeneration]
	if body == nil {
		return Segment{}, false
	}
	return *body, true
}

// SegmentByID returns one segment generation.
func (w *ShmSegmentWarden) SegmentByID(segmentID string) (Segment, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	body := w.segments[segmentID]
	if body == nil {
		return Segment{}, false
	}
	return *body, true
}

// GenerationOf reports the current generation of one name.
func (w *ShmSegmentWarden) GenerationOf(namespace, name string) (uint64, bool) {
	namespace = strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	entry := w.names[nameKey(namespace, name)]
	if entry == nil || entry.generations[entry.currentGeneration] == nil {
		return 0, false
	}
	return entry.currentGeneration, true
}

// AttachCount reports the live attachment count of one segment.
func (w *ShmSegmentWarden) AttachCount(segmentID string) (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	body := w.segments[segmentID]
	if body == nil {
		return 0, false
	}
	return body.AttachCount, true
}

// ListAttachments lists the live attachments of one segment.
func (w *ShmSegmentWarden) ListAttachments(segmentID string) []Attachment {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	if w.segments[segmentID] == nil {
		return nil
	}
	var result []Attachment
	for _, attachment := range w.attachmentOrder {
		if attachment.SegmentID == segmentID && attachment.Active {
			result = append(result, *attachment)
		}
	}
	return result
}

// AuditEvents returns the ordered audit records.
func (w *ShmSegmentWarden) AuditEvents() []AuditEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	if len(w.audit) == 0 {
		return nil
	}
	result := make([]AuditEvent, len(w.audit))
	copy(result, w.audit)
	return result
}

func (w *ShmSegmentWarden) initLocked() {
	if w.segments == nil {
		w.segments = make(map[string]*Segment)
	}
	if w.names == nil {
		w.names = make(map[string]*segmentName)
	}
	if w.attachments == nil {
		w.attachments = make(map[string]*Attachment)
	}
}

func (w *ShmSegmentWarden) allocateSegmentIDLocked() string {
	for {
		w.nextSegmentID++
		id := fmt.Sprintf("seg-%d", w.nextSegmentID)
		if _, exists := w.segments[id]; !exists {
			return id
		}
	}
}

func (w *ShmSegmentWarden) allocateAttachmentIDLocked() string {
	for {
		w.nextAttachmentID++
		id := fmt.Sprintf("att-%d", w.nextAttachmentID)
		if _, exists := w.attachments[id]; !exists {
			return id
		}
	}
}

func (w *ShmSegmentWarden) appendAuditLocked(kind, segmentID, peer, detail string) uint64 {
	w.nextSeq++
	event := AuditEvent{
		Seq:       w.nextSeq,
		Kind:      kind,
		SegmentID: segmentID,
		Peer:      peer,
		Detail:    detail,
	}
	w.audit = append(w.audit, event)
	return event.Seq
}

func (w *ShmSegmentWarden) nonDestroyedSegmentsLocked() int {
	count := 0
	for _, body := range w.segments {
		if body.State != SegmentDestroyed {
			count++
		}
	}
	return count
}

func nameKey(namespace, name string) string {
	return namespace + "\x00" + name
}

func followingGeneration(generation uint64) uint64 {
	if generation == ^uint64(0) {
		return generation
	}
	return generation + 1
}

type snapshotName struct {
	Namespace         string `json:"namespace"`
	Name              string `json:"name"`
	CurrentGeneration uint64 `json:"current_generation"`
	NextGeneration    uint64 `json:"next_generation"`
}

type snapshotDocument struct {
	Version          int            `json:"version"`
	Segments         []Segment      `json:"segments"`
	Attachments      []Attachment   `json:"attachments"`
	Names            []snapshotName `json:"names"`
	AuditEvents      []AuditEvent   `json:"audit_events"`
	NextSeq          uint64         `json:"next_seq"`
	NextSegmentID    uint64         `json:"next_segment_id"`
	NextAttachmentID uint64         `json:"next_attachment_id"`
}

// Snapshot exports segments, attachments and audit records.
func (w *ShmSegmentWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	segments := make([]Segment, 0, len(w.segments))
	for _, body := range w.segments {
		segments = append(segments, *body)
	}
	sort.Slice(segments, func(i, j int) bool {
		return segments[i].ID < segments[j].ID
	})

	attachments := make([]Attachment, 0, len(w.attachmentOrder))
	for _, attachment := range w.attachmentOrder {
		attachments = append(attachments, *attachment)
	}

	names := make([]snapshotName, 0, len(w.names))
	for _, entry := range w.names {
		names = append(names, snapshotName{
			Namespace:         entry.namespace,
			Name:              entry.name,
			CurrentGeneration: entry.currentGeneration,
			NextGeneration:    entry.nextGeneration,
		})
	}
	sort.Slice(names, func(i, j int) bool {
		if names[i].Namespace == names[j].Namespace {
			return names[i].Name < names[j].Name
		}
		return names[i].Namespace < names[j].Namespace
	})

	audit := make([]AuditEvent, len(w.audit))
	copy(audit, w.audit)
	document := snapshotDocument{
		Version:          snapshotVersion,
		Segments:         segments,
		Attachments:      attachments,
		Names:            names,
		AuditEvents:      audit,
		NextSeq:          w.nextSeq,
		NextSegmentID:    w.nextSegmentID,
		NextAttachmentID: w.nextAttachmentID,
	}
	data, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (w *ShmSegmentWarden) Restore(data []byte) error {
	if !snapshotFieldsPresent(data) {
		return ErrBadSnapshot
	}

	var document snapshotDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != nil {
		if !errors.Is(err, io.EOF) {
			return ErrBadSnapshot
		}
	} else {
		return ErrBadSnapshot
	}
	if document.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	segments := make(map[string]*Segment, len(document.Segments))
	attachmentMap := make([]*Attachment, 0, len(document.Attachments))
	names := make(map[string]*segmentName, len(document.Names))
	activeBySegment := make(map[string]int)

	for i := range document.Segments {
		body := document.Segments[i]
		if !validSegmentForRestore(body) {
			return ErrBadSnapshot
		}
		if _, exists := segments[body.ID]; exists {
			return ErrBadSnapshot
		}
		clone := body
		segments[body.ID] = &clone
	}

	for _, name := range document.Names {
		if strings.TrimSpace(name.Namespace) != name.Namespace || name.Namespace == "" ||
			strings.TrimSpace(name.Name) != name.Name || name.Name == "" {
			return ErrBadSnapshot
		}
		key := nameKey(name.Namespace, name.Name)
		if _, exists := names[key]; exists {
			return ErrBadSnapshot
		}
		if name.CurrentGeneration == 0 || name.NextGeneration <= name.CurrentGeneration {
			if name.CurrentGeneration != ^uint64(0) || name.NextGeneration != ^uint64(0) {
				return ErrBadSnapshot
			}
		}
		if utf8.RuneCountInString(name.Name) > w.cfg.MaxNameLength {
			return ErrBadSnapshot
		}
		names[key] = &segmentName{
			namespace:         name.Namespace,
			name:              name.Name,
			currentGeneration: name.CurrentGeneration,
			nextGeneration:    name.NextGeneration,
			generations:       make(map[uint64]*Segment),
		}
	}

	for _, body := range segments {
		key := nameKey(body.Namespace, body.Name)
		entry := names[key]
		if entry == nil {
			return ErrBadSnapshot
		}
		if body.Generation > entry.nextGeneration ||
			(body.Generation == entry.nextGeneration && entry.nextGeneration != ^uint64(0)) {
			return ErrBadSnapshot
		}
		if body.Generation > w.cfg.MaxGeneration {
			return ErrBadSnapshot
		}
		if _, exists := entry.generations[body.Generation]; exists {
			return ErrBadSnapshot
		}
		entry.generations[body.Generation] = body
	}
	for _, entry := range names {
		if entry.generations[entry.currentGeneration] == nil {
			return ErrBadSnapshot
		}
	}

	for i := range document.Attachments {
		attachment := document.Attachments[i]
		if !validAttachmentForRestore(attachment) {
			return ErrBadSnapshot
		}
		if segments[attachment.SegmentID] == nil {
			return ErrBadSnapshot
		}
		body := segments[attachment.SegmentID]
		if attachment.Generation != body.Generation {
			return ErrBadSnapshot
		}
		if attachment.Active {
			activeBySegment[attachment.SegmentID]++
		}
		clone := attachment
		attachmentMap = append(attachmentMap, &clone)
	}
	attachmentByID := make(map[string]*Attachment, len(attachmentMap))
	for _, attachment := range attachmentMap {
		if attachmentByID[attachment.ID] != nil {
			return ErrBadSnapshot
		}
		attachmentByID[attachment.ID] = attachment
	}
	for id, body := range segments {
		if activeBySegment[id] != body.AttachCount {
			return ErrBadSnapshot
		}
		if body.AttachCount > w.cfg.MaxAttachPerSegment {
			return ErrBadSnapshot
		}
		if body.State == SegmentDestroyed && body.AttachCount != 0 {
			return ErrBadSnapshot
		}
	}
	nonDestroyed := 0
	for _, body := range segments {
		if body.State != SegmentDestroyed {
			nonDestroyed++
		}
	}
	if nonDestroyed > w.cfg.MaxSegments {
		return ErrBadSnapshot
	}

	var maxAudit uint64
	previousSeq := uint64(0)
	audit := make([]AuditEvent, len(document.AuditEvents))
	for i, event := range document.AuditEvents {
		if event.Seq == 0 || event.Seq <= previousSeq || !validAuditKind(event.Kind) {
			return ErrBadSnapshot
		}
		if segments[event.SegmentID] == nil {
			return ErrBadSnapshot
		}
		previousSeq = event.Seq
		if event.Seq > maxAudit {
			maxAudit = event.Seq
		}
		audit[i] = event
	}
	for _, body := range segments {
		if body.CreatedSeq > maxAudit || body.UnlinkedSeq > maxAudit || body.DestroyedSeq > maxAudit {
			return ErrBadSnapshot
		}
	}
	if maxAudit == ^uint64(0) {
		return ErrBadSnapshot
	}
	nextSeq := document.NextSeq
	if nextSeq <= maxAudit {
		nextSeq = maxAudit + 1
	}
	if nextSeq == 0 {
		nextSeq = 1
	}
	if nextSeq == ^uint64(0) {
		return ErrBadSnapshot
	}

	nextSegmentID := document.NextSegmentID
	nextAttachmentID := document.NextAttachmentID
	if nextSegmentID == ^uint64(0) || nextAttachmentID == ^uint64(0) {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.segments = segments
	w.names = names
	w.attachments = attachmentByID
	w.attachmentOrder = attachmentMap
	w.audit = audit
	w.nextSeq = nextSeq
	w.nextSegmentID = nextSegmentID
	w.nextAttachmentID = nextAttachmentID
	return nil
}

func snapshotFieldsPresent(data []byte) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return false
	}
	required := []string{
		"version",
		"segments",
		"attachments",
		"names",
		"audit_events",
		"next_seq",
		"next_segment_id",
		"next_attachment_id",
	}
	for _, key := range required {
		raw, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return false
		}
	}
	return true
}

func validSegmentForRestore(body Segment) bool {
	if body.ID == "" || body.Namespace == "" || body.Name == "" || body.Owner == "" {
		return false
	}
	if strings.TrimSpace(body.Namespace) != body.Namespace ||
		strings.TrimSpace(body.Name) != body.Name ||
		strings.TrimSpace(body.Owner) != body.Owner {
		return false
	}
	if body.Mode < 0 || body.Mode > 0o777 || body.Generation == 0 {
		return false
	}
	if body.AttachCount < 0 || body.CreatedSeq == 0 {
		return false
	}
	switch body.State {
	case SegmentLive:
		return body.UnlinkedSeq == 0 && body.DestroyedSeq == 0
	case SegmentUnlinked:
		return body.UnlinkedSeq != 0 && body.DestroyedSeq == 0 && body.AttachCount > 0
	case SegmentDestroyed:
		return body.UnlinkedSeq != 0 && body.DestroyedSeq != 0 && body.DestroyedSeq > body.UnlinkedSeq
	default:
		return false
	}
}

func validAttachmentForRestore(attachment Attachment) bool {
	if attachment.ID == "" || attachment.SegmentID == "" || attachment.Peer == "" || attachment.Generation == 0 {
		return false
	}
	return strings.TrimSpace(attachment.Peer) == attachment.Peer
}

func validAuditKind(kind string) bool {
	switch kind {
	case AuditCreated, AuditAttached, AuditDetached, AuditUnlinked, AuditDestroyed:
		return true
	default:
		return false
	}
}
