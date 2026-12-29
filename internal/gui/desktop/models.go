package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
)

// 连接与模型各有独立草稿，写盘成功后才更新已显示的配置。

// thinkingLevels 是表单的显示顺序。配置中的首档是模型默认档，保存时须保留原顺序。
var thinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

// thinkingKind 是模型的思考深度配置方式（底层用 int，方便直接绑定到分段控件）。
type thinkingKind = int

const (
	thinkingNone   thinkingKind = iota // 不支持思考，或始终思考而不可配置
	thinkingToggle                     // 仅开关
	thinkingEffort                     // 按档位控制
)

var thinkingKinds = []thinkingKind{thinkingNone, thinkingToggle, thinkingEffort}

func thinkingKindName(kind thinkingKind) string {
	switch kind {
	case thinkingToggle:
		return "开关"
	case thinkingEffort:
		return "档位"
	}
	return "不支持"
}

// modelsPage 是“模型服务”一类的状态。
type modelsPage struct {
	cfg             *config.Settings // 打开设置页时读到的，保存成功后更新；读不了时为空
	snapshot        []byte           // 与 cfg 同时读取的原始内容，用于保存时检查外部修改冲突
	keys            map[string]bool  // 各服务是否有可用的 API Key（auth.json 或内联 api_key）
	pickModel       string           // 默认模型下拉中选中的模型引用，空表示自动
	pickThinking    string           // 默认模型下拉中选中的思考深度，空表示模型默认
	pickCacheTTL    *ui.Signal[int]  // 全局默认缓存失效时间（秒），0 表示停用
	pickSubagentMax *ui.Signal[int]  // 子代理单轮最多请求次数，0 表示不限制
	loadErr         string
	saveErr         string
	refreshErr      string
	provider        string // 当前服务，空表示总览
	providerForm    *providerSettingsForm
	modelForm       *modelSettingsForm
	leaveOpen       *ui.Signal[bool]
	nextCategory    int
	nextProvider    string
	deleteOpen      *ui.Signal[bool]
	serviceScroll   *ui.ScrollState
	modelScroll     *ui.ScrollState
	formScroll      *ui.ScrollState
	focusService    string
	focusModel      string
	focusAddModel   bool
}

func newModelsPage() modelsPage {
	return modelsPage{
		pickCacheTTL:    ui.NewSignal(0),
		pickSubagentMax: ui.NewSignal(config.DefaultSubagentMaxRequests),
		leaveOpen:       ui.NewSignal(false),
		deleteOpen:      ui.NewSignal(false),
		serviceScroll:   ui.NewScrollState(),
		modelScroll:     ui.NewScrollState(),
		formScroll:      ui.NewScrollState(),
	}
}

// loadModels 读入 settings.json 与各服务的凭据状态。文件缺失视为零配置；读取或校验失败时
// 仅提示原因，避免覆盖不识别的配置。
func (a *App) loadModels() {
	p := &a.settings.models
	p.loadErr = ""
	dir, err := config.Dir()
	if err != nil {
		p.loadErr = err.Error()
		a.bumpSettings()
		return
	}
	cfg, snapshot, err := config.LoadSnapshot(dir)
	if err != nil {
		p.loadErr = err.Error()
		a.bumpSettings()
		return
	}
	p.cfg, p.snapshot = cfg, snapshot
	p.pickModel, p.pickThinking = cfg.DefaultModel, cfg.DefaultThinking
	p.pickCacheTTL.Set(int(cfg.EffectiveCacheTTL().Seconds()))
	p.pickSubagentMax.Set(cfg.EffectiveSubagentMaxRequests())
	p.refreshKeys(dir)
	a.bumpSettings()
}

// refreshKeys 更新各服务是否具备可用的 API Key（优先 auth.json，其次内联 api_key）。
func (p *modelsPage) refreshKeys(dir string) {
	p.keys = map[string]bool{}
	keys, _ := config.ReadAPIKeys(dir)
	for name, prov := range p.cfg.Providers {
		p.keys[name] = keys[name] != "" || prov.APIKey != ""
	}
}

func (p *modelsPage) providerNames() []string {
	return slices.Sorted(maps.Keys(p.cfg.Providers))
}

func (p *modelsPage) hasDraft() bool {
	return p.providerForm.dirty() || p.modelForm.dirty()
}

func (a *App) openProvider(name string) {
	p := &a.settings.models
	p.provider = name
	p.saveErr = ""
	p.modelScroll = ui.NewScrollState()
	p.focusModel, p.focusAddModel = "", false
	a.bumpSettings()
}

