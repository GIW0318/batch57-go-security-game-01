package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-03"
)

func newHopChain() *impl.ForwardedHopChain {
	return impl.NewForwardedHopChain(impl.ChainLimits{MaxHops: 6, MaxKeys: 12})
}

func mustKey(t *testing.T, c *impl.ForwardedHopChain, node string, generation int, secret string) impl.HopKey {
	t.Helper()
	key := impl.HopKey{Node: node, Generation: generation, Secret: secret}
	if err := c.RegisterKey(key); err != nil {
		t.Fatalf("RegisterKey(%+v) failed: %v", key, err)
	}
	return key
}

func mustSign(t *testing.T, c *impl.ForwardedHopChain, key impl.HopKey, forAddr, by, proto string) impl.HopRecord {
	t.Helper()
	rec := impl.HopRecord{For: forAddr, By: by, Proto: proto, Gen: key.Generation}
	sig, err := c.SignHop(key, rec)
	if err != nil {
		t.Fatalf("SignHop(%+v) failed: %v", rec, err)
	}
	rec.Sig = sig
	return rec
}

func encodeHop(rec impl.HopRecord) string {
	return fmt.Sprintf("for=%s;by=%s;proto=%s;gen=%d;sig=%s", rec.For, rec.By, rec.Proto, rec.Gen, rec.Sig)
}

func encodeHops(recs ...impl.HopRecord) string {
	parts := make([]string, 0, len(recs))
	for _, rec := range recs {
		parts = append(parts, encodeHop(rec))
	}
	return strings.Join(parts, ", ")
}

func TestRegisterKeyValidationAndLimits(t *testing.T) {
	c := newHopChain()
	if err := c.RegisterKey(impl.HopKey{Node: " ", Generation: 1, Secret: "s"}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank node error = %v, want ErrInvalidKey", err)
	}
	if err := c.RegisterKey(impl.HopKey{Node: "edge", Generation: 0, Secret: "s"}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("zero generation error = %v, want ErrInvalidKey", err)
	}
	if err := c.RegisterKey(impl.HopKey{Node: "edge", Generation: 1, Secret: " "}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank secret error = %v, want ErrInvalidKey", err)
	}
	key := mustKey(t, c, "edge", 2, "secret-2")
	if err := c.RegisterKey(key); err != nil {
		t.Fatalf("idempotent register failed: %v", err)
	}
	if err := c.RegisterKey(impl.HopKey{Node: "edge", Generation: 2, Secret: "other-secret"}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("conflicting secret error = %v, want ErrInvalidKey", err)
	}
	if err := c.RegisterKey(impl.HopKey{Node: "edge", Generation: 1, Secret: "old-secret"}); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("stale generation error = %v, want ErrKeyGeneration", err)
	}
	limited := impl.NewForwardedHopChain(impl.ChainLimits{MaxHops: 4, MaxKeys: 1})
	if err := limited.RegisterKey(impl.HopKey{Node: "a", Generation: 1, Secret: "s1"}); err != nil {
		t.Fatalf("first key failed: %v", err)
	}
	if err := limited.RegisterKey(impl.HopKey{Node: "b", Generation: 1, Secret: "s2"}); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("key over limit error = %v, want ErrKeyLimit", err)
	}
}

func TestParseSingleTrustedHop(t *testing.T) {
	c := newHopChain()
	key := mustKey(t, c, "edge", 1, "k1")
	rec := mustSign(t, c, key, "192.0.2.10", "edge", "https")
	out, err := c.ParseChain([]string{encodeHop(rec)})
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if out.TrustedHops != 1 || out.Rejected || out.BoundaryIndex != -1 {
		t.Fatalf("outcome = %+v, want one trusted hop and no boundary", out)
	}
	if out.ClientAddr != "192.0.2.10" {
		t.Fatalf("client address = %q, want 192.0.2.10", out.ClientAddr)
	}
	if addr, ok := c.ClientAddr(); !ok || addr != "192.0.2.10" {
		t.Fatalf("ClientAddr() = %q, %v; want 192.0.2.10, true", addr, ok)
	}
	if c.TrustedHops() != 1 {
		t.Fatalf("TrustedHops() = %d, want 1", c.TrustedHops())
	}
}

