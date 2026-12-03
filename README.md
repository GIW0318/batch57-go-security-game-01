# batch57-go-safety-net-08

## 题面

连接在本地或对端地址变化后出现了从未验证路径直接承载业务数据的情况：探测令牌还没核销，旧路径就被置为弃用，结果旧路径的迟到包被算到了新路径上，序号整体错乱。需要把路径验证与活动路径切换做成一次提交就能完成的状态迁移。

范围：模块 gsb/batch57-go-safety-net-08，文件 path_migration_validator.go，包名 task，核心类型 PathMigrationValidator。逻辑 tick 由调用方传入，测试不读系统时钟，也不做真实握手。

公开接口：
NewPathMigrationValidator(cfg PathConfig) *PathMigrationValidator
Config() PathConfig
RegisterPath(connID, pathID, addr string) (Path, error)
IssueProbeToken(connID, pathID string, tick uint64) (ProbeToken, error)
SubmitProbe(connID, pathID, token string, tick uint64) (Path, error)
BeginMigration(connID string) (Migration, error)
CommitPath(connID, pathID string, tick uint64) (SwitchResult, error)
AbortMigration(connID string) (Connection, error)
AcceptBytes(connID, pathID string, n int, tick uint64) (int, error)
DeprecatedPaths(connID string) []Path
CloseConnection(connID string) (Connection, error)
ConnectionOf(connID string) (Connection, bool)
PathOf(connID, pathID string) (Path, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 一条连接登记的第一个路径直接成为活动路径，代际为 1；之后登记的路径为候选。空连接、空路径或空地址返回 ErrInvalidPath；重复路径返回 ErrPathExists；超过 MaxPathsPerConn 返回 ErrPathLimit。
2. IssueProbeToken 只接受候选或探测中的路径，活动路径返回 ErrPathState；每次签发消耗一次该连接的探测额度，超过 MaxProbesPerConn 返回 ErrProbeBudget；令牌在签发的 tick 起、窗口长度内有效，窗口按逻辑 tick 计算，不读真实时间。
3. SubmitProbe 的令牌必须与最近一次签发的一致，否则 ErrProbeTokenMismatch；已核销返回 ErrProbeUsed；超出有效窗口返回 ErrProbeExpired；核销成功后路径进入 verified。
4. BeginMigration 要求连接处于稳定态且至少有一条已验证路径，否则返回 ErrConnectionState 或 ErrNoVerifiedPath；迁移中再次开启返回 ErrMigrationInProgress；迁移代际为当前代际加一。
5. CommitPath 只在迁移中可用，目标路径必须是 verified，否则返回 ErrPathNotVerified；提交一次完成：旧活动路径进入弃用并记录弃用 tick，新路径成为活动，连接回到稳定态并采用迁移代际。
6. AbortMigration 把连接退回稳定态，代际与活动路径都不变；非迁移中调用返回 ErrConnectionState。
7. 未验证路径累计承载的字节受 UnverifiedByteCap 约束：超出时整批丢弃并返回 ErrUnverifiedBudget，已承载的计数保留，活动路径不变。
8. 弃用路径只在弃用 tick 加 DeprecationWindow 之前接受迟到包，之后返回 ErrPathDeprecated。
9. 等价地址只是字面不同时仍按两条路径处理；两条候选同时完成探测时只允许其中一条进入活动，代际必须单调；切换失败后旧路径的迟到包仍按弃用路径判定。
10. CloseConnection 之后该连接不再接受登记、探测、迁移与字节承载，返回 ErrConnectionState；重复关闭同样返回 ErrConnectionState。
11. ConnectionOf、PathOf、DeprecatedPaths 只读；弃用路径按路径标识升序返回。

硬约束：
- 并发与原子：同一连接同时只允许一次迁移，并发 BeginMigration 只有一个成功；CommitPath 要么整体生效要么完全不改状态。
- 上限与预算：每连接的探测次数、未验证路径字节数、每连接路径数都有硬上限，超限只拒绝本次调用。
- 快照与恢复：Snapshot 保留活动路径、代际与各路径验证状态；Restore 必须拒绝让候选路径变成活动路径的数据，损坏输入返回 ErrBadSnapshot 且原状态不变。

验收：交回可运行的 go test ./...，覆盖令牌签发与核销、迁移互斥、提交与回退、字节上限、弃用窗口与快照恢复；测试文件保持原样，不要按固定标识硬编码结论。

## 运行方式

```
cd batch57-go-safety-net-08
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch57-go-safety-net-08`
- 包名：`task`
- 实现文件：`path_migration_validator.go`
- 测试文件：`tests/test_path_migration_validator_test.go`
