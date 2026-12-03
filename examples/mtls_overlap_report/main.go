package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	mtls "gsb/batch57-go-safety-net-01"
)

const reportLayout = "15:04:05 MST"

type bindingChange struct {
	Number int
	At     time.Time
	Before mtls.PeerBinding
	After  mtls.PeerBinding
	Basis  string
}

type rejectedHandshake struct {
	At          time.Time
	Identity    string
	Fingerprint string
	Stage       string
	Decision    mtls.HandshakeDecision
}

func main() {
	if err := writeReport(os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "generate mtls overlap report: %v\n", err)
		os.Exit(1)
	}
}

func writeReport(w io.Writer) error {
	if err := writeBindingComparison(w); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}
	return writeDrainComparison(w)
}

func writeBindingComparison(w io.Writer) error {
	base := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	m := mtls.NewMtlsTrustOverlap(mtls.OverlapConfig{
		MaxAnchors:       4,
		MaxBindings:      16,
		BindingRetention: 24 * time.Hour,
	})
	m.SetNow(base)

	if _, err := m.RegisterAnchor(mtls.TrustAnchor{
		ID:          "a-old",
		Generation:  1,
		Fingerprint: "anchor-fp-old-generation-1",
	}); err != nil {
		return err
	}
	if _, err := m.EnableAnchor("a-old"); err != nil {
		return err
	}
	newAnchorAt := base.Add(6 * time.Minute)
	m.SetNow(newAnchorAt)
	if _, err := m.RegisterAnchor(mtls.TrustAnchor{
		ID:          "a-new",
		Generation:  2,
		Fingerprint: "anchor-fp-new-generation-2",
	}); err != nil {
		return err
	}
	if _, err := m.EnableAnchor("a-new"); err != nil {
		return err
	}

	oldCert := "cert-fp-7c1f-old"
	midCert := "cert-fp-9d2a-mid"
	tieSmallCert := "cert-fp-0a7e-tie-small"
	oldIssued := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	midIssued := time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC)
	notAfter := base.Add(120 * 24 * time.Hour)

	handshake := func(at time.Time, anchorID string, fingerprint string, issuedAt time.Time) (mtls.HandshakeDecision, error) {
		m.SetNow(at)
		return m.Handshake(mtls.PeerHandshake{
			Identity:    "peer-edge-07",
			Fingerprint: fingerprint,
			IssuedAt:    issuedAt,
			NotAfter:    notAfter,
			AnchorID:    anchorID,
		})
	}
	currentBinding := func() (mtls.PeerBinding, error) {
		binding, ok := m.BindingOf("peer-edge-07")
		if !ok {
			return mtls.PeerBinding{}, errors.New("peer-edge-07 binding missing")
		}
		return binding, nil
	}

	firstAt := base
	firstDecision, err := handshake(firstAt, "a-old", oldCert, oldIssued)
	if err != nil {
		return err
	}
	if !firstDecision.Allowed || firstDecision.ReasonCode != mtls.ReasonAccepted {
		return fmt.Errorf("first binding decision = %+v", firstDecision)
	}
	firstBinding, err := currentBinding()
	if err != nil {
		return err
	}

	repeatAt := base.Add(4 * time.Minute)
	repeatDecision, err := handshake(repeatAt, "a-old", oldCert, oldIssued)
	if err != nil {
		return err
	}
	if !repeatDecision.Allowed {
		return fmt.Errorf("same fingerprint repeat decision = %+v", repeatDecision)
	}
	repeatedBinding, err := currentBinding()
	if err != nil {
		return err
	}
	if !repeatedBinding.BoundAt.Equal(firstBinding.BoundAt) || !repeatedBinding.LastSeenAt.Equal(repeatAt) {
		return fmt.Errorf("same fingerprint refresh mismatch: %+v", repeatedBinding)
	}

	changeOneAt := base.Add(8 * time.Minute)
	beforeOne, err := currentBinding()
	if err != nil {
		return err
	}
	changeOneDecision, err := handshake(changeOneAt, "a-new", midCert, midIssued)
	if err != nil {
		return err
	}
	if !changeOneDecision.Allowed {
		return fmt.Errorf("newer certificate rebind decision = %+v", changeOneDecision)
	}
	afterOne, err := currentBinding()
	if err != nil {
		return err
	}
	if afterOne.AnchorID != "a-new" || afterOne.Generation != 2 {
		return fmt.Errorf("first rebind anchor basis = %s/g%d, want a-new/g2", afterOne.AnchorID, afterOne.Generation)
	}

	staleAt := base.Add(12 * time.Minute)
	staleDecision, err := handshake(staleAt, "a-old", oldCert, oldIssued)
	if err != nil {
		return err
	}
	if staleDecision.Allowed || staleDecision.ReasonCode != mtls.ReasonBindingConflict {
		return fmt.Errorf("stale certificate decision = %+v", staleDecision)
	}
	afterStale, err := currentBinding()
	if err != nil {
		return err
	}
	if afterStale.Fingerprint != midCert || !afterStale.LastSeenAt.Equal(changeOneAt) {
		return fmt.Errorf("stale rejection changed binding: %+v", afterStale)
	}

	changeTwoAt := base.Add(16 * time.Minute)
	beforeTwo, err := currentBinding()
	if err != nil {
		return err
	}
	changeTwoDecision, err := handshake(changeTwoAt, "a-new", tieSmallCert, midIssued)
	if err != nil {
		return err
	}
	if !changeTwoDecision.Allowed {
		return fmt.Errorf("equal-issue smaller fingerprint rebind decision = %+v", changeTwoDecision)
	}
	afterTwo, err := currentBinding()
	if err != nil {
		return err
	}
	if afterTwo.AnchorID != "a-new" || afterTwo.Generation != 2 {
		return fmt.Errorf("second rebind anchor basis = %s/g%d, want a-new/g2", afterTwo.AnchorID, afterTwo.Generation)
	}

	tieLoserAt := base.Add(20 * time.Minute)
	tieLoserDecision, err := handshake(tieLoserAt, "a-new", midCert, midIssued)
	if err != nil {
		return err
	}
	if tieLoserDecision.Allowed || tieLoserDecision.ReasonCode != mtls.ReasonBindingConflict {
		return fmt.Errorf("larger equal-issue fingerprint decision = %+v", tieLoserDecision)
	}
	finalBinding, err := currentBinding()
	if err != nil {
		return err
	}
	if finalBinding.Fingerprint != tieSmallCert {
		return fmt.Errorf("final tie winner = %q, want %q", finalBinding.Fingerprint, tieSmallCert)
	}

	refreshAt := base.Add(24 * time.Minute)
	refreshDecision, err := handshake(refreshAt, "a-new", tieSmallCert, midIssued)
	if err != nil {
		return err
	}
	if !refreshDecision.Allowed {
		return fmt.Errorf("final fingerprint refresh decision = %+v", refreshDecision)
	}
	refreshedFinal, err := currentBinding()
	if err != nil {
		return err
	}
	if !refreshedFinal.LastSeenAt.Equal(refreshAt) || !refreshedFinal.BoundAt.Equal(changeTwoAt) {
		return fmt.Errorf("final refresh timestamps mismatch: %+v", refreshedFinal)
	}

	reverseTieA := tieOrderWinner(midCert, tieSmallCert, midIssued, notAfter)
	reverseTieB := tieOrderWinner(tieSmallCert, midCert, midIssued, notAfter)
	if reverseTieA != tieSmallCert || reverseTieB != tieSmallCert {
		return fmt.Errorf("tie order winners = %q/%q", reverseTieA, reverseTieB)
	}

	changes := []bindingChange{
		{
			Number: 1,
			At:     changeOneAt,
			Before: beforeOne,
			After:  afterOne,
			Basis: fmt.Sprintf(
				"候选签发 %s 晚于当前 %s，由交叠锚 `%s` g%d 准入；单次提交替换指纹、锚标识、代际与签发时刻",
				midIssued.Format("2006-01-02 15:04"),
				beforeOne.CertIssuedAt.Format("2006-01-02 15:04"),
				afterOne.AnchorID,
				afterOne.Generation,
			),
		},
		{
			Number: 2,
			At:     changeTwoAt,
			Before: beforeTwo,
			After:  afterTwo,
			Basis:  fmt.Sprintf("签发时刻相同；指纹字典序 %s < %s，较小者稳定胜出", tieSmallCert, midCert),
		},
	}

	var b strings.Builder
	b.WriteString("# mTLS 信任锚代际交叠：交付对照\n\n")
	b.WriteString("## 对照一：`peer-edge-07` 两次换绑前后的指纹与依据\n\n")
	b.WriteString("场景时间基准：`2026-04-01 09:00:00 UTC`；两个对照均为固定逻辑时钟下的独立公开 API 回放。对照一初始绑定到 `a-old` g1，`09:06` 启用交叠锚 `a-new` g2，`09:08` 第一次换绑迁移到新锚代际。\n\n")
	b.WriteString("| 换绑 | 换绑时刻 (UTC) | 换前指纹 | 换前签发/锚代际 | 换后指纹 | 换后签发/锚代际 | 判定依据 |\n")
	b.WriteString("|---:|---|---|---|---|---|---|\n")
	for _, change := range changes {
		fmt.Fprintf(&b, "| %d | %s | `%s` | %s / `%s` g%d | `%s` | %s / `%s` g%d | %s |\n",
			change.Number,
			change.At.Format(reportLayout),
			change.Before.Fingerprint,
			change.Before.CertIssuedAt.Format("2006-01-02 15:04"),
			change.Before.AnchorID,
			change.Before.Generation,
			change.After.Fingerprint,
			change.After.CertIssuedAt.Format("2006-01-02 15:04"),
			change.After.AnchorID,
			change.After.Generation,
			change.Basis,
		)
	}

	b.WriteString("\n### 裁决与审计稳定化记录\n\n")
	b.WriteString("| 时刻 (UTC) | 输入指纹 | 输入签发时刻 | 裁决 | 原因码 | 绑定结果 |\n")
	b.WriteString("|---|---|---|---|---|---|\n")
	writeBindingEvent(&b, firstAt, oldCert, oldIssued, firstDecision, firstBinding.Fingerprint, "首次绑定，`BoundAt=LastSeenAt=09:00:00`")
	writeBindingEvent(&b, repeatAt, oldCert, oldIssued, repeatDecision, repeatedBinding.Fingerprint, "同指纹重放，仅刷新 `LastSeenAt=09:04:00`")
	writeBindingEvent(&b, changeOneAt, midCert, midIssued, changeOneDecision, afterOne.Fingerprint, "第一次合法换绑")
	writeBindingEvent(&b, staleAt, oldCert, oldIssued, staleDecision, afterStale.Fingerprint, "旧证书重试被拒，绑定和 `LastSeenAt` 均不变")
	writeBindingEvent(&b, changeTwoAt, tieSmallCert, midIssued, changeTwoDecision, afterTwo.Fingerprint, "同时刻较小指纹换绑")
	writeBindingEvent(&b, tieLoserAt, midCert, midIssued, tieLoserDecision, finalBinding.Fingerprint, "同时刻较大指纹被拒，不随到达顺序改写")
	writeBindingEvent(&b, refreshAt, tieSmallCert, midIssued, refreshDecision, refreshedFinal.Fingerprint, "最终指纹重放，仅刷新 `LastSeenAt=09:24:00`")

	fmt.Fprintf(&b, "\n最终绑定：`%s`；`CertIssuedAt=%s`；`BoundAt=%s`；`LastSeenAt=%s`。\n",
		refreshedFinal.Fingerprint,
		refreshedFinal.CertIssuedAt.Format("2006-01-02 15:04:05 UTC"),
		refreshedFinal.BoundAt.Format(reportLayout),
		refreshedFinal.LastSeenAt.Format(reportLayout),
	)
	fmt.Fprintf(&b, "字典序稳定性反向到达校验：`[%s, %s]` 与 `[%s, %s]` 的最终绑定均为 `%s`。\n",
		midCert, tieSmallCert, tieSmallCert, midCert, reverseTieA,
	)

	if _, err := io.WriteString(w, b.String()); err != nil {
		return err
	}
	return nil
}

