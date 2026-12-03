package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-dev-07"
)

func newWarden() *impl.EquipBondWarden {
	return impl.NewEquipBondWarden(impl.BondConfig{MaxItems: 6, MaxLookahead: 10})
}

func addItem(t *testing.T, w *impl.EquipBondWarden, itemID string) impl.BondRecord {
	t.Helper()
	record, err := w.RegisterItem(itemID)
	if err != nil {
		t.Fatalf("RegisterItem(%q) failed: %v", itemID, err)
	}
	return record
}

func requireItem(t *testing.T, w *impl.EquipBondWarden, itemID string) impl.BondRecord {
	t.Helper()
	record, ok := w.ItemOf(itemID)
	if !ok {
		t.Fatalf("ItemOf(%q) not found", itemID)
	}
	return record
}

func requireVerdict(t *testing.T, w *impl.EquipBondWarden, itemID, channel string) impl.Verdict {
	t.Helper()
	verdict, err := w.TransferCheck(itemID, channel)
	if err != nil {
		t.Fatalf("TransferCheck(%q, %q) failed: %v", itemID, channel, err)
	}
	return verdict
}

func TestRegisterItemValidation(t *testing.T) {
	w := newWarden()
	cfg := w.Config()
	if cfg.MaxItems != 6 || cfg.MaxLookahead != 10 {
		t.Fatalf("Config() = %+v, want the constructed limits", cfg)
	}
	if _, err := w.RegisterItem("  "); !errors.Is(err, impl.ErrInvalidItem) {
		t.Fatalf("blank item error = %v, want ErrInvalidItem", err)
	}
	record := addItem(t, w, "i1")
	if record.State != impl.BondUnbound || record.Frame != 0 || record.Irreversible || record.Pending {
		t.Fatalf("new item = %+v, want unbound at frame 0", record)
	}
	if _, err := w.RegisterItem("i1"); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
	limited := impl.NewEquipBondWarden(impl.BondConfig{MaxItems: 2, MaxLookahead: 10})
	addItem(t, limited, "a")
	addItem(t, limited, "b")
	if _, err := limited.RegisterItem("c"); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("item over limit error = %v, want ErrItemLimit", err)
	}
}

func TestBondForwardTransitions(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	record, err := w.BondOnPick("i1", 5)
	if err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	if record.State != impl.BondPick || record.Frame != 5 || !record.Pending {
		t.Fatalf("after pick = %+v, want pick_bound frame 5 pending", record)
	}
	record, err = w.BondOnEquip("i1", 6)
	if err != nil {
		t.Fatalf("BondOnEquip failed: %v", err)
	}
	if record.State != impl.BondEquip || record.Frame != 6 {
		t.Fatalf("after equip = %+v, want equip_bound frame 6", record)
	}
	record, err = w.BondAccount("i1", 7)
	if err != nil {
		t.Fatalf("BondAccount failed: %v", err)
	}
	if record.State != impl.BondAccount || record.Frame != 7 {
		t.Fatalf("after account bond = %+v, want account_bound frame 7", record)
	}
	if events := w.FrameEvents(5); len(events) != 1 || events[0] != "i1" {
		t.Fatalf("FrameEvents(5) = %v, want i1", events)
	}
	if events := w.FrameEvents(7); len(events) != 1 || events[0] != "i1" {
		t.Fatalf("FrameEvents(7) = %v, want i1", events)
	}
	if events := w.FrameEvents(99); len(events) != 0 {
		t.Fatalf("FrameEvents(99) = %v, want none", events)
	}
}

func TestBondSameStateIdempotent(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	if _, err := w.BondOnPick("i1", 2); err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	record, err := w.BondOnPick("i1", 3)
	if err != nil {
		t.Fatalf("repeated BondOnPick failed: %v", err)
	}
	if record.State != impl.BondPick || record.Frame != 2 {
		t.Fatalf("repeated pick = %+v, want the first frame 2", record)
	}
	if events := w.FrameEvents(3); len(events) != 0 {
		t.Fatalf("FrameEvents(3) = %v, want none", events)
	}
}

