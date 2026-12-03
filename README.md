# batch57-go-game-other-05 / player_marker_registry

模块路径：`gsb/batch57-go-game-other-05`
包名：`task`
实现文件：`player_marker_registry.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-other-05` 导入实现）

## 题面

对局结束后玩家的有效标记出现了自相矛盾的结果：同一目标既在关注里又在屏蔽里，屏蔽明明优先级最高，查询却先返回了关注；另一份名单满额后悄悄丢了新标记，既没有拒绝也没有回收说明；还有条目在剩余场次归零后仍被当作有效返回。标记必须按类型各自限名、屏蔽优先且互斥，到期只改查询、不抹条目。请在模块 `gsb/batch57-go-game-other-05` 的文件 `player_marker_registry.go` 中实现包名 `task`、核心类型 `PlayerMarkerRegistry` 的标记登记与场次推进。

公开接口（签名需与下列接口逐字一致）：
NewPlayerMarkerRegistry(cfg MarkerConfig) *PlayerMarkerRegistry
Config() MarkerConfig
Mark(targetID, kind, source string, matches int) (Marker, error)
Block(targetID, source string, matches int) (Marker, error)
Unmark(targetID, kind string) (bool, error)
Unblock(targetID string) (bool, error)
Effective(targetID string) (string, bool)
AdvanceMatch() (MatchResult, error)
Quota(kind string) (MarkerQuota, error)
Quotas() []MarkerQuota
Explain(targetID string) (MarkerExplanation, bool)
MarkerOf(targetID, kind string) (Marker, bool)
MatchNumber() uint64
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为与边界：
1. 构造参数三类名额上限都必须为正；不合法时任何标记操作返回 ErrInvalidConfig。三类标记中前两类走写入入口，屏蔽走独立入口。
2. 写入校验：目标与来源去空白后非空，类型只能是关注或回避，剩余场次非负；不合法分别返回 ErrInvalidTarget、ErrInvalidSource、ErrInvalidKind、ErrMatchRange。
3. 同目标同类型重复写入幂等：返回已有条目，来源、创建场次与剩余场次都不变，即使第二次传入不同来源或场次也按首次处理，且不增加占用。
4. 屏蔽互斥：屏蔽成功时移除同目标的关注与回避；已有屏蔽时再写关注或回避返回 ErrTargetBlocked；屏蔽一旦存在，同目标不再允许另两类。
5. 优先级：有效标记按屏蔽、回避、关注取第一个未到期条目；屏蔽与另两类不同时生效；都没有或都已到期时返回不存在。
6. 名额上限：每类条目数（含已到期未移除的）不得超过该类名额；写入关注或回避遇到满额时，回收同类型中创建场次最早的一条非屏蔽条目后再写入；同场次有多条候选时按登记顺序先后回收。
7. 屏蔽满额：屏蔽名额已满时新的屏蔽请求返回 ErrBlockLimit，本次不得移除该目标已有的关注或回避条目，也不得回收任何旧屏蔽。
8. 场次推进：每次推进所有剩余场次大于零的条目减一，减到零的计入本次到期数；到期只影响查询，不删除条目。
9. 到期条目仍占该类名额，只有被同类型新标记回收或显式移除后才释放名额；屏蔽条目不得被自动回收，只能显式解除。
10. 解除：解除关注或回避按目标与类型删除并返回是否删到；用解除入口传屏蔽类型返回 ErrInvalidKind；屏蔽走独立解除入口，同样返回是否删到。
11. 统计与解释：名额查询返回上限、已用与余量，未知类型返回 ErrInvalidKind；批量名额按关注、回避、屏蔽顺序返回；解释返回有效标记、原因与条目，条目同序排列。
12. 快照保存配置、场次号与全部条目；恢复后场次号、有效标记、剩余场次与占用一致，继续推进按同一规则递减；损坏载荷返回 ErrBadSnapshot 且现有内容不变。并发标记、解除与场次推进必须串行，名额占用不得超发。

硬约束：三类名额是硬上限，回收只发生在写入关注或回避时且只回收最早的非屏蔽条目；屏蔽与另两类互斥；到期只改查询结果；场次推进与标记写入原子。交付时请给出三个目标的对照：先关注后屏蔽、名额写满被回收、剩余场次归零各一，写清有效标记、条目与名额占用，并说明屏蔽为何不能被自动回收。

## 运行方式

```bash
go test ./...
```
