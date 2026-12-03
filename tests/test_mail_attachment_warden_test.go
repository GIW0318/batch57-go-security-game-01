package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-25"
)

func mailConfig(slots int) impl.MailConfig {
	return impl.MailConfig{MaxMails: 6, MaxAttachmentsPerMail: 4, BackpackSlots: slots}
}

func specs(items ...impl.AttachmentSpec) []impl.AttachmentSpec {
	return items
}

func spec(itemID string, count, slots int) impl.AttachmentSpec {
	return impl.AttachmentSpec{ItemID: itemID, Count: count, Slots: slots}
}

func mustDeliver(t *testing.T, w *impl.MailAttachmentWarden, mailID, source string, attachments []impl.AttachmentSpec, expireTick uint64) impl.MailRecord {
	t.Helper()
	rec, err := w.DeliverMail(mailID, source, attachments, expireTick)
	if err != nil {
		t.Fatalf("DeliverMail(%q) failed: %v", mailID, err)
	}
	return rec
}

func mustClaimOne(t *testing.T, w *impl.MailAttachmentWarden, mailID string, seq int) impl.ClaimResult {
	t.Helper()
	res, err := w.ClaimOne(mailID, seq)
	if err != nil {
		t.Fatalf("ClaimOne(%q, %d) failed: %v", mailID, seq, err)
	}
	return res
}

func mustClaimAll(t *testing.T, w *impl.MailAttachmentWarden, mailID string) impl.ClaimResult {
	t.Helper()
	res, err := w.ClaimAll(mailID)
	if err != nil {
		t.Fatalf("ClaimAll(%q) failed: %v", mailID, err)
	}
	return res
}

func mustMail(t *testing.T, w *impl.MailAttachmentWarden, mailID string) impl.MailRecord {
	t.Helper()
	rec, ok := w.MailStateOf(mailID)
	if !ok {
		t.Fatalf("MailStateOf(%q) not found", mailID)
	}
	return rec
}

func mustAttachment(t *testing.T, w *impl.MailAttachmentWarden, mailID string, seq int) impl.Attachment {
	t.Helper()
	att, ok := w.AttachmentStateOf(mailID, seq)
	if !ok {
		t.Fatalf("AttachmentStateOf(%q, %d) not found", mailID, seq)
	}
	return att
}

func TestDeliverMailValidation(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	if _, err := w.DeliverMail("  ", "src", specs(spec("item-a", 1, 1)), 5); !errors.Is(err, impl.ErrInvalidMail) {
		t.Fatalf("blank mail error = %v, want ErrInvalidMail", err)
	}
	if _, err := w.DeliverMail("m-1", "  ", specs(spec("item-a", 1, 1)), 5); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("blank source error = %v, want ErrInvalidSource", err)
	}
	if _, err := w.DeliverMail("m-1", "src", nil, 5); !errors.Is(err, impl.ErrInvalidMail) {
		t.Fatalf("empty attachments error = %v, want ErrInvalidMail", err)
	}
	if _, err := w.DeliverMail("m-1", "src", specs(spec("  ", 1, 1)), 5); !errors.Is(err, impl.ErrInvalidAttachment) {
		t.Fatalf("blank item error = %v, want ErrInvalidAttachment", err)
	}
	if _, err := w.DeliverMail("m-1", "src", specs(spec("item-a", 0, 1)), 5); !errors.Is(err, impl.ErrInvalidAttachment) {
		t.Fatalf("zero count error = %v, want ErrInvalidAttachment", err)
	}
	if _, err := w.DeliverMail("m-1", "src", specs(spec("item-a", 1, 0)), 5); !errors.Is(err, impl.ErrInvalidAttachment) {
		t.Fatalf("zero slots error = %v, want ErrInvalidAttachment", err)
	}
	if _, err := w.DeliverMail("m-1", "src", specs(spec("item-a", 1, 1)), 0); !errors.Is(err, impl.ErrInvalidExpire) {
		t.Fatalf("expire at current tick error = %v, want ErrInvalidExpire", err)
	}
	rec := mustDeliver(t, w, "m-1", "src", specs(spec("item-b", 2, 1), spec("item-a", 1, 2)), 5)
	if rec.State != impl.MailPending || rec.Source != "src" || len(rec.Attachments) != 2 {
		t.Fatalf("delivered mail = %+v, want pending with 2 attachments", rec)
	}
	if rec.Attachments[0].Seq != 1 || rec.Attachments[1].Seq != 2 {
		t.Fatalf("attachment seqs = %d, %d; want 1, 2", rec.Attachments[0].Seq, rec.Attachments[1].Seq)
	}
	if _, err := w.DeliverMail("m-1", "src", specs(spec("item-a", 1, 1)), 9); !errors.Is(err, impl.ErrMailExists) {
		t.Fatalf("duplicate mail error = %v, want ErrMailExists", err)
	}

	tight := impl.NewMailAttachmentWarden(impl.MailConfig{MaxMails: 1, MaxAttachmentsPerMail: 2, BackpackSlots: 5})
	if _, err := tight.DeliverMail("m-1", "src", specs(spec("a", 1, 1), spec("b", 1, 1), spec("c", 1, 1)), 5); !errors.Is(err, impl.ErrAttachmentLimit) {
		t.Fatalf("attachment over limit error = %v, want ErrAttachmentLimit", err)
	}
	mustDeliver(t, tight, "only", "src", specs(spec("a", 1, 1)), 5)
	if _, err := tight.DeliverMail("second", "src", specs(spec("a", 1, 1)), 5); !errors.Is(err, impl.ErrMailLimit) {
		t.Fatalf("mail over limit error = %v, want ErrMailLimit", err)
	}
}