func TestBondRegressionRejected(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	if _, err := w.BondOnPick("i1", 1); err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	if _, err := w.BondOnEquip("i1", 2); err != nil {
		t.Fatalf("BondOnEquip failed: %v", err)
	}
	if _, err := w.BondOnPick("i1", 3); !errors.Is(err, impl.ErrBondRegression) {
		t.Fatalf("equip to pick error = %v, want ErrBondRegression", err)
	}
	if record := requireItem(t, w, "i1"); record.State != impl.BondEquip {
		t.Fatalf("state after rejected regression = %q, want equip_bound", record.State)
	}
	if _, err := w.BondAccount("i1", 4); err != nil {
		t.Fatalf("BondAccount failed: %v", err)
	}
	if _, err := w.BondOnEquip("i1", 5); !errors.Is(err, impl.ErrBondRegression) {
		t.Fatalf("account to equip error = %v, want ErrBondRegression", err)
	}
}

func TestFrameOrderValidation(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	if _, err := w.BondOnPick("i1", 0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame zero error = %v, want ErrFrameOrder", err)
	}
	if _, err := w.BondOnPick("i1", 11); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("frame beyond lookahead error = %v, want ErrFrameRange", err)
	}
	if _, err := w.SettleFrame(3); err != nil {
		t.Fatalf("SettleFrame(3) failed: %v", err)
	}
	if _, err := w.BondOnPick("i1", 2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame before settled error = %v, want ErrFrameOrder", err)
	}
	if _, err := w.BondOnPick("i1", 4); err != nil {
		t.Fatalf("BondOnPick(4) failed: %v", err)
	}
	if _, err := w.BondOnPick("i1", 3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward item frame error = %v, want ErrFrameOrder", err)
	}
}

func TestSettleFrameClearsPending(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	if _, err := w.BondOnPick("i1", 2); err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	mark, err := w.SettleFrame(2)
	if err != nil {
		t.Fatalf("SettleFrame(2) failed: %v", err)
	}
	if mark.Settled != 2 || mark.Cleared != 1 {
		t.Fatalf("settle mark = %+v, want frame 2 with one cleared item", mark)
	}
	if record := requireItem(t, w, "i1"); record.Pending {
		t.Fatalf("record after settlement = %+v, want pending cleared", record)
	}
	if verdict := requireVerdict(t, w, "i1", impl.ChannelTrade); verdict.Allowed || verdict.Reason != impl.ReasonBonded {
		t.Fatalf("trade verdict = %+v, want rejected as bonded", verdict)
	}
}

func TestSettleFrameOrderValidation(t *testing.T) {
	w := newWarden()
	if _, err := w.SettleFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("settle frame zero error = %v, want ErrFrameOrder", err)
	}
	if _, err := w.SettleFrame(1); err != nil {
		t.Fatalf("SettleFrame(1) failed: %v", err)
	}
	if _, err := w.SettleFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated settle error = %v, want ErrFrameOrder", err)
	}
	if _, err := w.SettleFrame(12); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("settle beyond lookahead error = %v, want ErrFrameRange", err)
	}
	if _, err := w.SettleFrame(2); err != nil {
		t.Fatalf("SettleFrame(2) failed: %v", err)
	}
}

func TestTransferCheckUnboundAndInvalidChannel(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	verdict := requireVerdict(t, w, "i1", impl.ChannelTrade)
	if !verdict.Allowed || verdict.Reason != impl.ReasonClear {
		t.Fatalf("unbound trade verdict = %+v, want allowed", verdict)
	}
	verdict = requireVerdict(t, w, "i1", impl.ChannelMail)
	if !verdict.Allowed {
		t.Fatalf("unbound mail verdict = %+v, want allowed", verdict)
	}
	if _, err := w.TransferCheck("i1", "role"); !errors.Is(err, impl.ErrInvalidChannel) {
		t.Fatalf("invalid channel error = %v, want ErrInvalidChannel", err)
	}
	if _, err := w.TransferCheck("missing", impl.ChannelTrade); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item error = %v, want ErrItemNotFound", err)
	}
}

