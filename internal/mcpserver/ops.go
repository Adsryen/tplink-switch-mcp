package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	// rebootBlockedRe matches commands that reboot or reinitialize the switch.
	// The target is a production device, so these are refused even when
	// allow_dangerous=true (there is no flag that unlocks them).
	rebootBlockedRe = regexp.MustCompile(`(?i)\b(reboot|reload|restart|factory-reset|factory\s+reset)\b`)
	// configImportRe matches file-transfer copies that import/replace
	// configuration (TFTP/USB/HTTP...). Full-config restore is not supported.
	configImportRe = regexp.MustCompile(`(?i)\bcopy\s+(tftp|ftp|sftp|http|https|usb)\b`)
	// dangerousCommandRe matches other destructive commands that are only
	// allowed with allow_dangerous=true.
	dangerousCommandRe = regexp.MustCompile(`(?i)\b(reset|erase|format|upgrade|restore|delete)\b`)
)

func (b *Backend) backupDirPath() string {
	dir := strings.TrimSpace(b.backupDir)
	if dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".tplink-switch-mcp", "backups")
	}
	return filepath.Join(os.TempDir(), "tplink-switch-mcp-backups")
}

func writeFileAtomic(dir, name string, data []byte, mode os.FileMode) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".backup-*.part")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	_ = os.Chmod(tmpName, mode)
	dest := filepath.Join(dir, name)
	if err := os.Rename(tmpName, dest); err != nil {
		return "", err
	}
	cleanup = false
	return dest, nil
}

func (b *Backend) fetchRunningConfig(ctx context.Context) (string, error) {
	output, err := b.cli.Run(ctx, "show running-config")
	if err != nil {
		return "", err
	}
	output = strings.TrimRight(output, " \t\r\n")
	if strings.TrimSpace(output) == "" {
		return "", errors.New("switch returned an empty running configuration")
	}
	return output + "\n", nil
}

// ConfigBackup saves the running configuration text to a local file.
func (b *Backend) ConfigBackup(ctx context.Context, outputPath string, overwrite bool) (map[string]any, error) {
	var abs string
	if strings.TrimSpace(outputPath) == "" {
		abs = filepath.Join(b.backupDirPath(), "running-config-"+time.Now().Format("20060102-150405.000")+".cfg")
	} else {
		var err error
		abs, err = filepath.Abs(outputPath)
		if err != nil {
			return nil, fmt.Errorf("invalid output path: %w", err)
		}
	}
	if !overwrite {
		if _, err := os.Stat(abs); err == nil {
			return nil, fmt.Errorf("output file already exists: %s (set overwrite=true to replace it)", abs)
		}
	}
	config, err := b.fetchRunningConfig(ctx)
	if err != nil {
		return nil, err
	}
	if overwrite {
		_ = os.Remove(abs)
	}
	written, err := writeFileAtomic(filepath.Dir(abs), filepath.Base(abs), []byte(config), 0o600)
	if err != nil {
		return nil, fmt.Errorf("cannot save configuration backup: %w", err)
	}
	sum := sha256.Sum256([]byte(config))
	return map[string]any{
		"file":   written,
		"bytes":  len(config),
		"sha256": hex.EncodeToString(sum[:]),
		"host":   b.host,
		"source": "show running-config",
	}, nil
}

// autoBackup snapshots the running configuration before a write. A failure
// aborts the write.
func (b *Backend) autoBackup(ctx context.Context) (string, error) {
	if !b.autoBackupEnabled {
		return "", nil
	}
	config, err := b.fetchRunningConfig(ctx)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(b.backupDirPath(), "auto")
	name := "pre-write-" + time.Now().Format("20060102-150405.000") + ".cfg"
	written, err := writeFileAtomic(dir, name, []byte(config), 0o600)
	if err != nil {
		return "", err
	}
	pruneAutoBackups(dir, 30)
	return written, nil
}

