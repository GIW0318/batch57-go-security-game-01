# batch57-go-game-dev-03 / replay_digest_verifier

模块路径：`gsb/batch57-go-game-dev-03`
包名：`task`
实现文件：`replay_digest_verifier.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-03` 导入实现）

## 题面

回放校验把段号连续但摘要对不上的回放判成了通过：第 2 段摘要不匹配，校验继续向后推进，把第 3、4 段也标成已校验；另一份回放的第 4 段还没送到，结论却是已完成；重复推进同一份回放时，校验水位被重复累计。还有一份回放三段全部匹配，但总帧数声明为 40，最后一段只到第 30 帧，系统仍给出了通过结论。

请在模块 `gsb/batch57-go-game-dev-03` 的文件 `replay_digest_verifier.go` 中实现包名 `task`、核心类型 `ReplayDigestVerifier` 的回放摘要链逐段校验。对外接口如下：

NewReplayDigestVerifier(cfg VerifierConfig) *ReplayDigestVerifier
Config() VerifierConfig
SegmentDigest(segment ReplaySegment) string
OpenReplay(replayID string, expectedSegments, totalFrames int) (ReplayState, error)
AppendSegment(replayID string, segment ReplaySegment) (SegmentRecord, error)
VerifyNext(replayID string) (VerifyResult, error)
Watermark(replayID string) (int, error)
ReportMismatch(replayID string) (MismatchReport, error)
Summary(replayID string) (ReplaySummary, error)
SegmentAt(replayID string, number int) (SegmentRecord, bool)
SegmentCount(replayID string) (int, error)
CloseReplay(replayID string) (ReplayState, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记回放时给出回放标识、期望段数与总帧数；标识空白返回 ErrInvalidReplay，段数不在 1 到 MaxSegments 之间返回 ErrSegmentBudget，总帧数不在 1 到 MaxFrames 之间返回 ErrFrameBudget；重复登记返回 ErrReplayExists，回放数达到 MaxReplays 返回 ErrReplayLimit。
2. 段按段号顺序追加，段号必须等于已追加段数加一，否则返回 ErrSegmentOrder；超过期望段数返回 ErrSegmentBudget。
3. 段的首帧必须从第 1 帧开始并与前一段末帧连续，末帧不得小于首帧也不得超过总帧数，否则返回 ErrFrameRange；单段跨度超过 MaxSpan 返回 ErrFrameBudget。
4. 段必须带输入摘要、种子派生值与摘要，任一项空白返回 ErrInvalidSegment；段内回放标识与登记标识不一致返回 ErrSegmentReplay。
5. SegmentDigest 按回放标识、段号、首末帧、输入摘要与种子派生值确定性地给出摘要，同一输入结果一致，任一字段变化结果不同。
6. VerifyNext 只校验水位之后的下一段：摘要匹配才推进水位；摘要不匹配时定位该段、记录期望摘要与实际摘要，结论为 mismatch，水位停在上一段。
7. 已追加段全部校验匹配但段数未达到期望段数时，结论为 incomplete，并返回段缺失错误，水位停在最后一段；后续补上缺失段后可以继续校验并完成。
8. 全部期望段都匹配且最后一段末帧等于声明的总帧数时才判为 verified 并给出完成标记；覆盖帧号不足时判为 incomplete 并返回帧覆盖不足错误。
9. 水位只前进不后退，同一段的重复校验不推进水位；已完成的回放再次推进返回同一结论。
10. ReportMismatch 在不匹配时给出段号、期望摘要、实际摘要与帧区间，没有不匹配时标记为假；Summary 给出状态、期望段数、已追加段数、已校验段数、覆盖帧号、完成标记与不匹配段号。
11. SegmentAt 按段号返回已追加段及其校验标记，越界返回不存在；SegmentCount 返回已追加段数；CloseReplay 冻结回放，之后的追加与校验返回 ErrReplayClosed，重复关闭返回同一状态。
12. 快照包含回放计划、段链、校验水位与不匹配记录；恢复后水位、段数与结论一致，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：校验严格按段序推进，不匹配只定位该段并停止吞并后续段（确定性/帧序）；水位只能前进（幂等/顺序）；段号、帧号与期望段数只有一种解释；追加与校验串行，同一段并发追加只能成功一次（并发/原子）。交付时给出不匹配回放的水位与段号，以及覆盖帧号不足时 incomplete 的判定依据。

## 运行方式

```bash
go test ./...
```
