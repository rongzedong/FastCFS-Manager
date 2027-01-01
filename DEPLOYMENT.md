# FastCFS Manager 部署与接入指南

本文说明如何在一台管理机上运行 FastCFS Manager，并通过 SSH 管理两台或多台已部署 FastCFS 的服务器。Manager 是单实例 Go 服务，不需要在每个 FastCFS 节点上安装 Agent。

## 1. 部署前准备

### 管理机

- Linux 管理机（或其他能运行 Go 和 OpenSSH 的系统），安装 Go 1.22+ 和 OpenSSH 客户端。
- 管理机能够通过网络访问所有 FastCFS 节点的 SSH 端口（默认 TCP 22）。
- 创建专用操作系统账号运行 Manager；为其配置 SSH 私钥、`~/.ssh/config`（如需）和 `known_hosts`。
- 节点主机密钥应通过可信渠道核验后再登记到 `known_hosts`。Manager 使用 `StrictHostKeyChecking=yes`，不会自动接受未知主机密钥。

### FastCFS 节点

- FastCFS 对应服务已安装，并由预期的 systemd unit 管理。
- SSH 操作账号能免密登录节点，并能非交互执行 Manager 使用的 `sudo -n` 命令。配置同步会写入 `/etc/fastcfs/`、执行 `sha256sum`；启停服务会调用 `systemctl`。
- 上线前在测试节点验证发行包中的 unit 名称、配置目录权限及 sudo 行为。不要为了方便给不可信用户访问 Manager；同步配置所需的提权命令能力较高。

## 2. 启动 Manager

从仓库根目录构建并运行：

```sh
go build -o fastcfs-manager ./cmd/fastcfs-manager
```

默认监听 `127.0.0.1:8080`，仅本机可访问，数据文件默认为 `./data/manager.json`。远程管理时，应设置强随机 Bearer Token（至少 32 字节）、使用持久化数据路径，并将服务放在 TLS 反向代理后面：

```sh
export FCFS_MANAGER_LISTEN=127.0.0.1:8080
export FCFS_MANAGER_TOKEN='<至少32字节的随机令牌>'
export FCFS_MANAGER_DATA=/var/lib/fastcfs-manager/state.json
./fastcfs-manager
```

将反向代理配置为转发到 `127.0.0.1:8080`，并限制可访问的网络或用户。若确实要让 Manager 直接监听非回环地址，例如 `0.0.0.0:8080`，必须配置 `FCFS_MANAGER_TOKEN`；生产环境仍应通过 TLS 代理访问，并用防火墙限制来源。`/api/health` 不需要 Token，其余 API 需要 `Authorization: Bearer <token>`。

打开反向代理的 HTTPS 地址即可访问内嵌 Web 控制台。页面的 API Token 输入框使用与 `FCFS_MANAGER_TOKEN` 相同的值。当前版本是单实例 JSON 文件存储，配置数据可能含敏感参数；限制状态文件访问、定期备份，并避免多个 Manager 实例同时写同一数据文件。仓库没有附带 systemd 服务文件或自动安装脚本，部署时可由现有进程管理工具负责拉起和监控进程。

## 3. 登记集群和节点

在 Web 控制台“登记集群”中填写 JSON。`host` 是节点 IP 或主机名，`user` 是 SSH 用户，`port` 省略时默认为 22；`modules` 只填写该节点实际部署的 FastCFS 模块。

```json
{
  "id": "prod",
  "name": "生产集群",
  "nodes": [
    {
      "id": "node1",
      "host": "10.0.0.1",
      "user": "ops",
      "port": 22,
      "modules": ["fdir", "fstore"]
    },
    {
      "id": "node2",
      "host": "10.0.0.2",
      "user": "ops",
      "port": 22,
      "modules": ["fdir", "fstore"]
    }
  ]
}
```

示例地址和模块需要替换为实际值。支持的模块、systemd unit 和配置目录如下：

| 模块 | systemd unit | 配置目录 | 允许同步的配置文件 |
|---|---|---|---|
| `fdir` | `fastdir` | `/etc/fastcfs/fdir` | `client.conf`、`cluster.conf`、`server.conf`、`storage.conf`、`dbstore.conf` |
| `fstore` | `faststore` | `/etc/fastcfs/fstore` | `client.conf`、`cluster.conf`、`server.conf`、`storage.conf`、`dbstore.conf` |
| `auth` | `fastauth` | `/etc/fastcfs/auth` | `auth.conf`、`client.conf`、`cluster.conf`、`server.conf`、`session.conf` |
| `vote` | `fastvote` | `/etc/fastcfs/vote` | `client.conf`、`cluster.conf`、`server.conf` |
| `fuseclient` | `fastcfs` | `/etc/fastcfs/fcfs` | `fuse.conf` |

以上是 Manager 内置的固定映射。首次部署时请先核对节点上的实际目录、服务 unit 和发行包约定。

## 4. 配置、同步和服务操作

建议按以下顺序操作：

1. 对集群执行“状态”查询，确认 SSH 连通以及服务状态符合预期。
2. 在配置 JSON 中保存配置 bundle。每次保存都会生成一个新版本；共享配置放在 `files` 中，需要节点差异时可用 `node_files` 按节点覆盖同名配置。
3. 选择模块执行“同步配置”。Manager 将配置写入对应节点的 `/etc/fastcfs/<配置目录>/`，并通过 SHA-256 校验写入结果。
4. **同步配置不会自动重启服务。** 检查配置无误后，再对相应模块显式执行重启；“启动”“停止”“重启”均通过上述固定 systemd unit 执行。
5. 在任务结果中查看每个节点的执行状态。状态查询是按需触发的，不是后台持续轮询或告警。

节点覆盖配置优先于同名共享配置。配置只允许同步表格列出的文件，不包括认证密钥文件。恢复历史配置版本会创建一个新的期望配置版本，不会自动同步或重启服务。

## 5. 常见连接检查

在管理机上以运行 Manager 的同一账号逐台验证 SSH 和 sudo；以下命令中的账号、主机和 unit 应替换为真实值：

```sh
ssh -o BatchMode=yes -o StrictHostKeyChecking=yes ops@10.0.0.1 'hostname'
ssh -o BatchMode=yes -o StrictHostKeyChecking=yes ops@10.0.0.1 'sudo -n systemctl is-active fastdir'
```

如 SSH 失败，检查网络、防火墙、私钥权限和 `known_hosts`；如返回 `sudo: a password is required`，需调整节点上的非交互权限配置。不要关闭主机密钥校验来绕过连接问题。

## 6. 版本边界

当前版本使用单实例 JSON 状态文件，不提供高可用、多租户、细粒度 RBAC、密钥管理、配置漂移对比、持续健康轮询或自动告警。建议先在测试集群验证流程，再用于受控网络中的生产运维。