func TestTransferCheckMigratingThenBonded(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	if _, err := w.BondOnPick("i1", 2); err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	verdict := requireVerdict(t, w, "i1", impl.ChannelTrade)
	if verdict.Allowed || verdict.Reason != impl.ReasonMigrating {
		t.Fatalf("verdict before settlement = %+v, want rejected as migrating", verdict)
	}
	if _, err := w.SettleFrame(2); err != nil {
		t.Fatalf("SettleFrame(2) failed: %v", err)
	}
	verdict = requireVerdict(t, w, "i1", impl.ChannelMail)
	if verdict.Allowed || verdict.Reason != impl.ReasonBonded {
		t.Fatalf("verdict after settlement = %+v, want rejected as bonded", verdict)
	}
}

func TestUnbindPickBoundItem(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	if _, err := w.BondOnPick("i1", 1); err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	if _, err := w.SettleFrame(1); err != nil {
		t.Fatalf("SettleFrame(1) failed: %v", err)
	}
	record, err := w.Unbind("i1", "cred-1", 2)
	if err != nil {
		t.Fatalf("Unbind failed: %v", err)
	}
	if record.State != impl.BondUnbound || !record.Irreversible || record.Pending {
		t.Fatalf("record after unbind = %+v, want unbound with irreversible mark", record)
	}
	if verdict := requireVerdict(t, w, "i1", impl.ChannelTrade); verdict.Allowed || verdict.Reason != impl.ReasonIrreversible {
		t.Fatalf("verdict after unbind = %+v, want rejected as irreversible", verdict)
	}
	if _, err := w.BondOnEquip("i1", 3); !errors.Is(err, impl.ErrIrreversible) {
		t.Fatalf("bond after unbind error = %v, want ErrIrreversible", err)
	}
	if events := w.FrameEvents(2); len(events) != 1 || events[0] != "i1" {
		t.Fatalf("FrameEvents(2) = %v, want i1", events)
	}
}

func TestUnbindAccountBoundRejected(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	if _, err := w.BondAccount("i1", 1); err != nil {
		t.Fatalf("BondAccount failed: %v", err)
	}
	if _, err := w.SettleFrame(1); err != nil {
		t.Fatalf("SettleFrame(1) failed: %v", err)
	}
	if _, err := w.Unbind("i1", "cred-x", 2); !errors.Is(err, impl.ErrIrreversible) {
		t.Fatalf("unbind account bound error = %v, want ErrIrreversible", err)
	}
	record := requireItem(t, w, "i1")
	if record.State != impl.BondAccount || record.Irreversible {
		t.Fatalf("record after rejected unbind = %+v, want account bound unchanged", record)
	}
}

func TestUnbindCredentialSpent(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	addItem(t, w, "i2")
	if _, err := w.BondOnPick("i1", 1); err != nil {
		t.Fatalf("BondOnPick(i1) failed: %v", err)
	}
	if _, err := w.BondOnPick("i2", 2); err != nil {
		t.Fatalf("BondOnPick(i2) failed: %v", err)
	}
	if _, err := w.SettleFrame(2); err != nil {
		t.Fatalf("SettleFrame(2) failed: %v", err)
	}
	if _, err := w.Unbind("i1", "cred-1", 3); err != nil {
		t.Fatalf("first Unbind failed: %v", err)
	}
	if _, err := w.Unbind("i2", "cred-1", 4); !errors.Is(err, impl.ErrCredentialSpent) {
		t.Fatalf("second Unbind error = %v, want ErrCredentialSpent", err)
	}
	if record := requireItem(t, w, "i2"); record.State != impl.BondPick || record.Irreversible {
		t.Fatalf("second item after rejected unbind = %+v, want pick bound unchanged", record)
	}
}

