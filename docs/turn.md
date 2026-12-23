# coturn 部署与验证

本实验的 [turnserver.conf](../deploy/turnserver.conf) 使用长期凭据 `lab:labturnpass`，仅适合本机实验。TURN 会消耗中继带宽；上线前更换强密码，优先由业务服务器签发有时效的 TURN REST 凭据，使用 TLS 保护信令并控制访问。

## 配置和启动

修改配置中的 `realm`、`user` 和 `external-ip`。公网机器直接使用 `external-ip=公网IP`；云主机在 NAT 后面时使用 `external-ip=公网IP/私网IP`，并确保端口映射不改变中继端口号。`min-port=49160`、`max-port=49200` 必须与安全组和宿主机防火墙一致。`lt-cred-mech` 启用长期凭据；`no-multicast-peers` 和 `denied-peer-ip` 限制中继访问，私网互通实验需要根据网络仔细调整禁止列表。

在仓库根目录执行：

```sh
MQTT_TCP_PORT=18831 MQTT_WS_PORT=8087 docker compose -f deploy/docker-compose.yml up -d --build
docker compose -f deploy/docker-compose.yml logs -f coturn mqttd
```

IDC 防火墙和安全组需要允许 UDP/TCP 3478，以及 UDP 49160–49200；若启用 TCP 中继还须放行对应 TCP 端口。本模板采用 Linux host 网络，直接占用宿主机端口；Docker Desktop 的虚拟网络行为不同，远程 TURN 应在 Linux ECS 验证。`external-ip=127.0.0.1` 不能作为远程设备的公网地址。实验结束后可用 `docker compose -f deploy/docker-compose.yml down` 停止本实验的服务。

## 验证

在有 Docker 和 Go 的开发机上，运行 `./deploy/test-coturn.sh` 可在无外网、无端口映射的隔离容器中验证配置不可读时退出、匿名及错误凭据被拒绝、有效凭据可分配。脚本使用临时测试凭据和配置，不连接部署服务。

打开 [Trickle ICE](https://webrtc.github.io/samples/src/content/peerconnection/trickle-ice/)，添加 `turn:<TURN服务器地址>:3478?transport=udp`，并填写当前服务器实际配置的用户名和密码，开始收集并确认出现 `relay` 候选。远程验证时使用可从客户端访问的公网地址；获得 relay 表示 allocation 成功，完整通话还要验证对端可以访问该中继地址及端口。

也可以使用 coturn 的 `turnutils_uclient`，例如在可连通 TURN 服务器和测试对端的主机上执行 `turnutils_uclient -u <实际用户名> -w <实际密码> -p 3478 -e <对端公网IP> -r <对端UDP端口> <TURN公网IP>`（请将占位符替换为实际值，注意命令行密码可能暴露在进程列表及 shell 历史中）。该工具需要可达的对端 echo 服务；单纯 allocation 测试可优先使用 Trickle ICE。

## TLS / turns 与 443

为 coturn 挂载证书，配置 `cert`、`pkey` 和 `tls-listening-port`，放行相应 TCP 端口，客户端填写 `turns:域名:端口?transport=tcp`。已有 nginx 占用 TCP 443 时不能让 coturn 同时绑定同一地址和端口：可使用独立公网 IP、使用 5349，或者配置支持 TLS SNI 分流的 nginx stream 入口，将不同域名分别转发到 HTTPS 和 coturn；分流时需保留 TLS 直到 coturn 并正确部署证书。UDP 443 与 TCP 443 是不同端口协议，但也要确认现有 QUIC 服务没有占用 UDP 443。

## 常见故障

- pion 报 `failed to allocate ... attribute not found` 时，检查服务端是否按预期配置启用了长期凭据认证；本次是 coturn 未读取配置，以无认证默认配置运行。此错误也可能有其他原因，不能单凭报错确定。
- `turnutils_uclient` 能通过但 pion 不能通过时，不要据此认定认证配置正常：检查 `docker compose -f deploy/docker-compose.yml logs coturn`，旧版可能出现 `Cannot find config`，当前启动脚本会报告配置不可读并退出；再检查挂载路径、文件可读权限和启动日志。镜像以 `nobody` 运行，文件设为 644（宿主机目录可设 700），或在 compose 中指定 `user: "0:0"`。启动后验证认证确实生效；不要让无认证的默认实例暴露公网。
