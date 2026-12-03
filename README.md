# batch57-go-game-av-06 / play_window_index

模块路径：`gsb/batch57-go-game-av-06`
包名：`task`
实现文件：`play_window_index.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-06` 导入实现）

## 题面

回放定位在拖动进度条后出现空白：分段表里存在覆盖该 tick 的记录，查询却返回空；两段首尾相接时，边界 tick 落到前一段；分段滑出播放窗口后仍被定位命中，清理之后又在扩大窗口时复活。请在模块 `gsb/batch57-go-game-av-06` 的文件 `play_window_index.go` 中实现包名 `task`、核心类型 `PlayWindowIndex` 的内存分段索引：分段按左闭右开区间登记，播放窗口只随播放 tick 单调前进。

关键方法签名：
NewPlayWindowIndex(cfg WindowConfig) *PlayWindowIndex
Config() WindowConfig
Register(spanID string, startTick, endTick int64, breakPoint bool) (Span, error)
Advance(tick int64) (Window, error)
Lookup(tick int64) (Span, bool)
Window() Window
Trim() int
SetWindowSize(backTicks, aheadTicks int64) (Window, error)
Reset() Window
SpanOf(spanID string) (Span, bool)
Spans() []Span
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 分段标识非空且唯一，起止 tick 按左闭右开登记；标识重复返回 ErrSpanExists，起点为负或终点小于起点返回 ErrInvalidRange，登记条数到上限返回 ErrSpanLimit。
2. 任何两条未滑出分段不得重叠，首尾相接不算重叠；重叠登记返回 ErrSpanOverlap。
3. 播放窗口取当前 tick 往前 backTicks、往后 aheadTicks 的闭区间；分段区间与窗口相交或正好相接都算窗口内，整体落在窗口之前的段进入已滑出。
4. Advance 只接受不小于当前 tick 的值，回退返回 ErrTickBackwards；同值调用不改变窗口代与保留集。
5. Lookup 只在窗口内的分段中返回覆盖该 tick 的唯一分段；空隙、已滑出段与已清理段一律返回空，不得返回邻近分段。
6. Trim 清理全部已滑出分段并返回清理条数，重复调用返回零；清理后该标识不可再查，也不会因窗口扩大而复活。
7. SetWindowSize 调整前后保留范围，两者之和不得超过配置上限，越界返回 ErrWindowSize；调整立即重算保留集，但已滑出段不因扩大范围回到窗口。
8. Window 返回当前 tick、前后范围、首末 tick、窗口代与窗口内条数；每次前进、调整尺寸或重置都推进窗口代。
9. Reset 把窗口退回 tick 零并推进窗口代，保留尚未清理的已登记分段，不改变它们已有的滑出状态。
10. 同一标识的并发登记只能有一个成功，其余返回 ErrSpanExists；快照覆盖当前 tick、窗口尺寸、窗口代与全部分段状态，恢复后查询结果一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
11. 分段的断点标记随分段整体滑出，不影响相邻分段的断点判定；零长度分段按左闭右开规则不覆盖任何 tick，登记时直接拒绝。

硬约束：区间左闭右开且同一标识唯一，未滑出分段之间不得重叠；窗口位置只随 tick 单调前进，同一 tick 的查询结果确定；登记与窗口推进必须并发安全，查询不得读取过期缓存，快照与恢复必须原子生效；登记条数与窗口范围都有上限，保留条数随尺寸调整即时生效。

验收：交回三组对照数据，分别是相接两段在边界 tick 的查询结果、滑出前后同一 tick 的命中变化、清理后再扩大窗口的命中变化，三组都要与窗口内集合以及窗口代逐行对齐；go test ./... 15 条全部通过，不改用例、不跳过、不按固定输入写死，只做本地内存实现。

## 运行方式

```bash
go test ./...
```
