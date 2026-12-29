//go:build android

package mobile

import (
	"cmp"
	"context"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/ws"
)

const getpropTimeout = 500 * time.Millisecond

func detectDeviceInfo() (ws.DeviceInfo, bool) {
	props, ok := readAndroidProps()
	market := cmp.Or(
		props["ro.product.marketname"],
		props["ro.config.marketing_name"],
		props["ro.product.vendor.marketname"],
		props["ro.product.odm.marketname"],
	)
	model := formatAndroidModel(
		market,
		props["ro.product.brand"],
		props["ro.product.manufacturer"],
		props["ro.product.model"],
	)
	if model == "" && mygo.App.IsReady() {
		if label := strings.TrimSpace(mygo.Screen.PrimaryDisplay().Label); label != "" {
			model = label
		}
	}
	osVer := strings.TrimSpace(props["ro.build.version.release"])
	cacheable := ok && (model != "" || osVer != "")
	return ws.DeviceInfo{
		Name:      cmp.Or(model, "Android 设备"),
		Platform:  "Android",
		Model:     model,
		OSVersion: osVer,
	}, cacheable
}

func readAndroidProps() (map[string]string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), getpropTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/system/bin/getprop").Output()
	if err != nil {
		out, err = exec.CommandContext(ctx, "getprop").Output()
		if err != nil {
			return nil, false
		}
	}
	want := map[string]bool{
		"ro.product.marketname":        true,
		"ro.config.marketing_name":     true,
		"ro.product.vendor.marketname": true,
		"ro.product.odm.marketname":    true,
		"ro.product.brand":             true,
		"ro.product.manufacturer":      true,
		"ro.product.model":             true,
		"ro.build.version.release":     true,
	}
	res := make(map[string]string, len(want))
	for line := range strings.SplitSeq(string(out), "\n") {
		k, v, ok := strings.Cut(line, "]: [")
		if !ok {
			continue
		}
		key := strings.TrimPrefix(strings.TrimSpace(k), "[")
		if !want[key] {
			continue
		}
		val := strings.TrimSuffix(strings.TrimSpace(v), "]")
		if val != "" {
			res[key] = val
		}
	}
	return res, true
}

// formatAndroidModel 结合市场名、品牌、制造商与型号构造简洁可读的 Android 设备名。
func formatAndroidModel(marketName, brand, manufacturer, model string) string {
	if m := strings.TrimSpace(marketName); m != "" {
		return m
	}
	model = strings.TrimSpace(model)
	vendor := cmp.Or(strings.TrimSpace(brand), strings.TrimSpace(manufacturer))
	if model == "" {
		return titleVendor(vendor)
	}
	if vendor == "" {
		return model
	}
	if strings.Contains(strings.ToLower(model), strings.ToLower(vendor)) {
		return model
	}
	return titleVendor(vendor) + " " + model
}

func titleVendor(vendor string) string {
	v := strings.TrimSpace(vendor)
	if v == "" {
		return ""
	}
	switch strings.ToLower(v) {
	case "oneplus":
		return "OnePlus"
	case "iqoo":
		return "iQOO"
	case "oppo":
		return "OPPO"
	case "vivo":
		return "vivo"
	case "realme":
		return "realme"
	case "redmi":
		return "Redmi"
	case "huawei":
		return "HUAWEI"
	case "honor":
		return "HONOR"
	case "xiaomi":
		return "Xiaomi"
	case "samsung":
		return "Samsung"
	case "google":
		return "Google"
	case "nothing":
		return "Nothing"
	case "motorola":
		return "Motorola"
	case "sony":
		return "Sony"
	case "asus":
		return "ASUS"
	case "meizu":
		return "Meizu"
	case "lenovo":
		return "Lenovo"
	case "nubia":
		return "nubia"
	}
	if strings.ToLower(v) == v {
		if r, size := utf8.DecodeRuneInString(v); r != utf8.RuneError && unicode.IsLower(r) {
			return string(unicode.ToUpper(r)) + v[size:]
		}
	}
	return v
}