func writeBindingEvent(b *strings.Builder, at time.Time, fingerprint string, issuedAt time.Time, decision mtls.HandshakeDecision, resultingFingerprint string, note string) {
	verdict := "allowed"
	if !decision.Allowed {
		verdict = "denied"
	}
	fmt.Fprintf(b, "| %s | `%s` | %s | %s | `%s` | `%s` | %s |\n",
		at.Format(reportLayout),
		fingerprint,
		issuedAt.Format("2006-01-02 15:04"),
		verdict,
		decision.ReasonCode,
		resultingFingerprint,
		note,
	)
}

func tieOrderWinner(first, second string, issuedAt time.Time, notAfter time.Time) string {
	m := mtls.NewMtlsTrustOverlap(mtls.OverlapConfig{MaxAnchors: 2, MaxBindings: 2, BindingRetention: time.Hour})
	base := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	m.SetNow(base)
	if _, err := m.RegisterAnchor(mtls.TrustAnchor{ID: "tie-anchor", Generation: 1, Fingerprint: "tie-anchor-fp"}); err != nil {
		panic(err)
	}
	if _, err := m.EnableAnchor("tie-anchor"); err != nil {
		panic(err)
	}
	for _, fingerprint := range []string{first, second} {
		decision, err := m.Handshake(mtls.PeerHandshake{
			Identity:    "tie-identity",
			Fingerprint: fingerprint,
			IssuedAt:    issuedAt,
			NotAfter:    notAfter,
			AnchorID:    "tie-anchor",
		})
		if err != nil {
			panic(err)
		}
		if fingerprint == first && !decision.Allowed {
			panic(fmt.Sprintf("first tie handshake %q rejected: %+v", fingerprint, decision))
		}
	}
	binding, ok := m.BindingOf("tie-identity")
	if !ok {
		panic("tie binding missing")
	}
	return binding.Fingerprint
}

