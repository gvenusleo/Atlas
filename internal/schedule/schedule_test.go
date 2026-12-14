package schedule_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gvenusleo/atlas/internal/schedule"
)

// 验证定时任务经 schedule.json 持久化往返后的完整触发周期：跨周、周日零值、夏令时、
// 容忍窗口边界、触发标记持久化与一次性任务自动停用。
func TestSchedulePersistenceAndTriggerCycle(t *testing.T) {
	dir := t.TempDir()
	if tasks, err := schedule.Load(dir); tasks != nil || err != nil {
		t.Fatalf("文件不存在时 Load = %v, %v，期望没有任务也没有错误", tasks, err)
	}

	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	utc8 := time.FixedZone("UTC+8", 8*3600)
	at := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, utc8)
	}

	saved := []schedule.Task{
		{
			ID: "dst", Name: "夏令时每日", Prompt: "日报", Cwd: "/work", Model: "p/m", Thinking: "high",
			Rule:    schedule.Rule{Kind: schedule.Daily, At: "09:00"},
			Enabled: true, Created: time.Date(2026, 3, 1, 0, 0, 0, 0, ny),
		},
		{
			// 周日是零值，写文件时省略，读回来仍是周日。
			ID: "sunday", Name: "周日", Prompt: "周报", Cwd: "/work",
			Rule:    schedule.Rule{Kind: schedule.Weekly, At: "09:00", Day: time.Sunday},
			Enabled: true, Created: at(10, 1, 0, 0),
		},
		{
			ID: "once", Name: "一次性", Prompt: "提醒", Cwd: "/work",
			Rule:    schedule.Rule{Kind: schedule.Once, Time: at(11, 1, 8, 0)},
			Enabled: true, Created: at(10, 27, 10, 0),
		},
		{
			ID: "interval", Name: "间隔", Prompt: "巡检", Cwd: "/work",
			Rule:    schedule.Rule{Kind: schedule.Interval, Every: 45},
			Enabled: true, Created: at(10, 27, 10, 0),
		},
	}
	if err := schedule.Save(dir, saved); err != nil {
		t.Fatal(err)
	}
	loaded, err := schedule.Load(dir)
	if err != nil || len(loaded) != len(saved) {
		t.Fatalf("Load = %v, %v", loaded, err)
	}

	// 1. 跨夏令时当天（仅 23 小时）仍指向当地时间 09:00，容忍窗口内触发、超出算错过。
	dstTask := &loaded[0]
	if next, ok := dstTask.Next(time.Date(2026, 3, 7, 23, 30, 0, 0, ny)); !ok ||
		!next.Equal(time.Date(2026, 3, 8, 9, 0, 0, 0, ny)) {
		t.Fatalf("夏令时前深夜 Next = %v, %v", next, ok)
	}
	dstTrigger := time.Date(2026, 3, 8, 9, 0, 0, 0, ny)
	if got, fire := dstTask.Due(dstTrigger.Add(schedule.Grace)); !got.Equal(dstTrigger) || !fire {
		t.Fatalf("容忍边界应触发：%v, %v", got, fire)
	}
	late := dstTrigger.Add(schedule.Grace + time.Second)
	if got, fire := dstTask.Due(late); !got.Equal(dstTrigger) || fire {
		t.Fatalf("超出容忍应错过：%v, %v", got, fire)
	}
	dstTask.Done(dstTrigger)

	// 2. 周日零值往返后跨月计算正确，间隔从创建时刻起算，一次性任务触发后自动停用。
	if loaded[1].Rule.Day != time.Sunday {
		t.Fatalf("周日任务读回为 %v", loaded[1].Rule.Day)
	}
	if latest, ok := loaded[1].Latest(at(11, 4, 12, 0)); !ok || !latest.Equal(at(11, 1, 9, 0)) {
		t.Fatalf("周日跨月 Latest = %v, %v", latest, ok)
	}
	if next, ok := loaded[3].Next(at(10, 27, 12, 0)); !ok || !next.Equal(at(10, 27, 12, 15)) {
		t.Fatalf("间隔 Next = %v, %v", next, ok)
	}
	loaded[2].Done(at(11, 1, 8, 0))

	// 3. 保存执行结果并重新加载：已处理的触发点与停用的一次性任务不再触发。
	if err := schedule.Save(dir, loaded); err != nil {
		t.Fatal(err)
	}
	reloaded, err := schedule.Load(dir)
	if err != nil || len(reloaded) != len(saved) {
		t.Fatalf("重载失败：%v, %v", reloaded, err)
	}
	if got, _ := reloaded[0].Due(dstTrigger.Add(time.Minute)); !got.IsZero() {
		t.Fatalf("已保存的触发点重载后仍触发：%v", got)
	}
	if reloaded[2].Enabled {
		t.Fatal("一次性任务保存重载后应保持停用")
	}
	if got, _ := reloaded[2].Due(at(11, 1, 8, 1)); !got.IsZero() {
		t.Fatalf("停用的一次性任务重载后仍触发：%v", got)
	}
}

// 读不了的文件（权限、临时不可读）不是损坏：原样留在原处，不改名，返回读取的错误。
func TestUnreadableFileIsNotRenamed(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("需要可由权限阻止读取文件的环境")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, schedule.File)
	if err := schedule.Save(
		dir, []schedule.Task{{ID: "a", Name: "n", Prompt: "p", Cwd: "/"}},
	); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	tasks, err := schedule.Load(dir)
	if tasks != nil || err == nil {
		t.Fatalf("Load = %v, %v，期望没有任务并给出错误", tasks, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("读不了的文件不应被改名：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, schedule.File+".bad")); err == nil {
		t.Error("读不了的文件不应出现 .bad")
	}
}

// 损坏的文件改名保留，不能被之后的保存覆盖。
func TestCorruptFileIsKept(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, schedule.File), []byte("{坏的"), 0o600); err != nil {
		t.Fatal(err)
	}
	tasks, err := schedule.Load(dir)
	if tasks != nil || err == nil {
		t.Fatalf("Load = %v, %v，期望没有任务并给出错误", tasks, err)
	}
	backupPath := filepath.Join(dir, schedule.File+".bad")
	if data, err := os.ReadFile(backupPath); err != nil || string(data) != "{坏的" {
		t.Errorf("备份 = %q, %v，期望保留原内容", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, schedule.File)); err == nil {
		t.Error("损坏的文件还在原处")
	}
}