func TestSignHopRequiresRegisteredKey(t *testing.T) {
	c := newHopChain()
	rec := impl.HopRecord{For: "192.0.2.1", By: "edge", Proto: "https", Gen: 1}
	if _, err := c.SignHop(impl.HopKey{Node: "edge", Generation: 1, Secret: "s"}, rec); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("sign with unknown key error = %v, want ErrUnknownKey", err)
	}
	key := mustKey(t, c, "edge", 1, "secret")
	sig, err := c.SignHop(key, rec)
	if err != nil {
		t.Fatalf("SignHop failed: %v", err)
	}
	if len(sig) != 64 || strings.ToLower(sig) != sig {
		t.Fatalf("signature = %q, want lower case 64 hex chars", sig)
	}
}

func TestTamperedHopTruncatesChain(t *testing.T) {
	c := newHopChain()
	clientKey := mustKey(t, c, "client-gw", 1, "s-client")
	midKey := mustKey(t, c, "mid", 1, "s-mid")
	edgeKey := mustKey(t, c, "edge", 1, "s-edge")
	rec0 := mustSign(t, c, clientKey, "198.51.100.7", "client-gw", "https")
	rec1 := mustSign(t, c, midKey, "10.0.0.5", "mid", "https")
	rec2 := mustSign(t, c, edgeKey, "10.0.0.9", "edge", "https")
	rec1.For = "10.0.0.6"

	out, err := c.ParseChain([]string{encodeHops(rec0, rec1, rec2)})
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if out.TrustedHops != 1 || out.BoundaryIndex != 1 {
		t.Fatalf("outcome = %+v, want trusted 1 with boundary 1", out)
	}
	if out.ClientAddr != "10.0.0.9" {
		t.Fatalf("client address = %q, want the address seen by the direct peer", out.ClientAddr)
	}
	if len(out.Verdicts) != 3 {
		t.Fatalf("verdicts = %d, want 3", len(out.Verdicts))
	}
	if out.Verdicts[1].Trusted || out.Verdicts[1].Reason != impl.ReasonSignatureMismatch {
		t.Fatalf("verdict at tampered hop = %+v, want untrusted signature mismatch", out.Verdicts[1])
	}
	if !out.Verdicts[2].Trusted {
		t.Fatalf("verdict at direct peer = %+v, want trusted", out.Verdicts[2])
	}
	if out.Verdicts[0].Reason != impl.ReasonDiscarded {
		t.Fatalf("verdict at discarded hop = %+v, want discarded", out.Verdicts[0])
	}
}

func TestUnknownKeyStopsChain(t *testing.T) {
	c := newHopChain()
	midKey := mustKey(t, c, "mid", 1, "s-mid")
	rogueKey := mustKey(t, c, "rogue", 1, "s-rogue")
	edgeKey := mustKey(t, c, "edge", 1, "s-edge")
	rec0 := mustSign(t, c, midKey, "198.51.100.7", "mid", "https")
	rec1 := mustSign(t, c, rogueKey, "10.0.0.5", "rogue", "https")
	rec2 := mustSign(t, c, edgeKey, "10.0.0.9", "edge", "https")
	if err := c.RetireKey("rogue", 1); err != nil {
		t.Fatalf("RetireKey(rogue, 1) failed: %v", err)
	}
	out, err := c.ParseChain([]string{encodeHops(rec0, rec1, rec2)})
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if out.TrustedHops != 1 || out.BoundaryIndex != 1 {
		t.Fatalf("outcome = %+v, want trusted 1 with boundary 1", out)
	}
	if out.Verdicts[1].Reason != impl.ReasonUnknownKey {
		t.Fatalf("boundary reason = %q, want %q", out.Verdicts[1].Reason, impl.ReasonUnknownKey)
	}
	if out.ClientAddr != "10.0.0.9" {
		t.Fatalf("client address = %q, want 10.0.0.9", out.ClientAddr)
	}
}

