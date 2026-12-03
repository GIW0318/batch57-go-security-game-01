# batch57-go-safety-auth-19 / credential_change_fence

模块路径：`gsb/batch57-go-safety-auth-19`
包名：`task`
实现文件：`credential_change_fence.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-19` 导入实现）

## 题面

账号改密返回成功之后，旧会话仍在提交写操作并落库；另一些在改密前已经受理、尚未提交的写入被打断，补交时按新代号记错归属；只改凭据不推进代号时，旧会话完全无法被识别；新会话又沿用了旧代号，下一次改密无从区分。请在模块 gsb/batch57-go-safety-auth-19 的文件 credential_change_fence.go 中实现包名 task、核心类型 CredentialChangeFence 的凭据变更代号栅栏。

公开入口：
NewCredentialChangeFence(cfg FenceConfig) (*CredentialChangeFence, error)
Config() FenceConfig
SetNow(tick int64)
RegisterAccount(accountID string) (AccountState, error)
RegisterSession(sessionID, accountID string) (SessionRecord, error)
ChangeCredential(accountID, changeID string) (ChangeResult, error)
CheckAccess(sessionID string, write bool) (AccessDecision, error)
BeginWrite(writeID, sessionID string) (WriteRecord, error)
CommitWrite(writeID string) (WriteRecord, error)
RejectWrite(writeID, reason string) (WriteRecord, error)
RevokeSession(sessionID string) (SessionRecord, error)
AccountStateOf(accountID string) (AccountState, bool)
SessionStateOf(sessionID string) (SessionRecord, bool)
WriteStateOf(writeID string) (WriteRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 账号标识不得为空白，新账号代号从 1 开始；重复返回 ErrAccountExists，数量到顶返回 ErrAccountLimit。
2. 会话在登记时固化当时代号，新会话为可写；重复返回 ErrSessionExists，账号不存在返回 ErrAccountNotFound，每账号会话数到顶返回 ErrSessionLimit。
3. 每次凭据变更把账号代号推进一次，并把该账号下所有旧代号会话置为只读；变更结果给出前一代号、新一代号、被置只读的会话数与逻辑 tick。
4. 同一变更标识重复提交返回首次结论，不重复推进代号；变更标识已被另一账号使用时返回 ErrChangeConflict；空白标识返回 ErrInvalidChange。
5. 旧代号会话的读取一律允许但标记只读，写入一律按代号不符拒绝；读取不会清除只读标记，也不改变会话状态。
6. 接收写入时记录会话当时的代号；提交时按接收时记录的代号归属，不因账号代号已经推进而拒绝，提交结果保留该归属与提交 tick。
7. 改密之后新登记会话直接使用当前代号可写；旧会话再次接收写入返回 ErrEpochStale，不产生写入记录。
8. 已接收写入只能提交或拒绝一次：重复提交返回首次提交结果，重复拒绝返回首次拒绝结论，已提交再拒绝或已拒绝再提交返回 ErrWriteState，未知写入返回 ErrWriteNotFound。
9. 会话撤销后读写与接收写入一律返回 ErrSessionRevoked，重复撤销返回同一记录；撤销不改变账号代号。
10. 变更前已接收、变更后提交的写入仍可完成并归属旧代号；旧代号会话读取敏感配置仍按读取判定，不因操作敏感而弱化只读标记；同一账号连续两次变更后，第一次变更留下的旧会话仍为只读，代号不回退。
11. 快照保存账号代号、会话代号与状态、写入归属与已应用变更；恢复后旧代号会话不得回到可写，已提交写入的归属不得改写，损坏负载返回 ErrBadSnapshot 且现有内容不变。
12. 代号推进、旧会话转只读与变更结果写入必须原子，并发提交同一变更只推进一次；接收写入与提交结算各自只结算一次，写入记录数到顶返回 ErrWriteLimit。

硬约束：写入归属只由接收时的代号决定；代号只增不减；只读标记不可被读取或重复变更清除；快照与恢复必须原子。交付时给出改密前后的读写判定表与写入归属清单：每条写入列出接收代号、提交代号与最终状态，并说明改密后旧会话的新写入为何被拒绝。

## 运行方式

```bash
go test ./...
```
