# batch57-go-safety-sys-11 / socket_peer_credential_gate

模块路径：`gsb/batch57-go-safety-sys-11`
包名：`task`
实现文件：`socket_peer_credential_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-11` 导入实现）

## 题面

本地套接字路径在监听就绪后被另一个进程整体替换，接入方仍然成功连上；同一用户标识但启动代际不同的进程也被放行；权限从 0600 放宽到 0666 后，已登记连接继续接入，新的接入也没有被拒绝。排查发现，路径只按字符串登记，接入时没有核对属主、模式与路径标记，监听代际也没有进入判断。请在模块 gsb/batch57-go-safety-sys-11 的文件 socket_peer_credential_gate.go 里实现包名 task、核心类型 SocketPeerCredentialGate 的本地套接字接入门禁。路径从占位进入就绪，属主、模式、路径标记与监听代际一起决定能否接入；对端凭据由对端标识、用户标识与启动代际组成。

关键方法签名：
NewSocketPeerCredentialGate(cfg GateConfig) *SocketPeerCredentialGate
Config() GateConfig
ReservePath(path, ownerUID, token string, mode uint32) (PathBinding, error)
MarkReady(path string, generation uint64) (PathBinding, error)
RotateGeneration(path string, generation uint64) (PathBinding, error)
ObservePath(path, ownerUID, token string, mode uint32) (PathBinding, error)
RegisterPeer(peerID, uid string, startGeneration uint64) (Peer, error)
Admit(requestID, path string, listenerGeneration uint64, cred PeerCredential) (Admission, error)
CompleteAdmission(requestID string) (Admission, error)
Admissions() []Admission
AuditEvents() []AuditEvent
PathStateOf(path string) (PathBinding, bool)
AdmissionOf(requestID string) (Admission, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 路径登记要求路径、属主标识与路径标记非空，模式只能是 0600，重复路径返回 ErrPathExists，数量到上限返回 ErrPathLimit；非法模式返回 ErrInvalidMode。
2. 占位路径在监听就绪后记录监听代际；同一路径重复就绪返回 ErrPathState，代际必须为正，否则返回 ErrGeneration。
3. 监听代际只能单调提升：新代际必须大于当前代际，否则返回 ErrGeneration；提升后旧代际只允许已登记接入完成，新接入一律拒绝。
4. 对端登记以对端标识唯一，用户标识与启动代际必填；重复对端返回 ErrPeerExists，数量到上限返回 ErrPeerLimit，未知对端在接入时返回 ErrPeerUnknown。
5. 接入核对顺序固定：先查请求编号幂等，再查路径状态与代际，最后核对对端用户标识与启动代际；任一项不符即拒绝并写入一条审计事件。
6. 路径被替换、属主变化或模式变化时整条路径进入已替换状态，之后所有新接入返回 ErrPathReplaced；已登记接入仍可完成。同一属主进程用新路径标记替换套接字时也必须拒绝新接入，不能因为属主相同就放行。
7. 同一请求编号重复提交返回首次接入记录，不产生第二条；请求编号已被其他路径使用时返回 ErrAdmissionExists。
8. 旧代际上的新接入返回 ErrGenerationClosed，代际高于当前返回 ErrGeneration；已登记接入完成不受代际推进影响。
9. 接入完成后记录完成状态；重复完成返回同一记录，未知请求返回 ErrAdmissionNotFound；接入列表按请求编号稳定排序。
10. 对端标识相同但启动代际不同的凭据必须被拒绝并记录代际不符；同一用户标识下的对端按启动代际区分，不能只按用户标识认人。
11. 快照覆盖路径、对端、接入与审计序号；恢复后代际、路径状态与接入记录一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：路径占用与监听就绪必须原子提交，并发登记同一路径只能有一个成功；代际推进与接入判定在同一临界区内完成；请求编号幂等；快照恢复不得把已替换路径重新变成就绪，也不得回退监听代际。请交回路径替换前后的接入结果与审计序号，以及代际推进前后旧代际与新代际的接入结果对照。

## 运行方式

```bash
go test ./...
```