func TestSetTickRejectsRegression(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	if err := w.SetTick(5); err != nil {
		t.Fatalf("SetTick(5) failed: %v", err)
	}
	if w.Tick() != 5 {
		t.Fatalf("tick = %d, want 5", w.Tick())
	}
	if err := w.SetTick(4); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("tick regression error = %v, want ErrTickRegression", err)
	}
	if _, err := w.DeliverMail("m-1", "src", specs(spec("a", 1, 1)), 5); !errors.Is(err, impl.ErrInvalidExpire) {
		t.Fatalf("expire equal to tick error = %v, want ErrInvalidExpire", err)
	}
	mustDeliver(t, w, "m-1", "src", specs(spec("a", 1, 1)), 6)
}

func TestClaimOneSuccess(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 1, 1), spec("item-b", 2, 2)), 5)
	res := mustClaimOne(t, w, "m-1", 2)
	if !reflect.DeepEqual(res.ClaimedSeqs, []int{2}) || res.State != impl.MailPending {
		t.Fatalf("claim result = %+v, want seq 2 and pending mail", res)
	}
	if att := mustAttachment(t, w, "m-1", 2); att.State != impl.AttachmentClaimed {
		t.Fatalf("attachment 2 = %+v, want claimed", att)
	}
	if att := mustAttachment(t, w, "m-1", 1); att.State != impl.AttachmentPending {
		t.Fatalf("attachment 1 = %+v, want pending", att)
	}
	if used := w.BackpackUsed(); used != 2 {
		t.Fatalf("backpack used = %d, want 2", used)
	}
	res = mustClaimOne(t, w, "m-1", 1)
	if !reflect.DeepEqual(res.ClaimedSeqs, []int{1}) {
		t.Fatalf("second claim result = %+v, want seq 1", res)
	}
	if mail := mustMail(t, w, "m-1"); mail.State != impl.MailClaimed {
		t.Fatalf("mail after all claimed = %+v, want claimed", mail)
	}
	if used := w.BackpackUsed(); used != 3 {
		t.Fatalf("backpack used = %d, want 3", used)
	}
}

func TestClaimOneAlreadyClaimed(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 1, 1), spec("item-b", 1, 1)), 5)
	mustClaimOne(t, w, "m-1", 1)
	if _, err := w.ClaimOne("m-1", 1); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("double claim error = %v, want ErrAlreadyClaimed", err)
	}
	if _, err := w.ClaimOne("m-1", 3); !errors.Is(err, impl.ErrAttachmentNotFound) {
		t.Fatalf("missing attachment error = %v, want ErrAttachmentNotFound", err)
	}
	if _, err := w.ClaimOne("m-missing", 1); !errors.Is(err, impl.ErrMailNotFound) {
		t.Fatalf("missing mail error = %v, want ErrMailNotFound", err)
	}
	if used := w.BackpackUsed(); used != 1 {
		t.Fatalf("backpack used = %d, want 1", used)
	}
}

