# batch57-go-safety-net-20 / hello_fingerprint_gate

模块路径：`gsb/batch57-go-safety-net-20`
包名：`task`
实现文件：`hello_fingerprint_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-20` 导入实现）

## 题面

指纹目录换代后，已经建立的多条连接在下一个请求上被重新按新目录判定：原本放行的被改成质询，原本拒绝的突然放行；同一个问候只是扩展顺序不同，却被算成两个不同指纹；未收录的指纹在默认动作设为质询时仍然被直接放行。请在模块 gsb/batch57-go-safety-net-20 的文件 hello_fingerprint_gate.go 里实现包名 task、核心类型 HelloFingerprintGate 的客户端问候裁决闸门。

关键方法签名：
NewHelloFingerprintGate(cfg GateConfig) *HelloFingerprintGate
Config() GateConfig
ComputeFingerprint(fields []HelloField) (string, error)
RegisterEntry(name string, fields []HelloField, action string) (DirectoryEntry, error)
PublishRevision() (Revision, error)
SetDefaultAction(action string) error
DefaultAction() string
OpenConnection(connID string, fields []HelloField) (ConnectionVerdict, error)
EvaluateRequest(connID string, fields []HelloField) (ConnectionVerdict, error)
CloseConnection(connID string) (ConnectionVerdict, error)
VerdictOf(connID string) (ConnectionVerdict, bool)
EntriesOf(revisionID string) []DirectoryEntry
Revisions() []Revision
ActiveRevision() (Revision, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 指纹只由问候字段计算：字段名统一小写并去除首尾空白，按名称升序拼接后取摘要；字段列表为空、名称为空或同名重复返回 ErrInvalidHello；扩展顺序不同但字段集合相同的问候必须得到同一指纹。
2. 目录修订从 rev-1 开始，初始为草稿；RegisterEntry 把条目写入当前草稿：名称为空返回 ErrInvalidEntry，动作不是 allow、challenge、reject 之一返回 ErrInvalidAction，同一草稿内指纹重复返回 ErrEntryExists，条目数达到 MaxEntries 返回 ErrEntryLimit。
3. PublishRevision 把草稿转为生效修订并自动开下一份草稿：草稿为空返回 ErrEmptyRevision；修订总数含草稿达到 MaxRevisions 返回 ErrRevisionLimit；原生效修订转 retired 且条目保留可查，新草稿复制上一份生效修订的条目并改写归属修订标识。
4. 每份修订有稳定摘要，由条目名称、指纹与动作排序后计算；同一组条目在两个实例上必须得到同一摘要。
5. SetDefaultAction 只接受三种动作，非法返回 ErrInvalidAction；初始默认动作为 allow。
6. OpenConnection 只在连接建立时裁决一次：连接标识为空返回 ErrInvalidConnection，标识已被使用返回 ErrConnectionExists（关闭后也不复用），没有生效修订返回 ErrNoActiveRevision；命中条目时动作取条目动作并记录条目名称，未命中时取默认动作；裁决结果钉住当时的修订标识与修订序号，并按连接隔离，不随目录变化漂移。
7. EvaluateRequest 沿用连接已钉住的裁决：未知连接返回 ErrUnknownConnection，已关闭返回 ErrConnectionClosed；后续请求即使传入另一组问候字段，动作、命中条目与修订都不得改变，只累加请求计数；同一会话的裁决口径只由首次建立时决定。
8. CloseConnection 把连接置为 closed 并保留最终裁决，重复关闭返回同一结果；请求计数不因关闭变化。
9. 未收录指纹且默认动作为 reject 时，裁决动作必须是 reject，不因目录里没有条目而改走放行。
10. 质询后关闭再重连：连接标识不复用，新连接按当前生效修订重新裁决，不继承旧连接的裁决。
11. 并发与确定性：同一连接标识的并发建立只有一个成功，其余返回 ErrConnectionExists；同一状态下的指纹、修订摘要与裁决完全可复现，不依赖系统时钟或遍历顺序。
12. 快照与恢复：Snapshot 覆盖修订、条目、连接裁决、默认动作与计数器；Restore 校验魔数、版本、修订序号连续、至多一个生效修订且草稿在末尾、条目归属与修订摘要、连接所钉修订存在，失败返回 ErrBadSnapshot 且现有内容不变；恢复后既有连接仍按原修订裁决。

交付时给出两张表：换代前后的生效修订与条目归属，以及同一批连接在各次请求上的裁决；钉住的修订与动作必须逐行不变，新连接必须落在新修订。

## 运行方式

```bash
go test ./...
```
