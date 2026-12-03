# batch57-go-safety-sys-19 / audit_segment_sealer

模块路径：`gsb/batch57-go-safety-sys-19`
包名：`task`
实现文件：`audit_segment_sealer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-19` 导入实现）

## 题面

审计事件写入链路在段封存之后出现两种不一致：已封存的段被补发事件重新计入，段摘要随追加变化；编号出现跳跃时序列直接续写，缺口从记录里消失；封存后才补发的事件带着更早编号到达，却被当成新事件写进当前段，段边界和计数一起被冲乱。请在模块 gsb/batch57-go-safety-sys-19 的文件 audit_segment_sealer.go 里实现包名 task、核心类型 AuditSegmentSealer 的审计段封存器。

关键方法签名：
NewAuditSegmentSealer(cfg SealerConfig) *AuditSegmentSealer
Config() SealerConfig
OpenSegment() (SegmentInfo, error)
AppendEvent(seq uint64, payload string) (EventRecord, error)
SealSegment() (SegmentInfo, error)
SegmentInfoOf(segmentID string) (SegmentInfo, bool)
Segments() []SegmentInfo
ChainHead() (ChainHead, bool)
RegisterGap(seq uint64, note string) (GapMark, error)
Gaps() []GapMark
EventsOf(segmentID string) []EventRecord
LateEvents(segmentID string) []EventRecord
Sequence() []SequenceEntry
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 段标识从 seg-1 递增，同一时刻最多一个开放段；已有开放段时再开返回 ErrSegmentOpen，段总数达到 MaxSegments 返回 ErrSegmentLimit；段内事件数达到 MaxEventsPerSegment 后追加返回 ErrSegmentFull，必须先封存再开新段。
2. AppendEvent 先校验：内容空白返回 ErrInvalidPayload，编号为 0 返回 ErrInvalidSeq，没有开放段返回 ErrNoOpenSegment，已有同编号事件返回 ErrSeqConflict。
3. 编号大于封存水位（封存段中的最大事件编号，没有封存段时为 0）的是常规事件：它必须大于开放段最后写入的编号，否则返回 ErrSeqOrder；与上一编号之间的空缺逐个生成缺口标记，注记 unobserved；单次跳跃超过 MaxSeqJump 返回 ErrSeqJumpTooLarge 且不留下标记。
4. 编号小于等于封存水位且未被事件占用的是迟到事件：写入当前开放段，Late 为真，来源段标识取编号范围覆盖该编号的最早封存段，没有覆盖时取最后一个封存段；封存段的计数与摘要都不得改变。迟到编号恰好落在两段封存边界时的来源归属按较早封存段优先处理。
5. 抵达的迟到事件若该编号已有缺口标记，缺口标记转为已填补，统一序列里该编号只保留事件一项；缺口标记仍可查，原注记不进入段摘要，只在缺口清单保留。
6. RegisterGap 为尚未出现的编号登记缺口：编号为 0 返回 ErrInvalidSeq，该编号已有事件返回 ErrSeqConflict，重复登记返回首次记录且不新增，注记空白时记为 manual；缺口标记不属于任何段，在统一序列里按编号占位。
7. SealSegment 只在有开放段且有事件时成立：无开放段返回 ErrNoOpenSegment，空段返回 ErrEmptySegment；封存时按写入顺序对段内事件计算一次摘要，PrevDigest 取前一个封存段的 Digest（首段为空串），状态变为 sealed；封存段只读，追加只能进入新的开放段。
8. ChainHead 返回最后一个封存段的标识、摘要、前段摘要，以及用签名密钥对该段标识与摘要计算的签名；没有封存段时返回 false；同一签名密钥、同一操作序列的两个实例必须得到相同摘要与签名。
9. Sequence 按编号升序返回统一序列：事件条目带 Late 与来源段标识，缺口条目 Kind 为 gap 且不带段标识，同一编号只出现一次。
10. 快照与恢复：Snapshot 覆盖段、事件、缺口、计数器与限制；Restore 校验魔数、版本、段序号连续、至多一个开放段且必须在末尾、摘要链首尾相接、编号唯一，任一项不成立返回 ErrBadSnapshot，现有内容不变；恢复后继续追加迟到事件时，来源段按恢复后的封存段解析。
11. 并发与原子：追加、封存与缺口登记在同一实例上串行；并发追加同一编号只有一个成功，其余返回 ErrSeqConflict；封存与追加并发时封存段不被修改。
12. 确定性：摘要与签名只由事件编号、内容、迟到标记、来源段与签名密钥决定，不依赖系统时钟、随机源或遍历顺序；同一输入重复封存得到同一摘要。

交付时把跳跃前后的统一序列与封存段摘要并排放好：缺口显式占位，补发落在新段并带原段标识，两列逐行对得上。

## 运行方式

```bash
go test ./...
```
