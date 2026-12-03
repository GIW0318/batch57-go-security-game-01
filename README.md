# batch57-go-safety-vuln-08 / waf_suppression_registry

模块路径：`gsb/batch57-go-safety-vuln-08`
包名：`task`
实现文件：`waf_suppression_registry.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-08` 导入实现）

## 题面

规则库把一条本该被拦下的请求放行了。某租户先为一个查询参数登记了误报抑制，随后另一条路径上的相似请求也被放行，攻击流量顺着这个缺口穿过了防护；同一批抑制项在规则修订推进后仍然继续放行，直到有人手工删除才止住；还有一次重复登记把租户的抑制额度算了两遍，新出现的误报反而登记不上。请在模块 gsb/batch57-go-safety-vuln-08 的文件 waf_suppression_registry.go 中实现包名 task、核心类型 WafSuppressionRegistry 的误报抑制登记。

关键方法签名：
NewWafSuppressionRegistry(cfg SuppressionConfig) *WafSuppressionRegistry
Config() SuppressionConfig
SetNow(now time.Time)
RegisterSuppression(tenant string, fp SuppressionFingerprint, ttlHours int) (SuppressionEntry, error)
EvaluateHit(hit HitObservation) (HitVerdict, error)
AdvanceRevision(tenant string, revision int64) (RevisionResult, error)
ConfirmPending(tenant string, fp SuppressionFingerprint) (SuppressionEntry, error)
RevisionOf(tenant string) (int64, bool)
QuotaUsage(tenant string) (QuotaUsage, error)
EntryOf(tenant string, fp SuppressionFingerprint) (SuppressionEntry, bool)
Entries(tenant string) []SuppressionEntry
SweepExpired() []SuppressionEntry
AuditEvents() []AuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 抑制指纹由规则编号、归一化参数名与归一化路径模板三段组成，三段完全一致才算同一指纹；任一段不同就是不同指纹，登记、查询与评估都不得只比较两段；租户为空与指纹段缺失分别返回 ErrInvalidTenant 与 ErrInvalidFingerprint。
2. 参数名归一化去首尾空白、转小写、去掉末尾方括号；路径归一化丢弃查询串与片段，折叠连续斜杠、去掉末尾斜杠，把纯十进制数字段与不短于八位的十六进制段替换为 `{id}`，其余段原样保留并区分大小写。
3. 同一租户内同一指纹重复登记只保留一项，返回首次登记记录与到期时刻；重复登记不延长到期也不重复占额度。
4. 每租户抑制项有硬上限，只统计生效与待确认项；达到上限后新指纹登记返回 ErrSuppressionQuota，已登记项与其他租户不受影响。
5. 到期是绝对的：登记时写入到期时刻，评估、重复登记与确认都不延长；到期当刻即失效，任意入口识别到到期项都转失效并释放额度；时长非正或超过配置上界返回 ErrInvalidTTL。
6. 命中评估只认指纹：完全匹配且生效的抑制返回放行，理由为 suppressed 并带绑定修订号；没有匹配项返回不放行，理由为 blocked；观察字段不合法返回 ErrInvalidHit。
7. 规则修订按租户推进且只能严格递增，不大于当前修订号的返回 ErrRevisionStale 且不改动任何抑制项；推进成功时把旧修订的生效项转为待确认并返回转出数量。
8. 待确认项不放行：评估理由为 pending_confirmation，仍占额度；只有确认能把它拉回生效并把修订号改绑到当前修订。
9. 确认只接受待确认项，对生效项或已失效项返回 ErrSuppressionState，对不存在的指纹返回 ErrSuppressionNotFound；确认不改到期时刻，也不释放额度。
10. 全部公开入口共享同一把锁：登记、修订推进、确认、扫描与评估之间必须原子，并发重复登记不得出现两项或半个待确认状态。
11. 条目与审计按稳定顺序输出：条目先按规则编号、再按参数名、最后按路径模板升序；登记、转待确认、确认、失效各写一条审计事件，事件带指纹与修订号。
12. 快照覆盖租户当前修订、全部抑制项与审计事件；恢复后指纹、状态、修订号、到期时刻与审计条数一致，载荷损坏返回 ErrBadSnapshot 且现有内容不变。

硬约束：抑制项按租户封顶，额度只统计生效与待确认项；同一指纹的登记必须幂等；修订推进、确认与到期扫描要和命中评估互斥；快照必须覆盖修订与到期时刻。交付时把同一条抑制在登记、推进、确认三个时刻的裁决并排列好，每行的理由、绑定修订号与额度占用要对得上；再给到期扫描前后的额度对照，释放项与仍占用项必须逐行吻合。

## 运行方式

```bash
go test ./...
```
