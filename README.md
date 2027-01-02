# FastCFS Manager

FastCFS 集群集中配置与运维管理平台。首版以单个 Go 服务提供内嵌 Web 控制台和 JSON REST API，集中登记集群、节点、期望配置版本，并通过 SSH 执行状态查询、配置同步和服务启停。


## 运行效果

<img width="1920" height="1080" alt="Screenshot 2027-01-02 16-41-01" src="https://github.com/user-attachments/assets/64b0094e-c4c8-4088-8784-b12266df1840" />
<img width="1920" height="1080" alt="Screenshot 2027-01-02 20-13-33" src="https://github.com/user-attachments/assets/57b2e086-f3cb-4ea6-acd2-b342c8113157" />



## 部署与接入

生产集群的引导、Manager 部署、SSH 与 sudo 准备、集群登记及配置同步步骤见 [DEPLOYMENT.md](DEPLOYMENT.md)。Manager 管理已部署或已完成引导的 FastCFS 集群，不负责下载安装包、生成集群配置或创建存储。

## 首版能力

- 集群与节点登记，记录节点地址、SSH 用户/端口及部署模块。
- 配置版本管理：保存、查询历史版本、将历史版本恢复为一个新的当前版本。
- 可从 `node1` 和集群节点读取现有白名单配置；一致的文件作为共享配置，差异作为节点覆盖，供复核后保存。
- 通过 SSH 分发配置到所选模块的全部节点，并在远端校验 SHA-256。
- 异步执行状态查询、启动、停止、重启和配置同步；保存每个节点的执行结果。
- 每个集群同一时刻只允许一个管理任务；进程重启后未完成任务会标记为 `interrupted`。
- 支持 `fdir`、`fstore`、`auth`、`vote`、`fuseclient`。同步文件采用白名单，只允许已知 `.conf` 文件，不包含认证密钥文件。

配置保存、配置同步和服务重启是独立操作。同步配置不会自动重启服务，避免产生意外停机。状态由操作员按需查询，首版不做后台轮询或自动告警。

## 启动

需要 Go 1.22+ 和 OpenSSH 客户端：

```sh
go run ./cmd/fastcfs-manager
```

打开 <http://127.0.0.1:8080>。默认只监听本机回环地址。要允许远程访问，必须配置足够强的 Bearer Token，并在前面部署 TLS 反向代理：

```sh
FCFS_MANAGER_LISTEN=0.0.0.0:8080 \
FCFS_MANAGER_TOKEN='替换为随机长令牌' \
FCFS_MANAGER_DATA=/var/lib/fastcfs-manager/state.json \
go run ./cmd/fastcfs-manager
```

运行服务的账户需要通过 OpenSSH 免密访问所有节点，`known_hosts` 中应预先登记可信主机密钥；启动、停止、重启和写入 FastCFS 配置需要免密 sudo。不要关闭 SSH 主机密钥校验。默认数据文件为 `./data/manager.json`，创建时权限为仅所有者可读写。配置内容可能包含敏感参数，请限制数据文件的访问并做好备份。

## 节点通信

管理服务通过本机 `ssh` 命令调用节点，不在平台保存 SSH 密码或私钥；SSH 使用运行账户的密钥、`~/.ssh/config` 和 `known_hosts`。节点配置里的 `host`、`user`、`port` 应与该账户的 SSH 配置匹配。服务启停使用固定 systemd unit 映射：

| 模块 | unit |
|---|---|
| `fdir` | `fastdir` |
| `fstore` | `faststore` |
| `auth` | `fastauth` |
| `vote` | `fastvote` |
| `fuseclient` | `fastcfs` |

首次部署请先在测试集群验证发行包中的 unit 名称及 sudo 权限。

## REST API

配置 `FCFS_MANAGER_TOKEN` 后，除 `/api/health` 外所有 API 都需要请求头 `Authorization: Bearer <token>`。

登记集群：

```sh
curl -X POST http://127.0.0.1:8080/api/clusters \
  -H 'Content-Type: application/json' \
  -d '{"id":"prod","name":"生产集群","nodes":[{"id":"node1","host":"10.0.0.11","user":"ops","modules":["fdir","fstore","auth","vote","fuseclient"]}]}'
```

保存配置 bundle（每次 PUT 都创建一个新版本）：

```sh
curl -X PUT http://127.0.0.1:8080/api/clusters/prod/config \
  -H 'Content-Type: application/json' \
  -d '{"files":{"fdir":{"cluster.conf":"[server-1]\nhost = 10.0.0.11\n"},"fuseclient":{"fuse.conf":"mountpoint = /opt/fastcfs/fuse\n"}}}'
```

`files` 是模块级共享配置，`node_files` 可按节点 ID 覆盖同名文件；不在节点模块列表中的配置会被拒绝。例如：

```json
{
  "files": {"fdir": {"cluster.conf": "...", "server.conf": "shared defaults"}},
  "node_files": {"node1": {"fdir": {"server.conf": "node1-specific settings"}}}
}
```

节点覆盖优先于共享配置。完整的共享配置及节点覆盖会作为一个 revision 保存。

控制台“从 node1 导入当前配置”会读取 `node1` 和其它节点现有的白名单配置，并将结果填入编辑框；读取不会创建版本或更改节点。请复核导入结果后再点击“保存新配置版本”。完全一致的配置文件放入 `files`，不同节点的内容放入对应的 `node_files`，从而避免把节点专属配置错误地覆盖到其它节点。读取要求所有已登记节点可通过 SSH 访问；节点上不存在的可选配置文件会跳过。

提交状态查询、配置同步或服务操作；创建后返回 operation ID，可通过 API 查看进度及节点结果：

```sh
curl -X POST http://127.0.0.1:8080/api/clusters/prod/operations \
  -H 'Content-Type: application/json' \
  -d '{"action":"status"}'

curl -X POST http://127.0.0.1:8080/api/clusters/prod/operations \
  -H 'Content-Type: application/json' \
  -d '{"action":"sync-config","module":"fdir"}'

curl http://127.0.0.1:8080/api/clusters/prod/operations
```

支持的操作：`status`、`start`、`stop`、`restart`、`sync-config`。除 `status` 外都要求指定 `module`；状态查询默认检查集群中已登记的全部模块。请求可带 `node_ids` 限定节点。其它端点包括：

- `GET /api/clusters`、`GET|PUT|DELETE /api/clusters/{id}`
- `GET|PUT /api/clusters/{id}/config`
- `GET /api/clusters/{id}/config/versions`
- `GET /api/clusters/{id}/config?version=1`
- `POST /api/clusters/{id}/config/versions/{version}/restore`
- `GET /api/clusters/{id}/operations`、`GET /api/operations/{id}`

## 当前边界

配置 revision 是集群级共享 bundle，可通过 `node_files` 对具体节点覆写。历史版本恢复会创建新的期望配置版本，不会自动部署到节点。状态需要操作员主动查询，JSON 状态文件也只支持单实例写入。首版未实现配置漂移对比、持续健康轮询、密钥管理、细粒度 RBAC、多租户、HA 部署或专用节点 Agent；当前设计适合受控网络中的单实例运维入口，应先在测试集群验证。
