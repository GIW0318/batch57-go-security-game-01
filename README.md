# batch57-go-game-render-02 / camera_pass_merger

模块路径：`gsb/batch57-go-game-render-02`
包名：`task`
实现文件：`camera_pass_merger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-02` 导入实现）

## 题面

同一帧里，两个相机都声明了同名的阴影 pass，结果它被执行了两次；读后写的依赖被排在写之前，画面出现一帧脏数据；某次合并让依赖成环，帧序却仍然发布出去，下一帧继续沿用错误排列。请把多相机 pass 的合并与定序重新整理成一条可复现的链路。

在模块 `gsb/batch57-go-game-render-02` 的文件 `camera_pass_merger.go` 中实现包名 `task`、核心类型 `CameraPassMerger`，负责按相机收集 pass、合并同键同集合的节点、按资源依赖定序并发布当帧顺序。公开方法签名如下：

NewCameraPassMerger(cfg MergeConfig) *CameraPassMerger
Config() MergeConfig
SetBudget(n int) error
SetCameraOrder(cameras []string) error
DeclarePass(camera, key string, reads, writes []string) (PassNode, error)
DisablePass(camera, key string) error
Merge() (int, error)
Sequence() ([]string, error)
Publish() (PassOrder, error)
Order() (PassOrder, bool)
Nodes() []PassNode
Frame() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 每个 pass 由相机标识、键、读资源与写资源声明；相机或键为空白返回 ErrInvalidPass，同一相机的同一键重复声明返回 ErrPassExists。
2. 读写资源按集合处理，重复项合并、顺序归一；资源名空白视为非法声明，声明失败不得留下半个节点。
3. 合并只对键与读写集合都完全相同的声明生效，合并后的节点记录全部来源相机且每帧只执行一次；键相同但任一集合不同不得合并。
4. 相机序由 SetCameraOrder 显式给出，重复或空白相机返回 ErrBadCameraOrder；未列出的相机排在显式相机之后，按首次声明先后确定次序。
5. 依赖由资源推出：同一资源的所有写 pass 排在所有读 pass 之前；多个写 pass 之间按相机序与声明序定序，保证结果与输入枚举顺序无关。
6. 同一层的 pass 按相机序、再按声明序稳定排列，连续两次定序结果必须逐项一致；改变相机序后无需重新声明即可重新定序。
7. 合并后的 pass 数超过每帧上限时，合并、定序与发布都返回 ErrPassBudget，帧号不推进，也不发布半个顺序。
8. 图存在环时定序返回 ErrCycle，发布不生效，帧号与上一帧顺序保持原样，不得做部分发布。
9. 禁用某个 pass 后，它的入边与出边先被移除，剩余节点重新定序；禁用中间 pass 可能使上下游直接相连并新成环。
10. 某个相机一个 pass 都没声明时仍占用相机序中的位置，不改变其它相机的相对次序。
11. 同一合并键在另一相机仍启用时，该 pass 继续执行，只有全部来源都被禁用才从顺序中消失。
12. 快照保存声明、相机序、合并结果与上一帧顺序，恢复必须原子生效；损坏载荷返回 ErrBadSnapshot 且现有帧序不变。

硬约束：同一帧只发布一次顺序，帧号随发布递增；同层顺序完全由相机序与声明序决定，不引入随机源；每帧 pass 数受上限约束；同一份声明在任意调用次序下重复定序必须给出逐项相同的顺序；快照与恢复必须保持已发布顺序可重放，禁用信息也要一并保留。

交回实现时，请把合并前后的节点清单与每层顺序对照列出，层内次序必须能由相机序与声明序唯一还原；`go test ./...` 应全部通过，不得修改用例、跳过检查或按固定输入写死。

## 运行方式

```bash
go test ./...
```
