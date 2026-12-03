# batch57-go-safety-net-01 / mtls_trust_overlap

模块路径：`gsb/batch57-go-safety-net-01`
包名：`task`
实现文件：`mtls_trust_overlap.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-01` 导入实现）

## 题面

双向 TLS 的对端在一个维护窗口里接连失败：旧信任锚在还有连接引用它的时候被停用，新握手全部被拒绝，既有连接被强制断开；恢复旧锚之后，同一对端身份在两份都有效的证书之间来回切换，绑定记录每隔几分钟改写一次，审计里出现两条互相矛盾的绑定依据。另有一次，对端离线超过保留期，绑定被清理，操作员据此把锚退役，随后一批只携带旧证书的对端再也连不上。请在模块 `gsb/batch57-go-safety-net-01` 的文件 `mtls_trust_overlap.go` 里实现包名 `task`、核心类型 `MtlsTrustOverlap` 的双向 TLS 信任锚代际交叠库：登记锚代际、维护对端身份绑定、评估握手准入，并在锚退役前确认没有会话仍引用它。

关键方法签名：
NewMtlsTrustOverlap(cfg OverlapConfig) *MtlsTrustOverlap
Config() OverlapConfig
SetNow(now time.Time)
RegisterAnchor(anchor TrustAnchor) (AnchorState, error)
AnchorStateOf(anchorID string) (AnchorState, bool)
EnableAnchor(anchorID string) (AnchorState, error)
DrainAnchor(anchorID string) (AnchorState, error)
RetireAnchor(anchorID string) (AnchorState, error)
Handshake(attempt PeerHandshake) (HandshakeDecision, error)
BindingOf(identity string) (PeerBinding, bool)
BindingCount() int
RevokeBinding(identity string) (PeerBinding, error)
EstablishSession(sessionID string, decision HandshakeDecision) (SessionState, error)
CloseSession(sessionID string) (SessionState, error)
SessionsForAnchor(anchorID string) []SessionState
SweepBindings() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 锚登记：标识、代际（必须大于零）、指纹都要有效，否则返回 ErrInvalidAnchor；标识重复返回 ErrAnchorExists；数量达到上限返回 ErrAnchorLimit；新锚为 pending。
2. 锚状态只能从 pending 依次进入 enabled、draining、retired：从 pending 直接排空或退役返回 ErrAnchorState；enabled 重复启用、draining 重复排空是幂等的；退役后的锚不得重新启用，也不得再次退役。
3. 退役必须在排空之后，且该锚名下没有任何已建立会话，否则返回 ErrAnchorInUse；已关闭会话不阻塞退役。
4. 握手输入先做校验：身份与指纹非空（ErrInvalidPeer），锚必须存在（ErrAnchorNotFound），证书已到期（ErrCertExpired）；任一错误都不得产生绑定。
5. 握手准入：只有 enabled 锚接受新握手；pending、draining、retired 一律返回 Allowed 为 false，并给出对应原因码与锚代际，不创建绑定。
6. 每个对端身份只保留一个当前绑定：首次通过后按证书指纹、锚标识、代际、证书签发时刻、首次绑定与最近握手时刻落一条记录；同一指纹再次握手只刷新最近握手时刻。
7. 换绑只允许更晚签发的证书；签发时刻相同时按指纹字典序较小者胜出并保持稳定，不随到达顺序改写；更旧的证书返回 binding_conflict 且绑定保持不变。
8. 解除绑定后该身份可以按任意有效证书重新绑定；解除不存在的绑定返回 ErrBindingNotFound。
9. 会话只能由 Allowed 为 true 的判定建立，标识唯一（重复返回 ErrSessionExists），空标识或空身份返回 ErrInvalidSession，被拒判定返回 ErrSessionDenied；关闭会话幂等，重复关闭返回同一结论。
10. 保留期清理：最近握手时刻超过保留期的绑定可被 SweepBindings 删除并返回条数；清理只影响绑定，不得改变锚状态，也不得成为锚退役的依据。
11. 快照覆盖锚状态、绑定与全部会话；恢复后 retired 锚仍为 retired，绑定与在途会话原样保留；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一身份的绑定改写必须在单次提交内完成，并发握手只落一条绑定（并发/原子）；锚退役与已建立会话互斥，排空期只影响新握手（幂等/顺序）；快照恢复保留锚代际与绑定，退役锚不得复活（快照/恢复）。交付时给出两份对照：一份列出某身份两次换绑前后的指纹与依据，另一份列出锚从排空到退役期间被拒绝的握手与仍存活的会话。

## 运行方式

```bash
go test ./...
```
