package kit_test

import (
	"context"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// 验证 QuotaSection 对 ACP 百分比窗口、零余额池隐藏、余额/消费上限明细及空池状态的渲染与响应式健康。
func TestQuotaSectionACPModes(t *testing.T) {
	store := kit.NewQuotaStore()
	themeCfg := ui.NewSignal(kit.ThemeConfig{})
	resetAt := time.Now().Add(2*time.Hour + 30*time.Minute).UTC()

	var (
		mu   sync.Mutex
		resp = protocol.GetAgentQuotaResponse{
			FetchedAt: time.Now(),
			Pools: []protocol.QuotaPool{
				{
					ID:    "codex",
					State: protocol.QuotaPoolAvailable,
					Meters: []protocol.QuotaMeter{
						{ID: "primary", Window: "PT5H", UsedPercent: new(12.0), ResetsAt: resetAt},
						{ID: "secondary", Window: "P7D", UsedPercent: new(18.0), ResetsAt: resetAt},
					},
				},
				{
					ID:    "credits",
					Label: "Credits",
					State: protocol.QuotaPoolExhausted,
					Meters: []protocol.QuotaMeter{
						{
							ID:        "balance",
							Remaining: new(0.0),
							Unit:      "credits",
							Status:    protocol.QuotaMeterExceeded,
						},
					},
				},
			},
		}
	)

	fetch := func(_ context.Context, _ protocol.GetAgentQuotaRequest) (
		protocol.GetAgentQuotaResponse, error,
	) {
		mu.Lock()
		defer mu.Unlock()
		return resp, nil
	}

	var post func(func())
	tt := ui.NewTester(func() {
		c := ui.Current()
		post = c.Post
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(kit.Space4), s.Background(s.Palette.Surface),
		).Children(func() {
			kit.QuotaSection(kit.QuotaSectionOptions{
				Store:       store,
				AgentID:     "codex",
				Title:       func() string { return "ChatGPT Plus" },
				ThemeCfg:    themeCfg,
				OnRefresh:   func() { store.Load("codex", true, fetch, post, func() bool { return true }) },
				HeaderFont:  13,
				CaptionFont: 12,
			})
		})
	}, 340, 320)
	t.Cleanup(tt.Close)
	tt.Frame()

	store.Load("codex", false, fetch, post, func() bool { return true })
	waitQuotaText(t, tt, "88%")

	// 1. 存在可用主池时，隐藏仅含零余额项的 Credits 池，且单池无 label 不显示多余分组标题。
	for _, want := range []string{"ChatGPT Plus", "5 小时", "88%", "每周", "82%"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("未渲染预期文本 %q", want)
		}
	}
	for _, hidden := range []string{"Credits", "0 credits", "Codex"} {
		if _, ok := tt.Find(hidden); ok {
			t.Fatalf("普通订阅态不应渲染冗余项 %q", hidden)
		}
	}

	// 2. 充值余额 + 月度消费上限：多池均展示，渲染金额明细与纯余额。
	mu.Lock()
	resp = protocol.GetAgentQuotaResponse{
		FetchedAt: time.Now(),
		Pools: []protocol.QuotaPool{
			{
				ID:    "codex",
				State: protocol.QuotaPoolAvailable,
				Meters: []protocol.QuotaMeter{
					{ID: "primary", Window: "PT5H", UsedPercent: new(40.0), ResetsAt: resetAt},
				},
			},
			{
				ID:    "credits",
				Label: "Credits",
				State: protocol.QuotaPoolAvailable,
				Meters: []protocol.QuotaMeter{
					{ID: "balance", Remaining: new(12.5), Unit: "credits", Status: protocol.QuotaMeterOK},
					{
						ID:     "spend_cap",
						Window: "P1M",
						Used:   new(25.0),
						Limit:  new(100.0),
						Unit:   "USD",
					},
				},
			},
		},
	}
	mu.Unlock()
	if err := tt.Click("刷新额度"); err != nil {
		t.Fatalf("点击刷新额度失败：%v", err)
	}
	waitQuotaText(t, tt, "12.5 credits")
	for _, want := range []string{"Codex", "Credits", "60%", "余额", "12.5 credits", "每月", "75%", "$75 / $100"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("多池限额与余额态未渲染预期文本 %q", want)
		}
	}

	// 3. 空 available 池不得隐藏唯一可渲染的零余额池；同时验证负余额、仅 used 与同窗口具名标签。
	mu.Lock()
	resp = protocol.GetAgentQuotaResponse{
		FetchedAt: time.Now(),
		Pools: []protocol.QuotaPool{
			{ID: "empty-avail", State: protocol.QuotaPoolAvailable},
			{
				ID:    "credits",
				Label: "Credits",
				State: protocol.QuotaPoolExhausted,
				Meters: []protocol.QuotaMeter{
					{ID: "balance", Remaining: new(0.0), Unit: "credits", Status: protocol.QuotaMeterExceeded},
				},
			},
		},
	}
	mu.Unlock()
	if err := tt.Click("刷新额度"); err != nil {
		t.Fatalf("刷新空 available 池场景失败：%v", err)
	}
	waitQuotaText(t, tt, "0 credits")

	mu.Lock()
	resp = protocol.GetAgentQuotaResponse{
		FetchedAt: time.Now(),
		Pools: []protocol.QuotaPool{
			{
				ID:    "codex",
				State: protocol.QuotaPoolAvailable,
				Meters: []protocol.QuotaMeter{
					{ID: "opus", Label: "Opus", Window: "PT5H", UsedPercent: new(10.0)},
					{ID: "sonnet", Label: "Sonnet", Window: "PT5H", UsedPercent: new(30.0)},
				},
			},
			{
				ID:    "billing",
				Label: "账单",
				Meters: []protocol.QuotaMeter{
					{ID: "balance", Remaining: new(-5.0), Unit: "USD", Status: protocol.QuotaMeterExceeded},
					{ID: "spent", Label: "本月", Used: new(25.0), Unit: "USD"},
				},
			},
		},
	}
	mu.Unlock()
	if err := tt.Click("刷新额度"); err != nil {
		t.Fatalf("刷新边界计量场景失败：%v", err)
	}
	waitQuotaText(t, tt, "-$5")
	for _, want := range []string{"Opus", "90%", "Sonnet", "70%", "-$5", "已用 $25"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("边界计量态未渲染预期文本 %q", want)
		}
	}

	// 4. 空 meter 但带 exhausted 状态的池：展示“已耗尽”。
	mu.Lock()
	resp = protocol.GetAgentQuotaResponse{
		FetchedAt: time.Now(),
		Pools: []protocol.QuotaPool{
			{ID: "codex", Label: "Codex", State: protocol.QuotaPoolExhausted},
		},
	}
	mu.Unlock()
	if err := tt.Click("刷新额度"); err != nil {
		t.Fatalf("再次点击刷新额度失败：%v", err)
	}
	waitQuotaText(t, tt, "已耗尽")

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("存在未追踪信号读取：%+v", untracked)
	}
	if staticEffects := tt.StaticEffects(); len(staticEffects) > 0 {
		t.Fatalf("存在静态无依赖 Effect：%+v", staticEffects)
	}
}

