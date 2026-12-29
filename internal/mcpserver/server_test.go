package mcpserver

import "testing"

func TestValidShowCommand(t *testing.T) {
	for _, command := range []string{"show system-info", "show interface status", "SHOW vlan", "display current-configuration", "show lldp neighbors"} {
		if err := validShowCommand(command); err != nil {
			t.Fatalf("expected valid show command %q: %v", command, err)
		}
	}
	for _, command := range []string{"", "reboot", "configure terminal", "show vlan\nreboot", "show vlan; reboot", "show vlan && reboot", "show vlan || reboot"} {
		if err := validShowCommand(command); err == nil {
			t.Fatalf("expected invalid command %q", command)
		}
	}
}