func TestClaimOneBackpackFull(t *testing.T) {
	w := impl.NewMailAttachmentWarden(impl.MailConfig{MaxMails: 2, MaxAttachmentsPerMail: 2, BackpackSlots: 2})
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 1, 3)), 5)
	if _, err := w.ClaimOne("m-1", 1); !errors.Is(err, impl.ErrBackpackFull) {
		t.Fatalf("full backpack claim error = %v, want ErrBackpackFull", err)
	}
	if att := mustAttachment(t, w, "m-1", 1); att.State != impl.AttachmentPending {
		t.Fatalf("attachment after rejected claim = %+v, want pending", att)
	}
	if used := w.BackpackUsed(); used != 0 {
		t.Fatalf("backpack used = %d, want 0", used)
	}
}

func TestClaimAllAllOrNothing(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(3))
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 1, 2), spec("item-b", 1, 2)), 5)
	if _, err := w.ClaimAll("m-1"); !errors.Is(err, impl.ErrBackpackFull) {
		t.Fatalf("insufficient backpack error = %v, want ErrBackpackFull", err)
	}
	for _, seq := range []int{1, 2} {
		if att := mustAttachment(t, w, "m-1", seq); att.State != impl.AttachmentPending {
			t.Fatalf("attachment %d after rejected ClaimAll = %+v, want pending", seq, att)
		}
	}
	if used := w.BackpackUsed(); used != 0 {
		t.Fatalf("backpack used = %d, want 0", used)
	}
	if mail := mustMail(t, w, "m-1"); mail.State != impl.MailPending {
		t.Fatalf("mail after rejected ClaimAll = %+v, want pending", mail)
	}
}

func TestClaimAllSuccess(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(5))
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 1, 1), spec("item-b", 2, 2)), 5)
	res := mustClaimAll(t, w, "m-1")
	if !reflect.DeepEqual(res.ClaimedSeqs, []int{1, 2}) || res.State != impl.MailClaimed {
		t.Fatalf("ClaimAll result = %+v, want both seqs and claimed mail", res)
	}
	if used := w.BackpackUsed(); used != 3 {
		t.Fatalf("backpack used = %d, want 3", used)
	}
	if mail := mustMail(t, w, "m-1"); mail.State != impl.MailClaimed {
		t.Fatalf("mail = %+v, want claimed", mail)
	}
	if _, err := w.ClaimAll("m-1"); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("second ClaimAll error = %v, want ErrAlreadyClaimed", err)
	}
}

func TestClaimRejectedAfterExpiry(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 1, 1), spec("item-b", 1, 1)), 5)
	if err := w.SetTick(6); err != nil {
		t.Fatalf("SetTick(6) failed: %v", err)
	}
	if _, err := w.ClaimOne("m-1", 1); !errors.Is(err, impl.ErrMailExpired) {
		t.Fatalf("claim after expiry error = %v, want ErrMailExpired", err)
	}
	if _, err := w.ClaimAll("m-1"); !errors.Is(err, impl.ErrMailExpired) {
		t.Fatalf("claim all after expiry error = %v, want ErrMailExpired", err)
	}
	if att := mustAttachment(t, w, "m-1", 1); att.State != impl.AttachmentPending {
		t.Fatalf("attachment after expired claim = %+v, want pending", att)
	}
	if used := w.BackpackUsed(); used != 0 {
		t.Fatalf("backpack used = %d, want 0", used)
	}
}

func TestExpireScanReturnsPendingOnly(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-1", "src-1", specs(spec("item-a", 1, 1), spec("item-b", 2, 2)), 5)
	mustClaimOne(t, w, "m-1", 1)
	if err := w.SetTick(6); err != nil {
		t.Fatalf("SetTick(6) failed: %v", err)
	}
	transitioned := w.ExpireScan()
	if !reflect.DeepEqual(transitioned, []string{"m-1"}) {
		t.Fatalf("expire scan = %v, want [m-1]", transitioned)
	}
	if att := mustAttachment(t, w, "m-1", 1); att.State != impl.AttachmentClaimed {
		t.Fatalf("claimed attachment = %+v, want claimed", att)
	}
	if att := mustAttachment(t, w, "m-1", 2); att.State != impl.AttachmentReturned {
		t.Fatalf("pending attachment = %+v, want returned", att)
	}
	if mail := mustMail(t, w, "m-1"); mail.State != impl.MailReturned {
		t.Fatalf("mail = %+v, want returned", mail)
	}
	if used := w.BackpackUsed(); used != 1 {
		t.Fatalf("backpack used = %d, want unchanged 1", used)
	}
	records := w.ReturnRecords("src-1")
	if len(records) != 1 {
		t.Fatalf("return records = %+v, want 1", records)
	}
	if records[0].MailID != "m-1" || records[0].Seq != 2 || records[0].ItemID != "item-b" || records[0].Count != 2 || records[0].Slots != 2 {
		t.Fatalf("return record = %+v, want m-1/2/item-b/2/2", records[0])
	}
	if got := w.ReturnRecords("other"); len(got) != 0 {
		t.Fatalf("return records other source = %+v, want none", got)
	}
}

