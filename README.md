# batch57-go-safety-auth-16 / assertion_replay_cache

模块路径：`gsb/batch57-go-safety-auth-16`
包名：`task`
实现文件：`assertion_replay_cache.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-16` 导入实现）

## 题面

验签服务滚动重启后接受了同一份联合断言：重启前该断言的编号已经登记过，重启后缓存从空开始，同一编号又被当成首次接收，下游因此签发了第二份会话。另一个签发方的同号断言也被牵连：缓存只按编号去重，两个签发方里先到的那条把另一条合法断言挡在门外。条目达到上限时，一批尚未到期的记录被直接丢弃，重放窗口重新打开。

请在模块 gsb/batch57-go-safety-auth-16 的文件 assertion_replay_cache.go 中实现包名 task、核心类型 AssertionReplayCache 的断言重放缓存。缓存键由签发方标识与断言编号联合组成，每条记录带首次登记时刻、到期时刻与登记序号；缓存按到期时刻清扫，并在总数与单签发方条数两道上限之内工作。

关键方法签名：
NewAssertionReplayCache(cfg AssertionCacheConfig) *AssertionReplayCache
Config() AssertionCacheConfig
SetNow(now time.Time)
Admit(issuerID, assertionID string, expiresAt time.Time) (AssertionDecision, error)
Seen(issuerID, assertionID string) (AssertionSeen, bool)
SweepExpired() int
PurgeIssuer(issuerID string) int
CountIssuer(issuerID string) int
Count() int
IssuerBuckets() []IssuerBucket
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 签发方标识与断言编号都不得为空白，空白一律返回 ErrInvalidAssertion；查询与登记走同一条校验。到期时刻为零值时按 DefaultWindow 从当前逻辑时刻起算，到期时刻不晚于当前时刻的断言返回 ErrExpiredAssertion，且不写入任何记录。
2. 首次登记写入 SeenAt、ExpiresAt 与递增的 Sequence，Accepted 为真、Reason 为 registered；重复登记返回 Accepted 为假、Replayed 为真、Reason 为 already_seen，并保持原记录的首次登记时刻、到期时刻与序号不变。
3. 只有到期时刻严格晚于当前时刻的记录才算已见；到期记录在登记、查询、计数、清扫与快照之前按当前时刻统一清除。
4. 同一签发方与同一断言编号构成唯一键；编号相同但签发方不同的两条断言各自占用自己的记录，互不遮挡。
5. 同一键再次登记只在旧记录已到期或被清理后成立，新记录使用新的到期时刻与新的序号。
6. 总数不得超过 MaxEntries，单签发方条数不得超过 MaxPerIssuer；达上限时先清除已到期记录，清理后仍无空位就返回 ErrCacheFull，不得为腾位删除未到期记录。
7. SweepExpired 返回本次清除的到期记录数，未到期记录一律保留；没有任何到期记录时返回零。
8. PurgeIssuer 清掉指定签发方的全部未到期记录并返回条数，其他签发方不受影响；未知签发方返回零，重复清理返回零。
9. IssuerBuckets 按签发方标识升序返回条数、最早到期时刻与最近登记时刻，只统计未到期记录。
10. 快照导出配置、序号水位与全部未到期记录，记录先按签发方、再按断言编号稳定排序；恢复整体替换配置与记录，并丢弃相对当前时刻已经到期的记录；快照生成后新登记但未落入快照的断言，在恢复后必须重新可登记；载荷格式或字段不自洽返回 ErrBadSnapshot，且现有内容保持不变。
11. 同一键的并发登记必须串行，只有一个调用得到 registered，其余返回 already_seen；快照与恢复不产生半新半旧的记录集。

硬约束：重复登记不得延长原到期时刻（幂等/顺序）；快照恢复必须整体替换并丢弃已到期记录（快照/恢复）；两道上限只允许按到期时刻回收，不允许挤掉未到期记录（上限/预算）。交付时给出两张对照：重启前后同一编号的判定结果、两个签发方同号断言的各自结论，逐项写清判定与依据。

## 运行方式

```bash
go test ./...
```
