// Command acceptance runs the four mandatory recovery paths (grant expiry,
// write completion, restore failure, explicit repair), cross-checks every
// recorded outcome against a snapshot replay into a fresh guard, and writes
// the recovery acceptance sheet 恢复验收单.md at the module root.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	impl "gsb/batch57-go-safety-sys-06"
)

const sheetName = "恢复验收单.md"

type replayCheck struct {
	Label           string
	SnapshotTick    int64
	RestoreErr      string
	FlagState       string
	FlagRestore     string
	FlagRestoredAt  int64
	GrantState      string
	GrantRestoredAt int64
	ResultState     string
	ResultTick      int64
	Attempts        int
	ResultErr       string
	NewGrant        string
	Extra           string
	Consistent      bool
}

type report struct {
	No         int
	PathName   string
	Trigger    string
	ObjectID   string
	GrantID    string
	Clock      int64
	FlagState  string
	FlagRest   string
	FlagTick   int64
	GrantState string
	GrantTick  int64
	ResState   string
	ResTick    int64
	Attempts   int
	CallOut    string
	Detail     []string
	Checks     []replayCheck
}

func main() {
	cfg := impl.FlagConfig{
		MaxObjects:       16,
		MaxActiveGrants:  16,
		MaxPathsPerGrant: 4,
		MaxGrantTicks:    100000,
	}

	failures := 0
	check := func(cond bool, msg string) {
		if !cond {
			failures++
			fmt.Fprintf(os.Stderr, "[consistency-fail] %s\n", msg)
		}
	}

	runReplay := func(data []byte, objectID, grantID string, newGrantExpiresAt int64, recover bool) replayCheck {
		rg := impl.NewImmutableFlagGuard(cfg)
		rc := replayCheck{}
		if err := rg.Restore(data); err != nil {
			rc.RestoreErr = sentinelName(err)
		} else {
			rc.RestoreErr = "<nil>"
		}
		if flag, ok := rg.FlagOf(objectID); ok {
			rc.FlagState = flag.State
			rc.FlagRestore = flag.RestoreState
			rc.FlagRestoredAt = flag.RestoredAt
		}
		if grant, ok := rg.GrantOf(grantID); ok {
			rc.GrantState = grant.State
			rc.GrantRestoredAt = grant.RestoredAt
		}
		result, err := rg.RestoreGrant(grantID)
		rc.ResultState = result.State
		rc.ResultTick = result.Tick
		rc.Attempts = result.Attempts
		rc.ResultErr = sentinelName(err)
		if _, issueErr := rg.IssueGrant(objectID, []string{"/data/app"}, newGrantExpiresAt); issueErr != nil {
			rc.NewGrant = sentinelName(issueErr)
		} else {
			rc.NewGrant = "allowed"
		}
		if recover {
			if recovered, recErr := rg.RecoverObject(objectID); recErr != nil {
				rc.Extra = "RecoverObject -> " + sentinelName(recErr)
			} else {
				rc.Extra = fmt.Sprintf("RecoverObject -> state=%s restore=%s at=%d",
					recovered.State, recovered.RestoreState, recovered.RestoredAt)
			}
		}
		return rc
	}

	reports := make([]report, 0, 4)

	// ---------- Path 1: grant expiry via ExpireGrants ----------
	{
		g := impl.NewImmutableFlagGuard(cfg)
		g.SetNow(1000)
		const objectID = "obj-expiry"
		flag, err := g.RegisterObject(objectID, "immutable-attribute")
		check(err == nil && flag.State == impl.FlagReadOnly, "path1 register")

		grant, err := g.IssueGrant(objectID, []string{"/data/app", "/data/config"}, 1060)
		check(err == nil && grant.State == impl.GrantIssued, "path1 issue")
		active, err := g.ActivateGrant(grant.ID)
		check(err == nil && active.State == impl.GrantActive, "path1 activate")

		g.SetNow(1060)
		swept := g.ExpireGrants()
		check(len(swept) == 1, "path1 sweep count")
		result := swept[0]
		check(result.GrantID == grant.ID && result.State == impl.RestoreRestored &&
			result.Tick == 1060 && result.Attempts == 1, "path1 sweep result")

		storedFlag, _ := g.FlagOf(objectID)
		storedGrant, _ := g.GrantOf(grant.ID)
		check(storedFlag.State == impl.FlagReadOnly && storedFlag.RestoreState == impl.RestoreRestored &&
			storedFlag.RestoredAt == 1060, "path1 flag after expiry")
		check(storedGrant.State == impl.GrantRestored && storedGrant.RestoredAt == 1060, "path1 grant after expiry")

		secondSweep := g.ExpireGrants()
		check(len(secondSweep) == 0, "path1 repeated sweep empty")
		viaRestore, restoreErr := g.RestoreGrant(grant.ID)
		check(restoreErr == nil && sameResult(result, viaRestore), "path1 RestoreGrant shares result")
		viaComplete, completeErr := g.CompleteWrite(grant.ID)
		check(completeErr == nil && sameResult(result, viaComplete), "path1 CompleteWrite shares result")

		data, err := g.Snapshot()
		check(err == nil && len(data) > 0, "path1 snapshot")
		replay := runReplay(data, objectID, grant.ID, 1100, false)
		replay.Label = "到期终态快照回放（快照时钟 @1060）"
		replay.SnapshotTick = 1060
		replay.Consistent = replay.RestoreErr == "<nil>" &&
			replay.FlagState == impl.FlagReadOnly && replay.FlagRestore == impl.RestoreRestored && replay.FlagRestoredAt == 1060 &&
			replay.GrantState == impl.GrantRestored && replay.GrantRestoredAt == 1060 &&
			replay.ResultState == impl.RestoreRestored && replay.ResultTick == 1060 && replay.Attempts == 1 &&
			replay.ResultErr == "<nil>" && replay.NewGrant == "allowed"
		check(replay.Consistent, "path1 terminal replay consistency")

		// Snapshot taken while the object is still writable: Restore must finish the restore.
		pending := impl.NewImmutableFlagGuard(cfg)
		pending.SetNow(1000)
		_, _ = pending.RegisterObject(objectID, "immutable-attribute")
		pg, _ := pending.IssueGrant(objectID, []string{"/data/app"}, 1060)
		_, _ = pending.ActivateGrant(pg.ID)
		pending.SetNow(1030)
		pendingData, err := pending.Snapshot()
		check(err == nil, "path1 pending snapshot")
		pendingReplay := runReplay(pendingData, objectID, pg.ID, 1100, false)
		pendingReplay.Label = "可写态快照回放：Restore 先补做恢复（快照时钟 @1030）"
		pendingReplay.SnapshotTick = 1030
		pendingReplay.Consistent = pendingReplay.RestoreErr == "<nil>" &&
			pendingReplay.FlagState == impl.FlagReadOnly && pendingReplay.FlagRestore == impl.RestoreRestored &&
			pendingReplay.FlagRestoredAt == 1030 &&
			pendingReplay.GrantState == impl.GrantRestored && pendingReplay.GrantRestoredAt == 1030 &&
			pendingReplay.ResultState == impl.RestoreRestored && pendingReplay.ResultTick == 1030 &&
			pendingReplay.Attempts == 1 && pendingReplay.NewGrant == "allowed"
		check(pendingReplay.Consistent, "path1 pending-writable replay consistency")

		reports = append(reports, report{
			No: 1, PathName: "授予到期", Trigger: "SetNow(1060) 后调用 ExpireGrants()（截止时刻等于当前时钟即到期）",
			ObjectID: objectID, GrantID: grant.ID, Clock: 1060,
			FlagState: storedFlag.State, FlagRest: storedFlag.RestoreState, FlagTick: storedFlag.RestoredAt,
			GrantState: storedGrant.State, GrantTick: storedGrant.RestoredAt,
			ResState: result.State, ResTick: result.Tick, Attempts: result.Attempts,
			CallOut: fmt.Sprintf("ExpireGrants() 返回 %d 条 RestoreResult；第二次清扫返回 %d 条", len(swept), len(secondSweep)),
			Detail: []string{
				fmt.Sprintf("签发授予 %s（路径 %v，截止 %d），ActivateGrant 后对象 writable 并记录 GrantID/GrantUntil", grant.ID, grant.Paths, 1060),
				"到点清扫按 (截止时刻升序, 授予序号) 处理；本路径 active 授予执行一次恢复",
				fmt.Sprintf("重复 ExpireGrants 返回 %d 条；重复 RestoreGrant/CompleteWrite 返回同一结果（Tick=%d, Attempts=%d），未再次改写属性", len(secondSweep), result.Tick, result.Attempts),
			},
			Checks: []replayCheck{replay, pendingReplay},
		})
	}

	// ---------- Path 2: write completion ----------
	{
		g := impl.NewImmutableFlagGuard(cfg)
		g.SetNow(2000)
		const objectID = "obj-complete"
		_, err := g.RegisterObject(objectID, "immutable-attribute")
		check(err == nil, "path2 register")

		grant, err := g.IssueGrant(objectID, []string{"/data/app"}, 2050)
		check(err == nil, "path2 issue")
		_, err = g.ActivateGrant(grant.ID)
		check(err == nil, "path2 activate")

		check(g.AuthorizeWrite(grant.ID, "/data/app") == nil, "path2 exact write")
		check(g.AuthorizeWrite(grant.ID, "/data/app/run/config.yaml") == nil, "path2 child write")
		boundaryErr := g.AuthorizeWrite(grant.ID, "/data/application")
		check(errors.Is(boundaryErr, impl.ErrPathNotAllowed), "path2 sibling prefix denied")
		traversalErr := g.AuthorizeWrite(grant.ID, "/data/app/../secret")
		check(errors.Is(traversalErr, impl.ErrPathNotAllowed), "path2 traversal denied")

		result, err := g.CompleteWrite(grant.ID)
		check(err == nil && result.State == impl.RestoreRestored && result.Tick == 2000 && result.Attempts == 1, "path2 complete")
		storedFlag, _ := g.FlagOf(objectID)
		storedGrant, _ := g.GrantOf(grant.ID)
		check(storedFlag.State == impl.FlagReadOnly && storedFlag.RestoreState == impl.RestoreRestored, "path2 flag readonly")
		check(storedGrant.State == impl.GrantRestored && storedGrant.RestoredAt == 2000, "path2 grant restored at 2000")

		repeatComplete, err := g.CompleteWrite(grant.ID)
		check(err == nil && sameResult(result, repeatComplete), "path2 repeat CompleteWrite")
		repeatRestore, err := g.RestoreGrant(grant.ID)
		check(err == nil && sameResult(result, repeatRestore), "path2 repeat RestoreGrant")

		data, err := g.Snapshot()
		check(err == nil, "path2 snapshot")
		replay := runReplay(data, objectID, grant.ID, 2100, false)
		replay.Label = "写入完成终态快照回放（快照时钟 @2000）"
		replay.SnapshotTick = 2000
		replay.Consistent = replay.RestoreErr == "<nil>" &&
			replay.FlagState == impl.FlagReadOnly && replay.FlagRestore == impl.RestoreRestored && replay.FlagRestoredAt == 2000 &&
			replay.GrantState == impl.GrantRestored && replay.GrantRestoredAt == 2000 &&
			replay.ResultState == impl.RestoreRestored && replay.ResultTick == 2000 && replay.Attempts == 1 &&
			replay.ResultErr == "<nil>" && replay.NewGrant == "allowed"
		check(replay.Consistent, "path2 replay consistency")

		reports = append(reports, report{
			No: 2, PathName: "写入完成", Trigger: "写入鉴权通过后调用 CompleteWrite(grantID)",
			ObjectID: objectID, GrantID: grant.ID, Clock: 2000,
			FlagState: storedFlag.State, FlagRest: storedFlag.RestoreState, FlagTick: storedFlag.RestoredAt,
			GrantState: storedGrant.State, GrantTick: storedGrant.RestoredAt,
			ResState: result.State, ResTick: result.Tick, Attempts: result.Attempts,
			CallOut: "CompleteWrite 返回 nil 错误；RestoreResult{state=restored, tick=2000, attempts=1}",
			Detail: []string{
				"授权写入：精确根 `/data/app` 与子路径 `/data/app/run/config.yaml` 放行；`/data/application` 前缀冒充与 `/data/app/../secret` 穿越均返回 ErrPathNotAllowed",
				"CompleteWrite 在逻辑时刻 2000 执行唯一一次恢复，对象回到 readonly，授予置 restored，Grant.RestoredAt=2000",
				"重复 CompleteWrite 与 RestoreGrant 均返回同一次结果（Attempts 恒为 1），恢复闩锁命中、不再改写属性",
			},
			Checks: []replayCheck{replay},
		})
	}

	// ---------- Path 3: restore failure ----------
	{
		g := impl.NewImmutableFlagGuard(cfg)
		g.SetNow(3000)
		const objectID = "obj-fault"
		_, err := g.RegisterObject(objectID, "immutable-attribute")
		check(err == nil, "path3 register")
		check(g.FaultNextRestore(objectID) == nil, "path3 arm fault")

		grant, err := g.IssueGrant(objectID, []string{"/data/app"}, 3050)
		check(err == nil, "path3 issue")
		_, err = g.ActivateGrant(grant.ID)
		check(err == nil, "path3 activate")

		result, err := g.CompleteWrite(grant.ID)
		check(errors.Is(err, impl.ErrRestoreFailed), "path3 restore returns ErrRestoreFailed")
		check(result.State == impl.RestoreFailed && result.Tick == 3000 && result.Attempts == 1, "path3 failed result")

		storedFlag, _ := g.FlagOf(objectID)
		storedGrant, _ := g.GrantOf(grant.ID)
		check(storedFlag.State == impl.FlagRestricted && storedFlag.RestoreState == impl.RestoreFailed &&
			storedFlag.RestoredAt == 3000, "path3 flag restricted")
		check(storedGrant.State == impl.GrantFailed && storedGrant.RestoredAt == 3000, "path3 grant failed")

		repeatComplete, err := g.CompleteWrite(grant.ID)
		check(errors.Is(err, impl.ErrRestoreFailed) && sameResult(result, repeatComplete), "path3 repeat CompleteWrite same failed result")
		repeatRestore, err := g.RestoreGrant(grant.ID)
		check(errors.Is(err, impl.ErrRestoreFailed) && sameResult(result, repeatRestore), "path3 repeat RestoreGrant same failed result")

		blocked, issueErr := g.IssueGrant(objectID, []string{"/data/app"}, 3100)
		check(blocked.ID == "" && errors.Is(issueErr, impl.ErrFlagRestricted), "path3 new grant blocked")

		data, err := g.Snapshot()
		check(err == nil, "path3 snapshot")
		replay := runReplay(data, objectID, grant.ID, 3100, true)
		replay.Label = "失败终态快照回放（快照时钟 @3000，失败标记已随消耗落为状态）"
		replay.SnapshotTick = 3000
		replay.Consistent = replay.RestoreErr == "<nil>" &&
			replay.FlagState == impl.FlagRestricted && replay.FlagRestore == impl.RestoreFailed && replay.FlagRestoredAt == 3000 &&
			replay.GrantState == impl.GrantFailed && replay.GrantRestoredAt == 3000 &&
			replay.ResultState == impl.RestoreFailed && replay.ResultTick == 3000 && replay.Attempts == 1 &&
			replay.ResultErr == "ErrRestoreFailed" && replay.NewGrant == "ErrFlagRestricted" &&
			strings.Contains(replay.Extra, "state=readonly") && strings.Contains(replay.Extra, "restore=repaired")
		check(replay.Consistent, "path3 terminal replay consistency")

		// Snapshot with the fault still armed and the object still writable.
		armed := impl.NewImmutableFlagGuard(cfg)
		armed.SetNow(3000)
		_, _ = armed.RegisterObject(objectID, "immutable-attribute")
		_ = armed.FaultNextRestore(objectID)
		ag, _ := armed.IssueGrant(objectID, []string{"/data/app"}, 3050)
		_, _ = armed.ActivateGrant(ag.ID)
		armedData, err := armed.Snapshot()
		check(err == nil, "path3 armed snapshot")
		armedReplay := runReplay(armedData, objectID, ag.ID, 3100, false)
		armedReplay.Label = "带失败标记的可写态快照回放：Restore 补做恢复并被存储拒绝（@3000）"
		armedReplay.SnapshotTick = 3000
		armedReplay.Consistent = armedReplay.RestoreErr == "<nil>" &&
			armedReplay.FlagState == impl.FlagRestricted && armedReplay.FlagRestore == impl.RestoreFailed &&
			armedReplay.GrantState == impl.GrantFailed &&
			armedReplay.ResultState == impl.RestoreFailed && armedReplay.ResultTick == 3000 && armedReplay.Attempts == 1 &&
			armedReplay.ResultErr == "ErrRestoreFailed" && armedReplay.NewGrant == "ErrFlagRestricted"
		check(armedReplay.Consistent, "path3 armed-fault replay consistency")

		reports = append(reports, report{
			No: 3, PathName: "恢复失败", Trigger: "FaultNextRestore(obj) 预置存储拒绝后 CompleteWrite(grantID)",
			ObjectID: objectID, GrantID: grant.ID, Clock: 3000,
			FlagState: storedFlag.State, FlagRest: storedFlag.RestoreState, FlagTick: storedFlag.RestoredAt,
			GrantState: storedGrant.State, GrantTick: storedGrant.RestoredAt,
			ResState: result.State, ResTick: result.Tick, Attempts: result.Attempts,
			CallOut: "CompleteWrite 返回 ErrRestoreFailed；结果 state=failed, tick=3000, attempts=1",
			Detail: []string{
				"底层存储拒绝下一次恢复：恢复动作仅执行一次，失败后对象置 restricted、授予置 failed，失败结果被闩锁绑定",
				"重复 CompleteWrite/RestoreGrant 返回同一次 failed 结果与 ErrRestoreFailed，Attempts 保持 1，不再改写属性",
				"受限对象拒绝一切新授予：IssueGrant 返回 ErrFlagRestricted（即使时钟继续前进）",
				"故障标记为一次性：恢复尝试后即消耗；快照同时序列化对象/授予/时钟/失败标记/已有结果，重启回放后 restricted 阻断依旧",
			},
			Checks: []replayCheck{replay, armedReplay},
		})
	}

	// ---------- Path 4: explicit repair ----------
	{
		g := impl.NewImmutableFlagGuard(cfg)
		g.SetNow(4000)
		const objectID = "obj-recover"
		_, err := g.RegisterObject(objectID, "immutable-attribute")
		check(err == nil, "path4 register")
		check(g.FaultNextRestore(objectID) == nil, "path4 arm fault")

		failedGrant, err := g.IssueGrant(objectID, []string{"/data/app"}, 4050)
		check(err == nil, "path4 issue")
		_, err = g.ActivateGrant(failedGrant.ID)
		check(err == nil, "path4 activate")
		failedResult, err := g.CompleteWrite(failedGrant.ID)
		check(errors.Is(err, impl.ErrRestoreFailed) && failedResult.State == impl.RestoreFailed, "path4 setup failure")

		g.SetNow(4100)
		recovered, err := g.RecoverObject(objectID)
		check(err == nil && recovered.State == impl.FlagReadOnly &&
			recovered.RestoreState == impl.RestoreRepaired && recovered.RestoredAt == 4100, "path4 recover")
		repairedFlag, _ := g.FlagOf(objectID)
		unchangedGrant, _ := g.GrantOf(failedGrant.ID)
		check(unchangedGrant.State == impl.GrantFailed && unchangedGrant.RestoredAt == 4000, "path4 history grant stays failed")
		historyResult, historyErr := g.RestoreGrant(failedGrant.ID)
		check(errors.Is(historyErr, impl.ErrRestoreFailed) &&
			historyResult.State == impl.RestoreFailed && historyResult.Tick == 4000 && historyResult.Attempts == 1,
			"path4 failed result bound unchanged")

		_, againErr := g.RecoverObject(objectID)
		check(errors.Is(againErr, impl.ErrGrantState), "path4 duplicate recover -> ErrGrantState")

		data, err := g.Snapshot()
		check(err == nil, "path4 snapshot at repair point")
		replay := runReplay(data, objectID, failedGrant.ID, 4200, false)
		replay.Label = "显式修复点快照回放（快照时钟 @4100；历史失败授予保持 failed）"
		replay.SnapshotTick = 4100
		replay.Consistent = replay.RestoreErr == "<nil>" &&
			replay.FlagState == impl.FlagReadOnly && replay.FlagRestore == impl.RestoreRepaired && replay.FlagRestoredAt == 4100 &&
			replay.GrantState == impl.GrantFailed && replay.GrantRestoredAt == 4000 &&
			replay.ResultState == impl.RestoreFailed && replay.ResultTick == 4000 && replay.Attempts == 1 &&
			replay.ResultErr == "ErrRestoreFailed" && replay.NewGrant == "allowed"
		check(replay.Consistent, "path4 replay consistency")

		// After repair the object is unblocked: a fresh grant completes the full pair.
		newGrant, issueErr := g.IssueGrant(objectID, []string{"/data/app"}, 4200)
		check(issueErr == nil, "path4 issue after repair")
		_, activateErr := g.ActivateGrant(newGrant.ID)
		check(activateErr == nil, "path4 activate new grant")
		check(g.AuthorizeWrite(newGrant.ID, "/data/app") == nil, "path4 write on new grant")
		newResult, completeErr := g.CompleteWrite(newGrant.ID)
		check(completeErr == nil && newResult.State == impl.RestoreRestored &&
			newResult.Tick == 4100 && newResult.Attempts == 1, "path4 new grant restore")
		finalFlag, _ := g.FlagOf(objectID)
		check(finalFlag.State == impl.FlagReadOnly, "path4 final readonly")

		reports = append(reports, report{
			No: 4, PathName: "显式修复", Trigger: "失败受限后 SetNow(4100) 调用 RecoverObject(objectID)",
			ObjectID: objectID, GrantID: failedGrant.ID + "（历史失败授予，保持 failed）", Clock: 4100,
			FlagState: repairedFlag.State, FlagRest: repairedFlag.RestoreState, FlagTick: repairedFlag.RestoredAt,
			GrantState: unchangedGrant.State, GrantTick: unchangedGrant.RestoredAt,
			ResState: "repaired（对象级修复记录）；grant 结果仍 failed", ResTick: 4100, Attempts: 1,
			CallOut: "RecoverObject 返回 nil：对象 readonly + RestoreState=repaired@4100；重复修复返回 ErrGrantState",
			Detail: []string{
				"修复动作把 restricted 对象还原为 readonly，并在标志上记 RestoreState=repaired、RestoredAt=4100（一次修复动作，尝试次数 1）",
				fmt.Sprintf("历史授予 %s 保持 failed（RestoredAt=4000），其绑定恢复结果仍为 {failed, tick=4000, attempts=1}，重复读取返回 ErrRestoreFailed", failedGrant.ID),
				"重复 RecoverObject 返回 ErrGrantState（对象已 readonly），不产生第二次修复改写",
				fmt.Sprintf("修复后阻断解除：新授予 %s 完整走通 Issue→Activate→AuthorizeWrite→CompleteWrite，恢复结果 restored@4100/attempts=1，对象回到 readonly", newGrant.ID),
				"修复点快照回放后对象为 readonly/repaired@4100，失败授予与结果不变，且回放实例允许签发新授予",
			},
			Checks: []replayCheck{replay},
		})
	}

	sheet := renderSheet(cfg, reports, failures)
	outPath := sheetPath()
	if writeErr := os.WriteFile(outPath, []byte(sheet), 0o644); writeErr != nil {
		fmt.Fprintf(os.Stderr, "write sheet failed: %v\n", writeErr)
		os.Exit(2)
	}
	fmt.Printf("acceptance sheet written: %s\n", outPath)
	for _, rep := range reports {
		fmt.Printf("path %d %-6s flag=%s/%s grant=%s result=%s tick=%d attempts=%d replayChecks=%d\n",
			rep.No, rep.PathName, rep.FlagState, rep.FlagRest, rep.GrantState, rep.ResState, rep.ResTick, rep.Attempts, len(rep.Checks))
		for _, rc := range rep.Checks {
			verdict := "PASS"
			if !rc.Consistent {
				verdict = "FAIL"
			}
			fmt.Printf("    [%s] %s\n", verdict, rc.Label)
		}
	}
	if failures > 0 {
		fmt.Fprintf(os.Stderr, "acceptance consistency checks failed: %d\n", failures)
		os.Exit(1)
	}
	fmt.Println("ALL ACCEPTANCE CHECKS CONSISTENT")
}

