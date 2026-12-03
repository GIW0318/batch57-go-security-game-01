# batch57-go-safety-auth-12 / login_identifier_registry

模块路径：`gsb/batch57-go-safety-auth-12`
包名：`task`
实现文件：`login_identifier_registry.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-12` 导入实现）

## 题面

登录入口同时接受几种写法，于是同一个标识被两个账户分别认领：一个提交 alice-smith，另一个提交 Alice_Smith，两边都能登录；改名之后旧写法被第三个账户抢注，原账户再用旧名登录却进不去；释放出来的标识还没有过冷却期，新账户就已经认领成功。请在模块 `gsb/batch57-go-safety-auth-12` 的文件 `login_identifier_registry.go` 中实现包名 `task`、核心类型 `LoginIdentifierRegistry` 的登录标识登记器，只使用标准库。

公开接口：
NewLoginIdentifierRegistry(cfg LoginConfig) *LoginIdentifierRegistry
Config() LoginConfig
Claim(accountID, identifier string, tick int64) (IdentifierRecord, error)
Rename(accountID, identifier string, tick int64) (RenameResult, error)
Release(accountID string, tick int64) (IdentifierRecord, error)
Resolve(identifier string, tick int64) (ResolvedIdentifier, error)
Aliases(accountID string) []AliasEntry
ActiveOf(accountID string) (IdentifierRecord, bool)
SweepCooldowns(tick int64) []CooldownRelease
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 归一化只有一种口径：去掉首尾空白、转成小写、把连续的连字符与下划线折叠成一个连字符、再去掉首尾连字符；归一化后为空即无效。认领、改名、解析与别名登记四处必须使用同一口径。
2. 账户标识去掉首尾空白后为空返回 ErrInvalidAccount；一个账户同时只能有一个生效标识，已有生效标识再认领返回 ErrAccountHasIdentifier。
3. 标识记录分三类状态：生效 active、只读别名 alias、释放后冷却 cooling；记录总数达到 MaxIdentifiers 返回 ErrIdentifierLimit。
4. 认领被他人生效占用的标识返回 ErrIdentifierTaken；被任一账户的别名占用的返回 ErrIdentifierReserved；仍在冷却期的返回 ErrCooldown；冷却已结束的可以直接认领并覆盖冷却记录。
5. 改名要求账户已有生效标识，否则返回 ErrNoActiveIdentifier；新标识与当前生效标识归一化后相同时返回 ErrSameIdentifier；改名到本账户旧别名的归一化键时按保留冲突返回 ErrIdentifierReserved，不得静默去掉别名。
6. 改名在一次迁移里把旧标识转成该账户的只读别名、把新标识置为生效；旧标识上的输入写法不再作为独立标识存在，只保留别名解析。
7. 别名链长度达到 MaxAliasesPerAccount 时拒绝改名并返回 ErrAliasLimit，不丢弃最早别名，账户的生效标识保持原值。
8. 释放把生效标识转为冷却，冷却时长取 CooldownTicks，超过 MaxRetentionTicks 时按上限截断；释放后账户没有生效标识，已经存在的别名不受影响。
9. 解析时生效标识返回账户与 active；别名返回账户、alias 与只读标记；冷却期内的标识仍解析到原账户并标记为只读，冷却结束后该标识不再属于原账户；未登记的标识返回 ErrIdentifierNotFound。
10. 冷却结束的标识被新账户认领后，原账户再用它登录必须失败，新账户的记录与别名链不得指回原账户。
11. SweepCooldowns 扫描所有到期冷却记录并删除，按标识排序返回释放记录；同一 tick 重复调用返回空。别名列表按归一化标识字典序返回，ActiveOf 只返回生效标识。
12. 快照覆盖三类记录、别名链与冷却到期时刻；恢复后 ActiveOf、Aliases 与认领判定一致，损坏载荷返回 ErrBadSnapshot。同一标识的并发认领只能有一个账户成功，其余返回 ErrIdentifierTaken。

硬约束：归一化、认领、登录解析与别名解析四处口径必须完全一致；同一标识的认领按归一化键串行，只有一个账户能成功；冷却时长与别名链长度都设上限，超限拒绝而不是丢弃已有记录。

交付时给出同一个标识在认领、改名、释放冷却三处的状态与归属，并把仅大小写不同的两个写法并排列出，注明第二次认领为何被拒。

## 运行方式

```bash
go test ./...
```
