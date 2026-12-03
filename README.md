# batch57-go-game-render-01 / scene_lod_propagator

模块路径：`gsb/batch57-go-game-render-01`
包名：`task`
实现文件：`scene_lod_propagator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-01` 导入实现）

## 题面

场景图上同一棵子树的细节级别每帧闪变：父节点在本帧被判定为低细节，子节点却仍然按上一帧的高细节提交，屏幕上出现远近层级颠倒；另一段路线上，两个误差几乎相同的子节点互换评估顺序，可见集合随之抖动；还有一次，帧预算在父节点结算完之后耗尽，尚未评估的子节点被整棵当作不可见，画面缺了一块。锁定为最低细节的根节点，也曾经因为子树误差升高而被抬高，与预期级别不符。请在模块 `gsb/batch57-go-game-render-01` 的文件 `scene_lod_propagator.go` 里实现包名 `task`、核心类型 `SceneLodPropagator` 的场景图细节级别传播器：自底向上汇总子节点误差，自顶向下用父级级别钳制子树，并按每帧误差预算发布可见集合。

关键方法签名：
NewSceneLodPropagator(cfg LodConfig) *SceneLodPropagator
Config() LodConfig
RegisterNode(spec NodeSpec) (NodeState, error)
SetLock(nodeID string, level int) (NodeState, error)
ClearLock(nodeID string) (NodeState, error)
SetError(nodeID string, ownError float64) (NodeState, error)
BeginFrame(frame uint64) error
Evaluate() (FrameReport, error)
Commit() (VisibleSet, error)
Published() VisibleSet
SetBudget(budget int) error
Explain(nodeID string) (NodeExplanation, bool)
NodeStateOf(nodeID string) (NodeState, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 节点注册：标识非空、自身误差非负、级别数在 1 到全局级别数之间，否则返回 ErrInvalidNode；父节点不存在返回 ErrInvalidParent；标识重复返回 ErrNodeExists；节点数达到 MaxNodes 返回 ErrNodeLimit；深度超过 MaxDepth 返回 ErrDepthLimit。
2. 级别编号从 0 开始，0 最精细、数值越大越粗糙；节点自身级别上限为自身级别数减一；误差按阈值升序换算原始级别，超过最后一个阈值时取全局最高级别。
3. 帧号从 1 开始连续：BeginFrame 只接受上一帧加一，跳号或重复返回 ErrFrameOrder；未开帧或本帧未评估就 Commit 返回 ErrNotEvaluated。
4. 误差汇总：父节点的汇总误差等于自身误差加上全部子节点的汇总误差；同一次评估内父节点先于子节点结算，汇总误差相同的节点按标识升序处理。
5. 上限/预算：每帧结算的节点数不超过预算；预算耗尽后剩余节点保留上一帧级别，状态标记为 carried，帧号更新，可见集合仍然包含它们；预算恰好耗尽在某个父节点结算之后、其子节点尚未评估时，子节点同样保留上一帧级别并在发布时接受父级钳制。
6. 父级钳制：子节点级别不得比父节点更精细；父节点换级后，子树的最终级别按本帧父级重算；说明信息要给出父级级别与钳制原因。
7. 锁定：锁定节点的最终级别不得比锁定级别更精细；锁定不阻止它继续变粗糙；解除锁定后按误差重新选择，但仍受父级钳制；根节点锁定在最粗糙级别时，子树误差再大也不得抬高。
8. 滞回：相邻两帧换级必须越过阈值两侧的滞回带，带内保持原级别；第一次评估直接取原始级别。
9. Evaluate 对同一帧重复调用返回同一份报告，不重复计数；Commit 对同一帧重复发布必须得到完全相同的可见集合。
10. SetBudget 只接受正整数（否则 ErrBudget），从下一帧评估开始生效；报告里给出本帧预算、已结算节点数与是否耗尽。
11. 快照包含节点规格、最终级别、原始级别、状态与帧号；恢复后继续开帧、评估与发布，结果与未中断时一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 所有评估只看节点误差、帧号与预算，不读系统时钟、随机源与真实图形设备。

硬约束：每帧结算节点数有上限，超出即停并保留上一帧结论（上限/预算）；父级级别是整棵子树的上限，锁定节点不受误差抬高（确定性/帧序）。交付时给出同一条链两帧的对照：第一帧误差在滞回带内外的级别、第二帧父级换级后子节点被钳制到哪一级，逐节点对齐。

## 运行方式

```bash
go test ./...
```