func (a *App) goBackModelSettings() {
	p := &a.settings.models
	provider := ""
	if p.providerForm != nil || p.modelForm != nil {
		provider = p.provider
	}
	a.leaveModelSettings(categoryModels, provider)
}

func (a *App) leaveModelSettings(category int, provider string) {
	p := &a.settings.models
	if p.hasDraft() {
		p.nextCategory, p.nextProvider = category, provider
		p.leaveOpen.Set(true)
		a.bumpSettings()
		return
	}
	a.finishLeavingModelSettings(category, provider)
}

func (a *App) finishLeavingModelSettings(category int, provider string) {
	s := &a.settings
	p := &s.models
	s.setCategory(category)
	if provider == "" {
		p.focusService = p.provider
	} else if p.modelForm != nil {
		p.focusModel = p.modelForm.origID
		p.focusAddModel = p.focusModel == ""
	}
	p.provider = provider
	p.providerForm, p.modelForm = nil, nil
	p.leaveOpen.Set(false)
	p.deleteOpen.Set(false)
	p.saveErr = ""
	a.bumpSettings()
}

func (a *App) chooseSettingsCategory() {
	s := &a.settings
	next := s.navCategory.Peek()
	cur := s.currentCategory()
	if next == cur {
		return
	}
	if cur == categoryModels {
		s.navCategory.Set(cur)
		a.leaveModelSettings(next, s.models.provider)
		return
	}
	if cur == categoryAgents {
		s.navCategory.Set(cur)
		a.leaveAgentSettings(next)
		return
	}
	s.setCategory(next)
	a.bumpSettings()
}

// defaultModelChoices 构建“默认模型”两级选择器的候选项：首项为“自动”，其后按服务列出模型。
func (p *modelsPage) defaultModelChoices() []modelChoice {
	choices := []modelChoice{{value: "", label: "自动"}}
	for _, name := range p.providerNames() {
		models := p.cfg.Providers[name].Models
		for _, id := range slices.Sorted(maps.Keys(models)) {
			ref := name + "/" + id
			label := cmp.Or(models[id].Name, id)
			thinking := configModelThinking(models[id])
			if p.pickModel == ref && p.pickThinking != "" &&
				!slices.ContainsFunc(thinking, func(c thinkingChoice) bool {
					return c.value == p.pickThinking
				}) && len(thinking) > 0 {
				thinking = append(thinking, thinkingChoice{
					value: p.pickThinking, label: thinkingDisplayName(p.pickThinking),
				})
			}
			choices = append(choices, modelChoice{value: ref, label: label, thinking: thinking})
		}
	}
	if p.pickModel != "" && !slices.ContainsFunc(choices, func(c modelChoice) bool {
		return c.value == p.pickModel
	}) {
		label := p.pickModel
		if _, id, err := config.ParseModel(p.pickModel); err == nil {
			label = id
		}
		var thinking []thinkingChoice
		if p.pickThinking != "" {
			thinking = []thinkingChoice{{
				value: p.pickThinking, label: thinkingDisplayName(p.pickThinking),
			}}
		}
		choices = append(choices, modelChoice{
			value: p.pickModel, label: label, thinking: thinking,
		})
	}
	return choices
}

// effectiveDefaultThinking 返回当前选中的默认模型实际生效的思考深度，与核心默认行为对齐。
func (p *modelsPage) effectiveDefaultThinking(ref, thinking string) string {
	if ref == "" {
		return ""
	}
	provider, id, err := config.ParseModel(ref)
	if err != nil {
		return thinking
	}
	m, ok := p.cfg.Providers[provider].Models[id]
	if !ok {
		return thinking
	}
	choices := configModelThinking(m)
	if len(choices) == 0 {
		return ""
	}
	if slices.ContainsFunc(choices, func(c thinkingChoice) bool { return c.value == thinking }) {
		return thinking
	}
	return choices[0].value
}

// commitModels 在配置副本上执行修改并写盘；若期间磁盘配置被外部修改则拒绝覆盖。
func (a *App) commitModels(edit func(next *config.Settings), changes ...config.KeyChange) error {
	p := &a.settings.models
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	next := *p.cfg
	next.Providers = maps.Clone(p.cfg.Providers)
	if next.Providers == nil {
		next.Providers = map[string]config.Provider{}
	}
	edit(&next)
	snapshot, err := config.SaveSettings(dir, &next, p.snapshot, changes...)
	if snapshot == nil {
		p.refreshKeys(dir)
		return err
	}
	p.cfg, p.snapshot = &next, snapshot
	a.tasks.modelConfigGen++
	a.tasks.modelConfig = &next
	p.pickModel, p.pickThinking = next.DefaultModel, next.DefaultThinking
	setSig(p.pickCacheTTL, int(next.EffectiveCacheTTL().Seconds()))
	setSig(p.pickSubagentMax, next.EffectiveSubagentMaxRequests())
	p.refreshKeys(dir)
	if err != nil {
		a.toastSettingsError(err.Error())
	}
	a.refreshOptions()
	a.bumpSettings()
	return nil
}

