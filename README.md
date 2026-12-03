# batch57-go-game-render-08

## 题面

场景在角色移动后出现了子节点先于父节点结算世界矩阵的现象：子树用的是上一帧的父变换，重新挂接后整棵子树还在沿用旧的世界版本，预算耗尽时一半子树已更新、一半仍是脏的，却照样对外发布。

范围：模块 gsb/batch57-go-game-render-08，文件 scene_transform_dirty_propagator.go，包名 task，核心类型 SceneTransformDirtyPropagator。帧号由调用方给定，测试不读系统时钟，也不依赖真实 GPU。

公开接口：
NewSceneTransformDirtyPropagator(cfg SceneConfig) *SceneTransformDirtyPropagator
Config() SceneConfig
AddNode(nodeID, parentID string, x, y float64) (Node, error)
MoveNode(nodeID string, x, y float64) (Node, error)
MarkDirty(nodeID string) (Node, error)
Reparent(nodeID, newParentID string) (Node, error)
BeginFrame(frame uint64) (Wave, error)
UpdateWave() (Wave, error)
Flush() (FrameResult, error)
WorldMatrix(nodeID string) (WorldTransform, error)
SetBudget(budget int) error
Explain(nodeID string) (NodeExplanation, bool)
NodeOf(nodeID string) (Node, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. AddNode 以空父标识建根节点、深度为 0；空标识返回 ErrInvalidNode，重复标识返回 ErrNodeExists，父节点不存在返回 ErrNodeNotFound，节点个数超过 MaxNodes 返回 ErrNodeLimit，深度超过 MaxDepth 返回 ErrDepthLimit。新节点本地版本为 1 且处于脏状态。
2. MarkDirty 把该节点本地版本加一并置脏，同时把脏位沿父链向上汇总；MoveNode 先改本地坐标再走同一套置脏逻辑。
3. 世界变换是父世界坐标与本地坐标的累加。更新只按深度从浅到深进行，同深度按节点标识升序，任一帧内每个节点最多更新一次；父节点先结算，子节点再结算。
4. BeginFrame 只能在上一帧已结算后开启，帧号必须恰好是上一帧加一，否则返回 ErrFrameSequence；已开启未结算时再次开启返回 ErrFrameActive。
5. UpdateWave 按当前预算从最浅脏层向下推进，预算按节点个数计，耗尽即停；未开启帧时调用 UpdateWave 或 Flush 返回 ErrNoActiveFrame。
6. Flush 结算当帧并返回已更新节点个数与剩余脏节点个数；仍有脏节点时帧不算封版，剩余节点带入下一帧。
7. WorldMatrix 只返回已结算的世界变换：节点自身为脏、或任一祖先为脏时返回 ErrNotUpdated，半更新的子树不得对外可见。
8. Reparent 修改父指针并把整棵子树标脏；新父节点位于自身子树内或等于自身时返回 ErrCycle；挂接后子树深度超出 MaxDepth 返回 ErrDepthLimit；成功挂接后子树各节点在重新结算时抬高世界版本。
9. 重新挂接到本身已脏的父节点时，子树版本要在父节点更新之后再抬高一次；同一帧内被两条路径标脏的节点只产生一次更新，脏位保留到波次结算。
10. 预算在某一层耗尽时，下一帧从该层继续，不从根节点重新开始，也不重复更新已结算节点。
11. SetBudget 只接受正整数，否则返回 ErrInvalidBudget；新预算从下一帧生效。Explain 给出节点自身与子树中的待更新节点个数。
12. NodeOf 只读；未知标识返回 false，不得改动任何节点。

硬约束：
- 确定性：同深度按节点标识升序处理，同一帧同一输入得到同一结果。
- 顺序与上限：父先子后，每帧更新的节点个数不超过预算，每帧每节点最多更新一次。
- 快照与恢复：Snapshot 保存父指针、本地与世界版本、脏位与帧号；Restore 必须拒绝父子深度不一致或存在环的数据，损坏输入返回 ErrBadSnapshot 且原状态不变。

验收：交回可运行的 go test ./...，覆盖深度序更新、预算切断与跨帧续做、重新挂接、重复标脏、并发置脏与快照恢复；不要改测试，也不要用固定输入直接产出答案。

## 运行方式

```
cd batch57-go-game-render-08
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch57-go-game-render-08`
- 包名：`task`
- 实现文件：`scene_transform_dirty_propagator.go`
- 测试文件：`tests/test_scene_transform_dirty_propagator_test.go`
