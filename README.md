# batch57-go-safety-vuln-05 / build_gate_snapshot

模块路径：`gsb/batch57-go-safety-vuln-05`
包名：`task`
实现文件：`build_gate_snapshot.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-05` 导入实现）

## 题面

构建门禁在锁定清单改动之后仍然放行了一次构建：门禁手里拿着上一版清单的扫描快照，快照里的摘要与当前清单已经对不上，结论却照旧被当成有效；另一条构建在策略版本推进后沿用了旧结论，审计里只留下一个快照编号，看不出它当时绑定的是哪一版策略。门禁必须把放行结论绑死在当前锁定清单摘要和当前策略版本上，任何一侧变化都要让未决结论立刻作废。请在模块 `gsb/batch57-go-safety-vuln-05` 的文件 `build_gate_snapshot.go` 中实现包名 `task`、核心类型 `BuildGateSnapshot` 的构建放行绑定。

公开接口（签名需与下列接口逐字一致）：
NewBuildGateSnapshot(cfg GateConfig) *BuildGateSnapshot
Config() GateConfig
RegisterSnapshot(id, lockDigest string, vulnerabilities, critical int) (ScanSnapshot, error)
UpdatePolicy(version int) error
PolicyVersion() int
RegisterBuild(buildID, lockDigest string) (BuildRequest, error)
PinSnapshot(buildID, snapshotID string) (BuildRequest, error)
NotifyLockChange(buildID, newDigest string) (BuildRequest, error)
Evaluate(buildID string) (GateDecision, error)
DecisionOf(buildID string) (GateDecision, bool)
BuildOf(buildID string) (BuildRequest, bool)
AuditTrail(buildID string) []string
Stats() GateStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为与边界：
1. 构造参数：构建上限、快照上限为正，允许的严重问题数为非负；不合法时任何操作返回 ErrInvalidConfig。当前策略版本初始为 1。
2. 快照登记：标识与锁定摘要去空白后非空，问题总数与严重问题数非负且严重数不得超过总数；重名返回 ErrSnapshotExists，超过上限返回 ErrSnapshotLimit；快照在登记时封存当前策略版本。
3. 策略版本只增不减：新版本必须严格大于当前版本，否则返回 ErrPolicyVersion；版本推进不改变已登记快照上的策略版本。
4. 构建登记：标识与锁定摘要非空且唯一，超过上限返回 ErrBuildLimit；新构建处于待钉住状态，尚未绑定任何快照。
5. 钉住：快照必须存在，且其摘要必须与构建当前摘要逐字一致，否则返回 ErrDigestMismatch 并保持原状态与已有绑定；成功后构建进入已钉住，并记住快照标识。
6. 求值：未绑定快照给出 pending 与 snapshot_not_pinned；摘要不一致给出 rescan 与 lock_digest_changed；快照策略版本与当前版本不一致给出 rescan 与 policy_outdated；严重问题数超过允许值给出 deny 与 critical_over_budget；全部一致给出 allow 与 ok。
7. 结论绑定：放行结论同时记录构建、快照标识与策略版本；输入未变化时重复求值必须返回同一结论，不得重新扫描、改用别的快照或改变绑定。
8. 清单变更：收到变更通知即更新构建摘要；若该构建已绑定快照，则无论新摘要是否等于原快照摘要，未决结论都立即失效并进入待重扫，原因为 lock_digest_changed。
9. 重新钉住：待重扫构建可绑定与当前摘要一致的新快照，再求值按新快照与当前策略版本裁决；旧快照仍可按标识查询，但不得为当前摘要背书。
10. 审计与统计：快照登记、构建登记、钉住、清单变更、策略推进与求值都追加可读记录；统计中的构建数、快照数、放行数、待重扫数、拒绝数、待钉住数与策略版本必须与当前状态一致。
11. 快照恢复：保存配置、策略版本、快照表、构建表、已存结论与审计记录；恢复后再次求值必须与恢复前一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 并发：钉住、清单变更与求值必须串行，同一构建不得同时落在两个矛盾结论里；并发求值不得产生第二个快照绑定或改写摘要。

硬约束：放行只能来自摘要、快照与策略版本三者同时匹配；清单变更通知的失效不依赖摘要是否相同；同一构建的求值幂等；快照恢复后结论与审计不得回退。交付时请给出三条构建的结论对照：一条摘要被改、一条策略推进、一条严重问题超限，分别写清快照标识、策略版本、结论与原因，并说明为什么旧快照不能给新摘要背书。

## 运行方式

```bash
go test ./...
```
