package desktop

import (
	"errors"
	"testing"
	"uuid"

	"golang.org/x/sys/windows/registry"
)

// 使用独立的临时注册表树，不修改运行测试的用户环境。
func TestCLIUserPathRegistry(t *testing.T) {
	name := `Software\AtlasTest-` + uuid.New().String()
	root, _, err := registry.CreateKey(registry.CURRENT_USER, name, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, key := range []string{cliRegistryKey, `Software`, `Environment`} {
			_ = registry.DeleteKey(root, key)
		}
		_ = root.Close()
		if err := registry.DeleteKey(registry.CURRENT_USER, name); err != nil {
			t.Error(err)
		}
	})
	const dir = `D:\应用\Atlas\bin`
	const raw = `%LOCALAPPDATA%\Atlas\bin;C:\Tools;`
	for _, kind := range []uint32{registry.SZ, registry.EXPAND_SZ} {
		k, _, err := registry.CreateKey(root, `Environment`, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		if kind == registry.SZ {
			err = k.SetStringValue("Path", raw)
		} else {
			err = k.SetExpandStringValue("Path", raw)
		}
		_ = k.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, install := range []bool{true, false} {
			if changed, err := updateCLIPath(root, dir, install); err != nil || !changed {
				t.Fatalf("写入失败：%v", err)
			}
			if changed, err := updateCLIPath(root, dir, install); err != nil || changed {
				t.Fatalf("重复操作改变了 PATH：%v", err)
			}
			want := cliPath{value: raw}
			if install {
				want = cliPath{value: dir + ";" + raw, owned: dir}
			}
			got, typ, err := readUserPath(root)
			if err != nil || typ != kind || got != want {
				t.Fatalf("PATH 内容、类型或归属不符：%+v，%d，%v", got, typ, err)
			}
			if !install {
				if k, err := registry.OpenKey(root, cliRegistryKey,
					registry.QUERY_VALUE); err == nil {
					_ = k.Close()
					t.Fatal("卸载后空的归属注册表键应已移除")
				} else if !errors.Is(err, registry.ErrNotExist) {
					t.Fatal(err)
				}
			}
		}
	}
	// 用户手动删掉 PATH 条目后，卸载仍应清理残留的 CLIDir 与空键。
	if changed, err := updateCLIPath(root, dir, true); err != nil || !changed {
		t.Fatalf("安装失败：%v", err)
	}
	k, _, err := registry.CreateKey(root, `Environment`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	err = k.SetExpandStringValue("Path", raw)
	_ = k.Close()
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := updateCLIPath(root, dir, false); err != nil || changed {
		t.Fatalf("仅清理残留归属时不应改写 PATH：changed=%v err=%v", changed, err)
	}
	if got, _, err := readUserPath(root); err != nil || got != (cliPath{value: raw}) {
		t.Fatalf("残留归属未清理：%+v，%v", got, err)
	}
}