func pruneAutoBackups(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasPrefix(name, "pre-write-") && strings.HasSuffix(name, ".cfg") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for len(names) > keep {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

func looksLikeCLIError(output string) bool {
	lower := strings.ToLower(output)
	for _, marker := range []string{"error:", "bad command", "invalid parameter", "incomplete command", "ambiguous command", "failed"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// RunCommands executes CLI lines after gating, optional dry-run, dangerous
// command guard, and a local running-config snapshot.
func (b *Backend) RunCommands(ctx context.Context, commands []string, dryRun, confirm, allowDangerous bool) (map[string]any, error) {
	if len(commands) == 0 {
		return nil, errors.New("commands is empty")
	}
	var blocked, dangerous []string
	for _, command := range commands {
		if rebootBlockedRe.MatchString(command) || configImportRe.MatchString(command) {
			blocked = append(blocked, command)
			continue
		}
		if dangerousCommandRe.MatchString(command) {
			dangerous = append(dangerous, command)
		}
	}
	if len(blocked) > 0 {
		return nil, fmt.Errorf("refused: this switch is a production device; restart and file-based config restore are never allowed (allow_dangerous does not unlock them): %s", strings.Join(blocked, "; "))
	}
	if dryRun {
		note := "dry run only; nothing was sent to the switch"
		if len(dangerous) > 0 && !allowDangerous {
			note += "; dangerous commands need allow_dangerous=true when executing"
		}
		return map[string]any{
			"dry_run":            true,
			"commands":           commands,
			"dangerous_commands": dangerous,
			"auto_backup":        b.autoBackupEnabled,
			"note":               note,
		}, nil
	}
	if !b.allowWrite {
		return nil, errors.New("writes are disabled; start the server with TPLINK_SWITCH_ALLOW_WRITE=true to enable run_commands")
	}
	if !confirm {
		return nil, errors.New("confirm=true is required for run_commands")
	}
	if len(dangerous) > 0 && !allowDangerous {
		return nil, fmt.Errorf("refusing dangerous commands without allow_dangerous=true: %s", strings.Join(dangerous, "; "))
	}
	backupPath, err := b.autoBackup(ctx)
	if err != nil {
		return nil, fmt.Errorf("automatic backup before write failed, write aborted: %w", err)
	}
	outputs, runErr := b.cli.RunCommands(ctx, commands)
	backupLabel := backupPath
	if backupLabel == "" {
		backupLabel = "(disabled)"
	}
	if runErr != nil {
		return nil, fmt.Errorf("command execution stopped (changes may have partially applied); backup: %s; error: %w", backupLabel, runErr)
	}
	pairs := make([]map[string]string, 0, len(commands))
	var cliErrors []string
	for i, command := range commands {
		output := ""
		if i < len(outputs) {
			output = outputs[i]
		}
		pairs = append(pairs, map[string]string{"command": command, "output": output})
		if looksLikeCLIError(output) {
			cliErrors = append(cliErrors, command)
		}
	}
	result := map[string]any{
		"dry_run":  false,
		"commands": pairs,
		"backup":   backupLabel,
		"saved":    false,
		"note":     "changes are in the running configuration only; call save_config to persist",
	}
	if backupPath != "" {
		result["backup_file"] = backupPath
	}
	if len(cliErrors) > 0 {
		result["cli_errors"] = cliErrors
	}
	return result, nil
}

// SaveConfig runs copy running-config startup-config (answering Y/N prompts)
// and reports obvious CLI errors.
func (b *Backend) SaveConfig(ctx context.Context) (map[string]any, error) {
	if !b.allowWrite {
		return nil, errors.New("writes are disabled; start the server with TPLINK_SWITCH_ALLOW_WRITE=true to enable save_config")
	}
	output, err := b.cli.SaveConfig(ctx)
	if err != nil {
		return nil, err
	}
	if looksLikeCLIError(output) {
		return nil, fmt.Errorf("save command reported an error: %s", strings.TrimSpace(output))
	}
	return map[string]any{
		"saved":   true,
		"command": "copy running-config startup-config",
		"output":  output,
	}, nil
}
