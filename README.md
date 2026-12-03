# batch57-go-safety-vuln-06 / patch_deadline_arbiter

模块路径：`gsb/batch57-go-safety-vuln-06`
包名：`task`
实现文件：`patch_deadline_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-06` 导入实现）

## 题面

漏洞实例在修复截止过去后仍停留在待修复：例外签发后没有回到逾期，例外到期被当成新的修复截止；严重程度从高危调到中危后，已经发布的截止被重新计算，和签发时绑定的策略版本对不上；已验证的实例还能再签例外，另一份证据也能覆盖已绑定的补丁摘要。请在模块 `gsb/batch57-go-safety-vuln-06` 的文件 `patch_deadline_arbiter.go` 中实现包名 `task`、核心类型 `PatchDeadlineArbiter` 的修复时限判定器：截止由严重程度与暴露面派生，并绑定判定时刻的策略版本。

关键方法签名：
NewPatchDeadlineArbiter(cfg DeadlineConfig) *PatchDeadlineArbiter
Config() DeadlineConfig
SetNow(now time.Time)
SetPolicy(policy Policy) error
Register(findingID, severity, exposure, patchDigest string) (Finding, error)
Reassess(findingID, severity, exposure string) (Deadline, error)
Sweep() []string
GrantException(findingID string, until time.Time) (Finding, error)
SubmitEvidence(findingID, patchDigest string) (Finding, error)
FindingOf(findingID string) (Finding, bool)
DeadlineOf(findingID string) (Deadline, bool)
OverdueList() []string
AuditTrail(findingID string) []AuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 策略是一张严重程度到暴露面到天数的表，版本非空且唯一；键为空、天数非正、条目超限或版本与当前相同都返回 ErrInvalidPolicy，未设策略时登记返回 ErrInvalidPolicy。
2. 实例登记要求标识、严重程度、暴露面、补丁摘要均非空且能在策略表查到；重复返回 ErrFindingExists，数量到上限返回 ErrFindingLimit，未知实例的查询与操作返回 ErrFindingNotFound。
3. 登记即按当前策略版本派生截止时刻并绑定该版本；换策略版本只影响之后的新登记与新判定，不重算已发布截止。
4. 状态为待修复、已逾期、例外、已验证；Sweep 在当前时刻严格大于截止时把待修复改为已逾期，等于截止仍为待修复。
5. 逾期扫描幂等，重复扫描不再产出迁移；OverdueList 只列已逾期实例并按标识升序。
6. 例外只允许从待修复签发，到期时刻须晚于当前且不超过配置的绝对上限，越界返回 ErrExceptionRange；签发保留原截止，状态进入例外；截止那一刻仍可按待修复签发例外。
7. 例外到期后自动回到已逾期，例外到期清空，原截止不变；当前时刻达到例外到期即算到期。
8. 已逾期与已验证都拒绝签发例外并返回 ErrNotEligible；例外态重复签发返回 ErrExceptionActive。
9. 证据摘要非空且与登记时补丁摘要一致，不一致返回 ErrEvidenceMismatch 且状态不变；一致进入已验证终态并记录验证时刻，重复同一摘要幂等。
10. 已验证为终态：再签例外、再改严重程度都返回 ErrNotEligible，另一份摘要仍按 ErrEvidenceMismatch 拒绝，状态与验证时刻不变。
11. 例外到期时刻与同一实例的验证证据同时到达时，只发生一次状态迁移，结果由先到的判定决定。
12. 每次迁移按实例写审计事件且序号单调；快照覆盖策略版本、截止、例外到期与证据，恢复后扫描与判定结果一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：截止一经签发即绑定策略版本，后续严重程度变化不影响它；例外存续时间有绝对上限；同一实例的状态迁移必须原子，已验证是终态；审计序号单调，快照恢复原子生效。

验收：交回两张截止对照表，一张是换策略版本前后同一实例的截止与版本，一张是例外签发到到期回逾期的迁移序列，两列都必须与审计事件逐条对齐；go test ./... 15 条全部通过，不改用例、不跳过、不按固定输入写死。

## 运行方式

```bash
go test ./...
```