func TestExpireScanIdempotent(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 1, 1)), 5)
	if err := w.SetTick(5); err != nil {
		t.Fatalf("SetTick(5) failed: %v", err)
	}
	first := w.ExpireScan()
	if !reflect.DeepEqual(first, []string{"m-1"}) {
		t.Fatalf("first scan = %v, want [m-1]", first)
	}
	second := w.ExpireScan()
	if len(second) != 0 {
		t.Fatalf("second scan = %v, want empty", second)
	}
	if records := w.ReturnRecords("src"); len(records) != 1 {
		t.Fatalf("return records after double scan = %+v, want 1", records)
	}
	if mail := mustMail(t, w, "m-1"); mail.State != impl.MailReturned {
		t.Fatalf("mail after double scan = %+v, want returned", mail)
	}
}

func TestExpireScanSkipsFutureAndSorts(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-b", "src", specs(spec("item-b", 1, 1)), 10)
	mustDeliver(t, w, "m-a", "src", specs(spec("item-a", 1, 1)), 10)
	mustDeliver(t, w, "m-z", "src", specs(spec("item-z", 1, 1)), 20)
	if err := w.SetTick(10); err != nil {
		t.Fatalf("SetTick(10) failed: %v", err)
	}
	if got := w.ExpireScan(); !reflect.DeepEqual(got, []string{"m-a", "m-b"}) {
		t.Fatalf("scan at tick 10 = %v, want [m-a m-b]", got)
	}
	if mail := mustMail(t, w, "m-z"); mail.State != impl.MailPending {
		t.Fatalf("future mail = %+v, want still pending", mail)
	}
	if err := w.SetTick(20); err != nil {
		t.Fatalf("SetTick(20) failed: %v", err)
	}
	if got := w.ExpireScan(); !reflect.DeepEqual(got, []string{"m-z"}) {
		t.Fatalf("scan at tick 20 = %v, want [m-z]", got)
	}
}

func TestReturnOnExpireRules(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-open", "src-1", specs(spec("item-a", 1, 1), spec("item-b", 1, 2)), 5)
	mustDeliver(t, w, "m-claimed", "src-2", specs(spec("item-c", 1, 1)), 5)
	mustClaimAll(t, w, "m-claimed")
	if err := w.SetTick(4); err != nil {
		t.Fatalf("SetTick(4) failed: %v", err)
	}
	if _, err := w.ReturnOnExpire("m-open"); !errors.Is(err, impl.ErrMailNotExpired) {
		t.Fatalf("early return error = %v, want ErrMailNotExpired", err)
	}
	if err := w.SetTick(5); err != nil {
		t.Fatalf("SetTick(5) failed: %v", err)
	}
	res, err := w.ReturnOnExpire("m-open")
	if err != nil {
		t.Fatalf("ReturnOnExpire(m-open) failed: %v", err)
	}
	if !reflect.DeepEqual(res.ReturnedSeqs, []int{1, 2}) || res.State != impl.MailReturned {
		t.Fatalf("return result = %+v, want seqs 1 2 returned", res)
	}
	again, err := w.ReturnOnExpire("m-open")
	if err != nil {
		t.Fatalf("second ReturnOnExpire failed: %v", err)
	}
	if !reflect.DeepEqual(again.ReturnedSeqs, []int{1, 2}) {
		t.Fatalf("second return result = %+v, want same seqs", again)
	}
	if _, err := w.ReturnOnExpire("m-claimed"); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("return on claimed mail error = %v, want ErrAlreadyClaimed", err)
	}
	if _, err := w.ReturnOnExpire("m-missing"); !errors.Is(err, impl.ErrMailNotFound) {
		t.Fatalf("return on missing mail error = %v, want ErrMailNotFound", err)
	}
}

