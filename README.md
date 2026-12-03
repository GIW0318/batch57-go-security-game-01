# batch57-go-safety-vuln-12 / false_positive_evidence_registry

模块路径：`gsb/batch57-go-safety-vuln-12`
包名：`task`
实现文件：`false_positive_evidence_registry.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-12` 导入实现）

## 题面

漏洞扫描的一条告警在两次判定之间从待定直接跳成误报：支撑结论的两段说明来自同一个上游，却被当成两类独立证据；另一条告警只有一类证据也被确认；还有一条在证据到期后仍停在误报，公告修订生效后旧结论也没有被推翻。请在模块 gsb/batch57-go-safety-vuln-12 的文件 false_positive_evidence_registry.go 里实现包名 task、类型 FalsePositiveEvidenceRegistry 的误报证据登记簿，只用标准库，时间全部用逻辑步号表示，不依赖系统时钟。

关键方法签名：
NewFalsePositiveEvidenceRegistry(cfg RegistryConfig) *FalsePositiveEvidenceRegistry
Config() RegistryConfig
SetStep(step int) error
RegisterAlert(alertID, advisoryID string, revision int) (AlertRecord, error)
AlertOf(alertID string) (AlertRecord, bool)
SubmitEvidence(alertID, evidenceID, class, originID string, ttlSteps int) (Evidence, error)
WithdrawEvidence(alertID, evidenceID string) (Evidence, error)
EvidenceOf(alertID string) ([]Evidence, error)
EffectiveClasses(alertID string) ([]string, error)
Verdict(alertID string) (Verdict, error)
ExpireDue() []string
NotifyRevision(advisoryID string, revision int) ([]string, error)
Audit() []RegistryAuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 告警标识与公告标识非空且唯一，修订号从 1 起；重复登记返回 ErrAlertExists，空值或非正修订号返回 ErrInvalidAlert，告警数超过 MaxAlerts 返回 ErrAlertLimit，新告警状态为 pending。
2. 证据类别只有 reachability 与 vendor_fix 两种，其他类别返回 ErrUnknownClass；证据标识在同一条告警下唯一，重复返回 ErrEvidenceExists；类别、标识、来源任一为空返回 ErrInvalidEvidence。
3. 证据存续步数取 1 到 MaxTTLSteps，越界返回 ErrTTLRange；每条告警保留的证据条数不超过 MaxEvidencePerAlert，超限返回 ErrEvidenceLimit；证据到期步号为提交步号加存续步数，到达该步即失效。
4. 结论只有 pending、hold、confirmed 三种：没有有效证据是 pending；有有效证据但凑不齐两类独立来源是 hold；两类证据同时有效且来源不同才是 confirmed。同一来源的两条不同类别证据不算两类，仍停在 hold。
5. 证据到期后在下次判定、证据变更或到期扫描时转为失效并从有效集合移除；只掉一类时结论回到 hold，两类都掉时回到 pending；ExpireDue 按告警标识升序返回本次结论或有效集合发生变化的告警。
6. 公告修订只能前进：新修订号必须大于该公告下所有告警的当前修订号，否则返回 ErrRevisionOrder；推进后该公告的告警全部回到 pending，已有证据转为历史并只读保留，告警修订号更新为新值；公告下没有告警返回 ErrAdvisoryNotFound。
7. 撤回只对有效证据生效，撤回后立即按剩余证据重算结论；同一证据重复撤回返回首次撤回记录且不重复推进证据版本；历史或失效的证据撤回返回 ErrEvidenceNotFound。
8. 查询接口按告警标识返回证据，按证据标识升序排列；EffectiveClasses 只列当前有效证据的类别并去重升序；Verdict 带结论、有效类别、当前修订号与有效证据条数。
9. 每条告警维护单调递增的证据版本，证据提交、撤回、到期与公告修订都推进一次；Verdict 返回的证据版本必须与最近一次变更一致。
10. 同一告警的并发证据提交必须串行，不能丢更新；并发结束后有效证据条数等于成功提交条数，结论按第 4 条重算。
11. 快照覆盖告警、证据、当前步号与审计事件，恢复后结论与证据版本一致，历史证据仍然只读；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 登记、提交、撤回、到期、修订与结论变化都写入审计事件，事件带递增序号、告警标识与非空动作。

硬约束：每告警证据条数、存续步数与告警总数都有上限，超限整次拒绝；证据到期与公告修订都要把结论推回未定态，不允许沿用旧结论；撤回按证据标识幂等，并发提交与判定必须串行。

交付时给出同一告警在两段同源说明、两类独立说明、其中一类到期三种情形下的结论与有效类别，并说明修订推进后哪些证据转为历史。

## 运行方式

```bash
go test ./...
```
