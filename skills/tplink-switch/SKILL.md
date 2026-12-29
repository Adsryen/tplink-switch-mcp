---
name: tplink-switch
description: "Use when working with a TP-LINK TL-SH5428 switch through the local tplink-switch MCP server: read CLI state, parse MAC/counter tables, dry-run CLI changes, backup configuration and save it safely."
---

# tplink-switch 使用指引

配合 DSH 里的 `tplink-switch` MCP（SSH CLI，目标 TL-SH5428，固件 1.2.3 Build 20250915）。

## 工具与只读查询

- `switch_info` → `show system-info`
- `port_status` → `show interface status`
- `vlan_list` → `show vlan`
- `running_config` → `show running-config`（可能很长且含敏感信息）
- `show_command`：单条只读 `show`/`display` 命令；不要用 `show lldp neighbors`（本机报参数错误），LLDP 邻居用 `lldp_neighbors` 工具或 `show lldp neighbor-information interface <port>`
- `mac_table`：结构化 MAC 表，支持 vlan/port/mac 过滤
- `interface_counters`：结构化端口计数（错包、碰撞、包字节数）
- `lldp_neighbors`：按端口查 LLDP 邻居

## 写操作与安全

- 默认只读；写需要服务端 `TPLINK_SWITCH_ALLOW_WRITE=true`。
- `run_commands`：先用 `dry_run=true` 预览；真实执行需要 `confirm=true`；含 reboot/reload/reset/erase/format/upgrade/restore/factory-reset/delete 的命令还需要 `allow_dangerous=true`。
- `run_commands` 执行前会自动把 running-config 另存到本地 `backups/auto/pre-write-*.cfg`；快照失败会中止执行。
- 改完运行配置不会自动持久化，需要 `save_config(confirm=true)`（执行 `copy running-config startup-config`，工具会自动应答 Y/N 确认）。
- `config_backup` 可以导出 running-config 到本地备份目录（`~/.tplink-switch-mcp/backups` 或 `TPLINK_SWITCH_BACKUP_DIR`）。
- 整机恢复工具目前没有；回退时用备份文本人工/CLI 回退，或按手册用 TFTP 导入 startup-config（会重启，先征得用户同意）。

## 登录与 CLI 注意

- SSH 登录后是 `TL-SH5428>` 用户模式，客户端会自动执行 `enable` 进入 `TL-SH5428#`；如果设备要求 enable 密码，需要 `TPLINK_SWITCH_ENABLE_PASSWORD`。
- 命令语法以 TL-SH5428 1.2.3 实测和本机 `?` 帮助为准。
- `show lldp` 是全局状态；邻居要用 `show lldp neighbor-information interface <port>`，输出可能很长。
- `show interface counters` 输出很大，优先用 `interface_counters` 工具（可按端口过滤）。
- 未支持：Telnet/SNMP/Web API、多交换机、整机恢复。

## 常见流程

- **巡检**：`switch_info` → `port_status` → `vlan_list` → `mac_table` → `interface_counters`，汇总离线端口、错包、VLAN 异常。
- **改配置**：`config_backup` → 读当前状态 → 设计 CLI 命令 → `run_commands(dry_run=true)` → 用户确认 → `run_commands(confirm=true)` → 只读验证 → `save_config(confirm=true)`。
- **查 MAC**：`mac_table(vlan="20")` 或 `port="Gi1/0/1"`。
