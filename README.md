# tplink-switch-mcp

面向 **TP-LINK TL-SH5428** 三层网管交换机的本地 [模型上下文协议](https://modelcontextprotocol.io)（MCP）服务器。
它通过交换机的 **SSH CLI** 读取系统信息、端口状态、VLAN、运行配置，并在显式开启后执行 CLI 命令。

> 相关项目：[tplink-mcp](https://github.com/Adsryen/tplink-mcp) —— 面向 TP-LINK TL-ER6220T 路由器的 MCP 服务器。

## 状态说明

项目按 TL-SH5428 的 CLI 命令（`show system-info`、`show interface status`、`show vlan`、`show running-config` 等）实现，命令语法参考 TP-LINK JetStream 系列 CLI 文档。
已在本机 TL-SH5428（硬件 2.0，固件 1.2.3 Build 20250915 Rel.61148(s)）上实测：`switch_info`、`port_status`、`vlan_list` 正常。该固件 SSH 登录后是 `TL-SH5428>` 用户模式，需要 `enable` 才能执行 `show` 命令；客户端检测到 `>` 提示符后会自动执行 `enable` 进入特权模式。

## 功能

| 工具 | 说明 |
|---|---|
| `switch_info` | 执行 `show system-info`：型号、运行时间、固件、序列号等 |
| `port_status` | 执行 `show interface status`：端口状态、速率、双工；`structured=true` 返回 JSON 行（port/status/speed/duplex/flow_control/jumbo/medium/pattern/loopback/eee） |
| `vlan_list` | 执行 `show vlan`：VLAN 与端口成员；`structured=true` 返回 JSON 行（vlan/name/status/ports） |
| `running_config` | 执行 `show running-config`（输出可能较长且含敏感配置） |
| `show_command` | 运行单条只读命令，必须以 `show ` 或 `display ` 开头；拒绝换行、分号、`&&`、`||` 等拼接 |
| `lldp_neighbors` | 按端口执行 `show lldp neighbor-information interface <port>`（TL-SH5428 的正确语法），输出该端口的 LLDP 邻居，可能很长 |
| `mac_table` | 把 `show mac address-table` 解析成 JSON 行（mac/vlan/port/type/aging），支持 `vlan`、`port`、`mac` 过滤和 `limit` |
| `interface_counters` | 把 `show interface counters` 解析成每端口计数（收发包/字节、单播/组播/广播、碰撞、对齐错误、undersize/oversize/jumbo 等），可按 `port` 过滤 |
| `config_backup` | 把 `show running-config` 保存成本地 `.cfg` 文件（默认 `~/.tplink-switch-mcp/backups`），返回路径、字节数、SHA-256；只读模式下可用 |
| `config_diff` | 把当前 `show running-config` 与本地备份 `.cfg` 做逐行对比，返回新增/删除行及行号（`max_lines` 默认 50），用于回滚前确认差异；只读 |
| `run_commands` | 在一个 SSH 会话里按顺序执行多条 CLI 命令。`dry_run=true` 只预览；真实执行需要写入门控 + `confirm=true`；reboot/reload/restart/factory-reset 和 `copy tftp/ftp/sftp/http/https/usb` 整机配置导入被无条件拒绝；reset/erase/format/upgrade/restore/delete 还要 `allow_dangerous=true`；执行前自动保存 running-config 快照 |
| `save_config` | 特权模式执行 `copy running-config startup-config`，自动应答 Y/N 确认；需要写入门控 + `confirm=true` |

此外还提供：

- MCP Resources：`tplink-switch://cli-guide`（静态命令参考）、`tplink-switch://device/info`、`tplink-switch://ports`、`tplink-switch://vlans`（实时查询交换机）
- MCP Prompts：`audit-switch`、`diagnose-port`、`vlan-audit`、`port-security-audit`、`change-plan`、`config-rollback`
- Skill：`skills/tplink-switch/SKILL.md`（DSH/agent 使用指引，同步安装到本机 DSH）
- 传输：stdio（默认）和 Streamable HTTP（`--http`）

## 安全模型

- 默认只读：只有 `TPLINK_SWITCH_ALLOW_WRITE=true` 时才允许 `run_commands`，且每次调用要 `confirm=true`。
- 只读工具只运行 `show`/`display` 命令；`show_command` 会拒绝换行、分号、`&&`、`||`、反引号等拼接。
- 目标设备是业务交换机，**不允许重启**：包含 reboot/reload/restart/factory-reset 或 `copy tftp/ftp/sftp/http/https/usb` 整机配置导入的命令会被无条件拒绝，`allow_dangerous=true` 也不放行。
- 其它破坏性命令（reset/erase/format/upgrade/restore/delete）必须额外传 `allow_dangerous=true`。执行前请先 `dry_run=true` 预览并确认。
- 不提供整机配置恢复；回滚只做运行配置内的最小范围精确撤销。
- `run_commands` 执行前会自动把 `show running-config` 保存到 `backups/auto/pre-write-*.cfg`（只保留最近 30 份，`TPLINK_SWITCH_AUTO_BACKUP=false` 可关闭）；快照失败则中止执行。
- 改配置后 **不会自动保存**；需要持久化时调用 `save_config`（执行 `copy running-config startup-config` 并自动应答 Y/N 确认）。
- 备份文件包含交换机配置（可能含密码、密钥），不要提交到 git 或外传。
- 忘记密码或账号锁定不在本工具处理范围内。
- SSH 主机密钥校验默认跳过（`TPLINK_SWITCH_INSECURE_SKIP_HOST_KEY=true`）；生产环境建议设为 `false` 并配置 `TPLINK_SWITCH_KNOWN_HOSTS`。
- HTTP 模式没有内置鉴权，只应绑定 `127.0.0.1` 或可信内网。

## 构建

要求 Go 1.25+。

```bash
go build -o tplink-switch-mcp.exe .
# 或（Linux/macOS）
go build -o tplink-switch-mcp .
```

Docker：

```bash
docker build -t tplink-switch-mcp --build-arg VERSION=dev .
docker run --rm -p 127.0.0.1:8766:8766 \
  -e TPLINK_SWITCH_HOST=192.168.30.2 \
  -e TPLINK_SWITCH_USERNAME=admin \
  -e TPLINK_SWITCH_PASSWORD=change-me \
  -e TPLINK_SWITCH_INSECURE_SKIP_HOST_KEY=true \
  tplink-switch-mcp
```

镜像默认以 `--http 0.0.0.0:8766` 启动；发布端口只绑定 `127.0.0.1`。tag 发布时 CI 把镜像推到 `ghcr.io/adsryen/tplink-switch-mcp`。

## 配置

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `TPLINK_SWITCH_HOST` | `192.168.30.2` | 交换机管理地址 |
| `TPLINK_SWITCH_PORT` | `22` | SSH 端口 |
| `TPLINK_SWITCH_USERNAME` | — | 登录用户名（必填） |
| `TPLINK_SWITCH_PASSWORD` | — | 登录密码（与私钥二选一） |
| `TPLINK_SWITCH_PRIVATE_KEY` | — | 可选：SSH 私钥文件路径（OpenSSH/PEM，RSA/ECDSA/ED25519）；配置后可用私钥认证 |
| `TPLINK_SWITCH_PRIVATE_KEY_PASSPHRASE` | — | 可选：私钥口令 |
| `TPLINK_SWITCH_ENABLE_PASSWORD` | — | 登录后提示符是 `>` 时客户端会自动执行 `enable`；如果设备要求 enable 密码，在这里配置该密码 |
| `TPLINK_SWITCH_ENV_FILE` | — | 可选 dotenv 文件，读取 `USERNAME` / `PASSWORD` / `ENABLE_PASSWORD` / `PRIVATE_KEY` / `PRIVATE_KEY_PASSPHRASE`；环境变量优先 |
| `TPLINK_SWITCH_TIMEOUT` | `30s` | 单条命令等待输出的超时 |
| `TPLINK_SWITCH_INSECURE_SKIP_HOST_KEY` | `true` | 跳过 SSH 主机密钥校验；设为 `false` 时用 known_hosts |
| `TPLINK_SWITCH_KNOWN_HOSTS` | `~/.ssh/known_hosts` | 校验主机密钥时的 known_hosts 路径 |
| `TPLINK_SWITCH_ALLOW_WRITE` | `false` | 写入门控；`true` 才允许 `run_commands` / `save_config` |
| `TPLINK_SWITCH_AUTO_BACKUP` | `true` | `run_commands` 执行前自动保存 running-config 快照 |
| `TPLINK_SWITCH_BACKUP_DIR` | `~/.tplink-switch-mcp/backups` | 本地备份目录（config_backup 默认输出和自动快照） |

`.env` 示例（仅通过 `TPLINK_SWITCH_ENV_FILE` 指定时读取）：

```dotenv
USERNAME=admin
PASSWORD=change-me
ENABLE_PASSWORD=
PRIVATE_KEY=
PRIVATE_KEY_PASSPHRASE=
```

## 运行

```bash
# 默认：stdio
tplink-switch-mcp.exe

# Streamable HTTP，MCP 端点 http://127.0.0.1:8766/mcp
tplink-switch-mcp.exe --http 127.0.0.1:8766
```

查看版本：`tplink-switch-mcp.exe --version`。

### MCP 客户端配置示例（stdio）

```json
{
  "mcpServers": {
    "tplink-switch": {
      "command": "C:\\path\\to\\tplink-switch-mcp.exe",
      "env": {
        "TPLINK_SWITCH_HOST": "192.168.30.2",
        "TPLINK_SWITCH_USERNAME": "admin",
        "TPLINK_SWITCH_PASSWORD": "change-me",
        "TPLINK_SWITCH_INSECURE_SKIP_HOST_KEY": "true",
        "TPLINK_SWITCH_ALLOW_WRITE": "false"
      }
    }
  }
}
```

更多示例见 [examples/mcp.json](examples/mcp.json)。

## 使用流程

1. 确认交换机已启用 SSH（当前设备 22 端口已开放），`TPLINK_SWITCH_USERNAME` / `PASSWORD` 可以登录本地用户账号。
2. `switch_info`、`port_status`、`vlan_list` 验证只读输出。
3. 其它只读查询：`mac_table`、`interface_counters`、`lldp_neighbors`（按端口），或用 `show_command` 执行单条 `show` 命令（如 `show mac address-table`）；`port_status` / `vlan_list` 传 `structured=true` 可得 JSON。
4. 修改前用 `config_backup` 导出 running-config（或依赖 `run_commands` 前的自动快照）。
5. 需要改配置时，把 `TPLINK_SWITCH_ALLOW_WRITE=true` 启动服务：先用 `run_commands` 的 `dry_run=true` 预览命令计划，确认后 `confirm=true` 执行；计划里只能有运行配置的增量修改，不能包含重启或整机导入命令；其它破坏性命令还需 `allow_dangerous=true`。
6. 执行后验证状态，再调用 `save_config(confirm=true)` 持久化（`copy running-config startup-config`）；需要回滚对照时用 `config_diff(backup_path=...)`。

## 开发与测试

```bash
go test ./...
go vet ./...
gofmt -l .
```

测试覆盖提示符/确认提示识别、ANSI 清理、分页输出清理、只读命令校验、MAC 表/接口计数/端口状态/VLAN 解析、配置 diff、run_commands 的 dry-run/危险命令/自动快照/save_config 逻辑；已在 TL-SH5428 上实测只读工具、结构化输出、config_backup、config_diff、`run_commands` 写前快照和 `save_config`。

目录结构：

```
main.go                       入口（stdio / Streamable HTTP）
internal/switchcli/client.go  SSH 交互会话、命令执行、提示符/分页处理
internal/mcpserver/config.go  环境变量与写入门控
internal/mcpserver/server.go  工具、Resource、Prompts 注册与传输
internal/mcpserver/ops.go     备份、写前快照、run_commands 门控、save_config
internal/mcpserver/stats.go   MAC 表与接口计数解析
internal/mcpserver/ports.go   端口状态与 VLAN 解析
internal/mcpserver/diff.go    running-config 与备份的逐行对比
Dockerfile / .github/workflows 容器镜像与发布
skills/tplink-switch/SKILL.md DSH/agent 技能说明
```

## 已知限制

- 仅支持 SSH CLI 传输；Telnet、Web API、SNMP 尚未实现（当前 TL-SH5428 的 SSH 22 已启用，Telnet 23 也开着）。
- 已实测型号/固件见上；提示符按 TP-LINK CLI 的 `TL-SH5428>` / `TL-SH5428#` 及同类样式识别。如果设备要求 enable 密码，请配置 `TPLINK_SWITCH_ENABLE_PASSWORD`。
- 分页输出（`---- More ----`）通过自动发送空格处理；若固件使用其它分页提示，可能需要在后续版本补充。
- `run_commands` 不做语法校验；错误配置可能导致网络中断。配置回滚只按 `config_diff` 的差异做运行配置内的精确撤销，未提供、也不会提供重启或整机恢复能力。
- `show lldp neighbors` 在本机固件报参数错误；已验证的邻居命令是按端口的 `show lldp neighbor-information interface <port>`（见 `lldp_neighbors` 工具）。
- CLI 命令随固件版本变化；升级固件后请先只读验证。

## 许可

[MIT](LICENSE)
