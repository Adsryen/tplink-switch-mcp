// Package switchcli runs CLI commands on a TP-LINK managed switch over SSH.
package switchcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type Config struct {
	Host                 string
	Port                 int
	Username             string
	Password             string
	EnablePassword       string
	PrivateKeyPath       string
	PrivateKeyPassphrase string
	Timeout              time.Duration
	InsecureSkipHostKey  bool
	KnownHostsFile       string
}

func (c Config) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

type Client struct {
	cfg       Config
	sshConfig *ssh.ClientConfig
}

func New(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.Host) == "" {
		return nil, errors.New("switch host is required")
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return nil, errors.New("switch port must be between 1 and 65535")
	}
	if cfg.Username == "" {
		return nil, errors.New("switch username is required")
	}
	if cfg.Password == "" && cfg.PrivateKeyPath == "" {
		return nil, errors.New("switch password or private key is required")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	var hostKeyCallback ssh.HostKeyCallback
	if cfg.InsecureSkipHostKey {
		hostKeyCallback = ssh.InsecureIgnoreHostKey()
	} else {
		path := cfg.KnownHostsFile
		if path == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, errors.New("cannot locate known_hosts; set TPLINK_SWITCH_KNOWN_HOSTS or TPLINK_SWITCH_INSECURE_SKIP_HOST_KEY=true")
			}
			path = filepath.Join(home, ".ssh", "known_hosts")
		}
		callback, err := knownhosts.New(path)
		if err != nil {
			return nil, fmt.Errorf("cannot load known_hosts %s: %w", path, err)
		}
		hostKeyCallback = callback
	}
	var authMethods []ssh.AuthMethod
	if cfg.Password != "" {
		password := cfg.Password
		authMethods = append(authMethods,
			ssh.Password(password),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = password
				}
				return answers, nil
			}),
		)
	}
	if cfg.PrivateKeyPath != "" {
		keyData, err := os.ReadFile(cfg.PrivateKeyPath)
		if err != nil {
			return nil, fmt.Errorf("cannot read private key: %w", err)
		}
		var signer ssh.Signer
		if cfg.PrivateKeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyData, []byte(cfg.PrivateKeyPassphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyData)
		}
		if err != nil {
			return nil, fmt.Errorf("cannot parse private key: %w", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}
	sshConfig := &ssh.ClientConfig{
		User:            cfg.Username,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         cfg.Timeout,
	}
	return &Client{cfg: cfg, sshConfig: sshConfig}, nil
}

func (c *Client) Host() string { return c.cfg.Host }

