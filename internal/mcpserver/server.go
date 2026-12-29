// Package mcpserver exposes a TP-LINK TL-SH5428 switch CLI over MCP.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Adsryen/tplink-switch-mcp/internal/switchcli"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Runner is the CLI surface the MCP tools depend on.
type Runner interface {
	Run(ctx context.Context, command string) (string, error)
	RunCommands(ctx context.Context, commands []string) ([]string, error)
	SaveConfig(ctx context.Context) (string, error)
}

type Backend struct {
	cli               Runner
	allowWrite        bool
	host              string
	autoBackupEnabled bool
	backupDir         string
}

type Server struct {
	mcp     *server.MCPServer
	backend *Backend
}

const instructions = `Manage a TP-LINK TL-SH5428 switch (production device, no restart allowed) through its SSH CLI.
Read tools run a single show command (show system-info, show interface status, show vlan,
show running-config) and are always available. run_commands sends arbitrary CLI lines and
requires TPLINK_SWITCH_ALLOW_WRITE=true plus confirm=true. Reboot/reload/factory-reset and
file-based config import commands (copy tftp/usb/...) are always refused. Changes are never
saved automatically: call save_config (copy running-config startup-config) to persist.`

func New(cfg Config, version string) (*Server, error) {
	cli, err := switchcli.New(switchcli.Config{
		Host:                 cfg.Host,
		Port:                 cfg.Port,
		Username:             cfg.Username,
		Password:             cfg.Password,
		EnablePassword:       cfg.EnablePassword,
		PrivateKeyPath:       cfg.PrivateKeyPath,
		PrivateKeyPassphrase: cfg.PrivateKeyPassphrase,
		Timeout:              cfg.Timeout,
		InsecureSkipHostKey:  cfg.InsecureSkipHostKey,
		KnownHostsFile:       cfg.KnownHostsFile,
	})
	if err != nil {
		return nil, err
	}
	return newWithRunner(cli, cfg, version), nil
}

func newWithRunner(runner Runner, cfg Config, version string) *Server {
	s := server.NewMCPServer("tplink-switch-mcp", version,
		server.WithToolCapabilities(false),
		server.WithResourceCapabilities(false, false),
		server.WithPromptCapabilities(false),
		server.WithRecovery(),
		server.WithInstructions(instructions),
	)
	srv := &Server{mcp: s, backend: &Backend{
		cli:               runner,
		allowWrite:        cfg.AllowWrite,
		host:              cfg.Host,
		autoBackupEnabled: cfg.AutoBackup,
		backupDir:         cfg.BackupDir,
	}}
	srv.registerTools()
	srv.registerResources()
	srv.registerPrompts()
	return srv
}

func (s *Server) ServeStdio() error {
	return server.ServeStdio(s.mcp)
}

func (s *Server) ServeHTTP(ctx context.Context, addr string) error {
	streamable := server.NewStreamableHTTPServer(s.mcp, server.WithEndpointPath("/mcp"))
	mux := http.NewServeMux()
	mux.Handle("/mcp", streamable)
	httpSrv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		return nil
	}
}

func toolText(text string) (*mcp.CallToolResult, error) {
	return mcp.NewToolResultText(text), nil
}

func toolError(err error) (*mcp.CallToolResult, error) {
	return mcp.NewToolResultText("Error: " + err.Error()), nil
}

func toolJSON(value any) (*mcp.CallToolResult, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return toolError(err)
	}
	return mcp.NewToolResultText(string(data)), nil
}

func validShowCommand(command string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return errors.New("command is required")
	}
	if len(command) > 500 {
		return errors.New("command is too long (max 500 characters)")
	}
	if strings.ContainsAny(command, "\r\n;`") || strings.Contains(command, "&&") || strings.Contains(command, "||") {
		return errors.New("only a single read-only command is allowed")
	}
	lower := strings.ToLower(command)
	if !strings.HasPrefix(lower, "show ") && !strings.HasPrefix(lower, "display ") {
		return errors.New("only show/display commands are allowed; use run_commands for other commands")
	}
	return nil
}

