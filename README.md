# batch57-go-game-render-09 / frustum_cull_hierarchy

模块路径：`gsb/batch57-go-game-render-09`
包名：`task`
实现文件：`frustum_cull_hierarchy.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-09` 导入实现）

## 题面

相机移动之后，可见集合里少了一整片物体，另一些本该被剔除的节点却还留在集合里。追查发现：父节点完全在视景体内时，子节点仍被逐个测试，还因为预算用尽被当成剔除；包围盒改过之后缓存没有失效，旧的剔除结论被继续沿用；预算耗尽时剩余节点被直接剔除，画面上出现空洞。请在模块 gsb/batch57-go-game-render-09 的文件 frustum_cull_hierarchy.go 中实现包名 task、核心类型 FrustumCullHierarchy 的层级裁剪。

关键方法签名：
NewFrustumCullHierarchy(cfg CullConfig) *FrustumCullHierarchy
Config() CullConfig
AddNode(nodeID, parentID string, bounds Box) (NodeState, error)
RemoveNode(nodeID string) error
UpdateBounds(nodeID string, bounds Box) error
SetViewVolume(planes [6]Plane) (int64, error)
SetBudget(n int) error
BeginFrame(frame int64) error
Test() (CullStats, error)
PublishVisible() ([]VisibleNode, error)
ExplainCull(nodeID string) (CullExplanation, bool)
Invalidate(nodeID string) error
NodeOf(nodeID string) (NodeState, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 节点按标识加入，父标识为空表示根节点，父节点必须已存在，否则返回 ErrNodeNotFound；标识为空返回 ErrInvalidNode，重复返回 ErrNodeExists，节点总数达到上限返回 ErrNodeLimit；移除节点会连同子树一起消失。
2. 包围盒的最小值不得大于最大值，三个轴都要满足，否则返回 ErrInvalidBounds；新节点的包围盒版本从 1 开始，更新一次加一；零体积包围盒按点处理，结论只会是全内或全外。
3. 视景体由六个平面给出，平面按“有符号距离非负即在内”解释，法向量为零向量的平面返回 ErrInvalidPlane；点恰好落在平面上按在内处理；每次设置都抬相机版本并返回新版本号。
4. 每帧先开帧再测试：帧号必须严格递增，否则返回 ErrFrameOrder；未开帧就测试返回 ErrNoFrame，未设置视景体就测试返回 ErrNoViewVolume；同一帧重复测试返回 ErrFrameState。
5. 裁剪自根向下：父节点全在内时整棵子树直接可见且不逐节点测试，父节点全在外时整棵剔除，只有部分相交才递归子节点。
6. 结论按相机版本与包围盒版本缓存，两个版本都一致才可复用；部分相交的结论不进入缓存，下一帧必须重测。
7. 包围盒更新只抬该节点的版本并清该节点的缓存，子节点各自的版本不变；相机版本一旦抬升，所有旧缓存同时失效。
8. 每帧可测试的节点个数有上限，缓存命中不占预算；预算耗尽后剩余节点不再测试，一律按可见发布并标记未测试，绝不允许因预算不足而剔除；预算为负返回 ErrInvalidBudget。
9. 可见集合按节点标识升序发布，每个条目带是否未测试与是否来自缓存，未测试就发布返回 ErrNotTested；测试统计带回本帧测试数、缓存命中数与预算是否耗尽。
10. 节点的剔除结论可以单独查询，返回结论、是否来自缓存与得出该结论的帧号；未走到过的节点按未测试返回。
11. 快照覆盖节点层级、包围盒版本、缓存结论、相机版本与平面；恢复后同一帧序下的测试数、缓存命中与可见集合一致，载荷损坏返回 ErrBadSnapshot 且现有内容不变。

硬约束：每帧测试节点个数受预算约束且预算耗尽只能放宽不能误剔；结论的复用必须同时匹配相机版本与包围盒版本；帧号严格递增，同一帧只测试一次；快照必须完整保存版本与缓存。交付时把连续三帧的测试数、缓存命中数与可见集合并排列出，改包围盒前后、抬相机版本前后的两列必须逐行对得上；再给出预算耗尽那一帧里被标记未测试的节点清单。

## 运行方式

```bash
go test ./...
```
