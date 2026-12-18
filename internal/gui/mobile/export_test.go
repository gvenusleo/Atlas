package mobile

// New 创建不读写本机偏好文件的无头移动端界面实例，仅在 go test 期间编译，供 mobile_test 使用。
func New() *App { return newApp(false) }

// View 返回移动端根视图函数，供挂载到 ui.NewTester。
func (a *App) View() func() { return a.view }

// Close 释放移动端连接与计时器资源。
func (a *App) Close() { a.closeAll() }

// SimulateForeground 在测试中触发与系统回前台/网络恢复一致的自动重连入口。
func (a *App) SimulateForeground() { a.ensureConnected() }