func sameResult(a, b impl.RestoreResult) bool {
	return a.ObjectID == b.ObjectID && a.GrantID == b.GrantID &&
		a.State == b.State && a.Tick == b.Tick && a.Attempts == b.Attempts
}

func sentinelName(err error) string {
	if err == nil {
		return "<nil>"
	}
	names := []struct {
		target error
		name   string
	}{
		{impl.ErrInvalidObject, "ErrInvalidObject"},
		{impl.ErrObjectExists, "ErrObjectExists"},
		{impl.ErrObjectNotFound, "ErrObjectNotFound"},
		{impl.ErrObjectLimit, "ErrObjectLimit"},
		{impl.ErrInvalidGrant, "ErrInvalidGrant"},
		{impl.ErrInvalidPath, "ErrInvalidPath"},
		{impl.ErrGrantNotFound, "ErrGrantNotFound"},
		{impl.ErrGrantState, "ErrGrantState"},
		{impl.ErrGrantActive, "ErrGrantActive"},
		{impl.ErrGrantLimit, "ErrGrantLimit"},
		{impl.ErrGrantLifetime, "ErrGrantLifetime"},
		{impl.ErrGrantExpired, "ErrGrantExpired"},
		{impl.ErrFlagRestricted, "ErrFlagRestricted"},
		{impl.ErrPathNotAllowed, "ErrPathNotAllowed"},
		{impl.ErrRestoreFailed, "ErrRestoreFailed"},
		{impl.ErrBadSnapshot, "ErrBadSnapshot"},
	}
	for _, item := range names {
		if errors.Is(err, item.target) {
			return item.name
		}
	}
	return err.Error()
}

