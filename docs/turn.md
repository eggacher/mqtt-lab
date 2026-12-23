# coturn 部署与验证

本实验的 [turnserver.conf](../deploy/turnserver.conf) 使用长期凭据 `lab:labturnpass`，仅适合本机实验。TURN 会消耗中继带宽；上线前更换强密码，优先由业务服务器签发有时效的 TURN REST 凭据，使用 TLS 保护信令并控制访问。

## 配置和启动

修改配置中的 `realm`、`user` 和 `external-ip`。公网机器直接使用 `external-ip=公网IP`；云主机在 NAT 后面时使用 `external-ip=公网IP/私网IP`，并确保端口映射不改变中继端口号。`min-port=49160`、`max-port=49200` 必须与 compose 映射及安全组一致。`lt-cred-mech` 启用长期凭据；`no-multicast-peers` 和 `denied-peer-ip` 限制中继访问，私网互通实验需要根据网络仔细调整禁止列表。

在仓库根目录执行：

```sh
MQTT_TCP_PORT=18831 MQTT_WS_PORT=8087 docker compose -f deploy/docker-compose.yml up -d --build
docker compose -f deploy/docker-compose.yml logs -f coturn mqttd
```

IDC 防火墙和安全组需要允许 UDP/TCP 3478，以及 UDP 49160–49200；若启用 TCP 中继还须映射并放行对应 TCP 端口。Mac Docker Desktop 有额外的虚拟网络，`external-ip=127.0.0.1` 只用于本机 allocation 验证，不能作为远程设备的公网地址。实验结束后可用 `docker compose -f deploy/docker-compose.yml down` 停止本实验的服务。

## 验证

打开 [Trickle ICE](https://webrtc.github.io/samples/src/content/peerconnection/trickle-ice/)，添加 `turn:127.0.0.1:3478?transport=udp`、用户名 `lab` 和密码 `labturnpass`，开始收集并确认出现 `relay` 候选。远程验证时使用可从客户端访问的公网地址；获得 relay 表示 allocation 成功，完整通话还要验证对端可以访问该中继地址及端口。

也可以使用 coturn 的 `turnutils_uclient`，例如在可连通 TURN 服务器和测试对端的主机上执行 `turnutils_uclient -u lab -w labturnpass -p 3478 -e 对端公网IP -r 对端UDP端口 TURN公网IP`。该工具需要可达的对端 echo 服务；单纯 allocation 测试可优先使用 Trickle ICE。

## TLS / turns 与 443

为 coturn 挂载证书，配置 `cert`、`pkey` 和 `tls-listening-port`，放行并映射相应 TCP 端口，客户端填写 `turns:域名:端口?transport=tcp`。已有 nginx 占用 TCP 443 时不能让 coturn 同时绑定同一地址和端口：可使用独立公网 IP、使用 5349，或者配置支持 TLS SNI 分流的 nginx stream 入口，将不同域名分别转发到 HTTPS 和 coturn；分流时需保留 TLS 直到 coturn 并正确部署证书。UDP 443 与 TCP 443 是不同端口协议，但也要确认现有 QUIC 服务没有占用 UDP 443。