func TestMultipleHeadersConcatenateInOrder(t *testing.T) {
	c := newHopChain()
	k0 := mustKey(t, c, "client-gw", 1, "s0")
	k1 := mustKey(t, c, "mid", 1, "s1")
	k2 := mustKey(t, c, "edge", 1, "s2")
	rec0 := mustSign(t, c, k0, "203.0.113.7", "client-gw", "https")
	rec1 := mustSign(t, c, k1, "10.2.0.4", "mid", "https")
	rec2 := mustSign(t, c, k2, "10.2.0.8", "edge", "https")
	headers := []string{encodeHops(rec0, rec1), encodeHop(rec2)}

	out, err := c.ParseChain(headers)
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if out.Records != 3 || out.TrustedHops != 3 || out.BoundaryIndex != -1 {
		t.Fatalf("outcome = %+v, want three records all trusted", out)
	}
	if out.ClientAddr != "203.0.113.7" {
		t.Fatalf("client address = %q, want 203.0.113.7 from the first header", out.ClientAddr)
	}
	if len(c.Verdicts()) != 3 {
		t.Fatalf("Verdicts() = %d, want 3", len(c.Verdicts()))
	}
}

func TestHopBudgetRejectsWholeChain(t *testing.T) {
	c := impl.NewForwardedHopChain(impl.ChainLimits{MaxHops: 2, MaxKeys: 12})
	k0 := mustKey(t, c, "client-gw", 1, "s0")
	k1 := mustKey(t, c, "mid", 1, "s1")
	k2 := mustKey(t, c, "edge", 1, "s2")
	rec0 := mustSign(t, c, k0, "203.0.113.7", "client-gw", "https")
	rec1 := mustSign(t, c, k1, "10.2.0.4", "mid", "https")
	rec2 := mustSign(t, c, k2, "10.2.0.8", "edge", "https")

	out, err := c.ParseChain([]string{encodeHops(rec0, rec1, rec2)})
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if !out.Rejected || out.Reason != impl.ReasonHopBudget {
		t.Fatalf("outcome = %+v, want rejected with hop budget", out)
	}
	if out.TrustedHops != 0 || out.BoundaryIndex != -1 || out.ClientAddr != "" {
		t.Fatalf("outcome = %+v, want no trusted hop and no address", out)
	}
	if _, ok := c.ClientAddr(); ok {
		t.Fatalf("ClientAddr() ok = true, want false after hop budget rejection")
	}
	if c.Stats().RecordsDropped != 3 {
		t.Fatalf("dropped records = %d, want 3", c.Stats().RecordsDropped)
	}
}

func TestEmptyHeadersRejectedAndOutcomeKept(t *testing.T) {
	c := newHopChain()
	key := mustKey(t, c, "edge", 1, "k1")
	rec := mustSign(t, c, key, "198.51.100.9", "edge", "https")
	if _, err := c.ParseChain([]string{encodeHop(rec)}); err != nil {
		t.Fatalf("initial ParseChain failed: %v", err)
	}
	if _, err := c.ParseChain(nil); !errors.Is(err, impl.ErrInvalidChain) {
		t.Fatalf("nil headers error = %v, want ErrInvalidChain", err)
	}
	if _, err := c.ParseChain([]string{"  ", " , "}); !errors.Is(err, impl.ErrInvalidChain) {
		t.Fatalf("blank headers error = %v, want ErrInvalidChain", err)
	}
	if addr, ok := c.ClientAddr(); !ok || addr != "198.51.100.9" {
		t.Fatalf("ClientAddr() after invalid parse = %q, %v; want previous result", addr, ok)
	}
	if c.Stats().ChainsParsed != 1 {
		t.Fatalf("chains parsed = %d, want 1", c.Stats().ChainsParsed)
	}
}

func TestAddressNormalization(t *testing.T) {
	c := newHopChain()
	key := mustKey(t, c, "edge", 1, "k1")

	rec6 := mustSign(t, c, key, "[2001:0db8:0000:0000:0000:0000:0000:0001]:8443", "edge", "https")
	out, err := c.ParseChain([]string{encodeHop(rec6)})
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if out.ClientAddr != "2001:db8::1" {
		t.Fatalf("ipv6 client address = %q, want 2001:db8::1", out.ClientAddr)
	}

	rec4 := mustSign(t, c, key, "192.0.2.10:8080", "edge", "https")
	out, err = c.ParseChain([]string{encodeHop(rec4)})
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if out.ClientAddr != "192.0.2.10" {
		t.Fatalf("ipv4 client address = %q, want 192.0.2.10", out.ClientAddr)
	}
}

