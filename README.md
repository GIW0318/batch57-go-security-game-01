# batch57-go-safety-other-02 / crl_delta_merger

模块路径：`gsb/batch57-go-safety-other-02`
包名：`task`
实现文件：`crl_delta_merger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-other-02` 导入实现）

## 题面

证书吊销合并器把一份基于旧基准的增量直接盖到了新基准上，导致一批本该保留的证书编号被清除；另一份跳号的增量被接受后，合并结果与权威列表再也对不上；重复提交同一编号的增量时，计数被加了两次。还有运维把新基准装载进去后，旧的增量仍留在链条里，查询仍按旧链条回答。

请在模块 `gsb/batch57-go-safety-other-02` 的文件 `crl_delta_merger.go` 中实现包名 `task`、核心类型 `CrlDeltaMerger` 的吊销列表基准与增量合并。对外接口如下：

NewCrlDeltaMerger(cfg MergerConfig) *CrlDeltaMerger
Config() MergerConfig
LoadBase(base RevocationBase) (BaseState, error)
ReplaceBase(base RevocationBase) (BaseState, error)
SubmitDelta(delta RevocationDelta) (DeltaResult, error)
Revoked(certID string) (bool, error)
DeltaChain() []DeltaRecord
RequiresFull() bool
RequestFull(reason string) (FullRefresh, error)
EntryCount() int
BaseStateOf() (BaseState, bool)
Trace() []MergeEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 基准以编号与证书编号集合装载，编号小于 1 返回 ErrInvalidBase，空白编号返回 ErrInvalidEntry；同一基准只装载一次，重复装载返回 ErrBaseExists；集合去重后超过 MaxEntries 返回 ErrBaseLimit。
2. 增量必须声明所基于的基准编号，编号小于 1 返回 ErrInvalidDelta；基准编号与当前基准不一致时整份增量拒绝并返回 ErrBaseMismatch，同时登记一次全量请求，撤销集合保持不变。
3. 增量编号必须严格接在当前链条之后；跳到更后的编号返回 ErrDeltaGap 并登记全量请求；提交早于已应用链条的编号返回 ErrDeltaStale 并登记全量请求。
4. 重复提交与最后一条已应用增量同编号的增量按幂等处理：返回该增量首次应用的结果，标记为重复，不重复增减条目。
5. 新增条目只加入当前未吊销的证书编号；移除条目只对当前已吊销的编号生效，作用于不存在编号时记入被忽略清单，不报错也不新增。
6. 链条长度达到 MaxDeltas 后拒绝新增量并返回 ErrDeltaLimit；新增后总数超过 MaxEntries 返回 ErrEntryLimit；两种拒绝都不改变撤销集合与链条。
7. 基准换代使用新编号整体替换：旧增量链清空、全量请求标记清除、撤销集合按新基准重建；换代编号与当前基准相同时返回 ErrSameBase 且不改变任何状态。
8. Revoked 按证书编号回答当前是否吊销；未装载基准时返回 ErrNoBase，空白编号返回 ErrInvalidEntry。
9. RequiresFull 反映是否存在未完成的全量请求；RequestFull 在未装载基准时返回 ErrNoBase，原因为空白返回 ErrInvalidReason，重复请求返回同一条记录与首次序号。
10. EntryCount 返回当前撤销集合大小，BaseStateOf 返回基准编号、基准条目数与已应用增量数；未装载基准时后者的存在标记为假。
11. Trace 按追加顺序给出审计事件，序号严格递增，拒绝事件带上拒绝原因码；增量应用、拒绝与全量请求都要留痕。
12. 快照包含基准、撤销集合、增量链、全量请求与审计事件；恢复后查询与计数一致，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：增量必须声明基准且编号连续，重复编号幂等（幂等/顺序）；移除只作用于已吊销编号；基准换代清空全部旧增量（快照/恢复）；同一编号基准不能静默替换内容。交付时列出被拒增量的编号、拒绝原因码与链条位置，以及换代前后链条长度的对照。

## 运行方式

```bash
go test ./...
```
