# batch57-go-safety-net-05

## 题面

出站请求首跳落在公共地址，跳转后落到链路本地地址，凭据仍被一起带了过去；用十进制写法表示的内网地址被当成公共目标放行；同一个主机只换了端口，第二跳却沿用了首跳的分类结果。分类快照与请求绑定，跳转链上的每一步都要留下可追溯的裁决。请重做出站请求目标分类与凭据携带裁决模块，路径 gsb/batch57-go-safety-net-05，文件 ssrf_target_classifier.go，包名 task，核心类型 SsrfTargetClassifier，只用标准库。

公开接口如下：
- NewSsrfTargetClassifier(cfg ClassifierConfig) *SsrfTargetClassifier
- (c *SsrfTargetClassifier) Config() ClassifierConfig
- (c *SsrfTargetClassifier) SetPolicyVersion(version int)
- (c *SsrfTargetClassifier) PolicyVersion() int
- (c *SsrfTargetClassifier) Classify(rawURL string) (TargetSnapshot, error)
- (c *SsrfTargetClassifier) RegisterRequest(requestID, rawURL string, withCredential bool) (HopDecision, error)
- (c *SsrfTargetClassifier) Redirect(requestID, rawURL string) (HopDecision, error)
- (c *SsrfTargetClassifier) Hops(requestID string) []HopDecision
- (c *SsrfTargetClassifier) LastDecision(requestID string) (HopDecision, bool)
- (c *SsrfTargetClassifier) Target(requestID string) (TargetSnapshot, bool)
- (c *SsrfTargetClassifier) RequestStateOf(requestID string) (RequestState, bool)
- (c *SsrfTargetClassifier) Snapshot() ([]byte, error)
- (c *SsrfTargetClassifier) Restore(data []byte) error

行为与边界：
1. 目标分公共、私网、链路本地、元数据四类；方案只接受 http 与 https，其余返回 ErrInvalidTarget，方案大小写不敏感；端口缺省时 https 补 443、http 补 80，端口越界返回 ErrInvalidTarget，路径与查询串不参与分类。
2. 分类只做静态判定，不发起解析：IPv4 的 0/8、10/8、172.16/12、192.168/16、127/8 与 IPv6 的 ::1、fc00::/7 归私网；169.254/16 与 fe80::/10 归链路本地；169.254.169.254 与 fd00:ec2::254 归元数据，元数据判定优先于链路本地，同一条请求的所有跳使用同一套分类口径。
3. 主机为纯十进制整数且能放进 32 位时按 IPv4 数值解释再分类，归一后的主机写回点分形式，地址族记为 ipv4。
4. 归一 authority 由小写主机与显式端口组成，IPv6 主机加方括号；分类结果带地址族 ipv4、ipv6 或 name，且只依赖目标地址本身，不依赖请求上下文。
5. RegisterRequest 为请求冻结首跳分类快照，请求编号重复返回 ErrRequestExists，编号或地址为空返回 ErrInvalidTarget，并记录当时的策略版本与是否携带凭据，两者在登记后不得改写。
6. 首跳公共目标且请求声明携带凭据时裁决为已携带；声明不携带时任何一跳都返回 none，首跳裁决在登记时立即产生。
7. 跳转时方案、主机、端口三者都与上一跳相同才视为同一目标并沿用冻结快照，任一变化即按新目标重新分类，同一目标重复出现时沿用首次冻结的快照。
8. 跳转序位大于零时凭据一律不带，模式为 stripped；此前任何一跳已经收紧，后续跳保持收紧，不因目标变回公共而恢复携带。
9. 目标为私网、链路本地或元数据时裁决为拒绝并返回 ErrTargetBlocked，原因分别记为 class_private、class_link_local、class_metadata，凭据模式为 blocked，拒绝裁决同样写入裁决链。
10. 跳转次数上限按配置计且不含首跳，超过返回 ErrHopLimit 并把请求置为已关闭；已拒绝或已关闭的请求再跳转返回 ErrRequestClosed。
11. 每次裁决记录跳转序位、目标快照、是否放行、凭据模式与原因，Hops 按序位升序返回，LastDecision 返回最后一次裁决，Target 返回最后一次裁决冻结的目标，裁决链一经记录不得回改。
12. 快照保存策略版本、请求状态与裁决链并按请求编号排序输出，恢复失败返回 ErrBadSnapshot 并保留原状态；策略版本变化只影响之后登记的请求，恢复后的开放请求可以继续跳转，已关闭请求保持关闭。

签名与错误码保持一致，最终以 go test ./... 的结果为准。

## 运行方式

模块路径：`gsb/batch57-go-safety-net-05`
包名：`task`
实现文件：`ssrf_target_classifier.go`
测试文件：`tests/test_ssrf_target_classifier_test.go`

在模块根目录执行：

```
go test ./...
```

只使用标准库，测试不依赖网络、系统时钟或外部服务。
