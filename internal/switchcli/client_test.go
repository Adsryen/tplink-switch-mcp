package switchcli

import (
	"strings"
	"testing"
)

func TestPromptDetection(t *testing.T) {
	for _, text := range []string{"Switch#", "TL-SH5428#", "Switch(config)#", "Switch(config-if)#", "Switch>"} {
		if !isPrompt(text) {
			t.Fatalf("expected prompt: %q", text)
		}
	}
	for _, text := range []string{"", "Switch", "Switch# show vlan", "1 default active"} {
		if isPrompt(text) {
			t.Fatalf("not a prompt: %q", text)
		}
	}
	if !isPromptOrPassword("Password:") || !isPromptOrPassword("Switch>") {
		t.Fatal("expected password prompt detection")
	}
}

func TestCleanTerminalStripsANSI(t *testing.T) {
	raw := "\x1b[32mSwitch#\x1b[0m\r\n"
	if got := cleanTerminal(raw); got != "Switch#\n" {
		t.Fatalf("cleanTerminal = %q", got)
	}
}

func TestCleanCommandOutput(t *testing.T) {
	raw := strings.Join([]string{
		"show vlan",
		"VLAN Name Status",
		"1 default active",
		"---- More ----",
		"2 test active",
		"Switch#",
	}, "\r\n")
	got := cleanCommandOutput(raw, "show vlan")
	want := "VLAN Name Status\n1 default active\n2 test active"
	if got != want {
		t.Fatalf("cleanCommandOutput = %q, want %q", got, want)
	}
}