func TestDuplicateByStopsChain(t *testing.T) {
	c := newHopChain()
	midKey := mustKey(t, c, "mid", 1, "s-mid")
	edgeKey := mustKey(t, c, "edge", 1, "s-edge")
	rec0 := mustSign(t, c, midKey, "198.51.100.7", "mid", "https")
	rec1 := mustSign(t, c, midKey, "10.3.0.5", "mid", "https")
	rec2 := mustSign(t, c, edgeKey, "10.3.0.9", "edge", "https")

	out, err := c.ParseChain([]string{encodeHops(rec0, rec1, rec2)})
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if out.TrustedHops != 2 || out.BoundaryIndex != 0 {
		t.Fatalf("outcome = %+v, want trusted 2 with boundary 0", out)
	}
	if out.Verdicts[0].Reason != impl.ReasonDuplicateBy {
		t.Fatalf("boundary reason = %q, want %q", out.Verdicts[0].Reason, impl.ReasonDuplicateBy)
	}
	if out.ClientAddr != "10.3.0.5" {
		t.Fatalf("client address = %q, want 10.3.0.5", out.ClientAddr)
	}
}

func TestMissingFieldStopsChain(t *testing.T) {
	c := newHopChain()
	k0 := mustKey(t, c, "client-gw", 1, "s0")
	k1 := mustKey(t, c, "mid", 1, "s1")
	k2 := mustKey(t, c, "edge", 1, "s2")
	rec0 := mustSign(t, c, k0, "198.51.100.7", "client-gw", "https")
	rec1 := mustSign(t, c, k1, "10.4.0.5", "mid", "https")
	rec2 := mustSign(t, c, k2, "10.4.0.9", "edge", "https")
	broken := fmt.Sprintf("for=%s;by=%s;proto=;gen=%d;sig=%s", rec1.For, rec1.By, rec1.Gen, rec1.Sig)

	out, err := c.ParseChain([]string{encodeHop(rec0) + ", " + broken + ", " + encodeHop(rec2)})
	if err != nil {
		t.Fatalf("ParseChain failed: %v", err)
	}
	if out.TrustedHops != 1 || out.BoundaryIndex != 1 {
		t.Fatalf("outcome = %+v, want trusted 1 with boundary 1", out)
	}
	if out.Verdicts[1].Reason != impl.ReasonMissingField {
		t.Fatalf("boundary reason = %q, want %q", out.Verdicts[1].Reason, impl.ReasonMissingField)
	}
}

func TestRetireKeyAffectsLaterParseOnly(t *testing.T) {
	c := newHopChain()
	key := mustKey(t, c, "edge", 1, "k1")
	rec := mustSign(t, c, key, "198.51.100.11", "edge", "https")
	if _, err := c.ParseChain([]string{encodeHop(rec)}); err != nil {
		t.Fatalf("initial ParseChain failed: %v", err)
	}
	if err := c.RetireKey("edge", 1); err != nil {
		t.Fatalf("RetireKey failed: %v", err)
	}
	out, err := c.ParseChain([]string{encodeHop(rec)})
	if err != nil {
		t.Fatalf("ParseChain after retire failed: %v", err)
	}
	if out.TrustedHops != 0 || out.BoundaryIndex != 0 {
		t.Fatalf("outcome after retire = %+v, want no trusted hop", out)
	}
	if out.Verdicts[0].Reason != impl.ReasonUnknownKey {
		t.Fatalf("reason after retire = %q, want %q", out.Verdicts[0].Reason, impl.ReasonUnknownKey)
	}
	if _, ok := c.ClientAddr(); ok {
		t.Fatalf("ClientAddr() ok = true, want false after retiring the only key")
	}
	if err := c.RetireKey("edge", 1); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("second retire error = %v, want ErrUnknownKey", err)
	}
	if err := c.RetireKey("edge", 9); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("unknown generation retire error = %v, want ErrUnknownKey", err)
	}
}

