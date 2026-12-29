package mcpserver

import (
	"regexp"
	"strings"
)

// PortStatusRow is one row of show interface status.
type PortStatusRow struct {
	Port        string `json:"port"`
	Status      string `json:"status"`
	Speed       string `json:"speed"`
	Duplex      string `json:"duplex"`
	FlowControl string `json:"flow_control"`
	Jumbo       string `json:"jumbo"`
	Medium      string `json:"medium"`
	Pattern     string `json:"pattern"`
	Loopback    string `json:"loopback"`
	EEE         string `json:"eee"`
}

var portNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*\d+/\d+/\d+$`)

func parsePortStatus(text string) []PortStatusRow {
	rows := make([]PortStatusRow, 0)
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 || !portNameRe.MatchString(fields[0]) {
			continue
		}
		rows = append(rows, PortStatusRow{
			Port:        fields[0],
			Status:      fields[1],
			Speed:       fields[2],
			Duplex:      fields[3],
			FlowControl: fields[4],
			Jumbo:       fields[5],
			Medium:      fields[6],
			Pattern:     fields[7],
			Loopback:    fields[8],
			EEE:         fields[9],
		})
	}
	return rows
}

// VLANRow is one VLAN parsed from show vlan.
type VLANRow struct {
	VLAN   string   `json:"vlan"`
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Ports  []string `json:"ports"`
}

var vlanStartRe = regexp.MustCompile(`^\s*(\d+)\s+(.+?)\s+(active|inactive)\s*(.*)$`)

func splitPortList(text string) []string {
	ports := make([]string, 0)
	for _, part := range strings.Split(text, ",") {
		if port := strings.TrimSpace(part); port != "" {
			ports = append(ports, port)
		}
	}
	return ports
}

func parseVLANList(text string) []VLANRow {
	rows := make([]VLANRow, 0)
	for _, line := range strings.Split(text, "\n") {
		if match := vlanStartRe.FindStringSubmatch(line); match != nil {
			row := VLANRow{VLAN: match[1], Name: strings.TrimSpace(match[2]), Status: match[3], Ports: splitPortList(match[4])}
			rows = append(rows, row)
			continue
		}
		if len(rows) == 0 {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || !strings.Contains(trimmed, "/") {
			continue
		}
		last := &rows[len(rows)-1]
		last.Ports = append(last.Ports, splitPortList(trimmed)...)
	}
	return rows
}
