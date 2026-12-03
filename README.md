# batch57-go-safety-sys-05 / audit_backlog_overflow

模块路径：`gsb/batch57-go-safety-sys-05`
包名：`task`
实现文件：`audit_backlog_overflow.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-05` 导入实现）

## 题面

审计缓冲在接近上限时出现了一段没有解释的序号缺口：连续到达的调试类记录被静默丢弃，既没有计数，也没有留下痕迹；更糟的是，解释缺口的那条说明记录本身也被挤掉了，事后只看到一个不连续的最后序号。审计要求任何丢弃都必须可解释，而解释本身不能再被丢弃。请在模块 `gsb/batch57-go-safety-sys-05` 的文件 `audit_backlog_overflow.go` 中实现包名 `task`、核心类型 `AuditBacklogOverflow` 的分类预留与丢弃记账。

公开接口（签名需与下列接口逐字一致）：
NewAuditBacklogOverflow(cfg AuditConfig) *AuditBacklogOverflow
Config() AuditConfig
RegisterCategory(name string, reserved, priority int, droppable bool) (CategoryQuota, error)
SetQuota(name string, reserved int) (CategoryQuota, error)
Write(category, recordID, payload string) (WriteResult, error)
Full() bool
Dropped() int
DropMarks() []DropMark
RecordOf(seq uint64) (AuditRecord, bool)
Usage(name string) (CategoryQuota, bool)
Stats() AuditStats
LastSeq() uint64
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为与边界：
1. 缓冲上限在构造时给定且必须为正；丢弃预留至少为 1 且小于上限，类别额度之和不得超过扣除丢弃预留后的普通上限。参数不合法时返回 ErrInvalidConfig，额度超出返回 ErrQuotaExceeded，缓冲不变。
2. 类别名称非空，额度与优先级不得为负；重名返回 ErrCategoryExists，未登记类别写入返回 ErrCategoryNotFound。优先级数值越小越先被驱逐，不可丢类别永不参与驱逐。
3. 每次接受的写入分配从 1 起递增的序号，普通记录与丢弃记录共用序号空间，不得跳号。写入结果带记录标识、序号、是否写入与丢弃区间；标识为空返回 ErrInvalidRecord。
4. 占用未达普通上限时直接写入，不驱逐任何记录；达到上限即满载，新记录必须从已用数超过额度的可丢类别中选一条驱逐，先比优先级、再比序号，一次只驱逐一条。
5. 满载且没有满足条件的驱逐对象时返回 ErrBufferFull，本次不写入、不分配序号、不生成丢弃记录；被拒绝的提交不占用序号，同一标识之后再次提交按新提交处理。
6. 丢弃记录占用独立预留额度，自身不可被驱逐或改写；驱逐成功后先给新记录分配序号，再给丢弃记录分配紧随的序号，丢弃记录区间覆盖被驱逐记录的原序号。
7. 丢弃预留用尽后再次需要驱逐时返回 ErrDropReserveFull，已写入的丢弃记录与普通记录保持不变，不得为腾位置删改丢弃记录。
8. 同一记录标识重复提交幂等：返回首次结果的同一序号与写入标记，不新增占用、不重复计数；即使第二次传入不同类别或载荷，也按首次记录处理。
9. 类别额度调整只影响之后接收的记录，已用计数不变；调整后额度之和超过普通上限返回 ErrQuotaExceeded 且不生效；满载瞬间调整额度后的第一条记录，按调整对新提交生效、已有占用不回溯判定。
10. 快照保存配置、类别额度与已用、普通与丢弃占用、最后序号、已写记录与已接受标识；恢复后序号不得回退，重复提交判定继续有效；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
11. 并发写入必须串行化：任意两条成功记录的序号不同，最后序号等于已分配序号总数，丢弃计数等于所有丢弃记录区间条数之和；Full 与 Stats 在任意时刻读到一致的一组数。

硬约束：普通记录与丢弃记录各有独立预算，一次写入最多驱逐一条记录且必须留下覆盖原序号的丢弃记录；序号单调无空洞；已接受标识永久幂等；快照恢复后序号不回退。交付时请给出从空缓冲到满载、连续驱逐、丢弃预留耗尽的序号与额度对照，标出每次驱逐的优先级依据与覆盖区间，并说明后续写入被拒绝的原因。

## 运行方式

```bash
go test ./...
```
