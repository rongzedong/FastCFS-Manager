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

### 初次部署与职责边界

FastCFS 官方提供的集群引导工具可用于生成配置和部署集群，但它们不是 Manager 的内置功能：

- `fcfs_conf.sh` 根据 `vote_ips`、`auth_ips`、`fdir_ips` 和 `fstore_group_N` 等参数生成集群配置。
- `fcfs.sh` 可通过 SSH 安装、卸载、升级、降级、分发配置，并启动、停止或重启集群服务。
- 上游的 `helloWorld.sh` 是面向 CentOS 8 单节点的快速体验脚本，不适合生产集群部署。
- Manager 不负责下载安装包、创建磁盘分区、编排集群配置或安装系统依赖；它只管理已存在或已完成引导的集群。

推荐顺序：先在独立工作站生成并复核集群配置、完成节点部署，再由 Manager 负责集中登记、配置版本、同步和日常启停：

```text
工作站：生成 fcfs_conf.settings
  -> fcfs_conf.sh create
工作站：准备 fcfs.settings 和 conf/
  -> fcfs.sh setup
节点：复核 systemd unit、配置目录和 sudo
  -> 在 Manager 中登记集群并保存配置
  -> Manager 同步配置并显式重启服务
```

## 2. 使用官方工具引导集群

