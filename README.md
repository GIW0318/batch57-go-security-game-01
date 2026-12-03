# batch57-go-safety-net-18 / response_amplification_cap

模块路径：`gsb/batch57-go-safety-net-18`
包名：`task`
实现文件：`response_amplification_cap.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-18` 导入实现）

## 题面

某个权威应答服务在伪造源地址的请求下放出远超请求体积的应答，一条小请求换来成百倍字节，出口带宽瞬间被打满；同一对等体完成地址验证后仍被按未验证档裁剪，验证凭据被搬到另一台主机使用也被放行；裁剪记录里只有总量，事后无法把被裁掉的应答与原始应答对上。请在模块 gsb/batch57-go-safety-net-18 的文件 response_amplification_cap.go 中实现包名 task、核心类型 ResponseAmplificationCap 的应答放大比预算。

公开入口如下：
NewResponseAmplificationCap(cfg AmplificationConfig) (*ResponseAmplificationCap, error)
Config() AmplificationConfig
SetNow(tick int64)
RegisterPeer(peerID, address string) (PeerState, error)
UpdatePeerAddress(peerID, address string) (PeerState, error)
IssueCredential(credentialID, peerID string) (ValidationCredential, error)
RedeemCredential(credentialID, address string) (PeerState, error)
PeerStateOf(peerID string) (PeerState, bool)
CredentialOf(credentialID string) (ValidationCredential, bool)
AdmitResponse(peerID, kind string, requestBytes, offeredBytes int, fullDigest string) (AmplificationDecision, error)
PromoteTrusted(peerID string) (PeerState, error)
TrimRecords() []TrimRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置必须给出非空的应答类型比例表、裁剪粒度、凭据时间窗与对等体上限；任一比例超过声明的放大比上限返回 ErrRatioCeiling，其余缺失返回 ErrInvalidConfig。
2. 对等体标识与地址都不得为空白，新登记的对等体处于未验证态；重复登记返回 ErrPeerExists，数量到顶返回 ErrPeerLimit；地址变更走单独入口，版本号加一、状态退回未验证，已签发凭据仍绑定旧地址。
3. 签发凭据时绑定对等体当前地址、签发 tick 与时间窗，凭据标识全局唯一；对等体从未验证转为已签发；重复标识返回 ErrCredentialExists，未知对等体返回 ErrPeerNotFound。
4. 核销必须同时匹配凭据绑定地址与对等体当前地址，任一不符返回 ErrAddressMismatch 且凭据保持有效；通过后对等体转为已验证，同一凭据再次核销只返回原结论，不重复计时。
5. 签发时刻加时间窗即到期 tick，到期及以后核销一律返回 ErrCredentialExpired 并把凭据标记为已过期，对等体状态保持不变。
6. 未验证对等体的应答上限是请求字节数乘以该应答类型的比例，再按裁剪粒度向下取整；应答不超过上限时整段放行，超过时只放行取整后的整段，其余记为裁剪量。
7. 已验证与可信对等体不受放大比约束，整段应答放行并在结论里标注已验证；应答类型不在比例表中返回 ErrUnknownKind，请求字节非正或应答字节为负返回 ErrInvalidSize。
8. 对等体只能从已验证进入可信，未验证与已签发状态调用可信入口返回 ErrPeerNotVerified，重复进入返回原记录。
9. 每次裁剪追加一条记录，序号单调递增，记录请求字节、允许字节、裁剪量与调用方给出的完整应答摘要；摘要原样保留，不得按裁剪后的长度改写。
10. 同一地址在凭据到期前持有多份凭据时，以首次成功核销为准，后续核销不得追加放大额度；地址族变化后旧凭据仍按签发时的地址字符串归属，不得静默改绑。
11. 快照保存对等体、凭据、裁剪记录与序号；恢复后已验证集合保持，仅签发未核销者不得变成可信；负载版本不符或解析失败返回 ErrBadSnapshot 且现有内容不变。
12. 登记、签发、核销、应答裁决与快照在同一临界区内完成，同一凭据的并发核销只能产生一个成功结论，裁剪记录不得丢条或重号。

硬约束：放大比只降不升且不得超过声明上限；裁剪只作用于超出部分并按粒度整段扣除；核销、状态迁移与快照必须原子，同一凭据只结算一次；所有时间判断只用逻辑 tick，不读系统时钟。交付时给出未验证与已验证两类对等体的裁决明细，逐条列出请求字节、允许字节、裁剪量与结论原因，并说明二次核销返回的仍是首次结论。

## 运行方式

```bash
go test ./...
```
