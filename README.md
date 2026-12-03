# batch57-go-safety-net-04 / ws_subscription_grants

模块路径：`gsb/batch57-go-safety-net-04`
包名：`task`
实现文件：`ws_subscription_grants.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-04` 导入实现）

## 题面

权限收窄后，长连接仍在向已经失去范围的主题推送消息：某租户把授权范围从两个房间缩到一个房间，另一条订阅仍按旧修订继续投递；连接排空期间到达的撤销没有落到既有订阅上；同一条主题被重复申请后计数翻倍，排空中的连接还能接到新订阅。请在模块 `gsb/batch57-go-safety-net-04` 的文件 `ws_subscription_grants.go` 中实现包名 `task`、核心类型 `WsSubscriptionGrants` 的连接级订阅授予。

公开方法签名：
NewWsSubscriptionGrants(cfg GrantConfig) *WsSubscriptionGrants
Config() GrantConfig
RegisterConnection(connectionID, subjectID string, revision int64) (Connection, error)
SetScopes(subjectID string, scopes []string) (RevisionResult, error)
Scopes(subjectID string) ([]string, int64, bool)
RequestSubscription(connectionID, grantID, topicPattern string, revision int64) (Grant, error)
GrantState(grantID string) (Grant, bool)
GrantsForConnection(connectionID string) []Grant
Deliver(connectionID, topic string, seq int64) (DeliveryReceipt, error)
RevokeGrant(grantID, reason string) (Grant, error)
CloseConnection(connectionID string) (Connection, error)
FinalizeConnection(connectionID string) (Connection, error)
ConnectionState(connectionID string) (Connection, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 主体授权范围以修订号推进：SetScopes 用新范围整体替换旧范围并把修订号加一，返回旧修订、新修订、受影响连接、被撤销授予与保留授予，列表按标识字典序。
2. 连接登记要求连接标识与主体标识非空，修订号必须等于主体当前修订，否则返回 ErrRevisionStale；空白返回 ErrInvalidConnection，重复返回 ErrConnectionExists，连接数到上限返回 ErrConnectionLimit。新连接为 established 并钉住登记时的修订。
3. 订阅申请要求连接为 established，排空返回 ErrConnectionDraining，已关闭返回 ErrConnectionClosed；携带的修订必须同时等于连接钉住的修订与主体当前修订，否则返回 ErrRevisionStale。
4. 主题模式按点分段，* 匹配恰好一段，# 只能出现在末段并匹配至少一段；空段、非末段 # 与空模式都返回 ErrInvalidGrant。
5. 同一连接对同一主题重复申请只保留一份授予并返回原授予标识，不增加计数；该授予已撤销时重复申请返回 ErrGrantRevoked。
6. 每连接的有效授予数受上限约束，超过返回 ErrSubscriptionLimit；申请的主题必须被主体当前范围的至少一项覆盖，否则返回 ErrScopeDenied。
7. 权限收窄时逐条重算已有授予：仍被新范围覆盖的授予保留并把修订推进到新修订；不再被覆盖的授予立即转为 revoked、原因记为 scope_narrowed，并进入撤销列表。已投递的消息不回滚，但后续投递一律拒绝。
8. 投递前复查该连接对主题的授予：没有匹配授予返回 ErrNotGranted；只匹配到已撤销授予返回 ErrGrantRevoked；连接已关闭返回 ErrConnectionClosed。
9. 同一连接同时持有具体主题与通配主题时，投递选取更具体的一条：通配段更少者优先，段数更多者优先，再按授予标识字典序；两条授予各自维护投递序号。
10. 投递序号必须严格大于该授予已记录的最后序号，否则返回 ErrSeqReplay；接受后同时更新授予与连接的最后序号。
11. 撤销单条授予是幂等的，重复撤销返回同一条记录；关闭连接先进入 draining，排空期间不再授予新订阅但已有授予仍可投递；排空期间到达的撤销立即生效；Finalize 之后为 closed，投递与申请都被拒绝。
12. 快照保存连接、授予、主体范围与修订、投递序号；恢复时只复活修订与主体当前修订一致的授予，其余标记为 revoked 且原因为 revision_stale；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：修订号只增不减；权限收窄后受影响授予立即撤销且投递前必须复查；同连接同主题只有一份授予；排空期间不再授予；快照恢复保留最后投递序号。交付时给出收窄前后的授予清单、修订号与投递结果，逐条对得上。

## 运行方式

```bash
go test ./...
```
