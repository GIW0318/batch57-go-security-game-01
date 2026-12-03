# batch57-go-safety-sys-17 / shm_segment_warden

模块路径：`gsb/batch57-go-safety-sys-17`
包名：`task`
实现文件：`shm_segment_warden.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-17` 导入实现）

## 题面

共享内存段在解绑后仍被新的附着请求命中：目录项已经移除，旧代际却还能附着；另一个进程解绑时把段体立刻销毁，最后一个附着者分离时拿到空段；同名重建后，旧代际的附着请求被当成新代际接受；重复解绑产生了两条墓碑记录；审计里只剩最后一条记录，创建与分离的序号无法对应。请实现模块 gsb/batch57-go-safety-sys-17 的文件 shm_segment_warden.go，包名 task，核心类型 ShmSegmentWarden，只依赖标准库。

公开方法与签名：
NewShmSegmentWarden(cfg SegmentConfig) *ShmSegmentWarden
Config() SegmentConfig
Create(namespace, name, owner string, mode int) (Segment, error)
Attach(namespace, name, peer string) (Attachment, error)
AttachGeneration(namespace, name string, generation uint64, peer string) (Attachment, error)
Detach(attachmentID string) (Detachment, error)
Unlink(namespace, name string) (Segment, error)
SegmentOf(namespace, name string) (Segment, bool)
SegmentByID(segmentID string) (Segment, bool)
GenerationOf(namespace, name string) (uint64, bool)
AttachCount(segmentID string) (int, bool)
ListAttachments(segmentID string) []Attachment
AuditEvents() []AuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 创建时命名空间、名称、属主去空白后不得为空，分别返回 ErrInvalidNamespace、ErrInvalidName、ErrInvalidOwner；名称长度超过 MaxNameLength 返回 ErrNameTooLong；模式不在 0 到 0777 返回 ErrModeRange。
2. 名称当前代际为 live 时重复创建返回 ErrSegmentExists；未销毁段体数达到 MaxSegments 返回 ErrSegmentLimit；代际超过 MaxGeneration 返回 ErrGenerationLimit。
3. 新段体从代际 1 开始，状态 live，附着数为 0，并记录创建序号；GenerationOf 与 SegmentByID 能查到同一代际，段体标识在该名称的全部代际中唯一。
4. Attach 只接受当前代际：名称不存在或当前段体已销毁返回 ErrSegmentNotFound，当前代际已解绑返回 ErrSegmentUnlinked，peer 为空返回 ErrInvalidPeer，附着数达到 MaxAttachPerSegment 返回 ErrAttachmentLimit。
5. AttachGeneration 先按名称与代际定位段体：段体不存在返回 ErrSegmentNotFound，已销毁返回 ErrSegmentDestroyed，不是该名称当前代际返回 ErrStaleGeneration，当前代际已解绑返回 ErrSegmentUnlinked；附着记录保留释放前后的状态。
6. Detach 释放一个附着并让计数减一，未知附着返回 ErrAttachmentNotFound，重复释放返回 ErrAttachmentReleased；段体已解绑且计数减到 0 时在同一操作内销毁并回报 Destroyed。
7. Unlink 只移除名称：live 段体进入 unlinked 并记录墓碑序号，段体与已有附着保留；已解绑再次调用返回同一墓碑且不产生第二条 unlinked 审计记录；没有附着者时解绑立即销毁；解绑不改变既有附着的代际归属。
8. 同名重建生成新代际，旧代际的段体、附着与待销毁状态不受影响；新代际的附着计数独立累计；旧代际上的附着仍按原代际计数，并在最后一个分离时销毁。
9. 审计事件按发生顺序追加，序号严格递增，覆盖创建、附着、分离、解绑、销毁五类；快照与恢复都保留审计与序号，恢复后的下一个序号必须大于已有最大序号。
10. 所有改动附着计数的入口串行化：同一附着被并发分离时只有一次成功，其余全部返回 ErrAttachmentReleased，计数不会变成负数。
11. 快照覆盖段体、附着、名称到当前代际的映射、下一个代际与审计；Restore 校验失败返回 ErrBadSnapshot 且现有内容不变，成功后新附着落在正确代际上。

硬约束：解绑只去名称、段体存活到最后一个附着者分离；旧代际一律拒绝新附着；附着计数与解绑判定原子完成；重复解绑幂等；恢复整体替换。

交付时请给出同名重建前后的两代段体对照：各自代际、状态、附着数、最后一次审计序号，并说明旧代际在最后一个附着者分离后何时销毁；两次创建各自的序号也要注明。

## 运行方式

```bash
go test ./...
```
