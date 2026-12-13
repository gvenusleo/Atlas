package gui

import "testing"

func TestCLIUserPathOwnership(t *testing.T) {
	const dir = `C:\Program Files\Atlas\bin`
	const raw = `%LOCALAPPDATA%\Atlas\bin;;"D:\Other Tools";C:\Users\me\bin;`
	original := cliPath{value: raw}
	added := original.update(dir, true)
	if added.value != dir+";"+raw || added.owned != dir || !added.owns(dir) ||
		added.update(dir, true) != added {
		t.Fatalf("安装应优先使用随包 CLI 且不能重复添加：%+v", added)
	}
	if got := added.update(dir, false); got != original {
		t.Fatalf("卸载未保留原有 PATH：%+v", got)
	}
	edited := cliPath{value: `"` + dir + `\";` + raw, owned: dir}
	if !edited.contains(dir) || edited.owns(dir) {
		t.Fatalf("用户编辑过的条目不得再视为 Atlas 归属：%+v", edited)
	}
	if got := edited.update(dir, false); got.value != edited.value || got.owned != "" {
		t.Fatalf("卸载不得移除用户编辑过的条目，且应清理归属记录：%+v", got)
	}
	manual := cliPath{value: raw + `"c:/PROGRAM FILES/Atlas/bin/"`}
	if manual.owns(dir) || manual.update(dir, true) != manual ||
		manual.update(dir, false) != manual {
		t.Fatal("不得重复添加或移除用户自行配置的目录")
	}
	moved := added.update(`D:\Atlas\bin`, true)
	if moved.value != `D:\Atlas\bin;`+raw || moved.update(dir, false) != moved {
		t.Fatalf("更换安装目录后旧应用不得移除新的条目：%+v", moved)
	}
	if got := (cliPath{}).update(dir, true).update(dir, false); got != (cliPath{}) {
		t.Fatalf("空 PATH 未还原：%+v", got)
	}
}
