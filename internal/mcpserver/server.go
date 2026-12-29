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
}

type Backend struct {
	cli        Runner
	allowWrite bool
	host       string
}

type Server struct {
	mcp     *server.MCPServer
	backend *Backend
}

const instructions = `Manage a TP-LINK TL-SH5428 switch through its SSH CLI.
Read tools run a single show command (show system-info, show interface status, show vlan,
show running-config) and are always available. run_commands sends arbitrary CLI lines and
requires TPLINK_SWITCH_ALLOW_WRITE=true plus confirm=true. Changing commands are NOT saved
automatically: include the switch's own save command when you want to persist configuration.`

func New(cfg Config, version string) (*Server, error) {
	cli, err := switchcli.New(switchcli.Config{
		Host:                cfg.Host,
		Port:                cfg.Port,
		Username:            cfg.Username,
		Password:            cfg.Password,
		EnablePassword:      cfg.EnablePassword,
		Timeout:             cfg.Timeout,
		InsecureSkipHostKey: cfg.InsecureSkipHostKey,
		KnownHostsFile:      cfg.KnownHostsFile,
	})
	if err != nil {
		return nil, err
	}
	return newWithRunner(cli, cfg.AllowWrite, cfg.Host, version), nil
}

func newWithRunner(runner Runner, allowWrite bool, host, version string) *Server {
	s := server.NewMCPServer("tplink-switch-mcp", version,
		server.WithToolCapabilities(false),
		server.WithResourceCapabilities(false, false),
		server.WithPromptCapabilities(false),
		server.WithRecovery(),
		server.WithInstructions(instructions),
	)
	srv := &Server{mcp: s, backend: &Backend{cli: runner, allowWrite: allowWrite, host: host}}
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
		{"port_status", "Show port status table (show interface status).", "show interface status"},
		{"vlan_list", "Show VLAN table (show vlan).", "show vlan"},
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
		mcp.WithDescription("Run one or more CLI commands on the switch in a single SSH session. Requires TPLINK_SWITCH_ALLOW_WRITE=true and confirm=true. Commands are sent verbatim (one per line); CLI output is returned per command. This does not save configuration automatically."),
		mcp.WithString("commands", mcp.Required(), mcp.Description("CLI commands separated by newlines, e.g. \"configure\\ninterface gigabitEthernet 1/0/1\\ndescription uplink\\nend\".")),
		mcp.WithBoolean("confirm", mcp.DefaultBool(false), mcp.Description("Must be true to acknowledge running commands on the switch.")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if !b.allowWrite {
			return toolError(errors.New("writes are disabled; start the server with TPLINK_SWITCH_ALLOW_WRITE=true to enable run_commands"))
		}
		if !request.GetBool("confirm", false) {
			return toolError(errors.New("confirm=true is required for run_commands"))
		}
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
		outputs, err := b.cli.RunCommands(ctx, commands)
		if err != nil {
			return toolError(err)
		}
		result := make([]map[string]string, 0, len(commands))
		for i, command := range commands {
			output := ""
			if i < len(outputs) {
				output = outputs[i]
			}
			result = append(result, map[string]string{"command": command, "output": output})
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

常见可用命令：show lldp neighbors、show mac address-table、show ip interface、show interface configuration。

## 写入

run_commands 需要 TPLINK_SWITCH_ALLOW_WRITE=true 且 confirm=true；命令原样发送，不会自动保存配置。
需要保存时按交换机 CLI 的保存命令执行（常见为 copy running-config startup-config 或 save），以设备实际 CLI 为准。

## 注意

- 命令语法以 TL-SH5428 的 CLI 手册为准；不同固件版本可能不同。
- 修改端口、VLAN、STP、聚合等可能中断网络，执行前确认。
- 如果登录后是 > 用户模式且 show 失败，配置 TPLINK_SWITCH_ENABLE_PASSWORD 以便自动进入 enable 模式。`

func (s *Server) registerResources() {
	s.mcp.AddResource(mcp.NewResource("tplink-switch://cli-guide", "TL-SH5428 CLI 快速参考",
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceDescription("TL-SH5428 SSH CLI 工具的命令参考和写入注意事项。"),
	), func(_ context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{&mcp.TextResourceContents{URI: request.Params.URI, MIMEType: "text/markdown", Text: cliGuide}}, nil
	})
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
- 用 show_command 执行 show lldp neighbors 看邻居。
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
- 如有需要检查 show lldp neighbors 和 show mac address-table。
- 只读诊断，给出原因假设和验证步骤；需要修改配置时先征得用户同意。`
		return promptResult("端口诊断", text), nil
	})
}