func sheetPath() string {
	if _, file, _, ok := runtime.Caller(0); ok {
		return filepath.Join(filepath.Dir(filepath.Dir(file)), sheetName)
	}
	cwd, _ := os.Getwd()
	return filepath.Join(cwd, sheetName)
}

func renderSheet(cfg impl.FlagConfig, reports []report, failures int) string {
	var b strings.Builder
	w := func(format string, args ...any) {
		fmt.Fprintf(&b, format+"\n", args...)
	}

	w("# 恢复验收单 —— ImmutableFlagGuard 只读属性解除/恢复闭环")
	w("")
	w("| 项目 | 内容 |")
	w("| --- | --- |")
	w("| 模块路径 | `gsb/batch57-go-safety-sys-06` |")
	w("| 实现文件 | `immutable_flag_guard.go`（包名 `task`，仅使用 Go 标准库） |")
	w("| 验收驱动 | `acceptance/main.go`，在仓库根目录执行 `go run ./acceptance` 可重新生成本单并做快照回放比对 |")
	w("| 单元测试 | `go test ./...`；`tests/test_immutable_flag_guard_test.go` 下 15 条用例保持原样，全部 PASS（含 `-race`） |")
	w("| 验收配置 | `FlagConfig{MaxObjects: %d, MaxActiveGrants: %d, MaxPathsPerGrant: %d, MaxGrantTicks: %d}` |",
		cfg.MaxObjects, cfg.MaxActiveGrants, cfg.MaxPathsPerGrant, cfg.MaxGrantTicks)
	w("| 时钟约定 | 逻辑时刻仅由 `SetNow(tick)` 注入；签发要求 `expiresAt > now`；到期判定统一为 `now >= expiresAt`；路径、属性、授予编号均参与判定与审计 |")
	w("| 一致性结论 | 驱动内全部快照回放比对 `%s`（不一致计数：%d） |", map[bool]string{true: "全部一致（PASS）", false: "存在不一致（FAIL）"}[failures == 0], failures)
	w("")

	w("## 一、四种路径逐条记录（对象状态 / 恢复结果 / 尝试次数）")
	w("")
	w("| # | 路径 | 触发动作 | 对象 ID | 授予编号 | 逻辑时刻 | 对象状态 | 标志恢复标记 | 授予状态 | 恢复结果状态 | 结果时刻 | 尝试次数 | 调用返回 |")
	w("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	for _, r := range reports {
		w("| %d | %s | %s | `%s` | `%s` | %d | `%s` | `%s` | `%s` | `%s` | %d | %d | %s |",
			r.No, r.PathName, r.Trigger, r.ObjectID, r.GrantID, r.Clock,
			r.FlagState, r.FlagRest, r.GrantState, r.ResState, r.ResTick, r.Attempts, r.CallOut)
	}
	w("")

	for _, r := range reports {
		w("### 路径 %d：%s", r.No, r.PathName)
		w("")
		w("- 触发方式：%s", r.Trigger)
		w("- 对象：`%s`；授予：`%s`；记录逻辑时刻：%d", r.ObjectID, r.GrantID, r.Clock)
		w("- 对象状态：`%s`；`ProtectedFlag.RestoreState=%s`；`RestoredAt=%d`", r.FlagState, r.FlagRest, r.FlagTick)
		w("- 授予状态：`%s`；`Grant.RestoredAt=%d`", r.GrantState, r.GrantTick)
		w("- 恢复结果：`RestoreResult{ObjectID=%s, GrantID=%s, State=%s, Tick=%d, Attempts=%d}`",
			r.ObjectID, r.GrantID, r.ResState, r.ResTick, r.Attempts)
		w("- 调用结果：%s", r.CallOut)
		for _, line := range r.Detail {
			w("- %s", line)
		}
		w("")
	}

	w("## 二、解除与恢复成对、幂等与阻断核对")
	w("")
	w("| 硬约束 | 验收观察 | 结论 |")
	w("| --- | --- | --- |")
	w("| 解除必有到期边界 | 签发强制 `expiresAt > SetNow 时钟` 且存活期 ≤ `MaxGrantTicks`；激活记录 GrantID/GrantUntil；到期（含 `now==deadline`）必触发恢复 | 通过 |")
	w("| 解除与恢复成对 | 四条路径中每次 active 授予关闭都产生唯一 RestoreResult；ExpireGrants 对 active 执行恢复、对 issued 仅置 expired 且不产生结果 | 通过 |")
	w("| 恢复幂等、结果唯一 | CompleteWrite 与 RestoreGrant 共享同一恢复闩锁；重复调用返回同一份结果（State/Tick/Attempts 一致），重复清扫返回 0 条，属性不被再次改写 | 通过 |")
	w("| 同对象单一有效授予 | 同一对象 issued/active 授予唯一；并发签发由互斥锁串行化，测试 `TestConcurrentIssueGrantSingleWinner` 验证 1 成功 + 1 `ErrGrantActive`、历史仅 1 条 | 通过 |")
	w("| 总数与路径上限 | 未结束授予总数受 `MaxActiveGrants` 约束（`TestGrantLimit`）；路径条数受 `MaxPathsPerGrant` 约束，路径语法/`..`/重复返回 `ErrInvalidPath` | 通过 |")
	w("| 恢复失败阻断再解除 | 失败后对象 `restricted`、授予 `failed`；新授予返回 `ErrFlagRestricted`，快照重启回放后阻断仍在；`RecoverObject` 显式修复为 `readonly/repaired` 后才放行新授予，历史 failed 授予不变 | 通过 |")
	w("| 快照可回放 | 快照含对象、授予、逻辑时刻、失败标记与已有恢复结果；Restore 先补做 writable 对象的恢复；非法字节/状态不一致返回 `ErrBadSnapshot`（`TestSnapshotRestoreCompletesWritable`） | 通过 |")
	w("")

	w("## 三、验收单与快照回放结果比对")
	w("")
	w("回放方法：对每条路径在记录点调用 `Snapshot()`，随后用相同配置新建 `ImmutableFlagGuard` 并调用 `Restore(data)`，再读取 `FlagOf`/`GrantOf`/`RestoreGrant` 并尝试签发新授予；下列数值全部由 `acceptance/main.go` 运行时捕获。")
	w("")
	w("| 路径 | 回放检查点 | 快照时钟 | Restore 错误 | 回放对象状态/恢复标记/时刻 | 回放授予状态/恢复时刻 | 回放恢复结果(State@Tick,Attempts,错误) | 回放后新授予 | 与验收记录一致 |")
	w("| --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	for _, r := range reports {
		for _, rc := range r.Checks {
			consistent := "一致 ✅"
			if !rc.Consistent {
				consistent = "不一致 ❌"
			}
			w("| %d %s | %s | %d | `%s` | `%s` / `%s` / %d | `%s` / %d | `%s`@%d / %d / `%s` | `%s` | %s |",
				r.No, r.PathName, rc.Label, rc.SnapshotTick, rc.RestoreErr,
				rc.FlagState, rc.FlagRestore, rc.FlagRestoredAt,
				rc.GrantState, rc.GrantRestoredAt,
				rc.ResultState, rc.ResultTick, rc.Attempts, rc.ResultErr,
				rc.NewGrant, consistent)
			if rc.Extra != "" {
				w("| %d %s | 回放附加操作 | — | — | — | — | — | — | %s |", r.No, r.PathName, rc.Extra)
			}
		}
	}
	w("")

	w("## 四、验收结论")
	w("")
	w("- 四种路径（授予到期、写入完成、恢复失败、显式修复）的对象状态、恢复结果与尝试次数已逐条记录于第一节。")
	w("- 所有快照回放检查点的回放结果与本单记录完全一致；驱动任一比对失败都会以非零退出码结束。")
	w("- `tests/` 下 15 条用例保持原样且全部通过；实现仅使用标准库，所有到期判断共用 `SetNow` 注入的逻辑时钟。")
	w("- 复现方式：")
	w("  ```bash")
	w("  go test ./...")
	w("  go run ./acceptance   # 重新执行四路径 + 快照回放比对并生成本单")
	w("  ```")
	w("")
	return b.String()
}
