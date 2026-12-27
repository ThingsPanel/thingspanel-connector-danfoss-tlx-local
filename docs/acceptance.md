# P008 验收记录
- 查重：GitHub 公共 repo query org:ThingsPanel danfoss =0、open PR=0；公开资源中心可见20条无匹配。Mac 离线，不能声称本机目录重新查重；云端已确认独立不存在。P001 HTTP GET/P001 Modbus 不支持 ComLynx HDLC/ECK。
- 固定任务参考 EVCC 458a0261dd771587cf944ce4dc2971eade9f9942 templates/definition/meter/danfoss-triplelynx-tlx.yaml、meter/danfoss.go；其 comlynx-go v0.1.0 (MIT) https://github.com/PanterSoft/comlynx-go/tree/v0.1.0，参数与帧格式事实；该库 Read 没有校验 reply source/destination，因此本实现独立严格校验。Danfoss 作者的 ComLynx User Guide rev16 镜像 https://www.frederiksson.dk/danfoss/Comlynx-user-guide.pdf：RS485 single master 19200 8N1、HDLC帧与CRC。未复制手册/驱动源。
- 实际 TCP 二进制模拟（分片帧、aggregate/phase_sum、三相倍率、能量、真零、CRC参考向量及错误CRC、错节点/目标/参数、禁止广播/任意读点），无真实硬件。
- SDK HTTP health/form/discovery/control拒绝，原始 external identity 独立平台命名空间；模拟认证平台 API+设备 token 更新、失联恢复及解绑。
- 云端真实 MQTT TCP fixture 解析实际 Paho CONNECT username、QoS1 PUBLISH/PUBACK，核对 power/energy/零current 与 online 状态。Mosquitto 不可用时独立 broker 测试明确 skip；不等于生产 ACL。
- 测试日志见 test-results.txt。平台和真机待验收，不发布正式镜像和资源中心。