// chooseDefaultModel 在默认模型或思考深度变化后立即保存。
func (a *App) chooseDefaultModel(model, thinking string) {
	p := &a.settings.models
	if model == p.pickModel && thinking == p.pickThinking {
		return
	}
	p.pickModel, p.pickThinking = model, thinking
	p.saveErr = ""
	if err := a.commitModels(func(next *config.Settings) {
		next.DefaultModel, next.DefaultThinking = model, thinking
	}); err != nil {
		p.saveErr = "保存失败：" + err.Error()
		p.pickModel, p.pickThinking = p.cfg.DefaultModel, p.cfg.DefaultThinking
	}
	a.bumpSettings()
}

var cacheTTLPresets = []int{0, 300, 600, 1800, 3600}

func (p *modelsPage) cacheTTLOptions() []int {
	options := slices.Clone(cacheTTLPresets)
	cur := 0
	if p.pickCacheTTL != nil {
		cur = p.pickCacheTTL.Get()
	}
	if !slices.Contains(options, cur) {
		options = append(options, cur)
		slices.Sort(options)
	}
	return options
}

func formatCacheTTL(seconds int) string {
	switch seconds {
	case 0:
		return "停用"
	case int(config.DefaultCacheTTL.Seconds()):
		return "30 分钟（默认）"
	}
	if seconds%3600 == 0 {
		return fmt.Sprintf("%d 小时", seconds/3600)
	}
	if seconds%60 == 0 {
		return fmt.Sprintf("%d 分钟", seconds/60)
	}
	return fmt.Sprintf("%d 秒", seconds)
}

func (a *App) chooseCacheTTL() {
	p := &a.settings.models
	if p.cfg == nil || p.pickCacheTTL == nil {
		return
	}
	prev := int(p.cfg.EffectiveCacheTTL().Seconds())
	chosen := p.pickCacheTTL.Peek()
	if chosen == prev {
		return
	}
	p.saveErr = ""
	if err := a.commitModels(func(next *config.Settings) {
		if chosen == int(config.DefaultCacheTTL.Seconds()) {
			next.CacheTTLSeconds = nil
		} else {
			next.CacheTTLSeconds = new(chosen)
		}
	}); err != nil {
		p.saveErr = "保存失败：" + err.Error()
		p.pickCacheTTL.Set(prev)
		a.bumpSettings()
	}
}

var subagentMaxPresets = []int{0, 50, 100, 200, 500}

func (p *modelsPage) subagentMaxOptions() []int {
	options := slices.Clone(subagentMaxPresets)
	cur := config.DefaultSubagentMaxRequests
	if p.pickSubagentMax != nil {
		cur = p.pickSubagentMax.Get()
	}
	if !slices.Contains(options, cur) {
		options = append(options, cur)
		slices.Sort(options)
	}
	return options
}

func formatSubagentMax(n int) string {
	switch n {
	case 0:
		return "不限制"
	case config.DefaultSubagentMaxRequests:
		return fmt.Sprintf("%d 次（默认）", n)
	default:
		return fmt.Sprintf("%d 次", n)
	}
}

func (a *App) chooseSubagentMax() {
	p := &a.settings.models
	if p.cfg == nil || p.pickSubagentMax == nil {
		return
	}
	prev := p.cfg.EffectiveSubagentMaxRequests()
	chosen := p.pickSubagentMax.Peek()
	if chosen == prev {
		return
	}
	p.saveErr = ""
	if err := a.commitModels(func(next *config.Settings) {
		if chosen == config.DefaultSubagentMaxRequests {
			next.SubagentMaxRequests = nil
		} else {
			next.SubagentMaxRequests = new(chosen)
		}
	}); err != nil {
		p.saveErr = "保存失败：" + err.Error()
		p.pickSubagentMax.Set(prev)
		a.bumpSettings()
	}
}

// providerSettingsForm 保留连接参数和打开编辑页时的凭据快照。
type providerSettingsForm struct {
	orig                         string
	name, baseURL, key           *ui.Signal[string]
	inlineKey                    string
	api                          *ui.Signal[config.WireAPI]
	apis                         []config.WireAPI
	keys                         map[string]string
	keysErr                      error
	showKey                      *ui.Signal[bool]
	nameErr, urlErr, keyErr, err string
	rev                          *ui.Signal[int]
	initial                      providerFormSnap
}

