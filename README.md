# batch57-go-game-render-07 / camera_stack_projector

模块路径：`gsb/batch57-go-game-render-07`
包名：`task`
实现文件：`camera_stack_projector.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-07` 导入实现）

## 题面

同一帧里两台相机同时激活后，画面先被第二台整块刷成背景色，第一台的合成结果消失；把其中一台改成叠加相机后，它又在基准相机尚未激活时单独出图，视口还落在半像素上，取整后直接越出画面边缘。两次改动只差激活顺序，发布结果却完全不同。请在模块 `gsb/batch57-go-game-render-07` 的文件 `camera_stack_projector.go` 里实现包名 `task`、核心类型 `CameraStackProjector` 的相机栈投影器。

关键方法签名：
NewCameraStackProjector(cfg StackConfig) *CameraStackProjector
Config() StackConfig
RegisterCamera(cameraID string, depth int, proj Projection) (Camera, error)
AttachOverlay(overlayID, baseID string) (Camera, error)
SetViewport(cameraID string, rect NormalizedRect) (Camera, error)
SetProjection(cameraID string, proj Projection) (Camera, error)
SetClear(cameraID string, clear bool) (Camera, error)
Activate(cameraID string) (Camera, error)
Deactivate(cameraID string) (Camera, error)
BeginFrame() int
PublishStack() (CameraStack, error)
ClearOrder() []string
CameraStateOf(cameraID string) (Camera, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 相机标识去空白后必须非空且唯一，深度在零到 MaxDepth 之间，投影的 FovY 与 Near 为正且 Far 大于 Near；任一不满足返回 ErrInvalidCamera，重复返回 ErrCameraExists，注册数达到 MaxCameras 返回 ErrCameraLimit。新相机视口为整帧、清除位关闭、未激活。
2. 叠加相机挂接到基准相机；任一端不存在返回 ErrCameraNotFound，自挂、二次挂接、把已有叠加相机当基准都返回 ErrInvalidOverlay。
3. 视口用零到一的归一化坐标给出，X 与 Y 不小于零，宽高为正且右、下边界不超过一，否则返回 ErrViewportRange；提交后的修改只是待生效值，不改变当帧结果。
4. 投影与清除位同样是待生效值，帧中修改当帧不变，下一次 BeginFrame 才生效；叠加相机不接受清除位，返回 ErrOverlayClear。
5. BeginFrame 推进帧号，把所有待生效参数冻结为当帧值，并按目标像素尺寸四舍五入得到像素视口；宽度按目标宽度取整，高度按目标高度取整。
6. 叠加相机只能在基准相机同帧已经激活时激活，否则返回 ErrOverlayBase；重复激活返回当前状态，不重复占用名额。
7. 单帧激活相机数量不超过 MaxActive，超出返回 ErrActiveLimit；停用基准相机时，挂在其上的全部叠加相机一并停用。
8. 同一帧内先停用叠加相机再停用基准，或顺序相反，结果都必须是没有孤立叠加留在发布栈里。
9. 视口宽或高取整为零的相机保留注册与激活状态，但不出现在发布栈里。
10. 发布栈按深度从小到大排列，同深度按注册序；每台基准相机之后紧跟它的叠加相机，叠加相机之间按自身注册序，不因注册表遍历顺序改变。
11. 清除只由基准相机执行，ClearOrder 按发布顺序列出清除位为真的基准相机；同深度不同清除位的基准按注册序决定谁先清。
12. 快照包含配置、帧号、注册序与每台相机的待生效和当帧参数，恢复后发布栈与帧号一致；损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：帧序确定，同一帧号与同一组待生效值只产生一种发布顺序，同一组输入换一次调用顺序也必须得到同一份栈；单帧激活数量有上限；快照与恢复必须保持待生效值和当帧值分离；并发激活与停用要串行化，同一相机并发激活只占一个名额。错误码除上面列出的以外不再增加。交付时按深度列出连续三帧的发布栈与清除顺序，逐帧核对激活数量没有超过上限，任何一项对不上都要能定位到具体相机。

## 运行方式

```bash
go test ./...
```
