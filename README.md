# batch57-go-safety-net-15 / cors_preflight_arbiter

模块路径：`gsb/batch57-go-safety-net-15`
包名：`task`
实现文件：`cors_preflight_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-15` 导入实现）

## 题面

同一来源的预检结论被跨请求复用了：请求头集合不同的两个请求命中了同一条缓存，携带凭据的跨源请求从通配来源拿到了放行，声明时限很长的来源在超过上限后仍按声明值继续命中。请在模块 gsb/batch57-go-safety-net-15 的文件 cors_preflight_arbiter.go 里实现包名 task、核心类型 CorsPreflightArbiter 的跨源预检裁决与结论缓存；所有时限用模块内 tick 表示，不读真实时钟。

关键方法签名：
NewCorsPreflightArbiter(cfg ArbiterConfig) *CorsPreflightArbiter
Config() ArbiterConfig
Advance(seconds int64) int64
RegisterOrigin(origin string, wildcard bool) error
DeclareMaxAge(origin string, seconds int64) error
SetCredentialAllowed(origin string, allowed bool) error
AllowMethods(origin string, methods []string) error
AllowHeaders(origin string, names []string) error
Evaluate(req PreflightRequest) (PreflightDecision, error)
Lookup(req PreflightRequest) (PreflightDecision, bool)
AdmitsSimple(origin string, credentialMode bool) (PreflightDecision, error)
PurgeExpired() int
CacheEntries() int
OriginPolicy(origin string) (OriginRule, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 来源登记去空白后必须非空且唯一，单星号表示通配来源且最多登记一条；空白、重复、来源数到上限分别返回 ErrInvalidOrigin、ErrOriginExists、ErrOriginLimit。OriginPolicy 返回规则副本，外部修改不影响内部。
2. 每个来源登记后必须声明有效时限，取值必须为正，否则 ErrMaxAgeRange；未登记来源返回 ErrOriginNotFound。
3. AllowMethods 把方法去空白并转大写、去重后保存，空方法返回 ErrInvalidMethod，超过每来源方法上限返回 ErrMethodBudget；AllowHeaders 把名称去空白并转小写、去重后保存，空名返回 ErrInvalidHeader，超过每来源名称上限返回 ErrHeaderBudget。
4. 预检结论先查缓存，缓存键由来源、方法、规范化后的请求头集合与凭据模式四项组成，四项全同才算命中；请求头名称按小写规范化后参与缓存键，大小写差异不产生第二个键。命中返回上次结论并标记 Cached，同时刷新该项的最近使用 tick。
5. 未命中时按来源规则求值：先找精确来源，找不到再用通配来源；来源未登记拒绝 origin_not_registered；方法不在允许集拒绝 method_not_allowed；请求头有任一不在允许集拒绝 header_not_allowed，并在应答里按升序列出不允许项。
6. 通配来源与凭据模式同时出现必须拒绝 wildcard_with_credentials，不得收窄为允许，也不得写入缓存。
7. 精确来源且请求不带凭据时为 allow；精确来源允许凭据且请求带凭据时为 allow；精确来源不允许凭据而请求带凭据时为 allow_without_credentials，原因码 credentials_stripped，应答明确标注凭据被剥离。每个来源默认不允许携带凭据。
8. 只有 allow 与 allow_without_credentials 写入缓存，拒绝结论不缓存；缓存键相同的并发求值只能留下一个条目，任一来源规则变更后立即清除该来源的缓存条目。
9. 有效时限取来源声明值与配置上限的较小者；模块 tick 到达有效时限时缓存项失效，查询与清理都不得返回失效项，PurgeExpired 返回本次移除条数。
10. 缓存条目达到上限时淘汰最久未使用的一条，最近使用 tick 相同时淘汰写入序号较小的一条；命中与写入都刷新最近使用 tick，CacheEntries 返回当前条数。
11. 简单请求不经过预检，AdmitsSimple 只按来源与凭据模式裁决，不读也不写缓存；通配来源在凭据模式下同样返回拒绝。该路径的结论不进入缓存，也不影响预检缓存的淘汰顺序。
12. 同一时刻的并发求值必须串行写缓存，同一请求并发只能产生一个条目；快照覆盖来源规则、缓存条目与 tick，恢复整体生效，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：缓存键必须同时覆盖来源、方法、规范化请求头集合与凭据模式，缺一项不得复用；通配来源与凭据模式不能同时成立；有效时限不得超过配置上限；缓存条目数受上限约束，淘汰顺序由最近使用 tick 与写入序号唯一确定。交回时给出同一来源不同请求头集合的两条预检结论、通配来源带凭据的拒绝原因码，以及缓存满额后的淘汰顺序。

## 运行方式

```bash
go test ./...
```