var (
	ansiRe      = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[()][A-Za-z0-9]|\x1b[=>]`)
	promptRe    = regexp.MustCompile(`^[A-Za-z0-9_.\-/]+(\([A-Za-z0-9_.\-]+\))?[>#]$`)
	pagerRe     = regexp.MustCompile(`(?i)----\s*more\s*----|--more--|press any key to continue`)
	passwordRe  = regexp.MustCompile(`(?i)password:\s*$`)
	confirmRe   = regexp.MustCompile(`(?i)(\[y/n\]|\(y/n\)|\[yes/no\]|\(yes/no\))\s*:?\s*$`)
	maxReadSize = 8 << 20
)

func cleanTerminal(raw string) string {
	s := strings.ReplaceAll(raw, "\r", "")
	return ansiRe.ReplaceAllString(s, "")
}

func lastLine(clean string) string {
	lines := strings.Split(strings.TrimRight(clean, "\r\n \t"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if text := strings.TrimSpace(lines[i]); text != "" {
			return text
		}
	}
	return ""
}

func isPrompt(clean string) bool {
	return promptRe.MatchString(lastLine(clean))
}

func isPromptOrPassword(clean string) bool {
	if isPrompt(clean) {
		return true
	}
	return passwordRe.MatchString(lastLine(clean))
}

func isConfirmPrompt(clean string) bool {
	return confirmRe.MatchString(lastLine(clean))
}

type shell struct {
	stdin io.Writer
	out   <-chan []byte
	cfg   Config
}

func (s *shell) readUntil(ctx context.Context, match func(string) bool) (string, error) {
	timer := time.NewTimer(s.cfg.Timeout)
	defer timer.Stop()
	var raw strings.Builder
	paged := 0
	for {
		select {
		case chunk, ok := <-s.out:
			if !ok {
				return cleanTerminal(raw.String()), errors.New("ssh session closed while reading output")
			}
			raw.Write(chunk)
			if raw.Len() > maxReadSize {
				return cleanTerminal(raw.String()), errors.New("switch output exceeds 8 MiB")
			}
			clean := cleanTerminal(raw.String())
			if matches := pagerRe.FindAllStringIndex(clean, -1); len(matches) > paged {
				_, _ = io.WriteString(s.stdin, " ")
				paged = len(matches)
			}
			if match(clean) {
				return clean, nil
			}
		case <-timer.C:
			return cleanTerminal(raw.String()), fmt.Errorf("timed out after %s waiting for switch output", s.cfg.Timeout)
		case <-ctx.Done():
			return cleanTerminal(raw.String()), ctx.Err()
		}
	}
}

// Run opens an SSH shell, enters privileged mode when an enable password is
// configured, runs one command, and returns its cleaned output.
func (c *Client) Run(ctx context.Context, command string) (string, error) {
	var output string
	err := c.withShell(ctx, func(sh *shell) error {
		var err error
		output, err = runOne(ctx, sh, command)
		return err
	})
	return output, err
}

// RunCommands opens one SSH shell and runs the commands in order. It does not
// interpret CLI errors; callers get each command's raw output.
func (c *Client) RunCommands(ctx context.Context, commands []string) ([]string, error) {
	outputs := make([]string, 0, len(commands))
	err := c.withShell(ctx, func(sh *shell) error {
		for _, command := range commands {
			output, err := runOne(ctx, sh, command)
			if err != nil {
				return err
			}
			outputs = append(outputs, output)
		}
		return nil
	})
	return outputs, err
}

func runOne(ctx context.Context, sh *shell, command string) (string, error) {
	if _, err := io.WriteString(sh.stdin, command+"\n"); err != nil {
		return "", errors.New("failed to send command to switch")
	}
	raw, err := sh.readUntil(ctx, isPrompt)
	if err != nil {
		return "", err
	}
	return cleanCommandOutput(raw, command), nil
}

func runConfirmable(ctx context.Context, sh *shell, command, answer string) (string, error) {
	if _, err := io.WriteString(sh.stdin, command+"\n"); err != nil {
		return "", errors.New("failed to send command to switch")
	}
	var combined strings.Builder
	for attempt := 0; attempt < 3; attempt++ {
		part, err := sh.readUntil(ctx, func(clean string) bool {
			return isPrompt(clean) || isConfirmPrompt(clean)
		})
		combined.WriteString(part)
		if err != nil {
			return cleanCommandOutput(combined.String(), command), err
		}
		if isPrompt(part) {
			return cleanCommandOutput(combined.String(), command), nil
		}
		if isConfirmPrompt(part) {
			if _, err := io.WriteString(sh.stdin, answer+"\n"); err != nil {
				return "", errors.New("failed to answer switch confirmation prompt")
			}
		}
	}
	return cleanCommandOutput(combined.String(), command), errors.New("switch asked for confirmation too many times")
}

// SaveConfig persists the running configuration with the switch's privileged
// CLI command and answers its Y/N confirmation prompt when one appears.
func (c *Client) SaveConfig(ctx context.Context) (string, error) {
	var output string
	err := c.withShell(ctx, func(sh *shell) error {
		var err error
		output, err = runConfirmable(ctx, sh, "copy running-config startup-config", "y")
		return err
	})
	return output, err
}

func (c *Client) withShell(ctx context.Context, fn func(*shell) error) error {
	conn, err := ssh.Dial("tcp", c.cfg.Address(), c.sshConfig)
	if err != nil {
		return fmt.Errorf("ssh connection to switch failed: %w", err)
	}
	defer conn.Close()
	session, err := conn.NewSession()
	if err != nil {
		return errors.New("switch refused a new ssh session")
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		return errors.New("cannot open ssh stdin")
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return errors.New("cannot open ssh stdout")
	}
	if err := session.RequestPty("vt100", 50, 200, ssh.TerminalModes{ssh.ECHO: 0}); err != nil {
		return errors.New("switch refused the pty request")
	}
	if err := session.Shell(); err != nil {
		return errors.New("switch refused the shell request")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make(chan []byte, 256)
	go func() {
		defer close(out)
		buf := make([]byte, 4096)
		for {
			n, readErr := stdout.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				select {
				case out <- chunk:
				case <-runCtx.Done():
					return
				}
			}
			if readErr != nil {
				return
			}
		}
	}()
	sh := &shell{stdin: stdin, out: out, cfg: c.cfg}
	initial, err := sh.readUntil(runCtx, isPrompt)
	if err != nil {
		return fmt.Errorf("waiting for the switch prompt failed: %w", err)
	}
	if strings.HasSuffix(lastLine(initial), ">") {
		if _, err := io.WriteString(stdin, "enable\n"); err != nil {
			return errors.New("failed to send enable command")
		}
		res, err := sh.readUntil(runCtx, isPromptOrPassword)
		if err != nil {
			return fmt.Errorf("entering enable mode failed: %w", err)
		}
		if passwordRe.MatchString(lastLine(res)) {
			if c.cfg.EnablePassword == "" {
				return errors.New("switch requires an enable password; set TPLINK_SWITCH_ENABLE_PASSWORD")
			}
			if _, err := io.WriteString(stdin, c.cfg.EnablePassword+"\n"); err != nil {
				return errors.New("failed to send enable password")
			}
			if _, err := sh.readUntil(runCtx, isPrompt); err != nil {
				return fmt.Errorf("entering enable mode failed: %w", err)
			}
		}
	}
	return fn(sh)
}

func cleanCommandOutput(raw string, command string) string {
	clean := cleanTerminal(raw)
	lines := make([]string, 0, 16)
	for _, rawLine := range strings.Split(clean, "\n") {
		line := strings.TrimRight(rawLine, " \t")
		if pagerRe.MatchString(line) {
			continue
		}
		lines = append(lines, line)
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == strings.TrimSpace(command) {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 0 && promptRe.MatchString(strings.TrimSpace(lines[len(lines)-1])) {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}
