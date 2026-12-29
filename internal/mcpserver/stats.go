package mcpserver

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MACEntry is one row of show mac address-table.
type MACEntry struct {
	MAC   string `json:"mac"`
	VLAN  string `json:"vlan"`
	Port  string `json:"port"`
	Type  string `json:"type"`
	Aging string `json:"aging,omitempty"`
}

var macLineRe = regexp.MustCompile(`^\s*([0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){5})\s+(\d+)\s+(\S+)\s+(\S+)(?:\s+(\S+))?\s*$`)

func parseMACTable(text string) []MACEntry {
	entries := make([]MACEntry, 0)
	for _, line := range strings.Split(text, "\n") {
		match := macLineRe.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		entries = append(entries, MACEntry{MAC: match[1], VLAN: match[2], Port: match[3], Type: match[4], Aging: match[5]})
	}
	return entries
}

func samePort(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// MACAddressTable returns parsed MAC table rows with optional filters.
func (b *Backend) MACAddressTable(ctx context.Context, vlan, port, macFilter string, limit int) (map[string]any, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	output, err := b.cli.Run(ctx, "show mac address-table")
	if err != nil {
		return nil, err
	}
	all := parseMACTable(output)
	vlan = strings.TrimSpace(vlan)
	port = strings.TrimSpace(port)
	macFilter = strings.ToLower(strings.TrimSpace(macFilter))
	matched := make([]MACEntry, 0, len(all))
	for _, entry := range all {
		if vlan != "" && entry.VLAN != vlan {
			continue
		}
		if port != "" && !samePort(entry.Port, port) {
			continue
		}
		if macFilter != "" && !strings.Contains(strings.ToLower(entry.MAC), macFilter) {
			continue
		}
		matched = append(matched, entry)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		vi, _ := strconv.Atoi(matched[i].VLAN)
		vj, _ := strconv.Atoi(matched[j].VLAN)
		if vi != vj {
			return vi < vj
		}
		if matched[i].Port != matched[j].Port {
			return matched[i].Port < matched[j].Port
		}
		return matched[i].MAC < matched[j].MAC
	})
	total := len(matched)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return map[string]any{
		"command":  "show mac address-table",
		"total":    len(all),
		"matched":  total,
		"returned": len(matched),
		"limit":    limit,
		"rows":     matched,
	}, nil
}

var counterPortRe = regexp.MustCompile(`(?m)^\s*port:\s*(\S+)\s*$`)

var counterFieldNames = map[string]string{
	"tx ucast":         "tx_ucast",
	"tx mcast":         "tx_mcast",
	"tx bcast":         "tx_bcast",
	"tx pkts":          "tx_pkts",
	"tx bytes":         "tx_bytes",
	"rx ucast":         "rx_ucast",
	"rx mcast":         "rx_mcast",
	"rx bcast":         "rx_bcast",
	"rx pkts":          "rx_pkts",
	"rx bytes":         "rx_bytes",
	"rx&tx collisions": "collisions",
	"rx&tx alignment":  "alignment",
	"rx&tx undersize":  "undersize",
	"rx&tx oversize":   "oversize",
	"rx&tx jumbo":      "jumbo",
}

func parseCounterNumber(raw string) (int64, bool) {
	value := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, false
	}
	return number, true
}

func parseInterfaceCounters(text string) []map[string]any {
	matches := counterPortRe.FindAllStringSubmatchIndex(text, -1)
	rows := make([]map[string]any, 0, len(matches))
	for i, match := range matches {
		port := text[match[2]:match[3]]
		start := match[1]
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		block := text[start:end]
		row := map[string]any{"port": port}
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			colon := strings.Index(line, ":")
			if colon < 0 {
				continue
			}
			name, ok := counterFieldNames[strings.ToLower(strings.TrimSpace(line[:colon]))]
			if !ok {
				continue
			}
			if number, valid := parseCounterNumber(line[colon+1:]); valid {
				row[name] = number
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// InterfaceCounters returns parsed per-port counters from show interface counters.
func (b *Backend) InterfaceCounters(ctx context.Context, port string) (map[string]any, error) {
	output, err := b.cli.Run(ctx, "show interface counters")
	if err != nil {
		return nil, err
	}
	rows := parseInterfaceCounters(output)
	port = strings.TrimSpace(port)
	if port != "" {
		filtered := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if name, _ := row["port"].(string); samePort(name, port) {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	return map[string]any{
		"command":  "show interface counters",
		"returned": len(rows),
		"rows":     rows,
		"note":     "counters are parsed numeric values; missing keys mean the switch did not print that counter",
	}, nil
}
