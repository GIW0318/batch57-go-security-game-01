# batch57-go-game-dev-16 / cheat_evidence_chain

模块路径：`gsb/batch57-go-game-dev-16`
包名：`task`
实现文件：`cheat_evidence_chain.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-16` 导入实现）

## 题面

反作弊服务在核对一批对局证据时发现摘要链对不上：中间某条证据的输入被改写，后续条目却仍带着旧摘要，校验走到第三条才暴露断裂；另一批对局在封存之后仍被追加了新条目，原链尾部的摘要因此漂移；申诉记录直接覆盖了原结论，原链的条目编号与摘要全部丢失。

请在模块 gsb/batch57-go-game-dev-16 的文件 cheat_evidence_chain.go 中实现包名 task、核心类型 CheatEvidenceChain 的反作弊证据链。链只按逻辑帧号追加，每条摘要绑定前条摘要、帧号与输入摘要；封存后链只读，申诉写入独立分支，不重写原链。

关键方法签名：
NewCheatEvidenceChain(cfg EvidenceConfig) *CheatEvidenceChain
Config() EvidenceConfig
State() string
AppendEvidence(frame uint64, inputDigest string) (EvidenceEntry, error)
EntryOf(entryID string) (EvidenceEntry, bool)
Entries() []EvidenceEntry
Appeals() []AppealEntry
LinkPrev(entryID string) (string, error)
DigestOf(entryID string) (string, bool)
ComputeDigest(prevDigest string, frame uint64, inputDigest string) (string, error)
Seal() (string, error)
VerifyChain() ChainVerification
Appeal(entryID, noteDigest string) (AppealEntry, error)
Snapshot() ChainSnapshot
Restore(snap ChainSnapshot) error

需要落地的行为：
1. 追加只接受大于等于一的帧号与非空、长度不超过 MaxInputDigestLen 的输入摘要，否则返回 ErrInvalidEvidence；条数达到 MaxEntries 返回 ErrEntryLimit。
2. 帧号必须非递减，回退的帧号返回 ErrFrameOrder，且不改变链；同一帧允许多条事件，按追加次序进入链。
3. 每条条目的摘要只由前条摘要、帧号与输入摘要决定：首条绑定固定的根摘要，后续条目绑定前一条的链摘要；ComputeDigest 对同一组输入必须给出同一结果，长度固定为六十四位十六进制。
4. 条目按追加次序编号并带稳定标识；EntryOf 按标识取条目，LinkPrev 返回该条目绑定的前条摘要，DigestOf 返回存储的链摘要。
5. 封存只允许从 collecting 进入 sealed，重复封存返回 ErrSealed；封存后追加一律返回 ErrSealed，条目数量与摘要保持不变。
6. 封存不要求帧号连续：帧号允许跳跃，缺失段不阻断封存，校验结果通过 Gaps 列出跳跃之后的起始帧号。
7. VerifyChain 逐条重算并核对两层绑定：条目自身摘要与前条摘要、帧号、输入摘要一致，条目的前条摘要与前一条的链摘要一致；第一处不符返回 BrokenIndex、BrokenEntryID、BrokenReason 以及期望值与实际值。
8. 改写中间条目的内容但没有同步更新其链摘要时，校验在该条目自身报告 chain_digest_mismatch；改写内容并同步重算该条目摘要、却没有更新后继条目的前条绑定时，校验在后继条目报告 prev_link_mismatch。
9. 申诉只允许在封存或已申诉状态下提交，链仍处于 collecting 时返回 ErrNotSealed；目标条目不存在返回 ErrEntryNotFound，备注摘要为空返回 ErrInvalidEvidence。
10. 申诉追加到独立分支并把状态推进到 appealed；原链条目的编号、帧号与摘要逐条不变，申诉条目的编号、分支标记与目标条目可查。
11. 快照导出状态、下一条目编号、全部条目与全部申诉；恢复只做结构校验（编号连续、标识唯一、帧号非递减、摘要为六十四位十六进制、状态与申诉数量自洽），摘要一致性交给校验入口；结构不合法返回 ErrBadSnapshot 且现有内容不变。

硬约束：帧号与摘要的确定性（确定性/帧序）；封存后不可追加、申诉不改原链（幂等/顺序）；快照恢复保留封存状态与分支（快照/恢复）。交付时给出改写前后两次校验的定位结果：断在第几条、原因是哪一类、期望值与实际值分别是什么，两列必须对得上。

## 运行方式

```bash
go test ./...
```
