package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidMail        = errors.New("invalid mail id")
	ErrInvalidSource      = errors.New("invalid source")
	ErrInvalidAttachment  = errors.New("invalid attachment spec")
	ErrInvalidExpire      = errors.New("invalid expire tick")
	ErrAttachmentLimit    = errors.New("attachment limit reached")
	ErrMailExists         = errors.New("mail already exists")
	ErrMailLimit          = errors.New("mail limit reached")
	ErrMailNotFound       = errors.New("mail not found")
	ErrAttachmentNotFound = errors.New("attachment not found")
	ErrMailExpired        = errors.New("mail expired")
	ErrAlreadyClaimed     = errors.New("attachment already claimed")
	ErrAlreadyReturned    = errors.New("attachment already returned")
	ErrBackpackFull       = errors.New("backpack has no room")
	ErrTickRegression     = errors.New("tick regression")
	ErrMailNotExpired     = errors.New("mail not expired")
	ErrBadSnapshot        = errors.New("malformed mail snapshot")
)

// Mail states.
const (
	MailPending  = "pending"
	MailClaimed  = "claimed"
	MailReturned = "returned"
)

// Attachment states.
const (
	AttachmentPending  = "pending"
	AttachmentClaimed  = "claimed"
	AttachmentReturned = "returned"
)

// MailConfig carries the hard limits of the module.
type MailConfig struct {
	MaxMails              int
	MaxAttachmentsPerMail int
	BackpackSlots         int
}

// AttachmentSpec describes one attachment at delivery time.
type AttachmentSpec struct {
	ItemID string
	Count  int
	Slots  int
}

// Attachment is one stored attachment and its terminal state.
type Attachment struct {
	MailID string `json:"mail_id"`
	Seq    int    `json:"seq"`
	ItemID string `json:"item_id"`
	Count  int    `json:"count"`
	Slots  int    `json:"slots"`
	State  string `json:"state"`
}

// MailRecord is one mail and its attachments.
type MailRecord struct {
	MailID      string       `json:"mail_id"`
	Source      string       `json:"source"`
	State       string       `json:"state"`
	ExpireTick  uint64       `json:"expire_tick"`
	Attachments []Attachment `json:"attachments"`
}

// ClaimResult reports which attachments were claimed or returned.
type ClaimResult struct {
	MailID       string
	ClaimedSeqs  []int
	ReturnedSeqs []int
	State        string
	Reason       string
}

// ReturnRecord is one attachment returned to its source.
type ReturnRecord struct {
	Source string `json:"source"`
	MailID string `json:"mail_id"`
	Seq    int    `json:"seq"`
	ItemID string `json:"item_id"`
	Count  int    `json:"count"`
	Slots  int    `json:"slots"`
}

// MailAttachmentWarden owns mails, attachment claims and expiry returns.
type MailAttachmentWarden struct {
	mu    sync.Mutex
	cfg   MailConfig
	tick  uint64
	used  int
	mails map[string]struct{}
}

// NewMailAttachmentWarden builds an empty module with the given limits.
func NewMailAttachmentWarden(cfg MailConfig) *MailAttachmentWarden {
	return &MailAttachmentWarden{cfg: cfg, mails: make(map[string]struct{})}
}

// Config returns the limits the module was built with.
func (w *MailAttachmentWarden) Config() MailConfig {
	return w.cfg
}

// SetTick moves the logical tick forward.
func (w *MailAttachmentWarden) SetTick(tick uint64) error {
	return errNotImplemented
}

// Tick returns the current logical tick.
func (w *MailAttachmentWarden) Tick() uint64 {
	return 0
}

// DeliverMail stores one mail with numbered attachments.
func (w *MailAttachmentWarden) DeliverMail(mailID, source string, attachments []AttachmentSpec, expireTick uint64) (MailRecord, error) {
	return MailRecord{}, errNotImplemented
}

// ClaimOne claims exactly one pending attachment.
func (w *MailAttachmentWarden) ClaimOne(mailID string, seq int) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// ClaimAll claims every pending attachment all or nothing.
func (w *MailAttachmentWarden) ClaimAll(mailID string) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// ExpireScan returns every pending attachment of expired mails to its source.
func (w *MailAttachmentWarden) ExpireScan() []string {
	return nil
}

// ReturnOnExpire returns the remaining attachments of one expired mail.
func (w *MailAttachmentWarden) ReturnOnExpire(mailID string) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// MailStateOf returns one mail record.
func (w *MailAttachmentWarden) MailStateOf(mailID string) (MailRecord, bool) {
	return MailRecord{}, false
}

// AttachmentStateOf returns one attachment record.
func (w *MailAttachmentWarden) AttachmentStateOf(mailID string, seq int) (Attachment, bool) {
	return Attachment{}, false
}

// ReturnRecords lists return records of one source ordered by mail and sequence.
func (w *MailAttachmentWarden) ReturnRecords(source string) []ReturnRecord {
	return nil
}

// BackpackUsed returns the number of backpack slots currently taken.
func (w *MailAttachmentWarden) BackpackUsed() int {
	return 0
}

// Snapshot exports tick, mails, backpack usage and return records.
func (w *MailAttachmentWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (w *MailAttachmentWarden) Restore(data []byte) error {
	return errNotImplemented
}