type providerFormSnap struct {
	name, baseURL, key string
	api                config.WireAPI
}

func (f *providerSettingsForm) snapshot() providerFormSnap {
	return providerFormSnap{
		name:    f.name.Get(),
		baseURL: f.baseURL.Get(),
		key:     f.key.Get(),
		api:     f.api.Get(),
	}
}

func (f *providerSettingsForm) dirty() bool {
	if f == nil {
		return false
	}
	return f.snapshot() != f.initial
}

func (a *App) editProvider(name string) {
	p := &a.settings.models
	if p.cfg == nil {
		return
	}
	f := &providerSettingsForm{
		name:    ui.NewSignal(""),
		baseURL: ui.NewSignal(""),
		key:     ui.NewSignal(""),
		api:     ui.NewSignal(config.WireAPIOpenAIResponses),
		apis:    slices.Clone(supportedWireAPIs),
		showKey: ui.NewSignal(false),
		rev:     ui.NewSignal(0),
	}
	if name != "" {
		prov := p.cfg.Providers[name]
		f.orig, f.inlineKey = name, prov.APIKey
		f.name.Set(name)
		f.baseURL.Set(prov.BaseURL)
		if prov.WireAPI != "" {
			f.api.Set(prov.WireAPI)
			if !slices.Contains(f.apis, prov.WireAPI) {
				f.apis = append(f.apis, prov.WireAPI)
			}
		}
	}
	dir, err := config.Dir()
	if err == nil {
		f.keys, err = config.ReadAPIKeys(dir)
	}
	f.key.Set(cmp.Or(f.keys[name], f.inlineKey))
	f.keysErr = err
	if err != nil {
		f.keyErr = "无法读取 API Key：" + err.Error()
	}
	f.initial = f.snapshot()
	p.saveErr = ""
	p.formScroll = ui.NewScrollState()
	p.providerForm = f
	a.bumpSettings()
}

func (f *providerSettingsForm) validate(cfg *config.Settings) (string, config.Provider, bool) {
	f.nameErr, f.urlErr, f.keyErr, f.err = "", "", "", ""
	name := strings.TrimSpace(f.name.Peek())
	switch {
	case name == "":
		f.nameErr = "请输入服务名称"
	case strings.Contains(name, "/"):
		f.nameErr = "服务名称不能包含 /"
	default:
		if _, exists := cfg.Providers[name]; exists && name != f.orig {
			f.nameErr = "已存在名为 " + name + " 的服务"
		}
	}
	base := strings.TrimSpace(f.baseURL.Peek())
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		f.urlErr = "请输入以 http:// 或 https:// 开头的有效地址"
	}
	if f.nameErr != "" || f.urlErr != "" {
		bump(f.rev)
		return "", config.Provider{}, false
	}
	models := map[string]config.Model{}
	if f.orig != "" && len(cfg.Providers[f.orig].Models) > 0 {
		models = maps.Clone(cfg.Providers[f.orig].Models)
	}
	prov := config.Provider{WireAPI: f.api.Peek(), BaseURL: base, Models: models}
	if f.keepInline() {
		prov.APIKey = f.inlineKey
	}
	return name, prov, true
}

func (f *providerSettingsForm) originalKey(name string) *string {
	if value, ok := f.keys[name]; ok {
		return new(value)
	}
	return nil
}

// keepInline 报告此次保存是否保留原内联 api_key：凭据未修改时原样保留，改动后迁移至 auth.json。
func (f *providerSettingsForm) keepInline() bool {
	return f.inlineKey != "" &&
		strings.TrimSpace(f.key.Peek()) == cmp.Or(f.keys[f.orig], f.inlineKey)
}

func (f *providerSettingsForm) keyChanges(name string, renamed bool) ([]config.KeyChange, error) {
	key := strings.TrimSpace(f.key.Peek())
	inlineOnly := f.keepInline() && f.keys[f.orig] == ""
	if f.keysErr != nil && (!inlineOnly && key != "" || renamed) {
		return nil, f.keysErr
	}
	if inlineOnly {
		if renamed && f.keys[name] != "" {
			return []config.KeyChange{{Name: name, Before: f.originalKey(name)}}, nil
		}
		return nil, nil
	}
	var changes []config.KeyChange
	if key != "" && (renamed || key != f.keys[f.orig]) {
		changes = append(changes, config.KeyChange{
			Name: name, Before: f.originalKey(name), After: new(key),
		})
	}
	if f.orig != "" && (renamed || key == "" && f.keys[f.orig] != "") {
		changes = append(changes, config.KeyChange{
			Name: f.orig, Before: f.originalKey(f.orig),
		})
	}
	return changes, nil
}

