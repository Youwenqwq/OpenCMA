//go:build windows

package main

import (
	"fmt"
	"sort"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// PortInfo describes a serial port discovered from Windows SERIALCOMM.
type PortInfo struct {
	Name   string // e.g. "COM9"
	Device string // e.g. "\Device\VCP0" or "\Device\Serial0"
}

// ListSerialPorts enumerates active COM ports from HKLM\HARDWARE\DEVICEMAP\SERIALCOMM.
func ListSerialPorts() ([]PortInfo, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DEVICEMAP\SERIALCOMM`, registry.QUERY_VALUE)
	if err != nil {
		return nil, fmt.Errorf("open SERIALCOMM: %w", err)
	}
	defer k.Close()

	names, err := k.ReadValueNames(0)
	if err != nil {
		return nil, fmt.Errorf("read SERIALCOMM names: %w", err)
	}
	ports := make([]PortInfo, 0, len(names))
	for _, devName := range names {
		com, _, err := k.GetStringValue(devName)
		if err != nil || com == "" {
			continue
		}
		ports = append(ports, PortInfo{Name: com, Device: devName})
	}
	sort.Slice(ports, func(i, j int) bool {
		return portPriority(ports[i]) < portPriority(ports[j])
	})
	return ports, nil
}

// portPriority ranks USB-serial adapters ahead of built-in COM1 motherboard ports.
func portPriority(p PortInfo) int {
	dev := strings.ToUpper(p.Device)
	name := strings.ToUpper(p.Name)
	switch {
	case strings.Contains(dev, "VCP") || strings.Contains(dev, "USBSER") || strings.Contains(dev, "CH34"):
		return 0
	case name != "COM1":
		return 1
	default:
		return 2
	}
}

// DetectDefaultPort picks the highest-priority serial port (preferring USB-serial).
func DetectDefaultPort() (string, []PortInfo, error) {
	ports, err := ListSerialPorts()
	if err != nil || len(ports) == 0 {
		return "COM9", ports, err
	}
	return ports[0].Name, ports, nil
}
