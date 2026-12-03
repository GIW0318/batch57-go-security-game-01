# batch57-go-safety-sys-06

## 题面

受保护对象的只读属性在一次临时解除后没有回到只读：写操作结束后恢复步骤只执行了一半，服务重启后对象仍然可写；更严重的一次是恢复被底层存储拒绝后，模块继续签发新的解除授予，把一个已经处于受限状态的对象再次放开。模块把只读属性、解除授予与恢复结果绑定在一起，任何放宽都必须有到期边界与唯一的恢复结果。

范围：模块路径 gsb/batch57-go-safety-sys-06，文件 immutable_flag_guard.go，包名 task，核心类型 ImmutableFlagGuard，受保护对象 ProtectedFlag，解除授予 Grant，恢复结果 RestoreResult，配置 FlagConfig。只使用标准库，逻辑时刻由 SetNow 注入，所有到期判断共用一个时钟；路径、属性与授予编号都参与权限判定与审计。

公开接口：
NewImmutableFlagGuard(cfg FlagConfig) *ImmutableFlagGuard
Config() FlagConfig
SetNow(tick int64)
RegisterObject(objectID, attribute string) (ProtectedFlag, error)
IssueGrant(objectID string, paths []string, expiresAt int64) (Grant, error)
ActivateGrant(grantID string) (Grant, error)
AuthorizeWrite(grantID, path string) error
CompleteWrite(grantID string) (RestoreResult, error)
RestoreGrant(grantID string) (RestoreResult, error)
ExpireGrants() []RestoreResult
FaultNextRestore(objectID string) error
RecoverObject(objectID string) (ProtectedFlag, error)
FlagOf(objectID string) (ProtectedFlag, bool)
GrantOf(grantID string) (Grant, bool)
GrantHistory(objectID string) []Grant
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. RegisterObject 要求对象编号与属性名非空，重复编号返回 ErrObjectExists，对象数达到 MaxObjects 返回 ErrObjectLimit；新对象状态为 readonly。
2. IssueGrant 只对只读对象签发：对象不存在返回 ErrObjectNotFound，对象受限返回 ErrFlagRestricted，对象处于可写或恢复中返回 ErrGrantActive。
3. 路径列表为空或条数超过 MaxPathsPerGrant 返回 ErrInvalidGrant；路径必须以 / 开头、不含 .. 片段且不重复，否则返回 ErrInvalidPath。
4. 到期时刻必须严格晚于当前逻辑时刻，否则返回 ErrInvalidGrant；授予存活期超过 MaxGrantTicks 返回 ErrGrantLifetime。
5. 同一对象同时只允许一份未结束的授予（issued 或 active），违规返回 ErrGrantActive；全局未结束授予数达到 MaxActiveGrants 返回 ErrGrantLimit。
6. 签发本身不改变对象状态；ActivateGrant 只接受 issued，激活后对象变为 writable 并记录授予编号与截止时刻；对非 issued 授予激活返回 ErrGrantState，已过截止时刻的授予置为 expired 并返回 ErrGrantExpired。
7. AuthorizeWrite 只接受 active 授予，其他状态返回 ErrGrantState；写入路径必须等于某个允许根，或位于该根加斜杠之后，否则返回 ErrPathNotAllowed；写入时已过截止时刻则先执行恢复再返回 ErrGrantExpired。
8. CompleteWrite 对 active 授予执行一次恢复并返回恢复结果；对已经恢复或已经失败的授予返回同一次结果；对 issued 授予返回 ErrGrantState；恢复结果必须带授予编号、状态、时刻与尝试次数。
9. RestoreGrant 用于显式恢复，与 CompleteWrite 共享同一次恢复结果；恢复只执行一次，重复调用不得再次改写对象属性。
10. ExpireGrants 按截止时刻升序、同刻按授予顺序处理：issued 授予直接置为 expired 且不产生恢复结果，active 授予执行恢复并返回结果；重复清扫不得重复返回。
11. 恢复失败把对象置为 restricted、授予置为 failed，并返回 ErrRestoreFailed；受限对象拒绝新授予；RecoverObject 把受限对象修复为 readonly 并记 repaired，历史授予保持 failed 不变。
12. 快照包含对象、授予、逻辑时刻、失败标记与已有恢复结果；恢复时必须先完成处于可写状态对象的恢复，再允许新授予；非法字节或状态不一致返回 ErrBadSnapshot。

硬约束：同一对象同一时刻只能存在一份有效授予，并发签发给同一对象只能有一个成功，其余返回 ErrGrantActive；解除与恢复成对且恢复幂等，重复触发返回同一结果；未结束授予总数与路径条数受上限约束；恢复失败后阻断后续解除，直到显式修复。

验收：交回 immutable_flag_guard.go 与一份恢复验收单，逐条记录授予到期、写入完成、恢复失败与显式修复四种路径的对象状态、恢复结果与尝试次数；tests 下 15 条用例保持原样并通过，验收单与快照回放结果不一致视为未达标。

## 运行方式

模块路径：`gsb/batch57-go-safety-sys-06`  
包名：`task`  
实现文件：`immutable_flag_guard.go`  
测试目录：`tests/`

```bash
go test ./...
```
