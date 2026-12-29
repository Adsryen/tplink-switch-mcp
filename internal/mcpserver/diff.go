package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func normalizeConfigLines(text string) []string {
	raw := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		lines = append(lines, strings.TrimRight(line, " \t"))
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// diffConfigLines does a line-level LCS diff. removed lines exist in the backup
// but not in current; added lines exist in current but not in the backup.
func diffConfigLines(backup, current []string) (removed, added []map[string]any) {
	n, m := len(backup), len(current)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if backup[i] == current[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	removed = make([]map[string]any, 0)
	added = make([]map[string]any, 0)
	i, j := 0, 0
	for i < n && j < m {
		if backup[i] == current[j] {
			i++
			j++
			continue
		}
		if dp[i+1][j] >= dp[i][j+1] {
			removed = append(removed, map[string]any{"line": backup[i], "backup_line": i + 1})
			i++
		} else {
			added = append(added, map[string]any{"line": current[j], "current_line": j + 1})
			j++
		}
	}
	for ; i < n; i++ {
		removed = append(removed, map[string]any{"line": backup[i], "backup_line": i + 1})
	}
	for ; j < m; j++ {
		added = append(added, map[string]any{"line": current[j], "current_line": j + 1})
	}
	return removed, added
}

// ConfigDiff compares the current running configuration with a local backup.
func (b *Backend) ConfigDiff(ctx context.Context, backupPath string, maxLines int) (map[string]any, error) {
	if maxLines <= 0 {
		maxLines = 50
	}
	if maxLines > 200 {
		maxLines = 200
	}
	path := strings.TrimSpace(backupPath)
	if path == "" {
		return nil, errors.New("backup_path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("invalid backup path: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("cannot read backup file: %w", err)
	}
	if info.IsDir() {
		return nil, errors.New("backup_path must point to a file")
	}
	if info.Size() > 64<<20 {
		return nil, errors.New("backup file exceeds the supported 64 MiB limit")
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("cannot read backup file: %w", err)
	}
	currentText, err := b.fetchRunningConfig(ctx)
	if err != nil {
		return nil, err
	}
	removed, added := diffConfigLines(normalizeConfigLines(string(data)), normalizeConfigLines(currentText))
	result := map[string]any{
		"backup":        abs,
		"changed":       len(removed) > 0 || len(added) > 0,
		"added_count":   len(added),
		"removed_count": len(removed),
		"note":          "added = present in current running-config but not in backup; removed = present in backup but missing now",
	}
	if len(added) > maxLines {
		result["added"] = added[:maxLines]
		result["added_truncated"] = true
	} else {
		result["added"] = added
	}
	if len(removed) > maxLines {
		result["removed"] = removed[:maxLines]
		result["removed_truncated"] = true
	} else {
		result["removed"] = removed
	}
	return result, nil
}
