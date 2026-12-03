package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ShmSegmentWarden owns named segments, generations and attachments.
type ShmSegmentWarden struct {
	cfg SegmentConfig
	mu  sync.Mutex
}

// NewShmSegmentWarden builds an empty warden with the given limits.
func NewShmSegmentWarden(cfg SegmentConfig) *ShmSegmentWarden {
	return &ShmSegmentWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *ShmSegmentWarden) Config() SegmentConfig {
	return w.cfg
}

// Create publishes one named segment generation.
func (w *ShmSegmentWarden) Create(namespace, name, owner string, mode int) (Segment, error) {
	return Segment{}, errNotImplemented
}

// Attach attaches one peer to the current generation of a name.
func (w *ShmSegmentWarden) Attach(namespace, name, peer string) (Attachment, error) {
	return Attachment{}, errNotImplemented
}

// AttachGeneration attaches one peer to an explicit generation.
func (w *ShmSegmentWarden) AttachGeneration(namespace, name string, generation uint64, peer string) (Attachment, error) {
	return Attachment{}, errNotImplemented
}

// Detach releases one attachment and may destroy the segment body.
func (w *ShmSegmentWarden) Detach(attachmentID string) (Detachment, error) {
	return Detachment{}, errNotImplemented
}

// Unlink removes the directory entry and leaves a tombstone.
func (w *ShmSegmentWarden) Unlink(namespace, name string) (Segment, error) {
	return Segment{}, errNotImplemented
}

// SegmentOf returns the current segment of one name.
func (w *ShmSegmentWarden) SegmentOf(namespace, name string) (Segment, bool) {
	return Segment{}, false
}

// SegmentByID returns one segment generation.
func (w *ShmSegmentWarden) SegmentByID(segmentID string) (Segment, bool) {
	return Segment{}, false
}

// GenerationOf reports the current generation of one name.
func (w *ShmSegmentWarden) GenerationOf(namespace, name string) (uint64, bool) {
	return 0, false
}

// AttachCount reports the live attachment count of one segment.
func (w *ShmSegmentWarden) AttachCount(segmentID string) (int, bool) {
	return 0, false
}

// ListAttachments lists the live attachments of one segment.
func (w *ShmSegmentWarden) ListAttachments(segmentID string) []Attachment {
	return nil
}

// AuditEvents returns the ordered audit records.
func (w *ShmSegmentWarden) AuditEvents() []AuditEvent {
	return nil
}

// Snapshot exports segments, attachments and audit records.
func (w *ShmSegmentWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (w *ShmSegmentWarden) Restore(data []byte) error {
	return errNotImplemented
}
