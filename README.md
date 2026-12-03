# batch57-go-game-dev-10 / quest_branch_migrator

模块路径：`gsb/batch57-go-game-dev-10`
包名：`task`
实现文件：`quest_branch_migrator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-10` 导入实现）

## 题面

任务换版之后，旧进度里已经完成的步骤被重置成未完成，玩家打过的节点又亮回未完成；新版本里不再存在的旧步骤仍然参与完成判定，界面一直停在差一步；同一个任务被迁移两次，进度表里出现两份记录；映射冲突只影响一个任务的内部分支，却被扩散到其它任务上。模块 `gsb/batch57-go-game-dev-10` 的文件 `quest_branch_migrator.go`（包名 `task`，核心类型 `QuestBranchMigrator`）负责任务分支定义改版后的进度迁移，只用标准库，所有迁移在任务帧边界一次性提交。

公开接口：
NewQuestBranchMigrator(cfg MigratorConfig) *QuestBranchMigrator
Config() MigratorConfig
RegisterQuest(questID string, version int, steps []StepDef) (QuestState, error)
QuestStateOf(questID string) (QuestState, bool)
ReplaceDefinition(questID string, version int, steps []StepDef) (QuestState, error)
CompleteStep(questID, stepID string) (QuestState, error)
BeginSubmission(questID string) (QuestState, error)
EndSubmission(questID string) (QuestState, error)
PlanMigration(questID string) (MigrationPlan, error)
MapStep(questID, oldStepID, newStepID string) error
ArchiveStep(questID, stepID string) error
ResolveConflict(questID, oldStepID string, keepProgress bool) error
CommitMigration(questID string) (MigrationRecord, error)
ProgressView(questID string) (Progress, bool)
ConflictList(questID string) []Conflict
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 任务标识非空且唯一，版本不小于 1，步骤数在 1 到 MaxSteps 之间；步骤标识非空且唯一，序号唯一并落在 1 到步骤数之间；对应返回 ErrInvalidQuest、ErrQuestExists、ErrQuestLimit、ErrInvalidStep、ErrStepOrder。
2. CompleteStep 只在 active 与 migrated 状态可用，其它状态返回 ErrProgressLocked；步骤必须存在于当前定义，重复完成幂等，不增加完成数。
3. BeginSubmission 把 active 转为 submitting，EndSubmission 把 submitting 转回 active，其它状态返回 ErrQuestState；submitting 期间进度只读，触发迁移返回 ErrSubmissionLocked。
4. ReplaceDefinition 要求新版本严格大于当前版本，否则返回 ErrVersionRegress；步骤校验与登记一致；没有完成步骤时立即换版，有完成步骤时进入 pending_migration，旧进度转为只读。
5. PlanMigration 只在 pending_migration 与 blocked 状态可用，返回按步骤标识映射的计划：旧完成步骤在新定义里同标识的继承完成标记，不同标识的转入归档区，归档步骤不阻塞后续步骤；新定义里没有被继承的步骤列为待完成。
6. 计划必须确定：映射按新序号升序，归档按旧序号升序，待完成按新序号升序；重复调用返回相同计划，不改变任何进度。
7. MapStep 只允许改映射那些在新定义里没有同标识的旧完成步骤，目标必须存在于新定义；两个旧步骤映射到同一目标时记录冲突并把任务置为 blocked，冲突只阻断该任务。
8. ArchiveStep 只允许归档没有映射的旧完成步骤，已映射步骤返回 ErrNotArchivable，重复归档幂等；ResolveConflict 按保留侧裁决，保留进度的一侧继续映射，另一侧转入归档，同一选择重复提交幂等，改选返回 ErrConflictResolved。
9. CommitMigration 需要先有计划，没有计划返回 ErrNoPlan，存在未解决冲突返回 ErrMigrationBlocked 且不写入任何进度；提交一次性完成换版、完成标记继承与归档登记，重复提交返回首次记录，不新增迁移记录。
10. ProgressView 给出当前版本的完成、归档与待完成清单，归档步骤既不出现在完成里也不出现在待完成里；ConflictList 按步骤标识升序返回未解决冲突。
11. 全部入口并发安全，同一任务的并发完成登记不能丢更新；快照覆盖定义、完成标记、映射、冲突与迁移记录，恢复后重复提交仍返回首次记录，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：迁移只对未提交流程生效，一次提交完成，归档不参与完成判定。交付时请给出换版前后的完成数、归档条数与每步映射表，三者的条数必须对得上；以 `go test ./...` 全量通过作为交付条件，测试代码不得修改，也不能对固定任务写死映射。

## 运行方式

```bash
go test ./...
```
