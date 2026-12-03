# batch57-go-game-dev-30 / spectator_lag_warden

模块路径：`gsb/batch57-go-game-dev-30`
包名：`task`
实现文件：`spectator_lag_warden.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-30` 导入实现）

## 题面

观战流在断流恢复后出现三类偏差：延迟窗口内的敏感事件在播放帧里提前可见；追帧把尚未到窗口的普通事件一起跳过，回放少了一段；断流恢复时又从已经播过的帧重新开始，观战端看到重复画面。请在模块 `gsb/batch57-go-game-dev-30` 的文件 `spectator_lag_warden.go` 里实现包名 `task`、核心类型 `SpectatorLagWarden` 的观战延迟缓冲。

关键方法签名：
NewSpectatorLagWarden(cfg SpectatorConfig) *SpectatorLagWarden
Config() SpectatorConfig
IngestFrame(frame Frame) (IngestReport, error)
PlayFrame(frameNo uint64) (PlayReport, error)
MaskEvent(ev SensitiveEvent) (MaskReport, error)
ReleaseMasked(atFrame uint64) ([]SensitiveEvent, error)
CatchUp(targetFrame uint64) (CatchUpReport, error)
ResumeFrom(frameNo uint64) (ResumeReport, error)
Break() WardenState
StateOf() WardenState
VisibleEvents(frameNo uint64) ([]string, error)
PendingMasked() []SensitiveEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 帧号必须严格递增：IngestFrame 收到不大于已收最大帧号的帧返回 ErrFrameOrder；帧内事件标识不能为空且不能重复，否则返回 ErrInvalidFrame；未播帧数达到缓冲上限返回 ErrBufferFull，失败的提交不改变任何水位。
2. 播放只能逐帧推进：PlayFrame 只接受已播帧号加一，跳播与重播返回 ErrFrameOrder；帧未收齐返回 ErrFrameNotReady；已收最大帧号未达到该帧加延迟 tick 时返回 ErrLagWindowPending；成功后进入 playing 并把该帧计入已播水位。
3. 遮蔽只登记在已收未播的帧上：帧号未知或已播返回 ErrFrameNotReady，事件标识为空返回 ErrInvalidEvent，重复遮蔽返回 ErrEventExists，待遮蔽数到上限返回 ErrMaskedLimit；释放帧为事件帧号加延迟 tick。
4. 遮蔽事件在释放前不出现在任何可见结果里；ReleaseMasked 只释放释放帧不大于入参的待处理事件，按事件帧号升序、同帧按登记顺序返回，且每个事件只释放一次。
5. 已播帧的可见事件为普通事件加已释放的遮蔽事件，统一按事件标识升序返回；查询未播帧返回 ErrFrameNotReady。
6. 追帧从已播帧号加一开始连续追到目标帧；中间缺帧返回 ErrFrameNotReady，延迟窗口未满足返回 ErrLagWindowPending，两种情况都不改动任何水位。
7. 追帧成功只推进已播水位并统计被遮蔽事件的展示跳过数量，不提前释放遮蔽事件，也不丢弃普通事件；遮蔽事件在窗口结束后仍按原帧序补发一次。
8. 追帧不改变可见事件的排序规则，也不改变遮蔽事件补发时的相对顺序；同一帧的遮蔽事件与普通事件在结果里按事件标识稳定排列。
9. 断流调用 Break 进入 buffering；ResumeFrom 只接受等于已播帧号的续播点，早于已播帧号返回 ErrWouldReplay 并在报告里给出应续播的帧号，晚于已播帧号返回 ErrFrameOrder；续播成功后进入 playing。
10. 延迟窗口边界上到达的事件归属由帧号与延迟 tick 唯一确定，释放帧等于入参时同样释放，不得提前也不得遗漏。
11. 快照保存帧、水位、状态、遮蔽事件与释放标记；恢复后逐项一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变；同一流上的并发释放只能让每个遮蔽事件被释放一次。

硬约束：播放由已收帧与延迟窗口唯一决定，按帧号推进；追帧与续播不得重播已播帧；未播帧与遮蔽表都有数量上限；快照与恢复必须保留释放标记。

交付时给出同一条敏感事件在窗口内、窗口结束后、追帧跨过其帧号三种情形下的可见性，以及断流后请求早于与等于已播帧号的两种续播结果；遮蔽事件只应补发一次，重复补发即为错误。

## 运行方式

```bash
go test ./...
```
