package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParsePortStatus(t *testing.T) {
	text := strings.Join([]string{
		" Port        Status      Speed     Duplex    FlowCtrl    Jumbo     Active-Medium   PatternCur  Loopback  EEE",
		" ----        ------      -----     ------    --------    -----     -------------   ----------  --------  ---",
		" Gi1/0/1     LinkUp      1000M     Full      Disable     Enable    Copper          N/A         Disable   Disable",
		" Gi1/0/2     LinkDown    N/A       N/A       N/A         Enable    Copper          N/A         N/A       N/A",
		" Te1/0/25    LinkUp      10G       Full      Disable     Enable    Fiber           10G/2.5G    Disable   N/A",
	}, "\n")
	rows := parsePortStatus(text)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	if rows[0].Port != "Gi1/0/1" || rows[0].Status != "LinkUp" || rows[0].Speed != "1000M" || rows[0].Duplex != "Full" {
		t.Fatalf("unexpected first row: %+v", rows[0])
	}
	if rows[2].Port != "Te1/0/25" || rows[2].Medium != "Fiber" || rows[2].Pattern != "10G/2.5G" {
		t.Fatalf("unexpected third row: %+v", rows[2])
	}
}

func TestParseVLANList(t *testing.T) {
	text := strings.Join([]string{
		"VLAN  Name                 Status    Ports",
		"----- -------------------- --------- ----------------------------------------",
		"1     System-VLAN          active    Gi1/0/2, Gi1/0/11, Gi1/0/12, Gi1/0/13,",
		"                                     Gi1/0/17, Gi1/0/19, Te1/0/25",
		"10    无线AP             active    Gi1/0/4, Gi1/0/6",
		"20    办公网络         active    Gi1/0/1, Gi1/0/3",
	}, "\n")
	rows := parseVLANList(text)
	if len(rows) != 3 {
		t.Fatalf("expected 3 VLANs, got %d: %+v", len(rows), rows)
	}
	if rows[0].VLAN != "1" || rows[0].Name != "System-VLAN" || len(rows[0].Ports) != 7 {
		t.Fatalf("unexpected VLAN 1: %+v", rows[0])
	}
	if rows[1].VLAN != "10" || rows[1].Name != "无线AP" || len(rows[1].Ports) != 2 {
		t.Fatalf("unexpected VLAN 10: %+v", rows[1])
	}
	if rows[2].VLAN != "20" || rows[2].Name != "办公网络" {
		t.Fatalf("unexpected VLAN 20: %+v", rows[2])
	}
}

func TestDiffConfigLines(t *testing.T) {
	backup := []string{"line1", "line2", "line3", "line4"}
	current := []string{"line1", "new2", "line3", "line4", "new5"}
	removed, added := diffConfigLines(backup, current)
	if len(removed) != 1 || removed[0]["line"] != "line2" {
		t.Fatalf("unexpected removed: %+v", removed)
	}
	if len(added) != 2 || added[0]["line"] != "new2" || added[1]["line"] != "new5" {
		t.Fatalf("unexpected added: %+v", added)
	}
}

func TestConfigDiff(t *testing.T) {
	dir := t.TempDir()
	backup := filepath.Join(dir, "old.cfg")
	if err := os.WriteFile(backup, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRunner{runOutputs: map[string]string{"show running-config": "a\nx\nc\nd\n"}}
	b := &Backend{cli: fake}
	result, err := b.ConfigDiff(context.Background(), backup, 10)
	if err != nil {
		t.Fatalf("ConfigDiff: %v", err)
	}
	if result["changed"] != true || result["added_count"] != 2 || result["removed_count"] != 1 {
		t.Fatalf("unexpected diff result: %+v", result)
	}
}
