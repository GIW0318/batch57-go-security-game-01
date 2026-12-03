# batch57-go-safety-net-17 / dmarc_alignment_arbiter

模块路径：`gsb/batch57-go-safety-net-17`
包名：`task`
实现文件：`dmarc_alignment_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-17` 导入实现）

## 题面

邮件进入认证链末端时，显示域 a.example.com 与签名域 b.example.com 同属 example.com，却被判成未对齐；另一些邮件首个签名未对齐、后一个签名对齐，结论仍是未对齐；子域没有单独声明处置时，父域策略没有被继承；同一封邮件重复求值，处置在隔离与拒绝之间跳动。请实现模块 gsb/batch57-go-safety-net-17 的文件 dmarc_alignment_arbiter.go，包名 task，核心类型 DmarcAlignmentArbiter，只依赖标准库。

公开方法与签名：
NewDmarcAlignmentArbiter(cfg AlignmentConfig) *DmarcAlignmentArbiter
Config() AlignmentConfig
RegisterOrgDomain(orgDomain, domain string) error
OrgDomainOf(domain string) (string, bool)
SetPolicy(domain string, policy PolicyRecord) (PolicyRecord, error)
PolicyOf(domain string) (PolicyRecord, bool)
BeginMessage(messageID, fromDomain string) (MessageIdentity, error)
AddSignature(messageID, signingDomain string) (SignatureRecord, error)
Evaluate(messageID string) (Verdict, error)
VerdictOf(messageID string) (Verdict, bool)
MessageOf(messageID string) (MessageIdentity, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 域标识统一去空白并转小写；消息标识为空返回 ErrInvalidMessage，显示域为空返回 ErrInvalidDomain；重复消息返回 ErrMessageExists，消息数达到 MaxMessages 返回 ErrMessageLimit。
2. RegisterOrgDomain 把子域映射到组织域，两端为空返回 ErrInvalidDomain，两端相同返回 ErrInvalidOrgDomain，映射数达到 MaxOrgDomains 返回 ErrOrgLimit；未登记的域以自身作为组织域。
3. 策略记录只接受 none、quarantine、reject 三种处置与 strict、relaxed 两种对齐模式，采样比例取 0 到 100，越界返回 ErrInvalidPolicy；策略数达到 MaxPolicies 返回 ErrPolicyLimit；同一域重复设置按覆盖处理。
4. 签名域为空返回 ErrInvalidSignature；消息不存在返回 ErrMessageNotFound；签名按登记顺序编号，前 MaxSignatures 个参与比较，超出部分只记录、标记为不参与。
5. 策略选取顺序固定：显示域自身有策略则用它，来源记为 exact；否则若它是某个组织域的子域且组织域有策略，声明了子域处置就采用该处置，空值按 none 处理，来源记为 subdomain，未声明则继承组织域自身的处置，来源记为 parent；都没有则来源为 none。
6. 对齐比较对每个参与签名分别进行：strict 要求签名域与显示域完全相同；relaxed 要求两者组织域相同；只要任一参与签名对齐，整封邮件即判为对齐，AlignedDomain 取登记顺序中第一个对齐的签名域；对齐依据写入对应签名结论。
7. 对齐成功时处置为 none；未对齐时采用所选策略的处置；没有策略时来源为 none、处置为 none。
8. 采样比例 100 表示全部求值，0 表示全部不施加处置，中间值按消息标识与显示域组成的稳定摘要决定，同一输入重复求值必须得到同一结论。
9. 结论按消息保存，VerdictOf 返回最近一次求值结果；求值前不存在结论返回 false；求值不存在的消息返回 ErrMessageNotFound。
10. 快照覆盖策略、组织域映射、消息、签名与已求值结论；Restore 校验失败返回 ErrBadSnapshot 且现有内容不变，成功后结论、策略与签名顺序一致，且快照之后新增的策略不会出现在恢复结果中。
11. 同一消息的签名清单顺序、结论中的签名顺序都保持登记顺序，不因遍历映射而改变。

硬约束：策略来源只有 exact、subdomain、parent、none 四种取值；子域处置的空值与缺失含义不同；参与比较的签名数有上限；求值结果对同一输入保持稳定；快照恢复是整体替换。

交付时请给出两封邮件的对齐依据：一封严格模式下签名域不同、一封宽松模式下组织域相同，分别写出参与比较的签名域、对齐结论与所用策略来源；签名不参与比较时也要列出原因。

## 运行方式

```bash
go test ./...
```
