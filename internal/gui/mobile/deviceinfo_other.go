//go:build !ios && !android

package mobile

import (
	"cmp"
	"os"
	"runtime"
	"strings"

	"github.com/gvenusleo/atlas/internal/ws"
)

func detectDeviceInfo() (ws.DeviceInfo, bool) {
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	lower := strings.ToLower(host)
	for _, suffix := range []string{".local", ".lan"} {
		if strings.HasSuffix(lower, suffix) {
			host = strings.TrimSpace(host[:len(host)-len(suffix)])
			break
		}
	}
	platform := runtime.GOOS
	switch runtime.GOOS {
	case "darwin":
		platform = "macOS"
	case "windows":
		platform = "Windows"
	case "linux":
		platform = "Linux"
	}
	name := cmp.Or(host, "移动设备")
	return ws.DeviceInfo{
		Name:     name,
		Platform: platform,
		Model:    host,
	}, true
}
