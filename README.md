# batch57-go-safety-auth-04 / webauthn_counter_guard

模块路径：`gsb/batch57-go-safety-auth-04`
包名：`task`
实现文件：`webauthn_counter_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-04` 导入实现）

## 题面

同一名玩家的两枚通行密钥在同一晚反复触发登录失败：其中一枚先上报计数 12，随后又上报 12，系统只记录了一条告警却继续放行；另一枚认证器根本不支持计数，每次登录都上报 0，却从第二次登录起被判为克隆而挂起；还有一枚凭据被替换后，旧标识仍能用更大的计数完成认证。请在模块 `gsb/batch57-go-safety-auth-04` 的文件 `webauthn_counter_guard.go` 中实现包名 `task`、核心类型 `SignatureCounterGuard` 的签名计数水位比较。

公开方法签名：
NewSignatureCounterGuard(cfg CounterConfig) *SignatureCounterGuard
Config() CounterConfig
SetTick(tick int64) error
RegisterCredential(subjectID, credentialID string, counterCapable bool) (PasskeyCredential, error)
SubmitAssertion(subjectID, credentialID string, counter uint32) (AssertionResult, error)
CredentialState(credentialID string) (PasskeyCredential, bool)
SuspendCredential(credentialID, reason string) (PasskeyCredential, error)
ReplaceCredential(oldCredentialID, newCredentialID string) (PasskeyCredential, error)
CredentialsBySubject(subjectID string) []PasskeyCredential
SweepRetired(upToTick int64) int
ActiveCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记凭据要求主体标识与凭据标识都非空且凭据标识全局唯一；空白返回 ErrInvalidCredential，重复返回 ErrCredentialExists，单主体数量到上限返回 ErrSubjectLimit，总数到上限返回 ErrCredentialLimit。新凭据为 active，水位为 0。
2. 断言先定位凭据，找不到返回 ErrCredentialNotFound，主体不匹配返回 ErrSubjectMismatch，已挂起返回 ErrCredentialSuspended，已替换返回 ErrCredentialRetired；这些情况都不改变任何水位，也不解除挂起。
3. 声明不支持计数的凭据，每次断言都放行且水位保持 0，不参与任何回退判定。
4. 支持计数的凭据，新计数严格大于水位时放行并把水位推进到新值；返回结果同时给出本次计数与推进后的水位。
5. 新计数等于水位且两者都非零时，判定为重放：凭据转为 suspended，原因记为 counter_replay，返回 ErrCounterReplay，水位保持原值。
6. 新计数小于水位时判定为回退：凭据转为 suspended，原因记为 counter_regressed，返回 ErrCounterRegressed，水位保持原值。
7. 计数比较与水位推进必须原子完成：多个并发断言不能都基于同一个旧水位通过，最终水位只能等于其中一个计数，其余断言必须被拒绝。
8. 挂起只能通过替换解除：替换要求旧凭据存在且未处于 replaced，新标识非空、与旧标识不同且未被占用；成功后旧记录进入 replaced 并记录替换者与退役刻度，新记录为 active、水位 0，继承主体的计数能力。
9. 已挂起凭据的任何断言都不放行，计数更大也不例外；手动挂起要求凭据存在且未退役，原因为空时记为 manual_suspension，重复挂起返回同一条记录。
10. 按主体列出的凭据按凭据标识字典序返回；清扫只删除退役刻度不晚于给定刻度的 replaced 记录，返回删除数量，不影响活跃与挂起记录。
11. 快照保存每条凭据的状态、水位、挂起原因与替换关系；恢复后挂起凭据必须仍为挂起，不能因为水位为零被当作新凭据放行。
12. 认证器始终上报零计数时，说明它实际上不支持计数，不能因为连续两次都是 0 就判为重放；零与零的相等只是正常的未推进，不触发挂起。

硬约束：计数比较与水位的推进必须原子完成；零计数与有计数两条路径完全分开；快照必须保存水位与挂起原因；所有刻度为逻辑值，不读系统时钟。交付时给出同一凭据的断言序列、每次决策与最终水位，并列出被挂起凭据的替换关系。

## 运行方式

```bash
go test ./...
```
