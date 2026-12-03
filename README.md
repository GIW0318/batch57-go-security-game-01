# batch57-go-game-dev-29 / path_request_budget

模块路径：`gsb/batch57-go-game-dev-29`
包名：`task`
实现文件：`path_request_budget.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-29` 导入实现）

## 题面

副本里的寻路请求在一个 tick 内集中涌入时，出现两类偏差：命中缓存的请求把每 tick 的求解预算吃掉了，后面的请求被迫走直线；已经回退成直线的请求在下一 tick 又被重新求解，请求方收到两套不同的路径；同一份缓存键在两个 tick 上还会返回不同长度的路径。请在模块 `gsb/batch57-go-game-dev-29` 的文件 `path_request_budget.go` 里实现包名 `task`、核心类型 `PathRequestBudget` 的每 tick 寻路预算与回退。

关键方法签名：
NewPathRequestBudget(cfg PathConfig) *PathRequestBudget
Config() PathConfig
Tick() uint64
BudgetLeft() int
SubmitPath(req PathRequest) (PathResult, error)
Solve(requestID string) (PathResult, error)
Degrade(requestID string) (PathResult, error)
CacheHit(requestID string) bool
PutCache(key string, path []Cell) error
Settle() (TickReport, error)
NextTick() (TickReport, error)
ResultOf(requestID string) (PathResult, bool)
Pending() []PathResult
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 请求标识非空且全局唯一，优先级只有 1、2、3 三档，3 最高；空标识返回 ErrInvalidRequest，越界优先级返回 ErrInvalidPriority，重复请求返回 ErrRequestExists，请求总数到配置上限返回 ErrRequestLimit；校验失败的提交不留任何记录。
2. 新请求状态为 pending，提交序号单调递增；提交本身不改动当前 tick 的预算，也不检查组内是否已有起点与终点相同的请求。
3. Settle 处理当前 tick 的全部待处理请求，顺序为先按优先级从高到低、同优先按提交序号从小到大，同优先的先后不得抖动；结算结束后待处理集合清空，报告里的三个列表按实际处理先后排列。
4. 命中缓存的请求直接 solved，Cached 为真且 Cost 为零，不占用每 tick 预算；缓存由 PutCache 按缓存键预先放入，缓存键为空表示不参与缓存；缓存条目独立于请求，请求结算后仍可用于后续同键请求，缓存路径按单元格逐点保存，取出时返回副本。
5. 非缓存请求每张消耗一份预算：还有剩余就 solved，Cost 为一；预算耗尽后的请求立即 degraded，Path 只含起点与终点，Degraded 为真；直线回退不写入缓存，也不占用预算。
6. 预算按 tick 重置：NextTick 推进 tick 并把已用预算清零；待处理请求不为空时 NextTick 返回 ErrPendingRequests 且不推进；推进成功后返回新 tick 的空报告。
7. Solve 只处理单张待处理请求，缓存命中同样不扣预算；预算为零时返回 ErrBudgetExhausted 且请求保持 pending。Degrade 把单张请求置为 degraded，路径只含起点与终点。
8. 已 solved 或 degraded 的请求是终态，再次 Solve 或 Degrade 返回 ErrRequestSettled；回退标记跨 tick 保留，下一 tick 不自动重解，终态结果不因后续 tick 或缓存变化而改写。
9. 快照保存 tick、序号、已用预算、请求与缓存；恢复后状态与路径逐项一致，请求保留原提交序号与所属 tick，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
10. 同一预算对象上的并发提交必须分配唯一序号且不丢请求；同一请求标识重复提交返回 ErrRequestExists，不做合并；序号分配、状态写入与待处理集合更新在一次临界区内完成。

硬约束：每 tick 求解数量有上限，缓存命中不占预算；处理顺序由优先级与提交序号唯一确定；所有推进按逻辑 tick，不读系统时钟。

交付时给出同一个 tick 的结算前后对照：命中缓存、正常求解、预算耗尽三类请求各落入哪种状态与各自花费，以及下一 tick 中已回退请求是否被改动；三类状态与预算数字必须与代码行为一致。

## 运行方式

```bash
go test ./...
```