func (a *App) saveProvider() {
	p := &a.settings.models
	f := p.providerForm
	if f == nil || p.cfg == nil {
		return
	}
	name, prov, ok := f.validate(p.cfg)
	if !ok {
		return
	}
	renamed := f.orig != "" && f.orig != name
	changes, err := f.keyChanges(name, renamed)
	if err != nil {
		f.keyErr = err.Error()
		bump(f.rev)
		return
	}
	err = a.commitModels(func(next *config.Settings) {
		if renamed {
			delete(next.Providers, f.orig)
			if rest, ok := strings.CutPrefix(next.DefaultModel, f.orig+"/"); ok {
				next.DefaultModel = name + "/" + rest
			}
		}
		next.Providers[name] = prov
	}, changes...)
	if err != nil {
		f.err = "保存失败：" + err.Error()
		bump(f.rev)
		return
	}
	p.saveErr = ""
	if p.provider != name {
		a.openProvider(name)
	}
	p.focusAddModel = len(prov.Models) == 0
	p.providerForm = nil
	a.bumpSettings()
}

func (a *App) requestProviderDeletion() {
	p := &a.settings.models
	f := p.providerForm
	if f == nil || f.orig == "" {
		return
	}
	if f.keysErr != nil {
		p.saveErr = "无法删除服务：" + f.keysErr.Error()
		bump(f.rev)
		return
	}
	p.deleteOpen.Set(true)
	a.bumpSettings()
}

// deleteProvider 删除服务及其保存在 auth.json 中的 API Key。
func (a *App) deleteProvider(f *providerSettingsForm) {
	p := &a.settings.models
	name := f.orig
	p.saveErr = ""
	change := config.KeyChange{Name: name, Before: f.originalKey(name)}
	err := a.commitModels(func(next *config.Settings) {
		delete(next.Providers, name)
		if strings.HasPrefix(next.DefaultModel, name+"/") {
			next.DefaultModel, next.DefaultThinking = "", ""
		}
	}, change)
	if err != nil {
		p.saveErr = "删除服务失败：" + err.Error()
		bump(f.rev)
		a.bumpSettings()
		return
	}
	p.providerForm = nil
	a.openProvider("")
}

// modelSettingsForm 保留原模型元数据，以便保存时保留表单没有提供的字段。
type modelSettingsForm struct {
	provider, origID                        string
	id, name, context, output               *ui.Signal[string]
	images                                  *ui.Signal[bool]
	kind                                    *ui.Signal[thinkingKind]
	levels                                  []*ui.Signal[bool]
	orig                                    config.Model
	images0                                 bool
	kind0                                   thinkingKind
	levels0                                 []bool
	idErr, contextErr, outputErr, levelsErr string
	err                                     string
	capabilitiesOpen                        *ui.Signal[bool]
	rev                                     *ui.Signal[int]
	initial                                 modelFormSnap
}

type modelFormSnap struct {
	id, name, context, output string
	images                    bool
	kind                      thinkingKind
	levels                    []bool
}

func (f *modelSettingsForm) levelBools() []bool {
	out := make([]bool, len(f.levels))
	for i, sig := range f.levels {
		out[i] = sig.Get()
	}
	return out
}

func (f *modelSettingsForm) snapshot() modelFormSnap {
	return modelFormSnap{
		id: f.id.Get(), name: f.name.Get(), context: f.context.Get(), output: f.output.Get(),
		images: f.images.Get(), kind: f.kind.Get(), levels: f.levelBools(),
	}
}

func (f *modelSettingsForm) dirty() bool {
	if f == nil {
		return false
	}
	base := f.initial
	return f.id.Get() != base.id || f.name.Get() != base.name ||
		f.context.Get() != base.context || f.output.Get() != base.output ||
		f.images.Get() != base.images || f.kind.Get() != base.kind ||
		!slices.Equal(f.levelBools(), base.levels)
}

