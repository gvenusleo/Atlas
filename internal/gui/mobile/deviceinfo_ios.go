//go:build ios

package mobile

import (
	"cmp"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/gvenusleo/atlas/internal/ws"
)

func detectDeviceInfo() (ws.DeviceInfo, bool) {
	machine, _ := unix.Sysctl("hw.machine")
	machine = strings.TrimSpace(machine)
	if sim := strings.TrimSpace(os.Getenv("SIMULATOR_MODEL_IDENTIFIER")); sim != "" {
		machine = sim
	}
	osVer, _ := unix.Sysctl("kern.osproductversion")
	platform, model := formatAppleModel(machine)
	return ws.DeviceInfo{
		Name:      cmp.Or(model, "iPhone / iPad"),
		Platform:  platform,
		Model:     model,
		OSVersion: strings.TrimSpace(osVer),
	}, true
}

// formatAppleModel 将 Apple hw.machine 标识映射为可读平台与机型名称。
func formatAppleModel(machine string) (platform, model string) {
	m := strings.TrimSpace(machine)
	if strings.HasPrefix(m, "iPad") {
		platform = "iPadOS"
	} else {
		platform = "iOS"
	}
	if name, ok := appleModelNames[m]; ok {
		return platform, name
	}
	switch {
	case strings.HasPrefix(m, "iPad"):
		return platform, "iPad (" + m + ")"
	case strings.HasPrefix(m, "iPhone"):
		return platform, "iPhone (" + m + ")"
	case m != "":
		return platform, m
	default:
		return platform, "iPhone / iPad"
	}
}

var appleModelNames = map[string]string{
	// iPhone 13 - 17 系列
	"iPhone14,2": "iPhone 13 Pro",
	"iPhone14,3": "iPhone 13 Pro Max",
	"iPhone14,4": "iPhone 13 mini",
	"iPhone14,5": "iPhone 13",
	"iPhone14,6": "iPhone SE (3rd gen)",
	"iPhone14,7": "iPhone 14",
	"iPhone14,8": "iPhone 14 Plus",
	"iPhone15,2": "iPhone 14 Pro",
	"iPhone15,3": "iPhone 14 Pro Max",
	"iPhone15,4": "iPhone 15",
	"iPhone15,5": "iPhone 15 Plus",
	"iPhone16,1": "iPhone 15 Pro",
	"iPhone16,2": "iPhone 15 Pro Max",
	"iPhone17,1": "iPhone 16 Pro",
	"iPhone17,2": "iPhone 16 Pro Max",
	"iPhone17,3": "iPhone 16",
	"iPhone17,4": "iPhone 16 Plus",
	"iPhone17,5": "iPhone 16e",
	"iPhone18,1": "iPhone 17 Pro",
	"iPhone18,2": "iPhone 17 Pro Max",
	"iPhone18,3": "iPhone 17",
	"iPhone18,4": "iPhone Air",
	// 近期 iPad 系列
	"iPad13,16": "iPad Air (5th gen)",
	"iPad13,17": "iPad Air (5th gen)",
	"iPad13,18": "iPad (10th gen)",
	"iPad13,19": "iPad (10th gen)",
	"iPad14,1":  "iPad mini (6th gen)",
	"iPad14,2":  "iPad mini (6th gen)",
	"iPad14,3":  "iPad Pro 11\"",
	"iPad14,4":  "iPad Pro 11\"",
	"iPad14,5":  "iPad Pro 12.9\"",
	"iPad14,6":  "iPad Pro 12.9\"",
	"iPad14,8":  "iPad Air 11\"",
	"iPad14,9":  "iPad Air 11\"",
	"iPad14,10": "iPad Air 13\"",
	"iPad14,11": "iPad Air 13\"",
	"iPad15,3":  "iPad Air 11\" (M3)",
	"iPad15,4":  "iPad Air 11\" (M3)",
	"iPad15,5":  "iPad Air 13\" (M3)",
	"iPad15,6":  "iPad Air 13\" (M3)",
	"iPad15,7":  "iPad (A16)",
	"iPad15,8":  "iPad (A16)",
	"iPad16,1":  "iPad mini (A17 Pro)",
	"iPad16,2":  "iPad mini (A17 Pro)",
	"iPad16,3":  "iPad Pro 11\" (M4)",
	"iPad16,4":  "iPad Pro 11\" (M4)",
	"iPad16,5":  "iPad Pro 13\" (M4)",
	"iPad16,6":  "iPad Pro 13\" (M4)",
}
