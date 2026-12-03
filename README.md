# batch57-go-game-render-04 / sprite_atlas_page_allocator

模块路径：`gsb/batch57-go-game-render-04`
包名：`task`
实现文件：`sprite_atlas_page_allocator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-04` 导入实现）

## 题面

动态立绘在切换动作时出现帧错位：同一组图集帧在页整理之后 UV 矩形对不上，原本固定在页首的技能特效被挪到别的槽位，本帧仍在引用的帧条目被提前释放，页满时新帧又挤进了已经固定的槽位。请在模块 `gsb/batch57-go-game-render-04` 的文件 `sprite_atlas_page_allocator.go` 里实现包名 `task`、核心类型 `SpriteAtlasPageAllocator` 的动态图集页分配器，只用标准库。

公开方法签名：
NewSpriteAtlasPageAllocator(cfg AtlasConfig) (*SpriteAtlasPageAllocator, error)
Config() AtlasConfig
CurrentFrame() int
BeginFrame(frame int) error
Acquire(entryID, sizeClass string) (AtlasEntry, error)
Touch(entryID string) (AtlasEntry, error)
Pin(entryID string) (AtlasEntry, error)
Unpin(entryID string) (AtlasEntry, error)
Release(entryID string) (AtlasEntry, error)
CompactPage(pageID int) (CompactReport, error)
Stats(pageID int) (PageStats, bool)
ResolveUV(entryID string) (Rect, bool)
EntriesOnPage(pageID int) []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置项 MaxPages、SlotsPerPage、GridColumns、MaxCompactionsPerFrame 必须为正，GridColumns 不得大于 SlotsPerPage，RetentionFrames 不得为负；任何一项不满足时构造返回 ErrInvalidConfig。
2. 每页有 SlotsPerPage 个槽位，按 GridColumns 列排布；槽位的 UV 矩形只由槽号、列数与每页槽数推出，在条目存活期内不再改变；槽位一旦分配给某个尺寸类就只服务该类，复用取该页同类的最小空闲槽号。
3. Acquire 遇到空标识或空尺寸类返回 ErrInvalidEntry，标识重复返回 ErrEntryExists；分配时先按页的创建顺序找第一个可用的同类槽位或尚未绑定的槽位，找不到就按 MaxPages 开新页，页数用尽返回 ErrPageLimit 且不改动任何已有页。
4. Touch 只对未释放条目生效，把最后使用帧写成当前帧；已释放返回 ErrEntryReleased，标识不存在返回 ErrEntryNotFound。
5. Pin 把固定计数加一，Unpin 把固定计数减一；未释放条目在计数为零时再 Unpin 返回 ErrPinUnderflow 且计数保持不变；已释放条目不允许再 Pin，但仍允许 Unpin 归还手里已有的固定。
6. Release 把条目置为已释放，写入释放帧并把最后使用帧写成当前帧；重复释放返回首次释放的记录，释放帧与最后使用帧都不再变化。
7. BeginFrame 要求帧号严格递增，等于或小于当前帧返回 ErrFrameOrder 且当前帧不变；推进成功时清空本帧已整理的页集合。
8. CompactPage 在页不存在时返回 ErrPageNotFound；页内只要还有固定计数大于零的条目就返回 ErrPagePinned 且一条都不回收；否则回收该页中已释放且当前帧减最后使用帧严格大于 RetentionFrames 的条目，按槽号升序放进结果。
9. 每帧最多整理 MaxCompactionsPerFrame 个页，同一页每帧最多整理一次；超出的请求返回 ErrCompactBudget，当帧不再回收任何条目。
10. 整理后页内没有存活条目时该页封页，封页不再接收新条目，但仍占用 MaxPages 的名额；Stats 给出总槽位、已用槽位、空闲槽位、固定槽位与封页标记。
11. ResolveUV 只对未释放条目返回矩形，释放后查询返回 false；EntriesOnPage 只列存活条目并按槽号升序。
12. 并发与快照：同一条目并发 Acquire 只有一个成功，其余返回 ErrEntryExists；快照覆盖帧号、页、槽位绑定、条目与固定计数，恢复后未释放条目的 UV 逐字段一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：单页槽位与总页数都有上限；固定计数只能成对增减；整理只认已释放且超过保留帧数的条目，整页只要有固定条目就一律跳过；每帧整理页数受预算限制。交付时请给出一次整理前后的槽位占用表，写清回收了哪些帧、哪个条目因固定被留下，两列要能对上。

## 运行方式

```bash
go test ./...
```
