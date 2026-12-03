# batch57-go-game-render-03 / material_variant_key_registry

模块路径：`gsb/batch57-go-game-render-03`
包名：`task`
实现文件：`material_variant_key_registry.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-03` 导入实现）

## 题面

材质变体的构建表在连续两帧里对不上：同一套特性先以省略默认位提交一次、再以显式写出默认位提交一次，表里出现了两个变体；互斥组里两位同时打开的请求落到了组内次序靠后的那一位；父键缺失时取用方拿到空值；而每帧的补齐登记没有上限，一帧内被同一批键撑满。请在模块 `gsb/batch57-go-game-render-03` 的文件 `material_variant_key_registry.go` 里实现包名 `task`、核心类型 `MaterialVariantKeyRegistry` 的变体键登记器。

关键方法签名：
NewMaterialVariantKeyRegistry(groups []VariantGroup, limits KeyLimits) (*MaterialVariantKeyRegistry, error)
Normalize(features []string) (NormalizedKey, error)
Request(normalized string) (VariantRequest, error)
Resolve(normalized string) (VariantState, bool)
MarkReady(normalized string) (VariantState, error)
SetParent(child, parent string) error
AdvanceFrame() FrameReport
SetBudget(maxRequests int) error
Stats() VariantStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 构造校验：组名唯一、组内特性名唯一、每组至少一个特性、默认特性属于本组，否则返回 ErrInvalidGroups；组数超过 MaxGroups 返回 ErrGroupLimit，组内特性超过 MaxFeaturesPerGroup 返回 ErrFeatureLimit。
2. MaxParents 只接受 1 到 3，MaxKeyLen 与 MaxRequestsPerFrame 必须为正，否则返回 ErrInvalidLimits；组表查询返回构造时的组表副本。
3. 归一入口接收“组:特性”形式的特性：未出现的组补默认位，同组出现多位时只保留组内次序最靠前的一位，其余按组内次序写入被忽略列表，补默认的位不计入该列表。
4. 归一键按组登记顺序拼成“组=特性”并以分号连接；显式写出默认位与完全省略该组得到同一个键，输入顺序不影响归一键；未知组或未知特性返回 ErrUnknownFeature，键长超过 MaxKeyLen 返回 ErrKeyTooLong。
5. 登记入口在当前帧登记补齐请求；同一归一键本帧只登记一次，重复调用返回同一请求并标记为合并、合并计数加一；登记数达到本帧预算后返回 ErrBudgetExhausted 并令丢弃计数加一。
6. 调整预算立即改变当帧剩余额度且不追溯已拒绝的请求，非正预算返回 ErrInvalidLimits；帧推进结算当帧并打开下一帧，报告帧号、登记数、合并数、丢弃数与本帧就绪数。
7. 取用入口在变体就绪时返回就绪状态，已登记但未就绪的键返回 pending 且不重复登记；缺失且设有父键时返回父变体的回退结果并登记一次缺失键的补齐；缺失且无父键返回 false 并登记一次；父键本身待补齐时只登记父键，不重复登记子键。
8. 设置父键拒绝自指、成环与超过 MaxParents 级的链，分别返回 ErrParentCycle 与 ErrParentDepth，被拒绝时保留原父键。
9. 标记就绪只对已登记的键生效，未登记键返回 ErrUnknownVariant；重复标记同一个键返回首次的就绪帧且不报错。
10. 快照保留组表、归一键表项、父键、就绪状态、当帧请求计数与帧号；恢复是原子替换，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
11. 并发登记与取用必须串行，同一归一键的并发请求只产生一条表项与一次当帧登记。
12. 统计汇总归一、登记、合并、丢弃、就绪与回退次数；已经交付给取用方的变体在父键被替换后仍持有原键直到帧末。

硬约束：父键回退最多 MaxParents 级且不得成环；同一归一键的请求幂等合并；每帧补齐请求数受预算限制，超出丢弃并记原因；键的组数与长度有上限。

## 运行方式

```bash
go test ./...
```
