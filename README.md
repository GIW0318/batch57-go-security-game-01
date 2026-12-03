# batch57-go-game-render-11 / shadow_cascade_splitter

模块路径：`gsb/batch57-go-game-render-11`
包名：`task`
实现文件：`shadow_cascade_splitter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-11` 导入实现）

## 题面

相机横向平移两厘米后，同一面墙的阴影边缘开始逐帧闪烁：分界带附近的接收者在两级联之间来回跳，光源原点每次取整都落到不同纹素，超出最远距离的物件反而拿到了最细的一级。排查发现，切分比例按当前相机位置实时重算，纹素对齐没有取整，级联数量也没有受预算限制。请在模块 gsb/batch57-go-game-render-11 的文件 shadow_cascade_splitter.go 里实现包名 task、核心类型 ShadowCascadeSplitter 的级联阴影切分。配置记录切分比例、最大距离与分辨率；每帧开始时冻结配置，级联表与接收者选择都基于冻结版本。

关键方法签名：
NewShadowCascadeSplitter(cfg CascadeConfig) *ShadowCascadeSplitter
Config() CascadeConfig
Budget() int
Configure(ratios []float64, maxDistance float64, resolution int) error
SetBudget(maxCascades int) error
BeginFrame(frame uint64) error
Split() ([]CascadeRange, error)
TexelSize(cascade int) (float64, error)
SnapOrigin(cascade int, origin Vec2) (Vec2, error)
SelectCascade(receiverID string, depth float64) (Selection, error)
Publish() (CascadeTable, error)
Explain(receiverID string) (SelectionExplanation, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 配置校验：比例非空、严格递增、每项在 0 与 1 之间且最后一项必须为 1；最大距离与分辨率必须为正，不满足分别返回 ErrInvalidConfig 与 ErrRatioCoverage。
2. 级联数量受预算约束：比例项数超过预算返回 ErrCascadeBudget；预算不能降到当前级联数以下，非正预算返回 ErrInvalidBudget；预算提升后可以配置更多级联。
3. 切分按累计比例覆盖零到最大距离：第 i 级近端等于上一级远端，最后一级远端等于最大距离；每级纹素尺寸等于该级覆盖距离除以分辨率。
4. 配置变更只影响下一帧：帧内切分、纹素尺寸、对齐、选择与发布都使用该帧开始时冻结的配置与版本号；下一帧开始才采用新配置，初始版本为一、每次成功变更加一。分界带内发生配置变更时，当帧仍用旧配置，下一帧重切后再判定。
5. 帧号必须从一严格递增，重复或回退返回 ErrFrameOrder；未开始帧时切分、对齐、选择与发布都返回 ErrNoFrame。
6. 接收者按视深度落到唯一级联：深度为负或非有限值返回 ErrInvalidDepth，接收者标识为空返回 ErrInvalidReceiver。
7. 分界带以两级边界为中心，半宽取相邻两级纹素尺寸中的较大者；带内接收者沿用上一帧级联号并标记 stable，带外立即切换到按深度得到的那一级。
8. 接收者恰好落在分界线时按分界带规则保持上一帧选择；上一帧没有选择时归入序号较小的级联。
9. 超过最大距离的接收者不参与重切，固定使用最后一级并标记衰减。
10. 光源原点按所选级联的纹素尺寸取整：同一纹素网格内的相机微动给出相同对齐结果，配置版本不变时结果稳定；级联号非法返回 ErrInvalidCascade。
11. 发布输出当帧级联表（帧号、配置版本、各级区间）；快照覆盖配置、预算、版本、帧号与上一帧选择，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：帧号与配置版本决定当帧结果，同一帧内重复查询必须完全一致；分界带内的选择沿用上一帧而不是按深度重取；级联数量受预算约束；快照恢复后帧号与上一帧选择不得回退。请交回分界带内往返两次的选择表、两次对齐结果，以及配置变更前后两帧的级联区间。

## 运行方式

```bash
go test ./...
```
