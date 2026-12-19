package mobile

// New 创建不读写本机偏好文件的无头移动端界面实例，仅在 go test 期间编译，供 mobile_test 使用。
func New() *App { return newApp(false) }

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
