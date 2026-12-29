package mobile

import (
	"cmp"
	"strings"
	"sync"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/ws"
)

var localDeviceCache struct {
	mu    sync.Mutex
	ready bool
	info  ws.DeviceInfo
}

func loadLocalDeviceInfo(override func() ws.DeviceInfo) ws.DeviceInfo {
	if override != nil {
		return override()
	}
	localDeviceCache.mu.Lock()
	if localDeviceCache.ready {
		info := localDeviceCache.info
		localDeviceCache.mu.Unlock()
		return info
	}
	localDeviceCache.mu.Unlock()

	info, cacheable := detectDeviceInfo()
	info.AppVersion = strings.TrimSpace(mygo.App.Version())
	info.Name = cmp.Or(strings.TrimSpace(info.Name), strings.TrimSpace(info.Model), "移动设备")
	if cacheable {
		localDeviceCache.mu.Lock()
		localDeviceCache.info = info
		localDeviceCache.ready = true
		localDeviceCache.mu.Unlock()
	}
	return info
}
