package mcpserver

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

type fakeRunner struct {
	runOutputs  map[string]string
	cmdOutputs  []string
	saveOutput  string
	ranCommands [][]string
	saved       bool
}

func (f *fakeRunner) Run(_ context.Context, command string) (string, error) {
	if f.runOutputs != nil {
		if out, ok := f.runOutputs[command]; ok {
			return out, nil
		}
	}
	return "", errors.New("unexpected command: " + command)
}

func (f *fakeRunner) RunCommands(_ context.Context, commands []string) ([]string, error) {
	f.ranCommands = append(f.ranCommands, commands)
	return f.cmdOutputs, nil
}

func (f *fakeRunner) SaveConfig(_ context.Context) (string, error) {
	f.saved = true
	return f.saveOutput, nil
}

func TestParseMACTable(t *testing.T) {
	text := strings.Join([]string{
		"                    MAC Address Table",
		"--------------------------------------------------------------",
		"MAC                VLAN    Port       Type            Aging",
		"---                ----    ----       ----            ---",
		"00:0c:29:1f:f9:83  20      Gi1/0/1    dynamic         aging",
		"60:a3:e3:41:d6:3b  1       Te1/0/25   dynamic         aging",
		"Total MAC Addresses for this criterion: 2",
	}, "\n")
	entries := parseMACTable(text)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if entries[0].MAC != "00:0c:29:1f:f9:83" || entries[0].VLAN != "20" || entries[0].Port != "Gi1/0/1" || entries[0].Type != "dynamic" {
		t.Fatalf("unexpected first entry: %+v", entries[0])
	}
}

func TestMACAddressTableFilters(t *testing.T) {
	text := "MAC Address Table\n00:0c:29:1f:f9:83  20  Gi1/0/1  dynamic  aging\n60:a3:e3:41:d6:3b  1  Te1/0/25  dynamic  aging\n"
	b := &Backend{cli: &fakeRunner{runOutputs: map[string]string{"show mac address-table": text}}}
	result, err := b.MACAddressTable(context.Background(), "20", "", "", 10)
	if err != nil {
		t.Fatalf("MACAddressTable: %v", err)
	}
	rows := result["rows"].([]MACEntry)
	if result["matched"] != 1 || len(rows) != 1 || rows[0].VLAN != "20" {
		t.Fatalf("unexpected filtered result: %+v", result)
	}
	byPort, err := b.MACAddressTable(context.Background(), "", "te1/0/25", "", 10)
	if err != nil {
		t.Fatalf("MACAddressTable port: %v", err)
	}
	if byPort["matched"] != 1 {
		t.Fatalf("port filter matched = %v, want 1", byPort["matched"])
	}
}

func TestParseInterfaceCounters(t *testing.T) {
	text := "  port:     Gi1/0/1\n  Tx Ucast:                     4,491,300,972\n  Tx Pkts:                      199,653,378\n  Rx Pkts:                      864,730,365\n  Rx&Tx Collisions:             0\n\n  port:     Gi1/0/2\n  Rx Pkts:                      0\n"
	rows := parseInterfaceCounters(text)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["port"] != "Gi1/0/1" || rows[0]["tx_pkts"] != int64(199653378) || rows[0]["tx_ucast"] != int64(4491300972) {
		t.Fatalf("unexpected first row: %+v", rows[0])
	}
	if rows[1]["port"] != "Gi1/0/2" || rows[1]["rx_pkts"] != int64(0) {
		t.Fatalf("unexpected second row: %+v", rows[1])
	}
}

func TestRunCommandsDryRunAndGuards(t *testing.T) {
	ctx := context.Background()
	fake := &fakeRunner{cmdOutputs: []string{"ok"}}

	b := &Backend{cli: fake, allowWrite: false}
	preview, err := b.RunCommands(ctx, []string{"configure terminal", "delete flash:/old.cfg"}, true, false, false)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if preview["dry_run"] != true {
		t.Fatalf("expected dry_run: %v", preview)
	}
	if danger, ok := preview["dangerous_commands"].([]string); !ok || len(danger) != 1 {
		t.Fatalf("expected one dangerous command, got %#v", preview["dangerous_commands"])
	}
	if len(fake.ranCommands) != 0 {
		t.Fatal("dry run must not execute commands")
	}
	if _, err := b.RunCommands(ctx, []string{"configure terminal"}, false, true, false); err == nil {
		t.Fatal("expected read-only gate error")
	}

	b.allowWrite = true
	if _, err := b.RunCommands(ctx, []string{"configure terminal"}, false, false, false); err == nil {
		t.Fatal("expected confirm error")
	}
	if _, err := b.RunCommands(ctx, []string{"delete flash:/old.cfg"}, false, true, false); err == nil {
		t.Fatal("expected dangerous command error")
	}
	if len(fake.ranCommands) != 0 {
		t.Fatal("blocked commands must not execute")
	}
	result, err := b.RunCommands(ctx, []string{"configure terminal"}, false, true, false)
	if err != nil {
		t.Fatalf("RunCommands: %v", err)
	}
	if result["saved"] != false || len(fake.ranCommands) != 1 {
		t.Fatalf("unexpected execution result: %+v", result)
	}
}

func TestRunCommandsNeverAllowsRestartOrConfigImport(t *testing.T) {
	ctx := context.Background()
	fake := &fakeRunner{cmdOutputs: []string{"ok"}}
	b := &Backend{cli: fake, allowWrite: true}
	blocked := []string{
		"reboot",
		"reload",
		"restart",
		"factory-reset",
		"copy tftp startup-config",
		"copy tftp://10.0.0.1/startup.cfg running-config",
		"copy usb:/startup.cfg startup-config",
	}
	for _, command := range blocked {
		for _, dryRun := range []bool{true, false} {
			if _, err := b.RunCommands(ctx, []string{command}, dryRun, true, true); err == nil {
				t.Fatalf("expected %q (dry_run=%v) to be refused even with allow_dangerous=true", command, dryRun)
			}
		}
	}
	if len(fake.ranCommands) != 0 {
		t.Fatalf("blocked commands must never execute: %v", fake.ranCommands)
	}
}

func TestRunCommandsAutoBackup(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeRunner{
		runOutputs: map[string]string{"show running-config": "hostname TL-SH5428\n"},
		cmdOutputs: []string{"done"},
	}
	b := &Backend{cli: fake, allowWrite: true, autoBackupEnabled: true, backupDir: dir}
	result, err := b.RunCommands(context.Background(), []string{"show running-config"}, false, true, false)
	if err != nil {
		t.Fatalf("RunCommands: %v", err)
	}
	backup, ok := result["backup_file"].(string)
	if !ok || backup == "" {
		t.Fatalf("missing backup_file: %+v", result)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup file not created: %v", err)
	}
}

func TestSaveConfig(t *testing.T) {
	fake := &fakeRunner{saveOutput: "copy success"}
	b := &Backend{cli: fake, allowWrite: false}
	if _, err := b.SaveConfig(context.Background()); err == nil {
		t.Fatal("expected write gate error")
	}
	b.allowWrite = true
	result, err := b.SaveConfig(context.Background())
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if result["saved"] != true || !fake.saved {
		t.Fatalf("unexpected save result: %+v", result)
	}
	fake.saveOutput = "Error: Bad command"
	if _, err := b.SaveConfig(context.Background()); err == nil {
		t.Fatal("expected CLI error to be reported")
	}
}
