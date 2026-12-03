# batch57-go-safety-net-14 / syn_backlog_budget

模块路径：`gsb/batch57-go-safety-net-14`
包名：`task`
实现文件：`syn_backlog_budget.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-14` 导入实现）

## 题面

一台边缘入口在流量突增时，半开连接表被单一来源网段占满：其他来源的新建请求全部被丢弃，连刚建立成功的连接也被挤掉。排查发现占位只按整表计数，既没有按来源分桶，也没有为其他来源保留公共余量；表满时淘汰还会挑到最近刚建立成功的连接。请在模块 gsb/batch57-go-safety-net-14 的文件 syn_backlog_budget.go 中实现包名 task、核心类型 SynBacklogBudget 的半开连接预算。

关键方法签名：
NewSynBacklogBudget(cfg SynBudgetConfig) *SynBacklogBudget
Config() SynBudgetConfig
SetPrefixOctets(octets int) error
RegisterBucket(prefix string, share int) (BucketState, error)
AdjustShare(prefix string, share int) (BucketState, error)
Reserve(leaseID, source string) (SynLease, error)
Establish(leaseID string) (SynLease, error)
Discard(leaseID string) (SynLease, error)
Bucket(prefix string) (BucketState, bool)
Lease(leaseID string) (SynLease, bool)
Usage() TableUsage
Evictions() []EvictionRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置由构造参数给出：半开表上限、桶数上限、单桶份额上限、自动建桶的段数与默认份额；Config 原样返回这份配置。
2. 前缀为 1 到 4 段点分十进制且每段 0 到 255，空白、段数越界、段值越界返回 ErrInvalidPrefix；份额取 0 到单桶上限，负数或超过上限返回 ErrInvalidShare；重复前缀 ErrBucketExists，桶数到顶 ErrBucketLimit。
3. 来源必须是四段点分十进制，否则 ErrInvalidSource；按已登记前缀做最长前缀匹配。没有匹配时按自动建桶段数截取来源并新建桶，份额取默认值；桶数到顶则拒绝。调整自动建桶段数只影响之后新建的桶，已有连接保留原桶归属；表接近上限时新桶的首个占位仍按公共余量接纳。
4. 占位时标识为空返回 ErrInvalidLeaseID，标识已出现过（含已丢弃）返回 ErrLeaseExists；桶份额为 0 返回 ErrBucketBlocked；桶内半开数达到份额返回 ErrShareExhausted，只影响该桶，其他桶照常占位；成功占位返回桶标识、序号与剩余份额，桶之间互相隔离。
5. 只有半开连接可进入已建立状态，重复建立或对已建立连接丢弃返回 ErrLeaseState；建立后释放半开槽位，并记录该桶最近成功建立的序号。
6. 丢弃是幂等操作，重复丢弃返回首次的已丢弃记录与原因；丢弃原因只有主动释放与表满淘汰两种。
7. 占位时若表已达上限，只能从申请方之外的桶选淘汰对象：先比桶内半开数，多者优先；相同则比该桶最近成功建立序号，更早者优先；再按桶名升序决定先后。选定桶后淘汰该桶中序号最小的半开连接；没有其他桶可淘汰时返回 ErrTableFull 且占用不变。
8. 被淘汰连接进入已丢弃状态、原因为淘汰，并写入淘汰记录，记录被淘汰标识、所属桶、获准标识与序号，按发生顺序返回；被淘汰连接不能再次建立。
9. 桶状态由份额与半开数推导：份额为 0 为 blocked，半开数达到份额为 limited，否则 normal；份额下调到低于当前半开数时已有连接不失效，只是不再接纳新占位。Usage 的半开数等于全部半开连接数，Free 等于表上限减半开数，已建立数、淘汰记录数与桶数一并返回。
10. 快照包含桶、全部连接与淘汰记录；恢复时按连接状态重算各桶半开数与已建立数，计数不一致、总数超过上限或载荷损坏返回 ErrBadSnapshot 且现有内容不变；已丢弃连接不计入占用。

硬约束：占位、建立、丢弃与淘汰在同一把锁内完成，任何时刻半开数不得超过表上限；同一来源的多个端口并发占位必须原子地落到同一个桶；淘汰策略与桶状态必须确定，不依赖遍历顺序。交付时把表满前后的桶占用、被淘汰连接与获准连接列成对照，逐行说明淘汰依据。

## 运行方式

```bash
go test ./...
```
