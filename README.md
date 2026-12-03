# batch57-go-safety-auth-02 / pushed_request_vault

模块路径：`gsb/batch57-go-safety-auth-02`
包名：`task`
实现文件：`pushed_request_vault.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-02` 导入实现）

## 题面

推送授权上线后，授权端报出三类问题：同一个引用被取回两次，各自换到一份授权码；调用方在推送之后又改了请求参数，授权端取回的内容与推送时不一致；引用换发之后旧引用仍能解析，调用方手里同时握着两份可用请求。请在模块 `gsb/batch57-go-safety-auth-02` 的文件 `pushed_request_vault.go` 里实现包名 `task`、核心类型 `PushedRequestVault` 的推送请求保管器：推送时把整份授权请求冻结成不可变摘要并换回一个不可猜测的引用凭据，引用只指向冻结后的请求对象；授权端完成调用方认证后凭引用取回请求，只能消费一次，引用被换发或到期后旧引用立即失效；每个调用方的未消费引用数、单请求字节数与引用存活期都有上限。

公开方法签名：
NewPushedRequestVault(cfg VaultConfig) *PushedRequestVault
Config() VaultConfig
AdvanceTick() int64
Tick() int64
PushRequest(callerID string, params map[string]string) (RequestReference, error)
Retrieve(referenceID, callerID, presentedDigest string) (FrozenRequest, error)
RevokeReference(referenceID, callerID string) (RequestReference, error)
ReissueReference(referenceID, callerID string) (RequestReference, error)
UnconsumedCount(callerID string) int
SweepExpired() []string
ReferenceOf(referenceID string) (RequestReference, bool)
FrozenRequestOf(referenceID string) (FrozenRequest, bool)
RequestOf(requestID string) (PushedRequest, bool)
Stats() VaultStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 推送要求调用方标识非空、参数至少一个非空键；请求字节数按所有键值长度求和，超过单请求上限返回 ErrRequestTooLarge，未消费引用数到上限返回 ErrCallerLimit 且不挤掉已有引用，参数为空返回 ErrInvalidRequest，调用方为空返回 ErrInvalidCaller。
2. 推送时深拷贝参数并算出摘要，返回的引用带标识、请求标识、调用方、摘要、签发 tick 与到期 tick，状态为 retrievable；引用标识不可猜测，不能由请求内容推导。
3. 未消费引用数只统计 retrievable 且未到期的引用；逻辑 tick 每推进一格，到期判定只看当前 tick 与到期 tick，全程不读墙钟。
4. 取回按引用标识找到记录并先核对归属：调用方不匹配返回 ErrRefNotOwned，引用与未消费数保持原样，归属调用方之后仍可取回。
5. 取回成功与消费标记在同一临界区内完成：返回冻结参数的副本，引用转 consumed，未消费数减一；重复取回返回 ErrRefConsumed，不产生新的授权请求。
6. 已撤销引用取回返回 ErrRefRevoked，已到期引用取回返回 ErrRefExpired 并把状态记为 expired；引用被撤销后，调用方重新推送一份参数完全相同的请求应得到新引用，而不是复活旧引用。
7. 撤销只允许归属调用方对 retrievable 引用执行，成功后转 revoked 且未消费数减一，重复撤销返回 ErrRefState。
8. 换发为同一冻结请求生成新引用并把旧引用置为 revoked，摘要保持不变；旧引用即使未到期也不能再取回，新引用可正常取回。
9. 到期清扫把当前 tick 已达到期时刻的 retrievable 引用转 expired，按标识升序返回被清扫标识，重复清扫不再返回，也不影响未到期引用。
10. 冻结对象在引用终止之后仍可只读读取，后续推送或改原参数都不得回写；同一请求标识下的参数与摘要一致。
11. 取回时出示的摘要与推送时不一致只是一次失败的取回，返回 ErrDigestMismatch，引用仍为 retrievable，未消费数不变，不允许先消费再报错。
12. 快照保存 tick、请求、冻结参数、引用状态与到期时刻，恢复后已消费引用不得重新可取回、已撤销引用不得复活、未消费计数一致，损坏载荷返回 ErrBadSnapshot 且状态不变；同一引用的并发取回只能有一个成功，其余返回 ErrRefConsumed。

硬约束：同一引用只能成功取回一次，消费与返回原子完成；每个调用方的未消费引用数与单请求字节数封顶，超限拒绝新推送；引用到期按逻辑 tick 判定并可清扫；快照与恢复逐字段一致，终止状态不可回退。交付时给出同一引用两次取回的状态迁移与摘要对照，以及换发前后新旧引用的可取回性，两列逐行对上。

## 运行方式

```bash
go test ./...
```
