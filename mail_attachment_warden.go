package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	mu      sync.Mutex
	cfg     MailConfig
	tick    uint64
	used    int
	mails   map[string]*MailRecord
	returns []ReturnRecord
}

// NewMailAttachmentWarden builds an empty module with the given limits.
func NewMailAttachmentWarden(cfg MailConfig) *MailAttachmentWarden {
	return &MailAttachmentWarden{cfg: cfg, mails: make(map[string]*MailRecord)}
}

// Config returns the limits the module was built with.
func (w *MailAttachmentWarden) Config() MailConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// SetTick moves the logical tick forward.
func (w *MailAttachmentWarden) SetTick(tick uint64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if tick < w.tick {
		return ErrTickRegression
	}
	w.tick = tick
	return nil
}

// Tick returns the current logical tick.
func (w *MailAttachmentWarden) Tick() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.tick
}

// DeliverMail stores one mail with numbered attachments.
func (w *MailAttachmentWarden) DeliverMail(mailID, source string, attachments []AttachmentSpec, expireTick uint64) (MailRecord, error) {
	mailID = strings.TrimSpace(mailID)
	source = strings.TrimSpace(source)
	if mailID == "" {
		return MailRecord{}, ErrInvalidMail
	}
	if source == "" {
		return MailRecord{}, ErrInvalidSource
	}
	if len(attachments) == 0 {
		return MailRecord{}, ErrInvalidMail
	}
	for _, spec := range attachments {
		if strings.TrimSpace(spec.ItemID) == "" || spec.Count <= 0 || spec.Slots <= 0 {
			return MailRecord{}, ErrInvalidAttachment
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if expireTick <= w.tick {
		return MailRecord{}, ErrInvalidExpire
	}
	if len(attachments) > w.cfg.MaxAttachmentsPerMail {
		return MailRecord{}, ErrAttachmentLimit
	}
	if _, ok := w.mails[mailID]; ok {
		return MailRecord{}, ErrMailExists
	}
	if len(w.mails) >= w.cfg.MaxMails {
		return MailRecord{}, ErrMailLimit
	}

	rec := &MailRecord{
		MailID:     mailID,
		Source:     source,
		State:      MailPending,
		ExpireTick: expireTick,
	}
	for i, spec := range attachments {
		rec.Attachments = append(rec.Attachments, Attachment{
			MailID: mailID,
			Seq:    i + 1,
			ItemID: strings.TrimSpace(spec.ItemID),
			Count:  spec.Count,
			Slots:  spec.Slots,
			State:  AttachmentPending,
		})
	}
	w.mails[mailID] = rec
	return copyMail(rec), nil
}

// ClaimOne claims exactly one pending attachment.
func (w *MailAttachmentWarden) ClaimOne(mailID string, seq int) (ClaimResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	mail, ok := w.mails[strings.TrimSpace(mailID)]
	if !ok {
		return ClaimResult{}, ErrMailNotFound
	}
	if w.tick >= mail.ExpireTick {
		return ClaimResult{}, ErrMailExpired
	}
	att := findAttachment(mail, seq)
	if att == nil {
		return ClaimResult{}, ErrAttachmentNotFound
	}
	switch att.State {
	case AttachmentClaimed:
		return ClaimResult{}, ErrAlreadyClaimed
	case AttachmentReturned:
		return ClaimResult{}, ErrAlreadyReturned
	}
	if w.used+att.Slots > w.cfg.BackpackSlots {
		return ClaimResult{}, ErrBackpackFull
	}
	att.State = AttachmentClaimed
	w.used += att.Slots
	refreshMailState(mail)
	return ClaimResult{MailID: mail.MailID, ClaimedSeqs: []int{seq}, State: mail.State}, nil
}

// ClaimAll claims every pending attachment all or nothing.
func (w *MailAttachmentWarden) ClaimAll(mailID string) (ClaimResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	mail, ok := w.mails[strings.TrimSpace(mailID)]
	if !ok {
		return ClaimResult{}, ErrMailNotFound
	}
	if w.tick >= mail.ExpireTick {
		return ClaimResult{}, ErrMailExpired
	}
	total := 0
	pending := 0
	returned := 0
	for i := range mail.Attachments {
		switch mail.Attachments[i].State {
		case AttachmentPending:
			pending++
			total += mail.Attachments[i].Slots
		case AttachmentReturned:
			returned++
		}
	}
	if pending == 0 {
		if returned > 0 {
			return ClaimResult{}, ErrAlreadyReturned
		}
		return ClaimResult{}, ErrAlreadyClaimed
	}
	if w.used+total > w.cfg.BackpackSlots {
		return ClaimResult{}, ErrBackpackFull
	}
	seqs := make([]int, 0, pending)
	for i := range mail.Attachments {
		if mail.Attachments[i].State != AttachmentPending {
			continue
		}
		mail.Attachments[i].State = AttachmentClaimed
		w.used += mail.Attachments[i].Slots
		seqs = append(seqs, mail.Attachments[i].Seq)
	}
	refreshMailState(mail)
	return ClaimResult{MailID: mail.MailID, ClaimedSeqs: seqs, State: mail.State}, nil
}

// ExpireScan returns every pending attachment of expired mails to its source.
func (w *MailAttachmentWarden) ExpireScan() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids := make([]string, 0, len(w.mails))
	for id := range w.mails {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var transitioned []string
	for _, id := range ids {
		mail := w.mails[id]
		if w.tick < mail.ExpireTick {
			continue
		}
		if !w.returnPendingLocked(mail) {
			continue
		}
		transitioned = append(transitioned, id)
	}
	return transitioned
}

// ReturnOnExpire returns the remaining attachments of one expired mail.
func (w *MailAttachmentWarden) ReturnOnExpire(mailID string) (ClaimResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	mail, ok := w.mails[strings.TrimSpace(mailID)]
	if !ok {
		return ClaimResult{}, ErrMailNotFound
	}
	if w.tick < mail.ExpireTick {
		return ClaimResult{}, ErrMailNotExpired
	}
	if w.returnPendingLocked(mail) {
		seqs := returnedSeqs(mail)
		return ClaimResult{MailID: mail.MailID, ReturnedSeqs: seqs, State: mail.State}, nil
	}
	if seqs := returnedSeqs(mail); len(seqs) > 0 {
		return ClaimResult{MailID: mail.MailID, ReturnedSeqs: seqs, State: mail.State}, nil
	}
	return ClaimResult{}, ErrAlreadyClaimed
}

// MailStateOf returns one mail record.
func (w *MailAttachmentWarden) MailStateOf(mailID string) (MailRecord, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	mail, ok := w.mails[strings.TrimSpace(mailID)]
	if !ok {
		return MailRecord{}, false
	}
	return copyMail(mail), true
}

// AttachmentStateOf returns one attachment record.
func (w *MailAttachmentWarden) AttachmentStateOf(mailID string, seq int) (Attachment, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	mail, ok := w.mails[strings.TrimSpace(mailID)]
	if !ok {
		return Attachment{}, false
	}
	att := findAttachment(mail, seq)
	if att == nil {
		return Attachment{}, false
	}
	return *att, true
}

// ReturnRecords lists return records of one source ordered by mail and sequence.
func (w *MailAttachmentWarden) ReturnRecords(source string) []ReturnRecord {
	w.mu.Lock()
	defer w.mu.Unlock()
	source = strings.TrimSpace(source)
	var out []ReturnRecord
	for _, rec := range w.returns {
		if rec.Source == source {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MailID != out[j].MailID {
			return out[i].MailID < out[j].MailID
		}
		return out[i].Seq < out[j].Seq
	})
	return out
}

// BackpackUsed returns the number of backpack slots currently taken.
func (w *MailAttachmentWarden) BackpackUsed() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.used
}

type snapshot struct {
	Tick    uint64         `json:"tick"`
	Used    int            `json:"used"`
	Mails   []MailRecord   `json:"mails"`
	Returns []ReturnRecord `json:"return_records"`
}

// Snapshot exports tick, mails, backpack usage and return records.
func (w *MailAttachmentWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	snap := snapshot{
		Tick:    w.tick,
		Used:    w.used,
		Returns: append([]ReturnRecord(nil), w.returns...),
	}
	ids := make([]string, 0, len(w.mails))
	for id := range w.mails {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		snap.Mails = append(snap.Mails, copyMail(w.mails[id]))
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (w *MailAttachmentWarden) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	mails := make(map[string]*MailRecord, len(snap.Mails))
	used := 0
	for i := range snap.Mails {
		mail := snap.Mails[i]
		if mail.MailID == "" || mail.Source == "" || len(mail.Attachments) == 0 {
			return ErrBadSnapshot
		}
		if !validMailState(mail.State) {
			return ErrBadSnapshot
		}
		if _, dup := mails[mail.MailID]; dup {
			return ErrBadSnapshot
		}
		for j, att := range mail.Attachments {
			if att.MailID != mail.MailID || att.Seq != j+1 || att.ItemID == "" ||
				att.Count <= 0 || att.Slots <= 0 || !validAttachmentState(att.State) {
				return ErrBadSnapshot
			}
			if att.State == AttachmentClaimed {
				used += att.Slots
			}
		}
		stored := mail
		mails[mail.MailID] = &stored
	}
	if used != snap.Used || used > w.cfg.BackpackSlots {
		return ErrBadSnapshot
	}
	for _, rec := range snap.Returns {
		mail, ok := mails[rec.MailID]
		if !ok || rec.Source != mail.Source || rec.Seq < 1 || rec.Seq > len(mail.Attachments) {
			return ErrBadSnapshot
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick = snap.Tick
	w.used = snap.Used
	w.mails = mails
	w.returns = append([]ReturnRecord(nil), snap.Returns...)
	return nil
}

// returnPendingLocked transitions pending attachments of one expired mail to
// returned and records one return record per attachment. It reports whether
// any attachment transitioned.
func (w *MailAttachmentWarden) returnPendingLocked(mail *MailRecord) bool {
	transitioned := false
	for i := range mail.Attachments {
		att := &mail.Attachments[i]
		if att.State != AttachmentPending {
			continue
		}
		att.State = AttachmentReturned
		w.returns = append(w.returns, ReturnRecord{
			Source: mail.Source,
			MailID: mail.MailID,
			Seq:    att.Seq,
			ItemID: att.ItemID,
			Count:  att.Count,
			Slots:  att.Slots,
		})
		transitioned = true
	}
	if transitioned {
		mail.State = MailReturned
	}
	return transitioned
}

func findAttachment(mail *MailRecord, seq int) *Attachment {
	for i := range mail.Attachments {
		if mail.Attachments[i].Seq == seq {
			return &mail.Attachments[i]
		}
	}
	return nil
}

func refreshMailState(mail *MailRecord) {
	claimed := 0
	for _, att := range mail.Attachments {
		if att.State == AttachmentClaimed {
			claimed++
		}
	}
	if claimed == len(mail.Attachments) {
		mail.State = MailClaimed
	}
}

func returnedSeqs(mail *MailRecord) []int {
	var seqs []int
	for _, att := range mail.Attachments {
		if att.State == AttachmentReturned {
			seqs = append(seqs, att.Seq)
		}
	}
	return seqs
}

func copyMail(mail *MailRecord) MailRecord {
	out := *mail
	out.Attachments = append([]Attachment(nil), mail.Attachments...)
	return out
}

func validMailState(state string) bool {
	return state == MailPending || state == MailClaimed || state == MailReturned
}

func validAttachmentState(state string) bool {
	return state == AttachmentPending || state == AttachmentClaimed || state == AttachmentReturned
}
