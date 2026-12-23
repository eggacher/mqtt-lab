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
