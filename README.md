# Danfoss TripleLynx TLX/TLX+ ComLynx 只读插件（P008）
免费任务，面向 TLX/TLX+ PV 逆变器原生 RS485 ComLynx，通过独占原始 TCP 串口桥接入。不是 Modbus，也不是 P001 HTTP；不提供写参数、逆变器控制、广播发现或自适应地址。USB/本地串口不直接映射进受限 Agent 容器；需要独立网关。本地硬件未验收。
## 安装配置
1. 由现场管理员按 Danfoss 文档确认 TLX/TLX+ 兼容 RS485 接线、终端电阻与唯一节点地址；桥设置 19200 8N1、透明原始 TCP（非 Modbus TCP、RFC2217 或 Telnet）。ComLynx 不支持多主，桥与总线必须独占，禁止其它控制/采集主站。该协议无内建加密/认证；仅限专用获准隔离网络，禁止公网。
2. go build -trimpath -o /tmp/danfoss-tlx-local .；docker build -t danfoss-tlx-local:local .；目录镜像 ID/架构需使用实际构建，官方 Agent 签名安装。管理员设置 DANFOSS_ALLOWED_CIDRS 精确桥地址 /32 或 /128。SDK 管理服务身份和 per-device MQTT token，health /health:9001。
3. 填 host/port（示例 4196，依实际桥）、明确 node（hex N-S-NN，不接受广播、自身、未设定）、power_mode 初始 aggregate；若设备不支持总功率点，由管理员明确选 phase_sum；可选择 include_energy / include_phase_values；默认采样30s。
4. 只有正确源/目标/读点回应通过 CRC 后显示可绑定设备。原始 device_number 与 remote_id 为 bridge host:port+node 的 SHA256 截断；与平台 namespaced number 分离，不冒称硬件序列号。换地址/桥时重新发现解绑绑定。
## 字段
power_w：0x0246 (W) 或 0x0242/43/44 完整三相相加（显式 profile）；energy_kwh：0x0102 (Wh÷1000)；可选三相功率 W、电压 0x023c..3e (÷10 V)、电流 0x023f..41 (mA÷1000 A)。真实零可上报；缺任一选定点、超时、错误 CRC/地址/参数时拒绝整个采样。能量以 unsigned 32 位读数解释，不虚构跨 rollover 的累计。
## 边界
仅固定 TLX read command 和上述点位，bounded PPP-style HDLC CRC16、严格应答源/目标/类型/point。128-byte 帧与512-byte扫描上限，单实例一次总线读，取消/超时关闭连接、失联退避恢复、解绑停止 worker；DNS 全地址 operator allowlist，拒绝未指定/链路本地/组播；不将此能力冒称加密或生产总线认证。平台/真机状态见 docs/acceptance.md，正式镜像/市场未发布。

## 1.0.1 原版目录兼容性测试候选（非正式发布）

仅测试独立分支，不改变已审批 1.0.0 镜像或正式目录。按原版打包器要求使用 UID/GID 65534:65534，运营方必须显式填写 DANFOSS_ALLOWED_CIDRS 精确批准的设备目标 CIDR，无默认值、拒绝 /0，未配置时不启动托管插件。隔离实验台经官方 API 显式提供 fixture CIDR，非生产默认配置。Go 业务源代码不变。正式目录白名单扩展、签名与平台发布须另行验证。