func (a *App) editModel(id string) {
	p := &a.settings.models
	provider := p.provider
	if p.cfg == nil {
		return
	}
	prov, ok := p.cfg.Providers[provider]
	if !ok {
		return
	}
	levels := make([]*ui.Signal[bool], len(thinkingLevels))
	for i := range levels {
		levels[i] = ui.NewSignal(false)
	}
	f := &modelSettingsForm{
		provider:         provider,
		id:               ui.NewSignal(""),
		name:             ui.NewSignal(""),
		context:          ui.NewSignal(""),
		output:           ui.NewSignal(""),
		images:           ui.NewSignal(false),
		kind:             ui.NewSignal(thinkingNone),
		levels:           levels,
		levels0:          make([]bool, len(thinkingLevels)),
		capabilitiesOpen: ui.NewSignal(false),
		rev:              ui.NewSignal(0),
	}
	if id != "" {
		m, exists := prov.Models[id]
		if !exists {
			return
		}
		f.populate(id, m)
		f.capabilitiesOpen.Set(f.images.Peek() || f.kind.Peek() != thinkingNone ||
			f.context.Peek() != "" || f.output.Peek() != "" || len(m.ReasoningOptions) > 0)
	}
	f.initial = f.snapshot()
	p.saveErr = ""
	p.formScroll = ui.NewScrollState()
	p.modelForm = f
	a.bumpSettings()
}

func (f *modelSettingsForm) capabilitiesSummary() string {
	var parts []string
	if f.images.Get() {
		parts = append(parts, "图片输入")
	}
	switch f.kind.Get() {
	case thinkingToggle:
		parts = append(parts, "思考开关")
	case thinkingEffort:
		parts = append(parts, "思考档位")
	}
	if strings.TrimSpace(f.context.Get()) != "" {
		parts = append(parts, "上下文窗口")
	}
	if strings.TrimSpace(f.output.Get()) != "" {
		parts = append(parts, "输出上限")
	}
	return strings.Join(parts, " · ")
}

func (f *modelSettingsForm) populate(id string, m config.Model) {
	f.origID, f.orig = id, m
	f.id.Set(id)
	f.name.Set(m.Name)
	if m.ContextWindow > 0 {
		f.context.Set(strconv.FormatInt(m.ContextWindow, 10))
	}
	if m.MaxOutput > 0 {
		f.output.Set(strconv.FormatInt(m.MaxOutput, 10))
	}
	f.images.Set(m.Modalities.AcceptsImages())
	for _, option := range m.ReasoningOptions {
		if option.Type != config.ReasoningTypeEffort {
			continue
		}
		for _, v := range option.Values {
			if i := slices.Index(thinkingLevels, v); i >= 0 {
				f.levels[i].Set(true)
			}
		}
	}
	f.images0, f.kind0, f.levels0 = f.images.Peek(), thinkingKindOf(m), f.levelBools()
	f.kind.Set(f.kind0)
}

func (f *modelSettingsForm) validate(prov config.Provider) (string, config.Model, bool) {
	f.idErr, f.contextErr, f.outputErr, f.levelsErr, f.err = "", "", "", "", ""
	id := strings.TrimSpace(f.id.Peek())
	switch {
	case id == "":
		f.idErr = "请输入模型 ID"
	default:
		if _, dup := prov.Models[id]; dup && id != f.origID {
			f.idErr = "该服务下已存在模型 ID " + id
		}
	}
	ctxVal, ctxErr := parseTokens(f.context.Peek())
	if ctxErr != nil {
		f.contextErr = ctxErr.Error()
	}
	outVal, outErr := parseTokens(f.output.Peek())
	if outErr != nil {
		f.outputErr = outErr.Error()
	}
	kind := f.kind.Peek()
	levels := f.levelBools()
	reasoningChanged := kind != f.kind0 || !slices.Equal(levels, f.levels0)
	if reasoningChanged && kind == thinkingEffort && !slices.Contains(levels, true) {
		f.levelsErr = "请至少选择一个思考档位"
	}
	if f.idErr != "" || f.contextErr != "" || f.outputErr != "" || f.levelsErr != "" {
		f.capabilitiesOpen.Set(f.capabilitiesOpen.Peek() || f.contextErr != "" ||
			f.outputErr != "" || f.levelsErr != "")
		bump(f.rev)
		return "", config.Model{}, false
	}
	out := f.orig
	out.Name = strings.TrimSpace(f.name.Peek())
	out.ContextWindow, out.MaxOutput = ctxVal, outVal
	if images := f.images.Peek(); images != f.images0 {
		out.Modalities.Input = withImage(out.Modalities.Input, images)
	}
	if reasoningChanged {
		f.applyThinking(&out)
	}
	return id, out, true
}

