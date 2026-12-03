# batch57-go-safety-auth-18 / step_up_grant_registry

模块路径：`gsb/batch57-go-safety-auth-18`
包名：`task`
实现文件：`step_up_grant_registry.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-18` 导入实现）

## 题面

敏感操作的提升凭据可以跨操作复用：为转账签发的凭据被用来执行改密；同一张凭据被并发提交两次，两次都成功；会话上下文变化后，未使用的凭据仍能通过校验；提升窗口结束后凭据还能继续使用；审计里，签发与使用没有可对应的凭据编号。请实现模块 gsb/batch57-go-safety-auth-18 的文件 step_up_grant_registry.go，包名 task，核心类型 StepUpGrantRegistry，只依赖标准库；逻辑时刻由 SetNow 设定。

公开方法与签名：
NewStepUpGrantRegistry(cfg GrantConfig) *StepUpGrantRegistry
Config() GrantConfig
SetNow(now time.Time)
OpenSession(sessionID, userID string) (Session, error)
SessionOf(sessionID string) (Session, bool)
RaiseAssurance(sessionID string, strength int) (Session, error)
ChangeContext(sessionID string) (Session, error)
DescribeAction(category, targetID string) (ActionTarget, error)
IssueGrant(sessionID, category, targetID string) (Grant, error)
UseGrant(sessionID, category, targetID string) (GrantUse, error)
RevokeGrant(grantID string) (Grant, error)
RevokeSessionGrants(sessionID string) ([]Grant, error)
GrantStateOf(grantID string) (Grant, bool)
SweepExpired() int
UnusedGrants(userID string) []Grant
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 会话标识或用户标识去空白后为空分别返回 ErrInvalidSession、ErrInvalidUser；重复会话返回 ErrSessionExists，会话数达到 MaxSessions 返回 ErrSessionLimit；新会话认证强度为 0、上下文版本为 1。
2. RaiseAssurance 只接受 1 到 MaxStrength，越界返回 ErrStrengthRange；低于当前强度返回 ErrStrengthDown；成功后强度只升不降。
3. 操作描述由类别与目标标识组成，任一为空返回 ErrInvalidAction；摘要按固定字段顺序计算，同一输入多次调用得到同一摘要。
4. IssueGrant 要求会话存在、认证强度不低于 MinGrantStrength，否则返回 ErrAssuranceLow；单会话未使用凭据数达到 MaxUnusedPerSession 返回 ErrGrantLimit 且不撤销已签发凭据；凭据记录类别、目标、摘要、上下文版本、签发时刻与到期时刻，到期时刻等于签发时刻加 GrantWindow，凭据标识在全部会话中唯一。
5. 凭据状态只有 pending、used、revoked、expired 四种；pending 只能转成其余三种终态，终态不可回到 pending；每次状态迁移都记录发生时刻。
6. UseGrant 重新计算摘要并与 pending 凭据逐张比较：没有匹配但仍有 pending 凭据返回 ErrDigestMismatch，且凭据保持 pending；没有任何凭据返回 ErrGrantNotFound；匹配的凭据一旦使用立即置为 used，第二次使用返回 ErrGrantUsed。
7. 校验与置为 used 必须原子完成：同一凭据被并发提交时只有一个成功，其余返回 ErrGrantUsed。
8. RevokeGrant 把 pending 置为 revoked 并记录时刻，重复撤销返回同一条记录；已使用或已过期的凭据撤销返回 ErrGrantState。
9. ChangeContext 让会话上下文版本加一并撤销该会话全部 pending 凭据；RevokeSessionGrants 返回本次撤销的凭据并按标识升序；未知会话均返回 ErrSessionNotFound；撤销后未使用列表立即不再包含这些凭据。
10. SweepExpired 把到达或超过到期时刻的 pending 凭据置为 expired 并返回数量；未使用凭据列表只含 pending，按标识升序。
11. 快照覆盖会话、凭据、签发顺序与逻辑时刻；Restore 校验失败返回 ErrBadSnapshot 且现有内容不变；恢复后 pending 凭据仍可使用，逻辑时刻按快照中的值继续判断。

硬约束：摘要绑定类别与目标，换类别或换目标都不能复用；单张凭据只能使用一次；单会话未使用凭据与提升窗口都有上限，且受配置约束；上下文变化级联撤销；快照恢复整体替换。

交付时请给出一次提升的完整过程：签发的凭据绑定了哪个类别与目标、首次使用的时刻与结果、第二次使用的返回、以及窗口结束清扫后的状态，四个时刻的状态必须首尾一致；每次迁移前后的状态也要写出。

## 运行方式

```bash
go test ./...
```
