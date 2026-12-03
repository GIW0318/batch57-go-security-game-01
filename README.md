# batch57-go-safety-auth-07 / recovery_code_set

模块路径：`gsb/batch57-go-safety-auth-07`
包名：`task`
实现文件：`recovery_code_set.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-07` 导入实现）

## 题面

账号找回的二次认证提交一组恢复码，其中一个码在两次提交里都被判为可用；重新生成之后，旧集合里没用过的码仍然能通过；剩余数量按提交次数递减而不是按码核销递减，同一个码重复提交时数量多减了一次；集合退役后旧码返回的原因和码不存在混在一起，审计里分不清。请在模块 `gsb/batch57-go-safety-auth-07` 的文件 `recovery_code_set.go` 中实现包名 `task`、核心类型 `RecoveryCodeSet` 的恢复码集合管理：集合不可变，单码只能核销一次，重生成让旧集合整体退役。

关键方法签名：
NewRecoveryCodeSet(cfg RecoveryConfig) *RecoveryCodeSet
Config() RecoveryConfig
SetNow(now time.Time)
GenerateSet(userID string) (IssuedSet, error)
CurrentSet(userID string) (SetSummary, bool)
Redeem(userID, code string) (RedeemResult, error)
Remaining(userID string) (int, error)
Retire(userID string) (SetSummary, error)
Regenerate(userID string) (IssuedSet, error)
History(userID string) []SetSummary
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 集合按不可变快照发放，生成返回的明文码只出现一次，内部只保存摘要；码数与码长取配置，集合标识唯一，代际从一代开始。
2. 同一用户同时只能有一个活跃集合；已有活跃集合再生成返回 ErrSetActive，用户集合总数到上限返回 ErrSetLimit。
3. 核销前去除码的首尾空白；不属于该用户任何集合的码返回 ErrCodeUnknown，已使用的码返回 ErrCodeUsed，属于已退役集合的码返回 ErrSetRetired，三种结论不得混用。
4. 核销成功即写入已用记录并原子递减剩余数量；同一码重复提交返回 ErrCodeUsed，剩余数量不再变化。
5. 剩余数量只统计当前活跃集合中未使用的码；无活跃集合时查询返回 ErrNoActiveSet。
6. 重生成创建新集合并把旧集合整体退役，旧集合的未用码立即失效；新集合代际加一，剩余数量重置为新码数。
7. 单用户重生成次数有上限，达到上限返回 ErrRegenerateLimit，当前活跃集合保持原样，不清空也不替换。
8. 剩余数量降到零时集合仍保持活跃，用户仍可主动重生成或退役。
9. 退役把活跃集合改为已退役并记录退役时刻，退役后该用户没有活跃集合，其他用户的集合与剩余数量不受影响；重复退役返回 ErrNoActiveSet；已用记录保留供审计。
10. 同一码的并发核销只能有一个成功，其余返回 ErrCodeUsed，且失败方不得递减剩余数量。
11. History 返回该用户全部集合，按代际从新到旧；快照覆盖集合代际、码摘要、已用记录与剩余数量，恢复后核销结论一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：集合一经发放不可修改，单码至多核销一次；核销与剩余递减必须原子，重复提交不重复扣减；重生成次数与集合总数都有上限；快照恢复必须原子生效，跨集合的码与已退役集合的码要能区分。

验收：交回两组交叉核对数据，一组是新旧集合各自可用与不可用的码清单，一组是同一码重复提交前后的剩余数量与已用记录，两列必须一一对应；go test ./... 15 条全部通过，不改用例、不跳过、不按固定输入写死。

## 运行方式

```bash
go test ./...
```
