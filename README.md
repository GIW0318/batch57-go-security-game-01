# batch57-go-game-render-05

## 题面

同一层同一材质的两个精灵在两帧之间互换了绘制顺序，画面闪烁；不同材质的精灵被并进同一个绘制组，图集页切错；透明精灵的深度小于前一项时仍然合组，叠色顺序反了；绘制组数量超过配置上限时当帧精灵被静默丢弃。合批结果必须可复现，同一帧输入在任何一次构建中都得到同一张组表。请重做 Sprite 合批与绘制序模块，路径 gsb/batch57-go-game-render-05，文件 sprite_draw_group_sequencer.go，包名 task，核心类型 SpriteDrawGroupSequencer，只用标准库。

公开接口如下：
- NewSpriteDrawGroupSequencer(cfg DrawConfig) *SpriteDrawGroupSequencer
- (s *SpriteDrawGroupSequencer) Config() DrawConfig
- (s *SpriteDrawGroupSequencer) BeginFrame(frame int) error
- (s *SpriteDrawGroupSequencer) Frame() int
- (s *SpriteDrawGroupSequencer) Submit(item DrawItem) (uint64, error)
- (s *SpriteDrawGroupSequencer) SortKey(item DrawItem) SortKey
- (s *SpriteDrawGroupSequencer) SetBudget(maxGroups int) error
- (s *SpriteDrawGroupSequencer) BuildGroups() ([]DrawGroup, error)
- (s *SpriteDrawGroupSequencer) Publish() ([]DrawGroup, error)
- (s *SpriteDrawGroupSequencer) Groups() []DrawGroup
- (s *SpriteDrawGroupSequencer) ExplainBreak() []BreakReason
- (s *SpriteDrawGroupSequencer) Snapshot() ([]byte, error)
- (s *SpriteDrawGroupSequencer) Restore(data []byte) error

行为与边界：
1. 排序键由层、材质键、图集页与插入序组成，逐字段升序；插入序由 Submit 按提交先后分配，从 1 开始单调递增，同一帧内不重复，进入新帧后从当前计数继续而不重置，深度不参与排序。
2. 绘制项标识只在当前帧内唯一，重复提交返回 ErrItemExists，进入新帧后可以再次提交，旧帧已发布组表不受影响；标识为空、层或材质键为负、图集页为负、透明度超出 0 到 255 返回 ErrInvalidItem。
3. BeginFrame 只能推进帧号，初始帧号为 0，等于或小于当前帧返回 ErrFrameOrder；进入新帧后清空待处理绘制项与断点说明，已发布组表保留到下一次成功发布，发布失败时帧号不回退。
4. 透明度为零的项归组时直接跳过，不产生绘制组、不产生断点、不消耗组预算。
5. 归组只发生在排序后相邻的项之间：层、材质键、图集页三者都相同才并入当前组，任一不同就在该项处断开并开启新组，组内成员保持排序后的先后次序。
6. 透明度小于 255 的项，其深度小于当前组前一项深度时强制断开，新组从该项开始；不透明项的深度差不触发断开，断组只发生在该透明项与前一项之间。
7. 每帧绘制组数量有上限，超过上限时 Publish 返回 ErrGroupBudget 并保留上一帧组表，不得丢弃绘制项后继续发布；组数恰好等于上限时允许发布，超限时不发布部分结果。
8. ExplainBreak 按排序后的项序返回每个非组首项的断点原因，原因取 layer、material、atlas_page、transparency_depth 之一；组首项不产生断点，断点说明与组表来自同一次构建。
9. 同一帧重复构建与发布结果一致，组数与组成员顺序都不随调用次数变化；构建与发布在同一临界区内完成，组表与断点说明一起提交，并发提交不会把同一插入序分配给两项。
10. 快照保存帧号、插入序计数、待处理项、已发布组表与组预算，恢复失败返回 ErrBadSnapshot 并保留原状态，恢复后待处理项仍可继续发布。
11. Groups 返回已发布组表的副本，发布前为空表而不是上一帧残留；SetBudget 只接受大于零的值，否则返回 ErrInvalidBudget，预算调整只影响之后的发布，预算值随快照保存并在恢复后继续生效。

按上述签名实现，go test ./... 全部通过后交付。

## 运行方式

模块路径：`gsb/batch57-go-game-render-05`
包名：`task`
实现文件：`sprite_draw_group_sequencer.go`
测试文件：`tests/test_sprite_draw_group_sequencer_test.go`

在模块根目录执行：

```
go test ./...
```

只使用标准库，测试不依赖网络、系统时钟或外部服务。