func (s *Server) registerTools() {
	b := s.backend

	simple := []struct {
		name        string
		description string
		command     string
	}{
		{"switch_info", "Show switch system information (show system-info): model, uptime, firmware, serial, etc.", "show system-info"},
		{"running_config", "Show the running configuration (show running-config). May be long and contains sensitive settings.", "show running-config"},
	}
	for _, item := range simple {
		command := item.command
		s.mcp.AddTool(mcp.NewTool(item.name,
			mcp.WithDescription(item.description+" Read-only."),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithIdempotentHintAnnotation(true),
		), func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			output, err := b.cli.Run(ctx, command)
			if err != nil {
				return toolError(err)
			}
			return toolText(output)
		})
	}

	s.mcp.AddTool(mcp.NewTool("port_status",
		mcp.WithDescription("Show port status table (show interface status). With structured=true returns JSON rows (port, status, speed, duplex, flow_control, jumbo, medium, pattern, loopback, eee). Read-only."),
		mcp.WithBoolean("structured", mcp.DefaultBool(false), mcp.Description("Return parsed JSON rows instead of raw text.")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		output, err := b.cli.Run(ctx, "show interface status")
		if err != nil {
			return toolError(err)
		}
		if !request.GetBool("structured", false) {
			return toolText(output)
		}
		rows := parsePortStatus(output)
		return toolJSON(map[string]any{"command": "show interface status", "returned": len(rows), "rows": rows})
	})

	s.mcp.AddTool(mcp.NewTool("vlan_list",
		mcp.WithDescription("Show VLAN table (show vlan). With structured=true returns JSON rows (vlan, name, status, ports). Read-only."),
		mcp.WithBoolean("structured", mcp.DefaultBool(false), mcp.Description("Return parsed JSON rows instead of raw text.")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		output, err := b.cli.Run(ctx, "show vlan")
		if err != nil {
			return toolError(err)
		}
		if !request.GetBool("structured", false) {
			return toolText(output)
		}
		rows := parseVLANList(output)
		return toolJSON(map[string]any{"command": "show vlan", "returned": len(rows), "rows": rows})
	})

	s.mcp.AddTool(mcp.NewTool("show_command",
		mcp.WithDescription("Run one read-only CLI command. The command must start with 'show ' or 'display '; newlines, semicolons and command chaining are rejected. Read-only."),
		mcp.WithString("command", mcp.Required(), mcp.Description("A single show/display command, e.g. \"show lldp neighbors\".")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		command, err := request.RequireString("command")
		if err != nil {
			return toolError(err)
		}
		if err := validShowCommand(command); err != nil {
			return toolError(err)
		}
		output, err := b.cli.Run(ctx, strings.TrimSpace(command))
		if err != nil {
			return toolError(err)
		}
		return toolText(output)
	})

	s.mcp.AddTool(mcp.NewTool("run_commands",
		mcp.WithDescription("Run one or more CLI commands on the switch in a single SSH session. dry_run=true previews the parsed commands without sending anything. A real run requires TPLINK_SWITCH_ALLOW_WRITE=true and confirm=true. Reboot/reload/restart/factory-reset and file-transfer config import (copy tftp/ftp/sftp/http/https/usb) are always refused because this is a production device that must not restart; allow_dangerous does not unlock them. reset/erase/format/upgrade/restore/delete still need allow_dangerous=true. A running-config snapshot is saved locally before execution (TPLINK_SWITCH_AUTO_BACKUP). Configuration is NOT saved automatically; call save_config."),
		mcp.WithString("commands", mcp.Required(), mcp.Description("CLI commands separated by newlines, e.g. \"configure\\ninterface gigabitEthernet 1/0/1\\ndescription uplink\\nend\".")),
		mcp.WithBoolean("dry_run", mcp.DefaultBool(false), mcp.Description("When true only returns the parsed command plan; nothing is sent.")),
		mcp.WithBoolean("confirm", mcp.DefaultBool(false), mcp.Description("Must be true to acknowledge running commands on the switch.")),
		mcp.WithBoolean("allow_dangerous", mcp.DefaultBool(false), mcp.Description("Must be true to allow reset/erase/format/upgrade/restore/delete commands. It never unlocks reboot/reload/restart/factory-reset or config-file imports.")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		raw, err := request.RequireString("commands")
		if err != nil {
			return toolError(err)
		}
		var commands []string
		for _, line := range strings.Split(raw, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				commands = append(commands, line)
			}
		}
		if len(commands) == 0 {
			return toolError(errors.New("commands is empty"))
		}
		result, err := b.RunCommands(ctx, commands, request.GetBool("dry_run", false), request.GetBool("confirm", false), request.GetBool("allow_dangerous", false))
		if err != nil {
			return toolError(err)
		}
		return toolJSON(result)
	})

	s.mcp.AddTool(mcp.NewTool("save_config",
		mcp.WithDescription("Persist the switch running configuration with 'copy running-config startup-config' in privileged mode, answering its Y/N confirmation prompt. Requires TPLINK_SWITCH_ALLOW_WRITE=true and confirm=true."),
		mcp.WithBoolean("confirm", mcp.DefaultBool(false), mcp.Description("Must be true to acknowledge saving the switch configuration.")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if !request.GetBool("confirm", false) {
			return toolError(errors.New("confirm=true is required for save_config"))
		}
		result, err := b.SaveConfig(ctx)
		if err != nil {
			return toolError(err)
		}
		return toolJSON(result)
	})

	s.mcp.AddTool(mcp.NewTool("config_backup",
		mcp.WithDescription("Save the switch running configuration (show running-config) to a local .cfg file and return path, bytes, and SHA-256. Works in read-only mode. Default directory: ~/.tplink-switch-mcp/backups (override with TPLINK_SWITCH_BACKUP_DIR)."),
		mcp.WithString("output_path", mcp.Description("Optional local destination file path.")),
		mcp.WithBoolean("overwrite", mcp.DefaultBool(false), mcp.Description("Replace output_path when it already exists (default false).")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		result, err := b.ConfigBackup(ctx, request.GetString("output_path", ""), request.GetBool("overwrite", false))
		if err != nil {
			return toolError(err)
		}
		return toolJSON(result)
	})

	s.mcp.AddTool(mcp.NewTool("mac_table",
		mcp.WithDescription("Read show mac address-table, parse it, and return structured JSON rows (mac, vlan, port, type, aging). Supports vlan/port/mac filters and a limit. Read-only."),
		mcp.WithString("vlan", mcp.Description("Optional VLAN ID filter, e.g. 20.")),
		mcp.WithString("port", mcp.Description("Optional exact port filter, e.g. Gi1/0/1.")),
		mcp.WithString("mac", mcp.Description("Optional MAC substring filter, case-insensitive.")),
		mcp.WithNumber("limit", mcp.DefaultNumber(100), mcp.Min(1), mcp.Max(500), mcp.Description("Maximum rows to return (default 100, max 500).")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		result, err := b.MACAddressTable(ctx, request.GetString("vlan", ""), request.GetString("port", ""), request.GetString("mac", ""), request.GetInt("limit", 100))
		if err != nil {
			return toolError(err)
		}
		return toolJSON(result)
	})

	s.mcp.AddTool(mcp.NewTool("interface_counters",
		mcp.WithDescription("Read show interface counters and return parsed per-port numeric counters (tx/rx packets/bytes/unicast/multicast/broadcast, collisions, alignment, undersize, oversize, jumbo). Optional port filter. Read-only."),
		mcp.WithString("port", mcp.Description("Optional exact port filter, e.g. Gi1/0/1 or Te1/0/25.")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		result, err := b.InterfaceCounters(ctx, request.GetString("port", ""))
		if err != nil {
			return toolError(err)
		}
		return toolJSON(result)
	})

	s.mcp.AddTool(mcp.NewTool("lldp_neighbors",
		mcp.WithDescription("Show LLDP neighbor information for one interface: runs 'show lldp neighbor-information interface <port>' (TL-SH5428 syntax). Read-only; output can be long when many neighbors are learned on the port."),
		mcp.WithString("port", mcp.Required(), mcp.Description("CLI interface name, e.g. gigabitEthernet 1/0/1 or tenGigabitEthernet 1/0/25.")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		port := strings.TrimSpace(request.GetString("port", ""))
		if port == "" {
			return toolError(errors.New("port is required"))
		}
		for _, ch := range port {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.ContainsRune(" /.-_", ch)) {
				return toolError(errors.New("port contains unsupported characters"))
			}
		}
		output, err := b.cli.Run(ctx, "show lldp neighbor-information interface "+port)
		if err != nil {
			return toolError(err)
		}
		return toolText(output)
	})

	s.mcp.AddTool(mcp.NewTool("config_diff",
		mcp.WithDescription("Compare the current running configuration (show running-config) with a local backup .cfg file. Returns added lines (current only) and removed lines (backup only) with line numbers. Read-only."),
		mcp.WithString("backup_path", mcp.Required(), mcp.Description("Local backup file path, e.g. a file written by config_backup.")),
		mcp.WithNumber("max_lines", mcp.DefaultNumber(50), mcp.Min(1), mcp.Max(200), mcp.Description("Maximum added/removed lines to return for each side (default 50, max 200).")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		backupPath, err := request.RequireString("backup_path")
		if err != nil {
			return toolError(err)
		}
		result, err := b.ConfigDiff(ctx, backupPath, request.GetInt("max_lines", 50))
		if err != nil {
			return toolError(err)
		}
		return toolJSON(result)
	})
}

const cliGuide = `# TL-SH5428 CLI 快速参考

这是给 TP-LINK TL-SH5428（三层网管交换机）用的 SSH CLI 工具集，命令通过 SSH 交互会话发送。

## 常用只读命令（可直接用对应工具）

- show system-info        → switch_info
- show interface status   → port_status
- show vlan               → vlan_list
- show running-config     → running_config
- 其它 show 命令           → show_command（必须以 show 或 display 开头）

本机实测可用：show mac address-table（或用 mac_table 工具）、show interface counters（或用 interface_counters 工具）、show lldp（全局状态）、show lldp neighbor-information interface <port>（或用 lldp_neighbors 工具，按端口查询）。show lldp neighbors 在 TL-SH5428 固件 1.2.3 上报参数错误。

## 写入

本设备是业务交换机，禁止重启。run_commands 会无条件拦截 reboot/reload/restart/factory-reset，以及 copy tftp/ftp/sftp/http/https/usb 这类整机配置导入命令，allow_dangerous 也不放行。其它破坏性命令（reset/erase/format/upgrade/restore/delete）需要 allow_dangerous=true。

run_commands 支持 dry_run=true 先预览；真正执行需要 TPLINK_SWITCH_ALLOW_WRITE=true 且 confirm=true。执行前会自动把 show running-config 保存到本地（TPLINK_SWITCH_AUTO_BACKUP 默认开启）；不会自动保存配置，需调用 save_config（copy running-config startup-config，会自动应答 Y/N 确认）。

不支持整机配置恢复。回滚只在运行配置里做最小范围的精确撤销（对照 config_diff 的差异行，用 CLI 把单项改回原值），不重启、不导入 startup-config。

## 注意

- 命令语法以 TL-SH5428 的 CLI 手册为准；不同固件版本可能不同。
- 修改端口、VLAN、STP、聚合等可能中断网络，执行前确认；变更要能增量完成，不依赖重启。
- 登录后是 > 用户模式时客户端会自动执行 enable；如果设备要求 enable 密码，配置 TPLINK_SWITCH_ENABLE_PASSWORD。`

func (s *Server) registerResources() {
	s.mcp.AddResource(mcp.NewResource("tplink-switch://cli-guide", "TL-SH5428 CLI 快速参考",
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceDescription("TL-SH5428 SSH CLI 工具的命令参考和写入注意事项。"),
	), func(_ context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{&mcp.TextResourceContents{URI: request.Params.URI, MIMEType: "text/markdown", Text: cliGuide}}, nil
	})

	for _, item := range []struct {
		uri     string
		name    string
		desc    string
		command string
	}{
		{"tplink-switch://device/info", "设备信息", "实时 show system-info 输出（每次读取时查询交换机）。", "show system-info"},
		{"tplink-switch://ports", "端口状态", "实时 show interface status 输出（每次读取时查询交换机）。", "show interface status"},
		{"tplink-switch://vlans", "VLAN 表", "实时 show vlan 输出（每次读取时查询交换机）。", "show vlan"},
	} {
		item := item
		s.mcp.AddResource(mcp.NewResource(item.uri, item.name,
			mcp.WithMIMEType("text/plain"),
			mcp.WithResourceDescription(item.desc),
		), func(ctx context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
			output, err := s.backend.cli.Run(ctx, item.command)
			if err != nil {
				return nil, err
			}
			return []mcp.ResourceContents{&mcp.TextResourceContents{URI: request.Params.URI, MIMEType: "text/plain", Text: output}}, nil
		})
	}
}

func promptResult(description, text string) *mcp.GetPromptResult {
	return mcp.NewGetPromptResult(description, []mcp.PromptMessage{
		mcp.NewPromptMessage(mcp.RoleUser, mcp.NewTextContent(text)),
	})
}

func (s *Server) registerPrompts() {
	s.mcp.AddPrompt(mcp.NewPrompt("audit-switch",
		mcp.WithPromptDescription("只读检查交换机系统信息、端口状态、VLAN 和 LLDP 邻居，汇总异常项。"),
	), func(_ context.Context, _ mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		text := `请对这台 TP-LINK TL-SH5428 交换机做一次只读巡检：
- 用 switch_info 看型号、固件、运行时间。
- 用 port_status 看端口 up/down、速率、双工，找出异常端口。
- 用 vlan_list 看 VLAN 和端口成员。
- 用 show_command 试 show lldp 看 LLDP 全局状态（TL-SH5428 1.2.3 上 show lldp neighbors 报参数错误，邻居命令按本机帮助确认）。
- 汇总：离线端口、速率协商异常、VLAN 异常、拓扑异常；不要修改配置。`
		return promptResult("交换机巡检", text), nil
	})

	s.mcp.AddPrompt(mcp.NewPrompt("diagnose-port",
		mcp.WithPromptDescription("诊断某个交换机端口的状态和配置。"),
		mcp.WithArgument("port", mcp.RequiredArgument(), mcp.ArgumentDescription("端口名，例如 gigabitEthernet 1/0/1 或 1/0/1。")),
	), func(_ context.Context, request mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		port := request.Params.Arguments["port"]
		text := `诊断 TL-SH5428 的端口 ` + port + `：
- 用 port_status 看该端口当前状态。
- 用 show_command 执行 show interface configuration 或对应端口信息命令看配置。
- 如有需要检查 mac_table（show mac address-table）和 interface_counters；LLDP 用 show lldp 或本机支持的邻居命令。
- 只读诊断，给出原因假设和验证步骤；需要修改配置时先征得用户同意。`
		return promptResult("端口诊断", text), nil
	})

	s.mcp.AddPrompt(mcp.NewPrompt("vlan-audit",
		mcp.WithPromptDescription("只读审计 VLAN 划分和端口成员，标出可能的异常。"),
	), func(_ context.Context, _ mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		text := `请对这台 TL-SH5428 做 VLAN 只读审计：
- 用 vlan_list 和 port_status 对比每个 VLAN 的成员端口与端口状态。
- 用 show_command 执行 show vlan 或本机支持的 VLAN 详情命令。
- 标出没有成员的 VLAN、成员很少的 VLAN、把未连接端口划入业务 VLAN、上行/互联端口 VLAN 配置不一致等可疑点。
- 只读，不改配置。`
		return promptResult("VLAN 审计", text), nil
	})

	s.mcp.AddPrompt(mcp.NewPrompt("port-security-audit",
		mcp.WithPromptDescription("只读检查端口安全相关配置和异常流量计数。"),
	), func(_ context.Context, _ mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		text := `请对这台 TL-SH5428 做端口与接入安全巡检：
- 用 port_status 看端口 up/down；用 interface_counters 看错包、碰撞、巨帧等异常计数。
- 用 mac_table 看 MAC 地址分布，找同一 MAC 在多个端口出现、某个端口有大量 MAC 等异常。
- 如需看端口安全/风暴抑制/ACL 配置，用 show_command 和 running_config（输出可能很长，按需筛选）。
- 只读，不改配置。`
		return promptResult("端口安全巡检", text), nil
	})

	s.mcp.AddPrompt(mcp.NewPrompt("change-plan",
		mcp.WithPromptDescription("把一次交换机配置变更做成可审阅的 CLI 计划，先 dry-run 再执行。"),
		mcp.WithArgument("change", mcp.RequiredArgument(), mcp.ArgumentDescription("要做的变更，例如“把 Gi1/0/5 的描述改成 uplink-2”。")),
	), func(_ context.Context, request mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		change := request.Params.Arguments["change"]
		text := `交换机的变更需求：` + change + `
- 先读当前状态（port_status / vlan_list / running_config / show_command），确认目标对象和 CLI 语法。
- 列出完整的 CLI 命令计划，并注明每条命令的作用和可能影响。
- 这台是业务设备，禁止任何重启类操作（reboot/reload/restart/factory-reset/upgrade）和整机配置导入；计划必须只包含运行配置里的增量修改，MCP 会无条件拦截重启类命令。
- 用 run_commands 配 dry_run=true 预览命令计划给用户确认（不发送）。
- 用户同意后再 confirm=true 执行（需要 TPLINK_SWITCH_ALLOW_WRITE=true）；执行前确认已有 config_backup 或自动快照。
- 执行后用只读工具验证，必要时再调用 save_config；save_config 需要 confirm=true。`
		return promptResult("配置变更计划", text), nil
	})

	s.mcp.AddPrompt(mcp.NewPrompt("config-rollback",
		mcp.WithPromptDescription("用运行配置备份做最小范围的精确撤销；不重启、不做整机恢复。"),
		mcp.WithArgument("backup_path", mcp.ArgumentDescription("本地 running-config 备份路径（可选）。")),
	), func(_ context.Context, request mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		backupPath := request.Params.Arguments["backup_path"]
		if backupPath == "" {
			backupPath = "（未指定；先查看 ~/.tplink-switch-mcp/backups）"
		}
		text := `撤销 TL-SH5428 的配置变更，参考备份：` + backupPath + `
- 这台是业务交换机，不允许重启：本流程只做运行配置里的精确撤销，不做整机恢复、不导入 startup-config、不执行 reboot/reload/factory-reset。
- 先用 config_diff 对比当前 running-config 和备份，列出 added/removed 行。
- 按差异设计最小范围的 CLI 撤销命令（把端口描述/VLAN/ACL/路由等单项改回备份里的值），先用 run_commands 的 dry_run=true 给用户确认。
- 用户确认后 confirm=true 执行；执行前会自动快照，执行后用 config_diff 复验差异是否清零，再按需 save_config(confirm=true)。
- 如果差异无法通过运行配置里的增量命令撤销，或需要重启/整机替换才能恢复，停下来把差异清单和原因交给用户人工处理。`
		return promptResult("配置回滚", text), nil
	})
}