func TestMailAndAttachmentQueries(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 3, 1)), 5)
	mail := mustMail(t, w, "m-1")
	if mail.MailID != "m-1" || mail.ExpireTick != 5 || mail.Attachments[0].Count != 3 {
		t.Fatalf("mail = %+v, want m-1 expire 5 count 3", mail)
	}
	if _, ok := w.MailStateOf("m-missing"); ok {
		t.Fatalf("MailStateOf missing returned ok")
	}
	if _, ok := w.AttachmentStateOf("m-1", 2); ok {
		t.Fatalf("AttachmentStateOf missing seq returned ok")
	}
	if att := mustAttachment(t, w, "m-1", 1); att.State != impl.AttachmentPending || att.ItemID != "item-a" {
		t.Fatalf("attachment = %+v, want pending item-a", att)
	}
}

func TestSnapshotRestoreKeepsMailState(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(10))
	mustDeliver(t, w, "m-keep", "src-1", specs(spec("item-a", 1, 1), spec("item-b", 1, 1)), 10)
	mustClaimOne(t, w, "m-keep", 1)
	mustDeliver(t, w, "m-expire", "src-2", specs(spec("item-c", 2, 2)), 5)
	if err := w.SetTick(5); err != nil {
		t.Fatalf("SetTick(5) failed: %v", err)
	}
	if got := w.ExpireScan(); !reflect.DeepEqual(got, []string{"m-expire"}) {
		t.Fatalf("expire scan = %v, want [m-expire]", got)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewMailAttachmentWarden(mailConfig(10))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != 5 || restored.BackpackUsed() != 1 {
		t.Fatalf("restored tick/used = %d/%d, want 5/1", restored.Tick(), restored.BackpackUsed())
	}
	keep := mustMail(t, restored, "m-keep")
	if keep.State != impl.MailPending || keep.Attachments[0].State != impl.AttachmentClaimed || keep.Attachments[1].State != impl.AttachmentPending {
		t.Fatalf("restored kept mail = %+v, want one claimed one pending", keep)
	}
	expired := mustMail(t, restored, "m-expire")
	if expired.State != impl.MailReturned || expired.Attachments[0].State != impl.AttachmentReturned {
		t.Fatalf("restored expired mail = %+v, want returned", expired)
	}
	if records := restored.ReturnRecords("src-2"); len(records) != 1 || records[0].MailID != "m-expire" {
		t.Fatalf("restored return records = %+v, want m-expire", records)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if mail := mustMail(t, restored, "m-expire"); mail.State != impl.MailReturned {
		t.Fatalf("state after bad restore = %+v, want unchanged returned", mail)
	}
}

func TestConcurrentClaimSameAttachment(t *testing.T) {
	w := impl.NewMailAttachmentWarden(mailConfig(4))
	mustDeliver(t, w, "m-1", "src", specs(spec("item-a", 1, 2)), 10)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	oks := make(chan bool, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := w.ClaimOne("m-1", 1)
			errs <- err
			oks <- err == nil && len(res.ClaimedSeqs) == 1 && res.ClaimedSeqs[0] == 1
		}()
	}
	wg.Wait()
	close(errs)
	close(oks)
	success := 0
	for err := range errs {
		switch {
		case err == nil:
		case errors.Is(err, impl.ErrAlreadyClaimed):
		default:
			t.Fatalf("unexpected claim error: %v", err)
		}
	}
	for ok := range oks {
		if ok {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful claims = %d, want exactly 1", success)
	}
	if used := w.BackpackUsed(); used != 2 {
		t.Fatalf("backpack used = %d, want 2", used)
	}
	if att := mustAttachment(t, w, "m-1", 1); att.State != impl.AttachmentClaimed {
		t.Fatalf("attachment = %+v, want claimed", att)
	}
	if mail := mustMail(t, w, "m-1"); mail.State != impl.MailClaimed {
		t.Fatalf("mail = %+v, want claimed", mail)
	}
	if _, err := w.ClaimOne("m-1", 1); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("claim after concurrency error = %v, want ErrAlreadyClaimed", err)
	}
}
