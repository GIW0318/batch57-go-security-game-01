# batch57-go-safety-net-06

## 题面

限流判定记录出现了互相矛盾的结论：同一主体在相邻两个窗口一个被判为放行、一个被判为拒绝，两个窗口用到的配置修订并不相同，事后按当前修订复算旧记录又全部翻案，审计时无法说明当时为什么放行。模块把每次判定绑定到窗口序号与配置修订，封存窗口的记录只读，复算必须按记录里的修订得到与原来一致的结论。

范围：模块路径 gsb/batch57-go-safety-net-06，文件 rate_decision_journal.go，包名 task，核心类型 RateDecisionJournal，判定记录 Decision，窗口摘要 WindowSummary，修订 Revision，复算结果 ReplayResult，解释 Explanation，配置 RateJournalConfig。只使用标准库；窗口序号由请求时刻按 WindowTicks 向下取整得到，边界时刻属于新窗口，全模块只使用这一种取整口径。

公开接口：
NewRateDecisionJournal(cfg RateJournalConfig) *RateDecisionJournal
Config() RateJournalConfig
PinRevision(revisionID string, limit int) (Revision, error)
CurrentRevision() Revision
Evaluate(subject string, tick int64) (Decision, error)
SealWindow() (WindowSummary, error)
Replay(seq uint64) (ReplayResult, error)
Explain(seq uint64) (Explanation, error)
Decision(seq uint64) (Decision, bool)
DecisionsBySubject(subject string) []Decision
WindowSummaryOf(windowSeq uint64) (WindowSummary, bool)
RevisionOf(windowSeq uint64) (Revision, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. Evaluate 要求主体非空、时刻非负、WindowTicks 为正；主体为空返回 ErrInvalidSubject，时刻为负返回 ErrInvalidTick，窗口长度非法返回 ErrInvalidConfig。
2. 窗口首次出现时钉扎当时的当前修订；未登记任何修订时使用 DefaultRevisionID 与 DefaultLimit；请求落在更晚窗口时先封存当前窗口再打开新窗口，中间没有请求的窗口不建档。
3. 判定按 usedBefore < limit 计算是否放行；只有放行才把该主体在本窗口的已用额度加一；被拒记录里的 usedAfter 等于 usedBefore。
4. 同一窗口内主体额度彼此独立；每窗口不同主体数不得超过 MaxSubjects，超出返回 ErrSubjectLimit 且不写记录、不消耗序号。
5. 判定记录总数不得超过 MaxRecords，超出返回 ErrRecordLimit 且不写记录、不消耗序号。
6. PinRevision 要求编号非空、上限为正；重复编号返回 ErrRevisionExists，数量超过 MaxRevisions 返回 ErrRevisionLimit；修订只对之后打开的窗口生效，已打开窗口保持钉扎的修订。
7. SealWindow 封存当前窗口并返回摘要；没有打开过窗口返回 ErrNoOpenWindow，重复封存返回 ErrWindowSealed；封存后向该窗口追加判定返回 ErrWindowSealed。
8. Replay 用记录里的上限与 usedBefore 复算，返回原判定、复算判定与一致性；判定序号不存在返回 ErrDecisionNotFound。
9. Explain 返回窗口序号、钉扎修订、上限、用量与一致性原因；一致时 Cause 为空，窗口已封存时 Sealed 为真，审计记录中的策略来源要能追溯到修订。
10. DecisionsBySubject 按序号升序返回同一主体的全部判定；Decision 按序号返回单条记录，不存在时第二返回值为假。
11. 快照包含修订表、窗口表（含已用额度与封存标记）、全部判定与序号；恢复后封存窗口仍为封存，已用额度按原值还原，不得重复计入已封存窗口。
12. 恢复后打开中的窗口继续累计；非法字节或窗口序号对不上的快照返回 ErrBadSnapshot；判定序号在恢复前后保持严格递增；对同一快照重复恢复不得叠加窗口与判定记录。

硬约束：判定顺序确定，序号只增不减且同一输入反复复算得到同一结论；窗口与修订的绑定在窗口打开后不可改写，切换修订只影响新窗口；封存窗口拒绝追加与覆盖；快照恢复后的判定与恢复前逐项可比。

验收：交回 rate_decision_journal.go 与一份判定复算对照表，按窗口序号列出钉扎修订、上限、用量与复算结论，并标出封存窗口拒绝追加的记录；tests 下 15 条用例全部通过且不许修改，对照表缺项或与复算结果不一致不予验收。

## 运行方式

模块路径：`gsb/batch57-go-safety-net-06`  
包名：`task`  
实现文件：`rate_decision_journal.go`  
测试目录：`tests/`

```bash
go test ./...
```