// 验证桌面浮层宽度（240 DIP）下：Antigravity 等后端返回的泛化周期英文标签会被折叠为简短中文，
// 且即使存在超长自定义标签，百分比与倒计时也不被压缩截断。
func TestQuotaSectionDesktopNarrowLayout(t *testing.T) {
	store := kit.NewQuotaStore()
	themeCfg := ui.NewSignal(kit.ThemeConfig{})
	reset5h := time.Now().Add(3*time.Hour + 25*time.Minute).UTC()
	reset7d := time.Now().Add(5*24*time.Hour + 22*time.Hour + 41*time.Minute).UTC()

	resp := protocol.GetAgentQuotaResponse{
		FetchedAt: time.Now(),
		Pools: []protocol.QuotaPool{
			{
				ID:    "Gemini Models",
				Label: "Gemini Models",
				Meters: []protocol.QuotaMeter{
					{
						ID:          "gemini-5h",
						Label:       "Five Hour Limit Remaining",
						Window:      "PT5H",
						UsedPercent: new(10.0),
						ResetsAt:    reset5h,
					},
					{
						ID:          "gemini-weekly",
						Label:       "Weekly Limit Remaining",
						Window:      "P7D",
						UsedPercent: new(17.0),
						ResetsAt:    reset7d,
					},
				},
			},
			{
				ID:    "Custom Models",
				Label: "Custom Models",
				Meters: []protocol.QuotaMeter{
					{
						ID:          "long-custom",
						Label:       "Very Long Custom Model Quota Remaining",
						UsedPercent: new(15.0),
						ResetsAt:    reset7d,
					},
				},
			},
		},
	}

	fetch := func(_ context.Context, _ protocol.GetAgentQuotaRequest) (
		protocol.GetAgentQuotaResponse, error,
	) {
		return resp, nil
	}

	var post func(func())
	tt := ui.NewTester(func() {
		c := ui.Current()
		post = c.Post
		ui.Column().Style(
			s.Width(240), s.Padding(kit.Space3), s.Background(s.Palette.Surface),
		).Children(func() {
			kit.QuotaSection(kit.QuotaSectionOptions{
				Store:           store,
				AgentID:         "antigravity",
				Title:           func() string { return "Google AI Ultra" },
				ThemeCfg:        themeCfg,
				OnRefresh:       func() {},
				HeaderFont:      kit.UISize,
				CaptionFont:     kit.CaptionSize,
				SectionGap:      kit.Space2,
				GroupGap:        kit.Space3,
				ActionSlotSize:  20,
				ActionIconSize:  kit.IconXS,
				LoadingIconSize: kit.IconSM,
				ScrollMaxHeight: 240,
			})
		})
	}, 240, 360)
	t.Cleanup(tt.Close)
	tt.Frame()

	store.Load("antigravity", false, fetch, post, func() bool { return true })
	waitQuotaText(t, tt, "90%")

	// 1. Antigravity 泛化周期标签应折叠为中文周期名，不显示冗长英文。
	for _, want := range []string{"5 小时", "每周", "90%", "83%"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("未渲染预期文本 %q", want)
		}
	}
	for _, raw := range []string{"Five Hour Limit Remaining", "Weekly Limit Remaining"} {
		if _, ok := tt.Find(raw); ok {
			t.Fatalf("泛化周期标签 %q 未折叠为中文周期名", raw)
		}
	}

	// 2. 长自定义标签行中，百分比与重置倒计时不得被压缩到小于自然宽度。
	refPct, ok := tt.Find("90%")
	if !ok {
		t.Fatal("未找到基准百分比 90%")
	}
	longPct, ok := tt.Find("85%")
	if !ok {
		t.Fatal("未找到长标签行百分比 85%")
	}
	if longPct.W+0.5 < refPct.W {
		t.Fatalf("长标签挤压了百分比宽度：85%% 宽 %.1f < 基准 90%% 宽 %.1f", longPct.W, refPct.W)
	}
	longLabel, ok := tt.Find("Very Long Custom Model Quota Remaining")
	if !ok {
		t.Fatal("未找到长自定义标签")
	}
	if longLabel.W <= 0 || longLabel.W >= 200 {
		t.Fatalf("长自定义标签应在可用空间内收缩截断，实际宽度 %.1f", longLabel.W)
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("存在未追踪信号读取：%+v", untracked)
	}
	if staticEffects := tt.StaticEffects(); len(staticEffects) > 0 {
		t.Fatalf("存在静态无依赖 Effect：%+v", staticEffects)
	}
}

func waitQuotaText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if _, ok := tt.Find(text); ok {
			return
		}
		tt.Advance(16 * time.Millisecond)
	}
	t.Fatalf("等待界面文本 %q 超时", text)
}