func (a *App) saveModel() {
	p := &a.settings.models
	f := p.modelForm
	if f == nil || p.cfg == nil {
		return
	}
	prov, ok := p.cfg.Providers[f.provider]
	if !ok {
		f.err = "对应的模型服务已不存在"
		bump(f.rev)
		return
	}
	id, model, valid := f.validate(prov)
	if !valid {
		return
	}
	err := a.commitModels(func(next *config.Settings) {
		cur := next.Providers[f.provider]
		cur.Models = cloneModels(cur.Models)
		if f.origID != "" && f.origID != id {
			delete(cur.Models, f.origID)
		}
		cur.Models[id] = model
		next.Providers[f.provider] = cur
		updateDefaultForModel(next, f.provider, f.origID, id, model)
	})
	if err != nil {
		f.err = "保存失败：" + err.Error()
		bump(f.rev)
		return
	}
	p.saveErr = ""
	p.modelForm = nil
	p.focusModel = id
	a.bumpSettings()
}

func cloneModels(src map[string]config.Model) map[string]config.Model {
	if len(src) == 0 {
		return map[string]config.Model{}
	}
	return maps.Clone(src)
}

func updateDefaultForModel(
	next *config.Settings, providerName, origID, newID string, model config.Model,
) {
	provider, curID, err := config.ParseModel(next.DefaultModel)
	if err != nil || provider != providerName {
		return
	}
	if curID != origID && curID != newID {
		return
	}
	next.DefaultModel = providerName + "/" + newID
	if next.DefaultThinking != "" && !slices.ContainsFunc(configModelThinking(model),
		func(c thinkingChoice) bool { return c.value == next.DefaultThinking }) {
		next.DefaultThinking = ""
	}
}

func (a *App) requestModelDeletion() {
	p := &a.settings.models
	f := p.modelForm
	if f == nil || f.origID == "" {
		return
	}
	needsConfirm := a.modelDeletionImpact(f.provider, f.origID) != "" || f.dirty()
	if needsConfirm {
		p.deleteOpen.Set(true)
		a.bumpSettings()
		return
	}
	a.deleteModel(f.provider, f.origID)
}

func (a *App) countModelTasks(provider, id string) int {
	count := 0
	for _, task := range a.tasks.list {
		if matchesModelRef(task.Model, provider, id) {
			count++
		}
	}
	return count
}

func matchesModelRef(model, provider, id string) bool {
	ref, ok := strings.CutPrefix(model, provider+"/")
	return ok && (id == "" || ref == id)
}

func (a *App) modelDeletionImpact(provider, id string) string {
	p := &a.settings.models
	var details []string
	if matchesModelRef(p.cfg.DefaultModel, provider, id) {
		details = append(details, "默认模型将改为自动")
	}
	if n := a.countModelTasks(provider, id); n > 0 {
		details = append(details, fmt.Sprintf("%d 个定时任务引用此配置，需重新选择模型", n))
	}
	return strings.Join(details, "。")
}

// deleteModel 立即从配置中删除指定模型并写盘，同时在设置窗口弹出撤销提示。
func (a *App) deleteModel(provider, id string) {
	p := &a.settings.models
	if p.cfg == nil {
		return
	}
	prov, ok := p.cfg.Providers[provider]
	if !ok {
		return
	}
	removed, exists := prov.Models[id]
	if !exists {
		return
	}
	wasDefault := p.cfg.DefaultModel == provider+"/"+id
	prevThinking := p.cfg.DefaultThinking
	p.saveErr = ""
	err := a.commitModels(func(next *config.Settings) {
		cur := next.Providers[provider]
		cur.Models = cloneModels(cur.Models)
		delete(cur.Models, id)
		next.Providers[provider] = cur
		if wasDefault {
			next.DefaultModel, next.DefaultThinking = "", ""
		}
	})
	if err != nil {
		p.saveErr = "删除模型失败：" + err.Error()
		if p.modelForm != nil {
			bump(p.modelForm.rev)
		}
		a.bumpSettings()
		return
	}
	p.modelForm = nil
	p.focusAddModel = true
	a.bumpSettings()
	a.toastSettingsUndo("已删除模型 "+cmp.Or(removed.Name, id), func() {
		a.undoDeleteModel(provider, id, removed, wasDefault, prevThinking)
	})
}

