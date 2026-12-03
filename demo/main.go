// Command delivery replays the register -> bind -> revoke -> rebind journey for
// batch57-go-safety-auth-09 and prints the four correlated records plus the
// assertion verdicts before and after device revocation.
package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	task "gsb/batch57-go-safety-auth-09"
)

const layout = "2006-01-02 15:04:05 MST"

func must(err error, context string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", context, err)
		os.Exit(1)
	}
}

func sentinelName(err error) string {
	switch {
	case errors.Is(err, task.ErrDeviceRevoked):
		return "ErrDeviceRevoked"
	case errors.Is(err, task.ErrAssertionStale):
		return "ErrAssertionStale"
	case errors.Is(err, task.ErrAssertionInvalid):
		return "ErrAssertionInvalid"
	case errors.Is(err, task.ErrAssertionReplayed):
		return "ErrAssertionReplayed"
	case errors.Is(err, task.ErrGrantInvalid):
		return "ErrGrantInvalid"
	case errors.Is(err, task.ErrBindingState):
		return "ErrBindingState"
	case err == nil:
		return "<nil>"
	default:
		return err.Error()
	}
}

func sign(b *task.DeviceBindingBinder, key, session, op string, at time.Time, gen int64) task.BindingAssertion {
	a := task.BindingAssertion{SessionID: session, Operation: op, IssuedAt: at, Generation: gen}
	a.Signature = b.SignAssertion(key, a)
	return a
}