func TestUnbindStateAndCredentialValidation(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	if _, err := w.Unbind("i1", "cred-1", 1); !errors.Is(err, impl.ErrNotBound) {
		t.Fatalf("unbind unbound error = %v, want ErrNotBound", err)
	}
	addItem(t, w, "i2")
	if _, err := w.BondOnPick("i2", 1); err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	if _, err := w.Unbind("i2", "  ", 1); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential error = %v, want ErrInvalidCredential", err)
	}
	if record := requireItem(t, w, "i2"); record.State != impl.BondPick || record.Irreversible {
		t.Fatalf("item after rejected unbind = %+v, want pick bound unchanged", record)
	}
}

func TestRemoveItem(t *testing.T) {
	w := newWarden()
	addItem(t, w, "i1")
	record, err := w.RemoveItem("i1")
	if err != nil {
		t.Fatalf("RemoveItem failed: %v", err)
	}
	if record.ItemID != "i1" {
		t.Fatalf("removed record = %+v, want i1", record)
	}
	if _, ok := w.ItemOf("i1"); ok {
		t.Fatalf("removed item must not stay registered")
	}
	if _, err := w.RemoveItem("i1"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("second removal error = %v, want ErrItemNotFound", err)
	}
	addItem(t, w, "i2")
	if _, err := w.BondOnPick("i2", 1); err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	if _, err := w.SettleFrame(1); err != nil {
		t.Fatalf("SettleFrame(1) failed: %v", err)
	}
	if _, err := w.RemoveItem("i2"); !errors.Is(err, impl.ErrItemBound) {
		t.Fatalf("removal of bound item error = %v, want ErrItemBound", err)
	}
}

func TestSnapshotRestoreKeepsBindState(t *testing.T) {
	w := newWarden()
	addItem(t, w, "a")
	addItem(t, w, "b")
	addItem(t, w, "c")
	if _, err := w.BondAccount("a", 1); err != nil {
		t.Fatalf("BondAccount failed: %v", err)
	}
	if _, err := w.BondOnPick("b", 2); err != nil {
		t.Fatalf("BondOnPick failed: %v", err)
	}
	if _, err := w.SettleFrame(2); err != nil {
		t.Fatalf("SettleFrame(2) failed: %v", err)
	}
	if _, err := w.Unbind("b", "cred-9", 3); err != nil {
		t.Fatalf("Unbind failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot() = %d bytes, %v; want data", len(data), err)
	}
	restored := newWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if record := requireItem(t, restored, "a"); record.State != impl.BondAccount {
		t.Fatalf("restored a = %+v, want account bound", record)
	}
	record := requireItem(t, restored, "b")
	if record.State != impl.BondUnbound || !record.Irreversible {
		t.Fatalf("restored b = %+v, want unbound with irreversible mark", record)
	}
	if verdict := requireVerdict(t, restored, "a", impl.ChannelTrade); verdict.Allowed || verdict.Reason != impl.ReasonBonded {
		t.Fatalf("restored a verdict = %+v, want bonded", verdict)
	}
	if verdict := requireVerdict(t, restored, "b", impl.ChannelTrade); verdict.Allowed || verdict.Reason != impl.ReasonIrreversible {
		t.Fatalf("restored b verdict = %+v, want irreversible", verdict)
	}
	addItem(t, restored, "d")
	if _, err := restored.BondOnPick("d", 4); err != nil {
		t.Fatalf("BondOnPick(d) failed: %v", err)
	}
	if _, err := restored.Unbind("d", "cred-9", 5); !errors.Is(err, impl.ErrCredentialSpent) {
		t.Fatalf("restored credential reuse error = %v, want ErrCredentialSpent", err)
	}
	if err := restored.Restore([]byte("broken-payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if record := requireItem(t, restored, "d"); record.State != impl.BondPick {
		t.Fatalf("state after corrupt restore = %+v, want pick bound", record)
	}
}
