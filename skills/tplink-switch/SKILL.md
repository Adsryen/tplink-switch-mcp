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

- 默认只读；写需要服务端 `TPLINK_SWITCH_ALLOW_WRITE=true`。
- `run_commands`：先用 `dry_run=true` 预览；真实执行需要 `confirm=true`；含 reboot/reload/reset/erase/format/upgrade/restore/factory-reset/delete 的命令还需要 `allow_dangerous=true`。
- `run_commands` 执行前会自动把 running-config 另存到 `backups/auto/pre-write-*.cfg`；快照失败会中止执行。
- 改完运行配置不会自动持久化，需要 `save_config(confirm=true)`（执行 `copy running-config startup-config`，会自动应答 Y/N 确认）。
- 整机恢复工具目前没有；回退时先用 `config_diff` 和备份文本确认差异，再人工/CLI 回退，或按手册用 TFTP 导入 startup-config（会重启，先征得用户同意）。

## 登录与 CLI 注意

- SSH 登录后是 `TL-SH5428>` 用户模式，客户端会自动执行 `enable` 进入 `TL-SH5428#`；如果设备要求 enable 密码，需要 `TPLINK_SWITCH_ENABLE_PASSWORD`。
- 支持密码或私钥认证（`TPLINK_SWITCH_PRIVATE_KEY` / 可选口令）。
- 命令语法以 TL-SH5428 1.2.3 实测和本机 `?` 帮助为准。
- `show interface counters` 输出很大，优先用 `interface_counters` 工具（可按端口过滤）。
- 未支持：Telnet/SNMP/Web API、多交换机、整机恢复。

## 常见流程

- **巡检**：`switch_info` → `port_status(structured=true)` → `vlan_list(structured=true)` → `mac_table` → `interface_counters`。
- **改配置**：`config_backup` → 读当前状态 → 设计 CLI 命令 → `run_commands(dry_run=true)` → 用户确认 → `run_commands(confirm=true)` → 只读验证 → `save_config(confirm=true)`。
- **回滚前对照**：`config_diff(backup_path="...")`，按新增/删除行决定精确撤销。
