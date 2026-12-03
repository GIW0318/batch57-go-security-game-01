# batch57-go-game-render-14 / lightmap_atlas_packer

模块路径：`gsb/batch57-go-game-render-14`
包名：`task`
实现文件：`lightmap_atlas_packer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-14` 导入实现）

## 题面

一张光照图集发布后出现两类异常：同一分组的图块被拆到不同页，采样在页边出现缝隙；复查发现后放的图块压进了先放图块的边距区，配置未变的重复装箱还把已有坐标整体挪动。请在模块 gsb/batch57-go-game-render-14 的文件 lightmap_atlas_packer.go 中实现包名 task、核心类型 LightmapAtlasPacker 的光照图集装箱。

关键方法签名：
NewLightmapAtlasPacker(cfg AtlasConfig) *LightmapAtlasPacker
Config() AtlasConfig
AddChart(chart Chart) error
RemoveChart(chartID string) error
SetGroup(chartID, group string) error
SetPadding(chartID string, padding int) error
SetPageLimit(limit int) error
Pack(frame uint64) (PackResult, error)
Publish(frame uint64) (PackResult, error)
Validate() []ValidationIssue
ExplainPlacement(chartID string) (Placement, bool)
ChartCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 构造参数给出页宽、页高、页数上限、图块数上限与单块边距上限，Config 原样返回。AddChart 要求标识非空、宽高为正、两种朝向至少一种能单独放进一页、边距在 0 到上限之间、分组非空；不满足分别返回 ErrInvalidChart、ErrInvalidPadding、ErrInvalidGroup，重复标识返回 ErrChartExists，图块到顶返回 ErrChartLimit。
2. RemoveChart、SetGroup、SetPadding、SetPageLimit 是仅有的修改入口；未知标识返回 ErrChartNotFound，页上限只接受 1 到配置页数，否则返回 ErrPageLimit；任何修改都把当前图集标记为待重装。
3. 装箱按分组名升序处理，一个分组独占一页，同组图块不得跨页；分组内按图块编号升序逐个尝试放置，页号从 0 连续递增。
4. 每块占位等于图块尺寸加两侧边距，边距区属于该块，其他块的占位不得进入；图块内框左上角等于占位左上角加边距。边距为零时相邻图块可以相接但不得重叠；占位恰好等于整页可用区域时仍要留出边距，放不下就整组拒绝。
5. 只允许零度或九十度旋转：先试未旋转，当前行余宽放不下时试旋转，旋转后宽高交换而边距不变；当前行两种朝向都放不下就换行；换行后两种朝向仍放不下则整组拒绝。
6. 行从页顶向下推进，行高取该行所有占位高度的最大值，行内从左向右放置；任何占位都不得越过页边界，单页可用面积以几何边界为准。
7. 装箱所需页数超过页上限时，排在后面的分组整体拒绝并写入 Rejected，已接受分组的页号保持连续；被拒绝分组不产生任何部分放置。
8. 图块尺寸、分组、边距与集合都没有变化时，重复装箱返回与上次完全相同的页、坐标、旋转与顺序；查询、校验和解释放置都不得触发重新装箱，也不得因调用顺序改变已有坐标。
9. Pack 的帧号必须严格递增，否则返回 ErrFrameOrder；Publish 只接受与最近一次 Pack 相同的帧号，没有待发布图集返回 ErrNoPendingPack，同帧重复发布或回退返回 ErrFrameOrder；发布后解释与校验仍可重放该图集。
10. Validate 检查越界、边距侵占、重叠与同组跨页，问题列表按页号与图块编号稳定排序；ExplainPlacement 只读；快照覆盖图块、页上限与已发布图集，损坏载荷返回 ErrBadSnapshot 且现有内容不变；同组总占位超过单页上限时整组拒绝，不跨页拆分。

硬约束：边距区内不得放置任何其他图块，同组图块必须落在同一页，单页放置受几何上限约束，放置顺序按图块编号稳定且发布只在新帧边界生效。交付时给出一次旋转前后的占位表：哪些块交换了宽高、页内坐标如何变化，逐行对齐。

## 运行方式

```bash
go test ./...
```
