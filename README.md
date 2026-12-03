# batch57-go-safety-net-16 / caa_issuance_gate

模块路径：`gsb/batch57-go-safety-net-16`
包名：`task`
实现文件：`caa_issuance_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-16` 导入实现）

## 题面

签发服务在给一个子域证书放行时出现了两套结论：子域自身没有任何授权记录，服务没有回退到父域，直接按未授权拒绝；另一个子域只登记了通配授权，普通签发请求却被当成通配放行；还有一层的标记无法识别，服务把整层记录丢弃后继续向上，放行了本该拒绝的请求。

请在模块 gsb/batch57-go-safety-net-16 的文件 caa_issuance_gate.go 中实现包名 task、核心类型 CaaIssuanceGate 的签发授权求值。授权记录按域名登记，求值从目标名逐级向上，只在第一个含有适用记录的层级给出唯一结论；通配签发与普通签发分开匹配，无法识别的关键标记一律按拒绝。

关键方法签名：
NewCaaIssuanceGate(cfg CaaGateConfig) *CaaIssuanceGate
Config() CaaGateConfig
ParseRecord(text string) (CaaRecord, error)
PublishRecords(zone string, records []CaaRecord) (RecordVersion, error)
ClearZone(zone string) (RecordVersion, error)
Evaluate(domain, issuer string, wildcard bool) (IssuanceVerdict, error)
EvaluateAt(domain, issuer string, wildcard bool, version uint64) (IssuanceVerdict, error)
Version() uint64
RecordsFor(zone string) ([]CaaRecord, bool)
Zones() []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 域名统一转小写并去掉末尾一个点；空名、空层级、以点开头、字面星号段一律返回 ErrInvalidDomain；签发者空白返回 ErrInvalidIssuer，签发者同样按域名规范化。
2. 目标名层级数超过 MaxDepth 返回 ErrDepthExceeded；域名的求值起点是目标名自身，参数 wildcard 只表示本次是否为通配签发，不改变起点。
3. 记录解析接受“标记 值; 参数”的形式：issue 与 issuewild 的值是签发者域名，空值或分号表示显式拒绝，iodef 的值是上报地址，其余标记原样保留；无法解析的文本返回 ErrInvalidRecord。
4. 每个域名一条记录集的发布整体替换旧集合并推进版本号，返回版本、域名与条数；单域名条数超过 MaxRecordsPerZone 返回 ErrRecordLimit，被拒绝的发布不推进版本。发布空集合等同于清空该域名。
5. 求值按层级逐级上溯：当前层没有任何记录时继续向父层；当前层有记录但只含另一类签发标记或只含 iodef 时，该层对本次请求不适用，继续上溯。
6. 当前层出现同类签发记录后该层即为终止层，不再向父层合并：记录中只要出现空签发者的同类记录就按 deny_record 拒绝；否则只要有一条记录列出本次签发者就按 authorized 放行，全部不匹配则按 issuer_not_listed 拒绝。
7. 普通签发只看 issue，通配签发只看 issuewild；同一层只有 issuewild 时，普通签发请求不适用该层；同一层同时存在两类记录时，各自按本次请求的类型取用。
8. 当前层存在无法识别的标记且该标记置了关键位时，无论其他记录是否可适用，该层一律按 unknown_critical 拒绝；无法识别的标记未置关键位时忽略该条记录并继续上溯。
9. 任一结论都带终止层级、终止域名、命中标记与记录版本；完全没有适用记录时返回 no_record，终止域名为空、层级为负一。
10. 求值绑定记录版本：Evaluate 使用当前版本，EvaluateAt 使用指定版本，版本不存在或被清理返回 ErrVersionUnknown；版本 0 表示空记录集。版本变化只影响之后的求值请求。
11. 版本保留受 MaxVersions 约束，超出时先清理最旧版本；并发发布必须串行推进，每个发布拿到互不相同的版本号，不会出现半个域名的记录集。
12. 快照导出配置、当前版本与全部保留版本；恢复整体替换，校验域名与记录结构自洽，不合法返回 ErrBadSnapshot 且现有内容不变。

硬约束：版本单调与并发发布原子（并发/原子）；结论由记录版本快照决定（确定性/版本）；记录条数与上溯深度都设上限（上限/预算）。交付时给出三条求值的定位信息：终止域名、终止层级与拒绝依据，并说明每条依据落在哪版记录上。

## 运行方式

```bash
go test ./...
```
