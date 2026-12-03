# batch57-go-game-other-02 / save_schema_migrator

模块路径：`gsb/batch57-go-game-other-02`
包名：`task`
实现文件：`save_schema_migrator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-other-02` 导入实现）

## 题面

读取旧版本存档时，迁移器从低版本一步跳到了目标版本，中间某一级必需字段其实缺失，但写入仍然成功，落盘后的存档带着半套字段；另一个存档迁移到一半失败，文件里留下了只完成第一级的中间结果；还有玩家反馈自己加上的外观配置在迁移后消失，那些键并不在已知字段表里。更麻烦的是，版本号高于当前支持范围的存档被强行迁移，未知字段被覆盖。

请在模块 `gsb/batch57-go-game-other-02` 的文件 `save_schema_migrator.go` 中实现包名 `task`、核心类型 `SaveSchemaMigrator` 的存档逐级迁移。对外接口如下：

NewSaveSchemaMigrator(cfg MigratorConfig) *SaveSchemaMigrator
Config() MigratorConfig
RegisterStep(step MigrationStep) error
Steps() []MigrationStep
Load(data []byte) (SaveRecord, error)
Validate(record SaveRecord) error
Migrate(record SaveRecord) (SaveRecord, error)
Save(record SaveRecord) ([]byte, error)
Version(record SaveRecord) int
Explain(fromVersion, toVersion int) (MigrationPlan, error)
Status(record SaveRecord) MigrationStatus
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 迁移步骤以源版本登记，只能把源版本推进到下一版本，源版本必须大于等于 1 且小于目标版本；重复登记返回 ErrStepExists，步骤数量超过 MaxSteps 返回 ErrStepLimit，必需字段为空白的步骤返回 ErrInvalidStep。
2. Steps 按源版本升序返回全部步骤，调用方修改返回结果不影响内部登记。
3. Load 解析版本、已知字段与未知字段三段，版本缺失或结构损坏返回 ErrBadSave，版本小于 1 返回 ErrInvalidVersion；读取时按版本、已知字段与未知字段重新计算校验和。
4. 版本高于目标版本的存档仍可读取，但标记为只读；对其迁移或保存返回 ErrVersionTooNew，不做任何回落尝试。
5. Migrate 只能逐级前进，每一级先校验该级的必需字段，缺失或空白返回 ErrMissingField；链条缺环返回 ErrNoStep。
6. 任一级失败时整体回到读取时的状态：版本、已知字段、未知字段与校验和都与传入记录一致，不允许留下已完成的前几级结果。
7. 记录已经位于目标版本时再次迁移按幂等处理，返回同一条记录，不重复应用步骤，也不改校验和。
8. 未知字段在每个步骤里原样带过，不参与必需字段校验，也不被丢弃；保存后再读取仍然一致。
9. 只有位于目标版本且校验和匹配的记录才能保存；版本不足返回 ErrNotMigrated，字段被改写导致校验和不符返回 ErrChecksumMismatch。
10. Validate 独立检查版本与校验和；Explain 返回从起始版本到目标版本的完整步骤链，方向颠倒返回 ErrInvalidVersion，越过目标版本返回 ErrVersionTooNew，链条缺环返回 ErrNoStep。
11. Status 给出当前版本、目标版本、只读标记、剩余步骤数与校验和是否有效；剩余步骤数在链缺环时返回负一。
12. 快照包含目标版本与全部已登记步骤；恢复后步骤链与迁移结果一致，损坏载荷返回 ErrBadSnapshot 且现有步骤不变。

硬约束：迁移必须逐级执行，不允许跳级（顺序）；失败必须整体回退到读取时状态，不能留下部分写入（快照/恢复）；未知字段必须原样保留；同一记录重复迁移与重复保存的结果保持一致（幂等）。交付时给出同一份存档在逐级迁移前后的字段表与校验和，以及中间一级失败后回退到的版本，两列要能对上。

## 运行方式

```bash
go test ./...
```