func (a *App) undoDeleteModel(
	provider, id string, removed config.Model, wasDefault bool, prevThinking string,
) {
	p := &a.settings.models
	if p.cfg == nil {
		return
	}
	prov, ok := p.cfg.Providers[provider]
	if !ok {
		p.saveErr = "无法撤销删除：模型服务已不存在"
		a.bumpSettings()
		return
	}
	if _, occupied := prov.Models[id]; occupied {
		p.saveErr = "无法撤销删除：模型 ID " + id + " 已被占用"
		a.bumpSettings()
		return
	}
	p.saveErr = ""
	if err := a.commitModels(func(next *config.Settings) {
		cur := next.Providers[provider]
		cur.Models = cloneModels(cur.Models)
		cur.Models[id] = removed
		next.Providers[provider] = cur
		if wasDefault && next.DefaultModel == "" {
			next.DefaultModel, next.DefaultThinking = provider+"/"+id, prevThinking
		}
	}); err != nil {
		p.saveErr = "撤销删除失败：" + err.Error()
		a.bumpSettings()
		return
	}
	if p.provider == provider && p.modelForm == nil && p.providerForm == nil {
		p.focusModel, p.focusAddModel = id, false
	}
	a.bumpSettings()
}

func parseTokens(text string) (int64, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n < 0 {
		return 0, errors.New("请输入非负整数")
	}
	return n, nil
}

// supportedWireAPIs 是当前桌面端可选的内置模型协议列表。
var supportedWireAPIs = []config.WireAPI{
	config.WireAPIOpenAIResponses,
	config.WireAPIOpenAICompletions,
	config.WireAPIAnthropicMessages,
}

func wireAPIName(api config.WireAPI) string {
	switch api {
	case config.WireAPIOpenAIResponses:
		return "OpenAI Responses"
	case config.WireAPIOpenAICompletions:
		return "OpenAI Chat Completions"
	case config.WireAPIAnthropicMessages:
		return "Anthropic Messages"
	default:
		return string(api) + "（当前版本不支持）"
	}
}

func wireAPIDefaultURL(api config.WireAPI) string {
	if api == config.WireAPIAnthropicMessages {
		return "https://api.anthropic.com"
	}
	return "https://api.openai.com/v1"
}

func modelCapabilitySummary(m config.Model) string {
	var parts []string
	if m.Modalities.AcceptsImages() {
		parts = append(parts, "图片")
	}
	switch thinkingKindOf(m) {
	case thinkingToggle, thinkingEffort:
		parts = append(parts, "思考")
	}
	return strings.Join(parts, " · ")
}

func withImage(in []config.Modality, on bool) []config.Modality {
	in = slices.DeleteFunc(slices.Clone(in), func(m config.Modality) bool {
		return m == config.ModalityImage
	})
	if !on {
		return in
	}
	if len(in) == 0 {
		in = []config.Modality{config.ModalityText}
	}
	return append(in, config.ModalityImage)
}

func thinkingKindOf(m config.Model) thinkingKind {
	if slices.ContainsFunc(m.ReasoningOptions, func(o config.ReasoningOption) bool {
		return o.Type == config.ReasoningTypeEffort && len(o.Values) > 0
	}) {
		return thinkingEffort
	}
	if slices.ContainsFunc(m.ReasoningOptions, func(o config.ReasoningOption) bool {
		return o.Type == config.ReasoningTypeToggle
	}) {
		return thinkingToggle
	}
	return thinkingNone
}

func (f *modelSettingsForm) applyThinking(m *config.Model) {
	options := slices.Clone(m.ReasoningOptions)
	kind := f.kind.Peek()
	levels := f.levelBools()
	var added []string
	if kind == thinkingEffort {
		for i, on := range levels {
			if on && !f.levels0[i] {
				added = append(added, thinkingLevels[i])
			}
		}
	}
	if kind != f.kind0 {
		options = slices.DeleteFunc(options, func(o config.ReasoningOption) bool {
			return o.Type == config.ReasoningTypeEffort || o.Type == config.ReasoningTypeToggle
		})
		switch kind {
		case thinkingEffort:
			option := config.ReasoningOption{Type: config.ReasoningTypeEffort, Values: added}
			options = slices.Insert(options, 0, option)
		case thinkingToggle:
			option := config.ReasoningOption{Type: config.ReasoningTypeToggle}
			options = slices.Insert(options, 0, option)
		}
	} else {
		// 新增档位只追加到最后一组，保留原有档位及其他控制方式的相对顺序。
		for i, option := range slices.Backward(options) {
			if option.Type != config.ReasoningTypeEffort {
				continue
			}
			values := slices.DeleteFunc(slices.Clone(option.Values), func(v string) bool {
				idx := slices.Index(thinkingLevels, v)
				return idx >= 0 && !levels[idx]
			})
			options[i].Values = append(values, added...)
			added = nil
		}
		options = slices.DeleteFunc(options, func(o config.ReasoningOption) bool {
			return o.Type == config.ReasoningTypeEffort && len(o.Values) == 0
		})
	}
	m.ReasoningOptions = options
}