func TestConcurrentParseIsConsistent(t *testing.T) {
	c := newHopChain()
	k0 := mustKey(t, c, "client-gw", 1, "s0")
	k1 := mustKey(t, c, "edge", 1, "s1")
	rec0 := mustSign(t, c, k0, "203.0.113.7", "client-gw", "https")
	rec1 := mustSign(t, c, k1, "10.5.0.9", "edge", "https")
	headers := []string{encodeHops(rec0, rec1)}

	const workers = 16
	var wg sync.WaitGroup
	outcomes := make(chan impl.ChainOutcome, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := c.ParseChain(headers)
			outcomes <- out
			errs <- err
		}()
	}
	wg.Wait()
	close(outcomes)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ParseChain failed: %v", err)
		}
	}
	for out := range outcomes {
		if out.TrustedHops != 2 || out.BoundaryIndex != -1 || out.ClientAddr != "203.0.113.7" {
			t.Fatalf("concurrent outcome = %+v, want identical bounded result", out)
		}
	}
	if c.Stats().ChainsParsed != workers {
		t.Fatalf("chains parsed = %d, want %d", c.Stats().ChainsParsed, workers)
	}
}

func TestSnapshotRestoreKeepsBoundOutcome(t *testing.T) {
	c := newHopChain()
	oldKey := mustKey(t, c, "edge", 1, "k1")
	oldRec := mustSign(t, c, oldKey, "10.1.1.1", "edge", "https")
	if _, err := c.ParseChain([]string{encodeHop(oldRec)}); err != nil {
		t.Fatalf("initial ParseChain failed: %v", err)
	}
	blob, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	newKey := mustKey(t, c, "edge", 2, "k2")
	newRec := mustSign(t, c, newKey, "10.1.1.2", "edge", "https")
	if _, err := c.ParseChain([]string{encodeHop(newRec)}); err != nil {
		t.Fatalf("ParseChain with new generation failed: %v", err)
	}
	if err := c.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if addr, ok := c.ClientAddr(); !ok || addr != "10.1.1.1" {
		t.Fatalf("ClientAddr() after restore = %q, %v; want bound outcome 10.1.1.1", addr, ok)
	}
	if err := c.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if addr, ok := c.ClientAddr(); !ok || addr != "10.1.1.1" {
		t.Fatalf("ClientAddr() after bad restore = %q, %v; want unchanged", addr, ok)
	}
	out, err := c.ParseChain([]string{encodeHop(newRec)})
	if err != nil {
		t.Fatalf("ParseChain after restore failed: %v", err)
	}
	if out.TrustedHops != 0 || out.BoundaryIndex != 0 {
		t.Fatalf("outcome of later generation after restore = %+v, want untrusted", out)
	}
}

func TestStatsAndVerdictsTrackLastParse(t *testing.T) {
	c := newHopChain()
	k0 := mustKey(t, c, "client-gw", 1, "s0")
	k1 := mustKey(t, c, "mid", 1, "s1")
	k2 := mustKey(t, c, "edge", 1, "s2")
	rec0 := mustSign(t, c, k0, "198.51.100.7", "client-gw", "https")
	rec1 := mustSign(t, c, k1, "10.6.0.5", "mid", "https")
	rec2 := mustSign(t, c, k2, "10.6.0.9", "edge", "https")
	if _, err := c.ParseChain([]string{encodeHops(rec0, rec1, rec2)}); err != nil {
		t.Fatalf("first ParseChain failed: %v", err)
	}
	rec1.For = "10.6.0.6"
	if _, err := c.ParseChain([]string{encodeHops(rec0, rec1, rec2)}); err != nil {
		t.Fatalf("second ParseChain failed: %v", err)
	}

	stats := c.Stats()
	if stats.ChainsParsed != 2 || stats.ChainsRejected != 0 {
		t.Fatalf("stats = %+v, want 2 parsed and 0 rejected", stats)
	}
	if stats.RecordsDropped != 2 {
		t.Fatalf("dropped records = %d, want 2", stats.RecordsDropped)
	}
	verdicts := c.Verdicts()
	if len(verdicts) != 3 {
		t.Fatalf("verdicts = %d, want 3", len(verdicts))
	}
	if verdicts[1].Trusted || verdicts[1].Reason != impl.ReasonSignatureMismatch {
		t.Fatalf("verdict 1 = %+v, want untrusted signature mismatch", verdicts[1])
	}
	if !verdicts[2].Trusted {
		t.Fatalf("verdict 2 = %+v, want trusted", verdicts[2])
	}
	if index, reason := c.Boundary(); index != 1 || reason != impl.ReasonSignatureMismatch {
		t.Fatalf("Boundary() = %d, %q; want 1, %q", index, reason, impl.ReasonSignatureMismatch)
	}
}
