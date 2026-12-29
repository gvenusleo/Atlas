package mobile

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"sync"

	"github.com/gvenusleo/atlas/internal/ws"
)

// New 创建不读写本机偏好文件的无头移动端界面实例，仅在 go test 期间编译，供 mobile_test 使用。
func New() *App { return newApp(false) }

// NewWithPrefsFile 创建使用指定临时 JSON 文件持久化偏好的无头移动端实例，不触碰系统钥匙串，
// 供端到端测试验证跨重启偏好恢复。
func NewWithPrefsFile(path string) *App {
	var mu sync.Mutex
	get := func(key string, v any) bool {
		mu.Lock()
		defer mu.Unlock()
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		var doc map[string]jsontext.Value
		if json.Unmarshal(data, &doc) != nil {
			return false
		}
		raw, ok := doc[key]
		if !ok {
			return false
		}
		return json.Unmarshal(raw, v) == nil
	}
	set := func(key string, v any) error {
		mu.Lock()
		defer mu.Unlock()
		doc := map[string]jsontext.Value{}
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &doc)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		doc[key] = raw
		out, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		return os.WriteFile(path, out, 0o600)
	}
	return newAppWithPrefs(false, get, set)
}

// SetPickQRImage 注入系统相册选择接缝，供端到端测试提供本地生成的二维码图片路径。
func (a *App) SetPickQRImage(fn func(context.Context) ([]string, error)) {
	a.pickQRImage = fn
}

// SetPickChatImages 注入聊天附件相册选择接缝，供端到端测试控制选图时机与返回路径。
func (a *App) SetPickChatImages(fn func(context.Context) ([]string, error)) {
	a.pickChatImages = fn
}

// SetOpenLocalFile 注入移动端「用其他应用打开」的系统接缝，供端到端测试断言下载路径与内容。
func (a *App) SetOpenLocalFile(fn func(path string) error) {
	a.openLocalFile = fn
}

// SetSaveLocalFile 注入移动端「保存到本机」的系统接缝，供端到端测试断言下载路径与建议文件名。
func (a *App) SetSaveLocalFile(fn func(path, name string) (string, error)) {
	a.saveLocalFile = fn
}

// SetDownloadCacheDir 注入移动端文件下载缓存根目录接缝，避免测试污染宿主机缓存目录。
func (a *App) SetDownloadCacheDir(fn func() (string, error)) {
	a.downloadCacheDir = fn
}

// SetWriteClipboard 注入系统剪贴板写入接缝，避免无头测试阻塞主线程并便于断言复制文本。
func (a *App) SetWriteClipboard(fn func(string)) {
	a.writeClipboard = fn
}

// SetDeviceInfo 注入客户端设备信息接缝，供端到端测试固定上报的机型与版本。
func (a *App) SetDeviceInfo(fn func() ws.DeviceInfo) {
	a.deviceInfo = fn
}

// View 返回移动端根视图函数，供挂载到 ui.NewTester。
func (a *App) View() func() { return a.view }

// Close 释放移动端连接与计时器资源。
func (a *App) Close() { a.closeAll() }

// NewBooting 创建模拟真实冷启动（处于启动校验宽限期）的无头移动端界面实例，仅在 go test 期间编译。
func NewBooting() *App {
	a := newApp(false)
	a.booting = true
	return a
}

// SimulateForeground 在测试中触发与系统回前台/网络恢复一致的自动重连与探活入口。
func (a *App) SimulateForeground() { a.onEnterForeground() }

// SimulateBackground 在测试中模拟应用退到后台，停止退避重连定时器。
func (a *App) SimulateBackground() { a.onEnterBackground() }

// Dialing 返回当前是否有在途的 WebSocket 建连请求，供 E2E 测试在静默重连后同步等待本轮拨号结束。
func (a *App) Dialing() bool { return a.dialing }

// SimulateBootCredentials 在测试中模拟钥匙串凭据读取完成后的冷启动流转（空地址表示无已保存凭据）。
func (a *App) SimulateBootCredentials(serverURL, fingerprint, token string) {
	a.post(func() {
		if serverURL == "" {
			a.finishBoot()
			return
		}
		a.applyCredentials(remoteCredentials{
			ServerURL:   serverURL,
			Fingerprint: fingerprint,
			Token:       token,
		}, false)
		a.connectCurrent()
	})
}
