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
| `port_status` | 执行 `show interface status`：端口状态、速率、双工 |
| `vlan_list` | 执行 `show vlan`：VLAN 与端口成员 |
| `running_config` | 执行 `show running-config`（输出可能较长且含敏感配置） |
| `show_command` | 运行单条只读命令，必须以 `show ` 或 `display ` 开头；拒绝换行、分号、`&&`、`||` 等拼接 |
| `run_commands` | 在一个 SSH 会话里按顺序执行多条 CLI 命令（每行一条）。需要写入门控 + `confirm=true`；命令原样发送，不自动保存配置 |

此外还提供：

- MCP Resource：`tplink-switch://cli-guide`（常用命令与写入注意事项）
- MCP Prompts：`audit-switch`（只读巡检）、`diagnose-port`（端口诊断，参数 `port`）
- 传输：stdio（默认）和 Streamable HTTP（`--http`）

## 安全模型

- 默认只读：只有 `TPLINK_SWITCH_ALLOW_WRITE=true` 时才允许 `run_commands`，且每次调用要 `confirm=true`。
- 只读工具只运行 `show`/`display` 命令；`show_command` 会拒绝换行、分号、`&&`、`||`、反引号等拼接。
- `run_commands` 不做命令白名单，命令原样发送（包括配置、重启、保存等），执行前请自行确认。
- 改配置后 **不会自动保存**；需要保存时按交换机实际 CLI 的保存命令执行（例如 `copy running-config startup-config` 或 `save`）。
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
| `TPLINK_SWITCH_PASSWORD` | — | 登录密码（必填） |
| `TPLINK_SWITCH_ENABLE_PASSWORD` | — | 登录后提示符是 `>` 时客户端会自动执行 `enable`；如果设备要求 enable 密码，在这里配置该密码 |
| `TPLINK_SWITCH_ENV_FILE` | — | 可选 dotenv 文件，读取 `USERNAME` / `PASSWORD` / `ENABLE_PASSWORD`；环境变量优先 |
| `TPLINK_SWITCH_TIMEOUT` | `30s` | 单条命令等待输出的超时 |
| `TPLINK_SWITCH_INSECURE_SKIP_HOST_KEY` | `true` | 跳过 SSH 主机密钥校验；设为 `false` 时用 known_hosts |
| `TPLINK_SWITCH_KNOWN_HOSTS` | `~/.ssh/known_hosts` | 校验主机密钥时的 known_hosts 路径 |
| `TPLINK_SWITCH_ALLOW_WRITE` | `false` | 写入门控；`true` 才允许 `run_commands` |

`.env` 示例（仅通过 `TPLINK_SWITCH_ENV_FILE` 指定时读取）：

```dotenv
USERNAME=admin
PASSWORD=change-me
ENABLE_PASSWORD=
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
3. 其它只读命令用 `show_command`，例如 `show lldp neighbors`、`show mac address-table`。
4. 需要改配置时，把 `TPLINK_SWITCH_ALLOW_WRITE=true` 启动服务，用 `run_commands` 逐行发送 CLI 命令并 `confirm=true`；按设备 CLI 的保存命令持久化。
5. 修改前先保存一份 `show running-config` 输出，便于人工比对或回滚。

## 开发与测试

```bash
go test ./...
go vet ./...
gofmt -l .
```

测试覆盖提示符识别、ANSI 清理、分页输出清理、只读命令校验等纯函数；已在 TL-SH5428 上手工验证 SSH 登录、自动 enable 和只读工具输出。

目录结构：

```
main.go                       入口（stdio / Streamable HTTP）
internal/switchcli/client.go  SSH 交互会话、命令执行、提示符/分页处理
internal/mcpserver/config.go  环境变量与写入门控
internal/mcpserver/server.go  工具、Resource、Prompts 注册与传输
Dockerfile / .github/workflows 容器镜像与发布
```

## 已知限制

- 仅支持 SSH CLI 传输；Telnet、Web API、SNMP 尚未实现（当前 TL-SH5428 的 SSH 22 已启用，Telnet 23 也开着）。
- 已实测型号/固件见上；提示符按 TP-LINK CLI 的 `TL-SH5428>` / `TL-SH5428#` 及同类样式识别。如果设备要求 enable 密码，请配置 `TPLINK_SWITCH_ENABLE_PASSWORD`。
- 分页输出（`---- More ----`）通过自动发送空格处理；若固件使用其它分页提示，可能需要在后续版本补充。
- `run_commands` 不做语法校验和回滚；错误配置可能导致网络中断。
- CLI 命令随固件版本变化；升级固件后请先只读验证。

## 许可

[MIT](LICENSE)
