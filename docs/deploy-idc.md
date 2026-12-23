# IDC 部署 MQTT 信令与 TURN

部署模板位于 [deploy](../deploy/)，包含多阶段构建的 mqttd、coturn 和 [nginx 示例](../deploy/nginx-mqtt.conf)。先阅读 [TURN 配置](turn.md)，替换示例凭据及公网地址，并按自己的安全组开放端口。

```sh
docker compose -f deploy/docker-compose.yml up -d --build
docker compose -f deploy/docker-compose.yml logs -f
```

默认 MQTT TCP 的 1883 绑定所有接口，WebSocket 8086 只绑定本机；公网服务应配置认证、访问控制和网络限制。示例 mqttd 使用的设置不应直接视为生产安全配置。根据机器实际端口设置 `MQTT_TCP_BIND`、`MQTT_TCP_PORT`、`MQTT_WS_BIND`、`MQTT_WS_PORT`。

IDC 已有 nginx 80/443 时，把示例中的 `/mqtt` location 合并到现有 HTTPS server，并按实际证书、域名和 upstream 修改；不要重复创建冲突的 80/443 server。该 location 使用 HTTP/1.1、Upgrade 和 Connection 头以及长读写超时，浏览器填写 `wss://域名/mqtt`。网页应通过 HTTPS 提供，以便远程浏览器使用摄像头和麦克风。

WebSocket 长连接通常每条占用 nginx 的客户端和 upstream 两个连接：根据并发量设置 `events` 中的 `worker_connections` 和文件描述符限制。可选的 8883 方案在示例末尾，使用 nginx stream 的 TLS 终止后转发到仅本机可访问的 1883；检查 nginx 已安装 stream 模块并开放 TCP 8883。`nginx -t` 检查配置，再按系统方式重载 nginx。

信令地址必须从观看端和摄像头两边均可访问；信令本身不转发 WebRTC 媒体。TURN 必须额外放通 UDP/TCP 3478 和配置的 UDP 中继端口段，不能仅开放 HTTPS 443。公网服务应配置 TLS、认证及 MQTT topic 授权，并使用短期 TURN 凭据。

## 公网部署后的用法

浏览器打开 `https://<域名>/`，MQTT WebSocket 地址默认是同域 `wss://<域名>/mqtt`；在观看端或 fakecam 填写 MQTT 用户名和密码。手机 App 的 broker 填 `<域名>:1883`，并填写同一账号密码。

网页会将账号密码保存到浏览器 localStorage。实验时也可通过 `?u=用户名&P=密码` 填入；URL 参数会留在浏览器历史里，只在实验时使用。

## 国内 ECS 准备与网络配置

本模板仅供实验。公网 TCP 1883 明文传输 MQTT 凭据，示例也没有 topic ACL；静态 TURN 凭据应视为已暴露并轮换。不要将这些配置作为生产就绪方案。

Ubuntu 24.04 安装 Docker Engine 后安装 Compose 插件（软件源需提供该包）：

```sh
sudo apt-get update
sudo apt-get install docker-compose-v2
```

若 Docker Hub 在国内不可达，可在 `/etc/docker/daemon.json` 中合并可用的镜像加速器配置（下列仅为示例，服务可用性及信任关系需自行验证；不要覆盖原有设置）：

```json
{
  "registry-mirrors": [
    "https://docker.m.daocloud.io",
    "https://docker.1ms.run",
    "https://dockerproxy.net"
  ]
}
```

执行 `sudo systemctl restart docker`，并用 `docker info` 检查配置。构建镜像使用 `GOPROXY=https://goproxy.cn,direct`。

阿里云入站安全组规则示例；同时检查宿主机防火墙、监听地址和云侧路由。**在华南 3（广州）区域修改该实例实际绑定的安全组**，并尽量限制来源 IP。控制台单端口范围例如写 `1883/1883`，范围写 `49160/49200`。

| 协议 | 端口 | 用途 |
|---|---|---|
| TCP | 1883/1883 | 实验用明文 MQTT |
| UDP、TCP | 3478/3478 | STUN / TURN |
| UDP | 49160/49200 | TURN 中继端口段 |
| TCP | 80/80、443/443 | HTTP / HTTPS / WSS |
| TCP | 8883/8883、5349/5349 | 可选 MQTT TLS / TURN TLS |

云 NAT 环境的 `turnserver.conf` 配置 `external-ip=<公网IP>/<私网IP>`，可用 `hostname -I` 查询 ECS 私网地址并选取对应网卡；中继范围与安全组一致。本模板用 Linux host 网络避免桥接地址与该配置不匹配，其他正确配置的网络拓扑也可以工作。coturn 镜像以 `nobody` 运行，宿主机配置文件必须可读：目录可设 700、文件设 644；或者在 compose 的 coturn 服务设置 `user: "0:0"`。文件 600 导致容器无法读取时，启动脚本会直接退出，阻止 coturn 使用默认配置。检查启动日志、验证认证，并确保未认证请求不能分配中继。

Ubuntu 24.04 的 nginx 1.24 不支持 `http2 on;`，使用 `listen 443 ssl http2;`（IPv6 同理）。合并 `/mqtt` 片段时，若 `$connection_upgrade` 的 map 尚不存在，在 `/etc/nginx/conf.d/` 新建文件，放入以下 `http` 上下文配置，避免重复定义；之后执行 `nginx -t` 并重载：

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}
```

## 实战记录（2026-12-24，阿里云）

环境为广州 Ubuntu 24.04 ECS（公网地址与域名已脱敏），手机使用 5G，Mac 使用家庭宽带。部署 mqttd、coturn 和 nginx，设置公网/私网地址、认证与安全组后，从两端进行跨网联调。

排查时，ECS 上 `tcpdump` 收不到外部测试包，发现安全组规则未在正确区域及实例绑定的安全组生效；检查并修正规则后再测。Mac 的 FlClash TUN 曾让 `nc` 显示假阳性，应结合服务器抓包及停用或绕开代理后的测试判断。不同 STUN 映射本身不足以证明 NAT 类型。

随后 pion 报 `failed to allocate ... attribute not found`，但 `turnutils_uclient` 测试可通过。检查容器日志发现 `Cannot find config file`：配置文件权限为 600，镜像中的 `nobody` 无法读取，coturn 退回无认证默认配置。修正权限并确认认证生效后重新测试；`stale-nonce` 未在最终配置启用，但没有证据表明它是根因。

探针结果摘录（15 秒，删除地址和会话标识）：

```text
ICE 已连接         : true
统计时长           : 15.00s
视频 RTP 包数      : 482（469469 字节，约 32.1 包/秒）
分辨率（RTP 关键帧）: 540x960
视频帧数（VP8 起始包）: 256（约 17.1 帧/秒）
选中候选对 RTT     : 41.9 ms
结果               : 成功（连接成功并收到视频 RTP 包）
```

探针收到视频 RTP 包；其选中对端候选为 `prflx <TUN 地址>:49173`，信令中手机提供的 relay 端口也是 49173，Mac TUN 地址改写使探针显示「打洞直连」，该分类不能作为直连证据。另一次浏览器观看端 ICE 为 CONNECTED，手机面板报告「TURN 中继」，选中本地 `relay <TURN 公网地址>:49189`；这些记录本身不证明浏览器画面已被人工观看。观看端仅下发 STUN 时，手机使用下发列表并出现 ICE FAILED。

![手机 TURN 中继诊断（已裁去凭据）](webrtc/idc-turn-relay-phone.png)

![观看端仅下发 STUN 时 ICE FAILED](webrtc/idc-ice-failed-viewer-stun-only.png)