以下流程适用于生产集群的初次部署或多节点扩容；具体参数应以所使用的 FastCFS 发行包及[官方运维工具说明](https://github.com/rongzedong/FastCFS/blob/master/docs/fcfs-ops-tool-zh_CN.md)为准。官方的[单节点快速体验说明](https://github.com/rongzedong/FastCFS/blob/master/docs/Easy-install-detail-zh_CN.md)仅适用于 CentOS 8 示例，不应用于生产集群部署。运维文档列出的脚本下载地址使用 HTTP；下载的脚本会在节点上执行安装和管理操作，使用前应通过可信渠道核验来源和内容。

### 2.1 创建集群配置

每个集群应使用独立工作目录；`fcfs_conf.settings`、生成的 `conf/`、`fcfs.settings` 都应位于同一目录，因为 `fcfs.sh` 会从当前工作目录读取后两者。先创建并进入工作目录：

```sh
mkdir -p fastcfs-ops
cd fastcfs-ops
```

可用 `fcfs_conf.settings` 预设节点和分组：

```ini
fastcfs_version=V5.5.6
vote_ips=10.0.1.11,10.0.1.12,10.0.1.13
auth_ips=10.0.1.11,10.0.1.12,10.0.1.13
fdir_ips=10.0.1.11,10.0.1.12,10.0.1.13
fstore_group_count=2
fstore_group_1=10.0.1.11,10.0.1.12,10.0.1.13
fstore_group_2=10.0.2.14,10.0.2.15,10.0.2.16
data_group_count=256
```

在该目录执行配置生成工具：

```sh
fcfs_conf.sh create
```

`fcfs_conf.sh` 会在当前工作目录直接生成 `conf/` 及其模块配置子目录。逐项复核生成的 IP、存储分组、端口和认证参数。不要假设配置对每个节点完全相同；节点差异应交给 Manager 的 `node_files` 覆盖。

### 2.2 配置 SSH 和安装集群

继续在上一步的 `fastcfs-ops` 工作目录中准备 `fcfs.settings`。该文件至少包含要安装的版本和 FUSE 客户端节点：

```ini
fastcfs_version=V5.5.6
fuseclient_ips=10.0.1.14
```

为工作站生成专用密钥，并将公钥部署到每个节点的 SSH 操作账号：

```sh
mkdir -p ~/.ssh && chmod 700 ~/.ssh
ssh-keygen -t rsa -C cfs -f ~/.ssh/cfs-ssh-key
ssh-copy-id -i ~/.ssh/cfs-ssh-key.pub ops@10.0.1.11
```

将以下配置加入工作站运行 `fcfs.sh` 的账号的 `~/.ssh/config`，并为每个节点配置一段；这里 `Host` 应与集群配置中使用的节点 IP 或主机名一致：

```sshconfig
Host 10.0.1.11
    HostName 10.0.1.11
    User ops
    Port 22
    PubkeyAuthentication yes
    IdentityFile ~/.ssh/cfs-ssh-key
```

节点上的 SSH 操作账号必须能够以 root 或免密 sudo 执行远程安装和服务管理命令。Manager 运行账号也需要自己的 SSH 私钥及 `known_hosts`；若 Manager 与工作站不是同一个账号或主机，应分别配置，不能依赖工作站的 SSH 设置。

配置和主机连通性复核完成后，可执行：

```sh
fcfs.sh setup
```

注意：当前上游 `fcfs.sh` 源码中的 SSH 命令使用 `StrictHostKeyChecking=no`，不会严格验证节点主机密钥；这与本项目 Manager 使用的 `StrictHostKeyChecking=yes` 不同。生产环境使用前应检查所获取的脚本，并在可信网络中操作。

也可按模块或节点限制操作：

```sh
fcfs.sh setup fdir
fcfs.sh setup fdir 10.0.1.11
fcfs.sh status
fcfs.sh tail fdir 10.0.1.11 -n 100
```

首次安装前应确认发行包支持节点的操作系统及版本。官方运维文档列出的支持范围包括 CentOS 7/8+、Red Hat 8+、Rocky Linux 8+、Anolis 7+、AlmaLinux 7+、Fedora 20+、Oracle Linux 8+、Amazon Linux、Alibaba Cloud Linux、BigCloud 21+、openEuler 20+、Kylin V10+、UOS 20+、Debian 10+ 和 Ubuntu 18.04+；生产环境仍应以实际节点执行验证为准。

`fcfs.sh` 不对集群配置做推断，只负责分发工作目录中的配置。因此，集群初始化应先由配置生成或人工复核完成，再交给分发和启动流程。

### 2.3 升级、降级和卸载

升级时先修改 `fcfs.settings` 的 `fastcfs_version`，再执行：

```sh
fcfs.sh install
```

降级前应先移除现有软件并修改版本号，再重新安装：

```sh
fcfs.sh remove
# 将 fcfs.settings 中的 fastcfs_version 改为目标旧版本
fcfs.sh install
```

卸载可使用：

```sh
fcfs.sh remove
```

升级、降级和卸载会影响现有集群；生产操作应先备份配置和数据并在维护窗口执行。

## 3. 启动 Manager

### 3.1 获取源码并安装

当前仓库没有提供预编译 Release 安装包；GitHub 的 ZIP 下载是源码，需要在管理机上使用 Go 1.22+ 编译。以下示例把源码放在 `/opt/fastcfs-manager`，把可执行文件安装到 `/usr/local/bin`，并将运行数据单独保存在 `/var/lib/fastcfs-manager`。`main` 分支 ZIP 会随分支更新；生产部署建议改用经过审核的 tag 或 commit 对应的 archive URL。

```sh
cd /tmp
curl -fL https://github.com/rongzedong/FastCFS-Manager/archive/refs/heads/main.zip -o FastCFS-Manager-main.zip
unzip -q FastCFS-Manager-main.zip
sudo install -d /opt/fastcfs-manager
sudo cp -a FastCFS-Manager-main/. /opt/fastcfs-manager/
cd /opt/fastcfs-manager
sudo go build -o /usr/local/bin/fastcfs-manager ./cmd/fastcfs-manager
```

也可以用 Git 获取源码，再在仓库根目录执行相同的 `go build`：

```sh
git clone https://github.com/rongzedong/FastCFS-Manager.git /opt/fastcfs-manager
cd /opt/fastcfs-manager
go build -o fastcfs-manager ./cmd/fastcfs-manager
```

若使用后一种方式，运行时可直接执行 `/opt/fastcfs-manager/fastcfs-manager`，或将二进制复制到 `/usr/local/bin`。编译后可检查程序是否可执行：

```sh
/usr/local/bin/fastcfs-manager --help
```

当前程序没有命令行参数，启动后会监听配置的地址；如不支持 `--help`，可用 `go version` 和 `test -x /usr/local/bin/fastcfs-manager` 分别确认 Go 版本及二进制文件。

### 3.2 使用 systemd 启动

生产部署建议以专用低权限系统账号运行服务。以下示例适用于使用 systemd 的 Linux 管理机；如果已有进程管理工具，也可由其管理同一个二进制。确保运行账号能读取自己的 SSH 私钥和已核验的 `known_hosts`，并具有访问状态文件目录的权限：

```sh
sudo useradd --system --create-home --home-dir /var/lib/fastcfs-manager --shell /usr/sbin/nologin fastcfs-manager
sudo install -d -o fastcfs-manager -g fastcfs-manager -m 700 /var/lib/fastcfs-manager/.ssh
sudo install -d -o root -g fastcfs-manager -m 750 /etc/fastcfs-manager
```

将专用 SSH 私钥和通过可信渠道核验的节点主机密钥放入 `/var/lib/fastcfs-manager/.ssh/`，并确保它们归 `fastcfs-manager` 所有，私钥权限为 `600`、目录权限为 `700`。不要直接使用未经核验的 `ssh-keyscan` 输出作为可信主机密钥。

创建 `/etc/fastcfs-manager/manager.env`，设置强随机 Token（例如用 `openssl rand -hex 32` 生成 64 个十六进制字符）：

```ini
FCFS_MANAGER_LISTEN=127.0.0.1:8080
FCFS_MANAGER_TOKEN=替换为随机生成的长令牌
FCFS_MANAGER_DATA=/var/lib/fastcfs-manager/state.json
```

保护这个包含访问令牌的文件：

```sh
sudo chown root:fastcfs-manager /etc/fastcfs-manager/manager.env
sudo chmod 640 /etc/fastcfs-manager/manager.env
```

创建 `/etc/systemd/system/fastcfs-manager.service`：

```ini
[Unit]
Description=FastCFS Manager
After=network.target

[Service]
Type=simple
User=fastcfs-manager
Group=fastcfs-manager
WorkingDirectory=/var/lib/fastcfs-manager
EnvironmentFile=/etc/fastcfs-manager/manager.env
ExecStart=/usr/local/bin/fastcfs-manager
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

加载并启动服务，查看运行状态和日志：

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now fastcfs-manager
sudo systemctl status fastcfs-manager
sudo journalctl -u fastcfs-manager -f
```

默认只监听 `127.0.0.1:8080`。生产环境应通过 TLS 反向代理对外提供 HTTPS，并限制可访问的网络或用户；不要把未加 TLS 保护的服务端口直接暴露到公网。若需让服务直接监听非回环地址，必须配置至少 32 字节的 `FCFS_MANAGER_TOKEN`，并通过防火墙限制来源。反向代理的上游地址应为 `http://127.0.0.1:8080`。

### 3.3 前台试运行

开发或临时试运行时，也可从仓库根目录构建并运行：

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

### 3.4 登录控制台

在运行 Manager 的管理机上可访问 `http://127.0.0.1:8080`；远程部署则访问 TLS 反向代理配置的 HTTPS 地址。页面内嵌 Web 控制台，不需要另外安装前端或创建用户名/密码账号。若配置了 `FCFS_MANAGER_TOKEN`，在页面的 **API Token** 输入框填写与服务环境变量完全相同的令牌并点击“保存”，控制台会将其保存在当前浏览器的本地存储中，并用它调用 API。忘记或需要轮换令牌时，修改服务端 `FCFS_MANAGER_TOKEN` 并重启服务，再在浏览器中更新令牌。当前版本使用 Bearer Token 认证，不提供多用户账号或细粒度角色权限；不要把控制台开放给不可信用户。

## 4. 登记集群和节点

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

以上是 Manager 内置的固定映射。首次接入时必须先核对节点上的实际目录、服务 unit 和发行包约定；如果安装结果与这些映射不一致，应先调整发行包、节点或项目中的映射及白名单，不应绕过校验直接同步。

当前上游 `fcfs_conf.sh` 的模板文件清单中，`fdir` 默认生成 `client.conf`、`cluster.conf`、`server.conf` 和 `dbstore.conf`，不包括 `storage.conf`。Manager 的白名单允许同步 `fdir/storage.conf`，但这不代表配置生成器会默认创建该文件；是否需要它应按实际 FastCFS 版本确认。

## 5. 配置、同步和服务操作

建议按以下顺序操作：

1. 对集群执行“状态”查询，确认 SSH 连通以及服务状态符合预期。
2. 在配置 JSON 中保存配置 bundle。每次保存都会生成一个新版本；共享配置放在 `files` 中，需要节点差异时可用 `node_files` 按节点覆盖同名配置。
3. 选择模块执行“同步配置”。Manager 将配置写入对应节点的 `/etc/fastcfs/<配置目录>/`，并通过 SHA-256 校验写入结果。
4. **同步配置不会自动重启服务。** 检查配置无误后，再对相应模块显式执行重启；“启动”“停止”“重启”均通过上述固定 systemd unit 执行。
5. 在任务结果中查看每个节点的执行状态。状态查询是按需触发的，不是后台持续轮询或告警。

节点覆盖配置优先于同名共享配置。配置只允许同步表格列出的文件，不包括认证密钥文件。恢复历史配置版本会创建一个新的期望配置版本，不会自动同步或重启服务。

## 6. 常见连接检查

在管理机上以运行 Manager 的同一账号逐台验证 SSH 和 sudo；以下命令中的账号、主机和 unit 应替换为真实值：

```sh
ssh -o BatchMode=yes -o StrictHostKeyChecking=yes ops@10.0.0.1 'hostname'
ssh -o BatchMode=yes -o StrictHostKeyChecking=yes ops@10.0.0.1 'sudo -n systemctl is-active fastdir'
```

如 SSH 失败，检查网络、防火墙、私钥权限和 `known_hosts`；如返回 `sudo: a password is required`，需调整节点上的非交互权限配置。不要关闭主机密钥校验来绕过连接问题。

## 7. 版本边界

当前版本使用单实例 JSON 状态文件，不提供高可用、多租户、细粒度 RBAC、密钥管理、配置漂移对比、持续健康轮询或自动告警。建议先在测试集群验证流程，再用于受控网络中的生产运维。
