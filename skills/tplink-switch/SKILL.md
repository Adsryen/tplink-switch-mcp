# tplink-switch 使用指引

配合 DSH 里的 `tplink-switch` MCP（SSH CLI，目标 TL-SH5428，固件 1.2.3 Build 20250915）。

## 工具与只读查询

- `switch_info` → `show system-info`
- `port_status` → `show interface status`；`structured=true` 返回 JSON（port/status/speed/duplex/...）
- `vlan_list` → `show vlan`；`structured=true` 返回 JSON（vlan/name/status/ports）
- `running_config` → `show running-config`（可能很长且含敏感信息）
- `show_command`：单条只读 `show`/`display` 命令；本机 LLDP 邻居命令是 `show lldp neighbor-information interface <port>`（`show lldp neighbors` 报参数错误）
- `mac_table`：结构化 MAC 表（vlan/port/mac 过滤）
- `interface_counters`：结构化端口计数（错包、碰撞、包字节数）
- `lldp_neighbors`：按端口查 LLDP 邻居
- `config_backup`：导出 running-config 到本地 `.cfg`（默认 `~/.tplink-switch-mcp/backups`）
- `config_diff`：对比当前 running-config 与本地备份，返回 added/removed 行

## 写操作与安全

- 这台是**业务交换机，不允许重启**：只做运行配置内的增量修改，不设计任何需要重启才能生效的变更。
- 默认只读；写需要服务端 `TPLINK_SWITCH_ALLOW_WRITE=true`。
- `run_commands`：先用 `dry_run=true` 预览；真实执行需要 `confirm=true`；含 reboot/reload/restart/factory-reset 或 `copy tftp/ftp/sftp/http/https/usb` 整机导入的命令会被无条件拒绝（`allow_dangerous` 也不放行）；其它破坏性命令（reset/erase/format/upgrade/restore/delete）需 `allow_dangerous=true`。
- `run_commands` 执行前会自动把 running-config 另存到 `backups/auto/pre-write-*.cfg`；快照失败会中止执行。
- 改完运行配置不会自动持久化，需要 `save_config(confirm=true)`（执行 `copy running-config startup-config`，会自动应答 Y/N 确认）。
- 不提供整机恢复，也不走 TFTP/startup-config 导入或重启：回滚只用 `config_diff` 找出差异，再在运行配置里逐项精确撤销；无法增量撤销的差异列给用户人工处理。

## 登录与 CLI 注意

- SSH 登录后是 `TL-SH5428>` 用户模式，客户端会自动执行 `enable` 进入 `TL-SH5428#`；如果设备要求 enable 密码，需要 `TPLINK_SWITCH_ENABLE_PASSWORD`。
- 支持密码或私钥认证（`TPLINK_SWITCH_PRIVATE_KEY` / 可选口令）。
- 命令语法以 TL-SH5428 1.2.3 实测和本机 `?` 帮助为准。
- `show interface counters` 输出很大，优先用 `interface_counters` 工具（可按端口过滤）。
- 未支持：Telnet/SNMP/Web API、多交换机、整机恢复。

## 常见流程

- **巡检**：`switch_info` → `port_status(structured=true)` → `vlan_list(structured=true)` → `mac_table` → `interface_counters`。
- **改配置**：`config_backup` → 读当前状态 → 设计 CLI 命令 → `run_commands(dry_run=true)` → 用户确认 → `run_commands(confirm=true)` → 只读验证 → `save_config(confirm=true)`。
- **回滚**：`config_backup` → `config_diff(backup_path="...")` → 按 added/removed 行设计精确撤销命令 → `run_commands(dry_run=true)` → 用户确认 → `run_commands(confirm=true)` → `config_diff` 复验 → 按需 `save_config`。