func main() {
	t0 := time.Date(2026, 4, 6, 9, 0, 0, 0, time.UTC)
	tRevoke := t0.Add(3 * time.Minute)
	tRebind := t0.Add(5 * time.Minute)

	b := task.NewDeviceBindingBinder(task.BindingConfig{
		MaxDevicesPerUser:    3,
		MaxSessionsPerDevice: 2,
		AssertionTTL:         5 * time.Minute,
		GrantTTL:             10 * time.Minute,
	})
	b.SetNow(t0)

	// 1) Register device dev-1 for user u-1 with key material key-a.
	dev1, err := b.RegisterDevice("u-1", "dev-1", "key-a")
	must(err, "RegisterDevice dev-1")
	fmt.Printf("key fingerprint dev-1 = %s\n\n", dev1.KeyFingerprint)

	// 2) Bind session s-1 to dev-1 at generation 1.
	bind1, err := b.BindSession("u-1", "s-1", "dev-1")
	must(err, "BindSession s-1")

	// Assertion check #1: fresh, correctly signed generation-1 assertion BEFORE revocation.
	assertBefore := sign(b, "key-a", "s-1", "profile.update", t0, 1)
	fmt.Printf("canonical payload (before): %s\n", b.AssertionPayload(assertBefore))
	resBefore, errBefore := b.SubmitAssertion("s-1", assertBefore)

	// 3) Revoke dev-1 atomically at tRevoke; every active binding is invalidated.
	b.SetNow(tRevoke)
	revoke, err := b.RevokeDevice("dev-1")
	must(err, "RevokeDevice dev-1")
	invalidatedGen1, ok := b.BindingStatus("s-1")
	if !ok {
		fmt.Fprintln(os.Stderr, "binding s-1 missing after revoke")
		os.Exit(1)
	}
	dev1After, _ := b.DeviceOf("dev-1")

	// Assertion check #2: a distinct, still-fresh and validly signed gen-1 assertion
	// submitted AFTER revocation must be rejected because the device/binding is dead.
	assertAfter := sign(b, "key-a", "s-1", "profile.update", tRevoke.Add(-30*time.Second), 1)
	_, errAfter := b.SubmitAssertion("s-1", assertAfter)

	// 4) Recovery path: enroll dev-2, re-authenticate with a one-time grant, rebind.
	dev2, err := b.RegisterDevice("u-1", "dev-2", "key-b")
	must(err, "RegisterDevice dev-2")
	fmt.Printf("key fingerprint dev-2 = %s (state=%s)\n", dev2.KeyFingerprint, dev2.State)
	grant, err := b.IssueAuthGrant("u-1", "s-1")
	must(err, "IssueAuthGrant")
	b.SetNow(tRebind)
	bind2, err := b.RebindSession("u-1", "s-1", "dev-2", grant.ID)
	must(err, "RebindSession")

	// Bonus: the new generation-2 assertion on dev-2 is accepted after recovery.
	assertRecovered := sign(b, "key-b", "s-1", "profile.update", tRebind, 2)
	resRecovered, errRecovered := b.SubmitAssertion("s-1", assertRecovered)
	must(errRecovered, "post-rebind assertion")

	// The one-time grant is spent: replaying it must be rejected.
	_, errGrantReuse := b.RebindSession("u-1", "s-1", "dev-2", grant.ID)

	// ---- Delivery table: four correlated records ----
	fmt.Println("================ 四条记录并排对照 (register / bind / revoke / rebind) ================")
	fmt.Println("| # | 环节 | 记录 | 代际 | 状态 | 失效原因 | 撤销/失效时刻 (UTC) | 登记/绑定时刻 (UTC) |")
	fmt.Println("|---|------|------|------|------|----------|---------------------|---------------------|")
	fmt.Printf("| 1 | 登记 RegisterDevice | DeviceRecord dev-1 / u-1 | - | %s | %s | %s | registered %s |\n",
		dev1After.State, task.InvalidReasonDeviceRevoked, fmtTime(dev1After.RevokedAt), fmtTime(dev1After.RegisteredAt))
	fmt.Printf("| 2 | 绑定 BindSession | DeviceBinding s-1 -> dev-1 | %d | %s | %s | %s | bound %s |\n",
		bind1.Generation, invalidatedGen1.State, invalidatedGen1.InvalidReason, fmtTime(invalidatedGen1.InvalidatedAt), fmtTime(bind1.BoundAt))
	fmt.Printf("| 3 | 撤销 RevokeDevice | RevokeResult dev-1 (newly invalidated bindings=%d) | - | %s | %s | %s | revoked %s |\n",
		revoke.RevokedBindings, revoke.State, task.InvalidReasonDeviceRevoked, fmtTime(revoke.RevokedAt), fmtTime(revoke.RevokedAt))
	fmt.Printf("| 4 | 换绑 RebindSession | DeviceBinding s-1 -> dev-2 (grant %s) | %d | %s | - | - | rebound %s |\n",
		grant.ID, bind2.Generation, bind2.State, fmtTime(bind2.BoundAt))

	fmt.Println()
	fmt.Println("================ 撤销前后两次断言核验 ================")
	fmt.Printf("[撤销前] assertion gen=%d issuedAt=%s sig=%s...\n", assertBefore.Generation, fmtTime(assertBefore.IssuedAt), assertBefore.Signature[:16])
	fmt.Printf("         SubmitAssertion => accepted=%v reason=%q generation=%d err=%s\n",
		resBefore.Accepted, resBefore.Reason, resBefore.Generation, sentinelName(errBefore))
	if errBefore != nil || !resBefore.Accepted {
		fmt.Fprintln(os.Stderr, "expected pre-revoke assertion to be accepted")
		os.Exit(1)
	}
	fmt.Printf("[撤销后] assertion gen=%d issuedAt=%s (within 5m TTL, valid HMAC by key-a)\n", assertAfter.Generation, fmtTime(assertAfter.IssuedAt))
	fmt.Printf("         SubmitAssertion => err=%s (raw: %v)\n", sentinelName(errAfter), errAfter)
	if !errors.Is(errAfter, task.ErrDeviceRevoked) {
		fmt.Fprintln(os.Stderr, "expected post-revoke assertion to fail with ErrDeviceRevoked")
		os.Exit(1)
	}
	fmt.Printf("         拒因: 设备 dev-1 已撤销，s-1 的 gen1 绑定在撤销事务中被原子置为 invalidated(%s)；核验先于代际/时效/签名/重放判定返回 ErrDeviceRevoked。\n",
		task.InvalidReasonDeviceRevoked)

	fmt.Println()
	fmt.Println("================ 恢复后（换绑 + 重新认证）闭环验证 ================")
	fmt.Printf("grant %s expiresAt=%s (absolute, one-time)\n", grant.ID, fmtTime(grant.ExpiresAt))
	fmt.Printf("grant reuse attempt after successful rebind => err=%s (raw: %v)\n", sentinelName(errGrantReuse), errGrantReuse)
	if !errors.Is(errGrantReuse, task.ErrGrantInvalid) {
		fmt.Fprintln(os.Stderr, "expected grant reuse to fail with ErrGrantInvalid")
		os.Exit(1)
	}
	fmt.Printf("[换绑后] gen=%d assertion signed by dev-2 key-b => accepted=%v reason=%q err=%s\n",
		assertRecovered.Generation, resRecovered.Accepted, resRecovered.Reason, sentinelName(errRecovered))
	fmt.Printf("current BindingStatus(s-1): device=%s generation=%d state=%s\n",
		bind2.DeviceID, bind2.Generation, bind2.State)
	fmt.Println("DELIVERY DEMO OK")
}

func reasonOrDash(reason string) string {
	if reason == "" {
		return "-"
	}
	return reason
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(layout)
}