func writeDrainComparison(w io.Writer) error {
	base := time.Date(2026, 4, 1, 9, 25, 0, 0, time.UTC)
	m := mtls.NewMtlsTrustOverlap(mtls.OverlapConfig{
		MaxAnchors:       4,
		MaxBindings:      16,
		BindingRetention: 24 * time.Hour,
	})
	m.SetNow(base)

	if _, err := m.RegisterAnchor(mtls.TrustAnchor{
		ID:          "a-old",
		Generation:  1,
		Fingerprint: "anchor-fp-old-generation-1",
	}); err != nil {
		return err
	}
	if _, err := m.EnableAnchor("a-old"); err != nil {
		return err
	}

	notAfter := base.Add(120 * 24 * time.Hour)
	handshake := func(at time.Time, identity, fingerprint string) (mtls.HandshakeDecision, error) {
		m.SetNow(at)
		return m.Handshake(mtls.PeerHandshake{
			Identity:    identity,
			Fingerprint: fingerprint,
			IssuedAt:    time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC),
			NotAfter:    notAfter,
			AnchorID:    "a-old",
		})
	}

	alphaAt := base.Add(1 * time.Minute)
	alphaDecision, err := handshake(alphaAt, "peer-live-alpha", "cert-session-alpha")
	if err != nil {
		return err
	}
	sessionOne, err := m.EstablishSession("sess-old-001", alphaDecision)
	if err != nil {
		return err
	}

	betaAt := base.Add(2 * time.Minute)
	betaDecision, err := handshake(betaAt, "peer-live-beta", "cert-session-beta")
	if err != nil {
		return err
	}
	sessionTwo, err := m.EstablishSession("sess-old-002", betaDecision)
	if err != nil {
		return err
	}

	gammaAt := base.Add(3 * time.Minute)
	gammaDecision, err := handshake(gammaAt, "peer-closing-gamma", "cert-session-gamma")
	if err != nil {
		return err
	}
	sessionThree, err := m.EstablishSession("sess-old-003", gammaDecision)
	if err != nil {
		return err
	}
	closeGammaAt := base.Add(4 * time.Minute)
	m.SetNow(closeGammaAt)
	closedThree, err := m.CloseSession("sess-old-003")
	if err != nil {
		return err
	}

	drainAt := base.Add(5 * time.Minute)
	m.SetNow(drainAt)
	drained, err := m.DrainAnchor("a-old")
	if err != nil {
		return err
	}
	if drained.State != mtls.AnchorDraining {
		return fmt.Errorf("anchor state after drain = %q", drained.State)
	}

	rejections := make([]rejectedHandshake, 0, 3)
	legacyOneAt := base.Add(6 * time.Minute)
	decisionOne, err := handshake(legacyOneAt, "peer-legacy-one", "cert-legacy-one-only")
	if err != nil {
		return err
	}
	rejections = append(rejections, rejectedHandshake{At: legacyOneAt, Identity: "peer-legacy-one", Fingerprint: "cert-legacy-one-only", Stage: mtls.AnchorDraining, Decision: decisionOne})

	legacyTwoAt := base.Add(7 * time.Minute)
	decisionTwo, err := handshake(legacyTwoAt, "peer-legacy-two", "cert-legacy-two-only")
	if err != nil {
		return err
	}
	rejections = append(rejections, rejectedHandshake{At: legacyTwoAt, Identity: "peer-legacy-two", Fingerprint: "cert-legacy-two-only", Stage: mtls.AnchorDraining, Decision: decisionTwo})

	blockedRetireAt := base.Add(9 * time.Minute)
	m.SetNow(blockedRetireAt)
	_, retireErr := m.RetireAnchor("a-old")
	if !errors.Is(retireErr, mtls.ErrAnchorInUse) {
		return fmt.Errorf("first retire error = %v, want ErrAnchorInUse", retireErr)
	}
	sessionsAtBlock := m.SessionsForAnchor("a-old")
	aliveAtBlock := make([]mtls.SessionState, 0, 2)
	for _, session := range sessionsAtBlock {
		if session.State == mtls.SessionEstablished {
			aliveAtBlock = append(aliveAtBlock, session)
		}
	}
	if len(aliveAtBlock) != 2 {
		return fmt.Errorf("alive sessions at blocked retire = %d, want 2", len(aliveAtBlock))
	}

	closeBetaAt := base.Add(11 * time.Minute)
	m.SetNow(closeBetaAt)
	closedTwo, err := m.CloseSession("sess-old-002")
	if err != nil {
		return err
	}
	closedTwoAgain, err := m.CloseSession("sess-old-002")
	if err != nil {
		return err
	}
	if !closedTwoAgain.ClosedAt.Equal(closedTwo.ClosedAt) {
		return fmt.Errorf("idempotent close changed ClosedAt: %s vs %s", closedTwo.ClosedAt, closedTwoAgain.ClosedAt)
	}

	secondBlockedAt := base.Add(13 * time.Minute)
	m.SetNow(secondBlockedAt)
	if _, err := m.RetireAnchor("a-old"); !errors.Is(err, mtls.ErrAnchorInUse) {
		return fmt.Errorf("second retire error = %v, want ErrAnchorInUse", err)
	}

	closeAlphaAt := base.Add(15 * time.Minute)
	m.SetNow(closeAlphaAt)
	closedOne, err := m.CloseSession("sess-old-001")
	if err != nil {
		return err
	}

	retireAt := base.Add(16 * time.Minute)
	m.SetNow(retireAt)
	retired, err := m.RetireAnchor("a-old")
	if err != nil {
		return err
	}
	if retired.State != mtls.AnchorRetired || retired.RetiredAt.IsZero() {
		return fmt.Errorf("retired anchor = %+v", retired)
	}

	postRetireAt := base.Add(17 * time.Minute)
	decisionPost, err := handshake(postRetireAt, "peer-after-retire", "cert-after-retire")
	if err != nil {
		return err
	}
	rejections = append(rejections, rejectedHandshake{At: postRetireAt, Identity: "peer-after-retire", Fingerprint: "cert-after-retire", Stage: mtls.AnchorRetired, Decision: decisionPost})

	finalSessions := m.SessionsForAnchor("a-old")
	if len(finalSessions) != 3 {
		return fmt.Errorf("SessionsForAnchor final len = %d, want 3 including closed", len(finalSessions))
	}
	for _, session := range finalSessions {
		if session.State != mtls.SessionClosed {
			return fmt.Errorf("final session %s state = %q", session.ID, session.State)
		}
	}

	var b strings.Builder
	b.WriteString("## 对照二：锚 `a-old`（g1）从排空到退役期间被拒绝的握手与存活会话\n\n")
	b.WriteString("时间基准：`2026-04-01 09:25:00 UTC`。`09:30:00` 进入 `draining`；排空只拒绝新握手，不关闭已建立会话。\n\n")
	b.WriteString("### 被拒绝的握手\n\n")
	b.WriteString("| 时刻 (UTC) | 对端身份 | 证书指纹 | 锚/代际 | 阶段 | Allowed | 原因码 | 绑定影响 |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|\n")
	for _, rejection := range rejections {
		fmt.Fprintf(&b, "| %s | `%s` | `%s` | `a-old` / g%d | `%s` | `false` | `%s` | 不创建/不改写绑定 |\n",
			rejection.At.Format(reportLayout),
			rejection.Identity,
			rejection.Fingerprint,
			rejection.Decision.Generation,
			rejection.Stage,
			rejection.Decision.ReasonCode,
		)
	}

	b.WriteString("\n### 退役检查时仍存活与已关闭的会话\n\n")
	b.WriteString("| 会话 ID | 对端身份 | 锚/代际 | 建立时刻 (UTC) | `09:34` 首次退役检查状态 | 关闭时刻 (UTC) | 对退役的影响 |\n")
	b.WriteString("|---|---|---|---|---|---|---|\n")
	sessionCloseTimes := map[string]time.Time{
		sessionOne.ID:   closedOne.ClosedAt,
		sessionTwo.ID:   closedTwo.ClosedAt,
		sessionThree.ID: closedThree.ClosedAt,
	}
	blockStates := map[string]string{
		sessionOne.ID:   mtls.SessionEstablished,
		sessionTwo.ID:   mtls.SessionEstablished,
		sessionThree.ID: mtls.SessionClosed,
	}
	for _, session := range finalSessions {
		impact := "不阻塞；关闭会话可保留审计记录"
		if blockStates[session.ID] == mtls.SessionEstablished {
			impact = "阻塞退役，返回 `ErrAnchorInUse`"
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` / g%d | %s | `%s` | %s | %s |\n",
			session.ID,
			session.Identity,
			session.AnchorID,
			session.Generation,
			session.EstablishedAt.Format(reportLayout),
			blockStates[session.ID],
			sessionCloseTimes[session.ID].Format(reportLayout),
			impact,
		)
	}

	fmt.Fprintf(&b, "\n裁决链：`09:34` 首次 `RetireAnchor` 被两条 established 会话阻止；`09:36` 幂等关闭 `sess-old-002`；`09:38` 再次退役仍被 `sess-old-001` 阻止；`09:40` 关闭最后一条存活会话；`09:41` 锚进入 `retired`（`RetiredAt=%s`）；`09:42` 新握手返回 `anchor_retired`。\n", retired.RetiredAt.Format(reportLayout))

	if _, err := io.WriteString(w, b.String()); err != nil {
		return err
	}
	return nil
}
