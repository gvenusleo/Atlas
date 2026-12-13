package gui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/schedule"
)

// 这个文件是定时任务在界面里的状态与逻辑：存取、到点触发、在后台建任务会话并发出用户消息、
// 任务会话的列表。判定哪一刻该触发在 schedule 里，视图的绘制在 tasksview.go。

// checkEvery 是检查有没有任务到点的间隔；触发最多晚这么久。
const checkEvery = 30 * time.Second

// taskRun 是任务的一次触发在 chat 上留下的记录：触发时任务的样子、触发点，以及标题改过没有。
type taskRun struct {
	task    schedule.Task
	at      time.Time // 触发点；立即运行时是现在
	titled  bool
	sending bool // 已建会话，第一条消息还在提交
}

// historyStep 是历史标签里每次多列出的条数。
const historyStep = 20

// tasksPage 是定时任务视图的状态。
type tasksPage struct {
	list []schedule.Task
	form *taskForm       // 正在新建或编辑的任务；没有时不弹对话框
	tab  *ui.Signal[int] // 视图选中的标签：0 是任务，1 是历史

	modelConfig    *config.Settings
	modelConfigGen int

	deleteID   string
	deleteOpen *ui.Signal[bool]

	// launched 是各任务最近一次触发的会话，用来判断上一次是否还在运行；
	// errs 是各任务最近一次触发失败的原因，只在内存里。
	launched map[string]*chat
	errs     map[string]string

	// detail 是任务面板里打开的任务，空表示在任务列表。
	detail string

	// history 是已读进来的任务会话，按更新时间倒序：historyOwner 不为空时只有这个任务的，
	// 否则是全部任务的。historyNext 是接着读的游标，空表示读完了；historyShown 是列出的条数；
	// historyGen 让过时的读取结果作废。
	history        []protocol.SessionInfo
	historyOwner   string
	historyNext    string
	historyShown   int
	historyGen     int
	historyLoading bool
}

// loadTasks 读取配置目录下的定时任务；读不了或文件损坏时没有任务，原因弹出提示。
func (a *App) loadTasks() {
	a.tasks = tasksPage{
		tab:          ui.NewSignal(0),
		deleteOpen:   ui.NewSignal(false),
		launched:     map[string]*chat{},
		errs:         map[string]string{},
		historyShown: historyStep,
	}
	dir, err := config.Dir()
	if err == nil {
		a.tasks.list, err = schedule.Load(dir)
	}
	if err != nil {
		a.showToast(err.Error())
	}
	a.bumpTasks()
}

// saveTasks 保存定时任务；失败只提示，任务在本次运行里仍有效。文件很小，在主线程同步写。
func (a *App) saveTasks() {
	dir, err := config.Dir()
	if err == nil {
		err = schedule.Save(dir, a.tasks.list)
	}
	if err != nil {
		a.showToast("保存定时任务失败：" + err.Error())
	}
	a.bumpTasks()
}

// openTasks 把主区换成定时任务视图，先看到列表。
func (a *App) openTasks() {
	if a.current != nil {
		setSig(a.current.usageOpen, false)
	}
	a.closeWorktreePicker()
	a.dialog.clearTransient()
	a.setShowTasks(true)
	a.tasks.form, a.tasks.detail = nil, ""
	a.bumpTasks()
	a.evictIdleChats()
	a.scopeHistory("")
	a.loadTaskModelConfig()
}

// openTask 打开任务的面板，历史换成这个任务的；closeTask 回到任务列表，历史换回全部任务的。
func (a *App) openTask(id string) {
	a.tasks.detail = id
	a.bumpTasks()
	a.scopeHistory(id)
	a.loadTaskModelConfig()
}

func (a *App) openTaskForm(form *taskForm) {
	a.tasks.form = form
	a.bumpTasks()
	a.loadTaskModelConfig()
}

// loadTaskModelConfig 在打开入口时刷新配置，避免视图重建时发生磁盘读取。
func (a *App) loadTaskModelConfig() {
	win := a.win
	if win == nil {
		return
	}
	a.tasks.modelConfigGen++
	gen := a.tasks.modelConfigGen
	go func() {
		cfg, _ := config.Load()
		win.Update(func() {
			if a.tasks.modelConfigGen == gen {
				a.tasks.modelConfig = cfg
				a.bumpTasks()
			}
		})
	}()
}

func (a *App) taskModelChoices(modelRef, thinking string) []modelChoice {
	choices := []modelChoice{{label: "默认"}}
	if cfg := a.tasks.modelConfig; cfg != nil && len(cfg.Providers) > 0 {
		for _, provider := range slices.Sorted(maps.Keys(cfg.Providers)) {
			models := cfg.Providers[provider].Models
			for _, id := range slices.Sorted(maps.Keys(models)) {
				m := models[id]
				choices = append(choices, modelChoice{
					value: provider + "/" + id, label: cmp.Or(m.Name, id),
					thinking: configModelThinking(m),
				})
			}
		}
	} else if a.current != nil && a.current.agentID == "" {
		if opt, ok := a.current.option(protocol.ConfigModel); ok {
			for _, v := range opt.Options {
				choices = append(choices, modelChoice{
					value: v.Value, label: v.Name, thinking: protocolModelThinking(v.Thinking),
				})
			}
		}
	}
	if modelRef != "" && !slices.ContainsFunc(choices, func(m modelChoice) bool {
		return m.value == modelRef
	}) {
		label := modelRef
		if _, id, err := config.ParseModel(modelRef); err == nil {
			label = id
		}
		choices = append(choices, modelChoice{value: modelRef, label: label})
	}
	for i := 1; i < len(choices); i++ {
		choice := &choices[i]
		var current string
		if choice.value == modelRef {
			current = thinking
		}
		choice.thinking = taskThinkingChoices(choice.thinking, current)
	}
	return choices
}

func taskThinkingChoices(choices []thinkingChoice, current string) []thinkingChoice {
	if len(choices) == 0 && current == "" {
		return nil
	}
	out := append([]thinkingChoice{{label: "默认"}}, choices...)
	if !slices.ContainsFunc(out, func(choice thinkingChoice) bool {
		return choice.value == current
	}) {
		out = append(out, thinkingChoice{value: current, label: thinkingDisplayName(current)})
	}
	return out
}

func (a *App) pickTaskDirectory(f *taskForm) {
	win := a.win
	options := mygo.OpenDialogOptions{
		Parent: win, Title: "选择工作目录", DefaultPath: f.cwd.Peek(), Directory: true,
	}
	go func() {
		paths, err := mygo.Dialog.Open(options)
		if err == nil && len(paths) > 0 {
			win.Update(func() {
				if a.tasks.form == f {
					f.cwd.Set(paths[0])
				}
			})
		}
	}()
}

func (a *App) closeTask() {
	a.tasks.detail = ""
	a.bumpTasks()
	a.scopeHistory("")
}

// scopeHistory 换一个范围重读历史：owner 是任务的标识，为空时是全部任务。
func (a *App) scopeHistory(owner string) {
	p := &a.tasks
	p.historyOwner, p.history, p.historyNext, p.historyShown = owner, nil, "", historyStep
	a.bumpTasks()
	a.refreshHistory()
}

// tasksNeedLook 报告有没有任务会话运行结束而还没看过（出错的也算）：侧栏的入口据此画状态点。
func (a *App) tasksNeedLook() bool {
	for _, ch := range a.chats {
		if ch.job != nil && ch.unread {
			return true
		}
	}
	for _, b := range a.badges {
		if b.scheduled && b.unread {
			return true
		}
	}
	return false
}

// refreshHistory 重新从头读取任务会话的第一页，历史据此更新；已经读进来的更早的几页丢掉，
// 需要时再点“显示更多”。
func (a *App) refreshHistory() {
	a.readHistory("", func(resp protocol.ListSessionsResponse) {
		a.tasks.history = resp.Sessions
		a.tasks.historyNext = resp.NextCursor
	})
}

// loadMoreHistory 接着读更早的一页，接在已读进来的后面。
func (a *App) loadMoreHistory() {
	p := &a.tasks
	if p.historyNext == "" {
		return
	}
	a.readHistory(p.historyNext, func(resp protocol.ListSessionsResponse) {
		p.history = append(p.history, resp.Sessions...)
		p.historyNext = resp.NextCursor
	})
}

// readHistory 在后台读一页任务会话，成功时在主线程调用 apply；读的时候又有新的读取开始，
// 这次的结果就作废。
func (a *App) readHistory(cursor string, apply func(protocol.ListSessionsResponse)) {
	p := &a.tasks
	p.historyGen++
	gen := p.historyGen
	p.historyLoading = true
	a.bumpTasks()
	req := protocol.ListSessionsRequest{
		Type: protocol.SessionScheduled, OwnerID: p.historyOwner, Cursor: cursor}
	go func() {
		resp, err := a.service.ListSessions(context.Background(), req)
		a.win.Update(func() {
			if gen != p.historyGen {
				return
			}
			p.historyLoading = false
			if err != nil {
				a.bumpTasks()
				a.showToast("读取任务会话失败：" + err.Error())
				return
			}
			apply(resp)
			a.bumpTasks()
		})
	}()
}

// showMoreHistory 多列出一些历史；已经读进来的不够时接着往前读。
func (a *App) showMoreHistory() {
	p := &a.tasks
	p.historyShown += historyStep
	a.bumpTasks()
	if p.historyShown > len(p.history) {
		a.loadMoreHistory()
	}
}

// watchTasks 开始定期检查有没有任务到点，窗口创建之后调用一次；启动时先检查一次，
// 刚错过一会儿的触发点也能赶上。
func (a *App) watchTasks() {
	a.win.Update(a.checkTasks)
	go func() {
		for range time.Tick(checkEvery) {
			a.win.Update(a.checkTasks)
		}
	}()
}

// checkTasks 触发到点的任务。触发点先记为已处理再触发，同一个触发点不会处理两次。
func (a *App) checkTasks() {
	p, now := &a.tasks, time.Now()
	changed := false
	for i := range p.list {
		task := &p.list[i]
		if at, fire := task.Due(now); fire && !a.branchSwitchPending(task.Cwd, "") {
			task.Done(at)
			changed = true
			a.runTask(*task, at)
		}
	}
	if changed {
		a.saveTasks()
	}
	a.evictIdleChats()
}

func (a *App) runTaskNow(task schedule.Task) {
	a.startTaskRun(task, time.Now(), true)
}

func (a *App) runTask(task schedule.Task, at time.Time) {
	a.startTaskRun(task, at, false)
}

func (a *App) startTaskRun(task schedule.Task, at time.Time, show bool) {
	if a.branchSwitchPending(task.Cwd, "") {
		a.showToast(branchSwitchWait)
		return
	}
	p := &a.tasks
	if a.worktreeBlocked(task.Cwd) {
		p.errs[task.ID] = "工作树正在维护，已跳过这一次"
	} else if prev := p.launched[task.ID]; prev != nil && prev.inFlight() {
		p.errs[task.ID] = "上一次还在运行，已跳过这一次"
	} else {
		delete(p.errs, task.ID)
	}
	if reason := p.errs[task.ID]; reason != "" {
		a.bumpTasks()
		if show {
			a.showToast(reason)
		}
		return
	}
	if show && !a.leave() {
		return
	}
	a.keys++
	ch := newChat("chat-"+strconv.Itoa(a.keys), "", task.Cwd, "", "Atlas")
	ch.job = &taskRun{task: task, at: at}
	p.launched[task.ID] = ch
	if show {
		a.setShowTasks(false)
		setSig(a.fromTasksSig, true)
		a.setCurrent(ch)
		a.touchChat(ch)
		a.showToast("已启动任务“" + task.Name + "”")
	}
	a.bumpTasks()
	a.start(ch)
}

// inFlight 报告会话还没结束：正在运行，或者还在建。
func (ch *chat) inFlight() bool {
	return ch.run.Running || ch.job != nil && ch.job.sending || ch.id == "" && ch.err == ""
}

// sendTask 在任务会话建好之后换上任务指定的模型与思考深度，再发出用户消息；任何一步失败，
// 这次触发作废。
func (a *App) sendTask(ch *chat) {
	task, id := ch.job.task, ch.id
	ch.job.sending = true
	go func() {
		ctx := context.Background()
		err := a.configureTask(ctx, id, task)
		if err == nil {
			_, err = a.service.SendPrompt(ctx, protocol.SendPromptRequest{
				SessionID: id, Prompt: []protocol.ContentBlock{protocol.Text(task.Prompt)}})
		}
		a.win.Update(func() {
			ch.job.sending = false
			if err != nil {
				a.failTask(ch, err)
				return
			}
			a.evictIdleChats()
		})
	}()
}

// configureTask 把会话的模型与思考深度换成任务指定的；任务没指定的保持默认。
func (a *App) configureTask(ctx context.Context, id string, task schedule.Task) error {
	if task.Model == "" && task.Thinking == "" {
		return nil
	}
	req := protocol.SetConfigOptionRequest{
		SessionID: id, ConfigID: protocol.ConfigModel, Value: task.Model, Thinking: task.Thinking,
	}
	kind := "模型"
	if task.Model == "" {
		req.ConfigID, req.Value, req.Thinking = protocol.ConfigThinking, task.Thinking, ""
		kind = "思考深度"
	}
	if _, err := a.service.SetConfigOption(ctx, req); err != nil {
		return fmt.Errorf("设置%s失败：%w", kind, err)
	}
	return nil
}

// failTask 记录触发失败的原因，并丢弃失败会话及其后台监视。
func (a *App) failTask(ch *chat, err error) {
	ch.err = err.Error()
	a.tasks.errs[ch.job.task.ID] = ch.err
	a.bumpTasks()
	a.discard(ch)
}

// titleTask 在任务会话保存了第一条消息（标题随之更新）之后，把标题改成触发的日期时间：
// 每次触发的用户消息一样，自动取的标题分不出来；任务名由视图里的分组给出。只改一次。
func (a *App) titleTask(ch *chat) {
	job := ch.job
	if job == nil || job.titled {
		return
	}
	job.titled = true
	id, title := ch.id, job.at.Format("01-02 15:04")
	go func() {
		err := a.service.RenameSession(context.Background(),
			protocol.RenameSessionRequest{SessionID: id, Title: title})
		a.win.Update(func() {
			if err != nil {
				a.showToast("任务会话改标题失败：" + err.Error())
			}
			a.refreshHistory()
			a.evictIdleChats()
		})
	}()
}

// setEnabled 启用或停用任务；重新启用的任务从现在起算，停用期间的触发点不算错过。
func (a *App) setEnabled(id string, on bool) {
	i := slices.IndexFunc(a.tasks.list, func(t schedule.Task) bool { return t.ID == id })
	if i < 0 {
		return
	}
	task := &a.tasks.list[i]
	if on && a.worktreeBlocked(task.Cwd) {
		a.showToast("工作树正在维护，请稍后再启用定时任务")
		a.bumpTasks()
		return
	}
	task.Enabled = on
	if on {
		task.Created, task.LastRun = time.Now(), time.Time{}
	}
	a.saveTasks()
}

// removeTask 删除任务和它的全部任务会话：先删会话，都删掉了才把任务从清单里去掉，这样会话
// 删不掉时（核心拒绝删正在运行的，比如用户正在里面聊）任务还在，会话不会变成找不到主人的孤儿。
// 任务最近一次触发的会话还在运行时直接不删。
func (a *App) removeTask(id string) {
	p := &a.tasks
	if prev := p.launched[id]; prev != nil && prev.inFlight() {
		a.showToast("任务正在运行，等这一轮结束再删除")
		return
	}
	go func() {
		ids, err := a.deleteRuns(context.Background(), id)
		a.win.Update(func() {
			for _, id := range ids {
				a.dropChat(id)
			}
			defer a.refreshHistory()
			if err != nil {
				a.showToast("没有删除任务，它的任务会话没删干净：" + err.Error())
				return
			}
			p.list = slices.DeleteFunc(p.list, func(t schedule.Task) bool { return t.ID == id })
			if p.detail == id {
				a.closeTask() // 删的是面板里打开的任务
			}
			delete(p.launched, id)
			delete(p.errs, id)
			a.saveTasks()
		})
	}()
}

// deleteRuns 逐页读出任务的全部任务会话并删除，返回已删除的会话；出错时停下。taskID 不能为空：
// 列表里空的属主不筛选，会读出所有任务的会话。
func (a *App) deleteRuns(ctx context.Context, taskID string) (deleted []string, err error) {
	if taskID == "" {
		return nil, errors.New("缺少任务标识")
	}
	req := protocol.ListSessionsRequest{Type: protocol.SessionScheduled, OwnerID: taskID}
	for {
		resp, err := a.service.ListSessions(ctx, req)
		if err != nil {
			return deleted, err
		}
		for _, info := range resp.Sessions {
			del := protocol.DeleteSessionRequest{SessionID: info.SessionID}
			if err := a.service.DeleteSession(ctx, del); err != nil {
				return deleted, err
			}
			deleted = append(deleted, info.SessionID)
		}
		// 已删的不会再出现在列表里，从头再读，直到读空。
		if len(resp.Sessions) == 0 {
			return deleted, nil
		}
	}
}

// ruleKinds 是规则选择的各项，次序与表单上的一致。
var ruleKinds = []struct {
	kind  schedule.Kind
	label string
}{
	{schedule.Interval, "间隔"}, {schedule.Daily, "每天"},
	{schedule.Weekly, "每周"}, {schedule.Once, "一次"},
}

type taskForm struct {
	id                string // 空表示新建
	name, prompt, cwd *ui.Signal[string]
	kind              *ui.Signal[int]          // ruleKinds 里选中的一项
	every             *ui.Signal[string]       // 间隔的分钟数，保存时才解析
	at                *ui.Signal[time.Time]    // 每天、每周的时刻；一次的日期与时刻
	weekday           *ui.Signal[time.Weekday] // 每周的星期几，界面一次选一天
	model, thinking   *ui.Signal[string]       // 空表示默认
	err               *ui.Signal[string]
	dateOpen          *ui.Signal[bool] // 日历是不是展开着
	discardOpen       *ui.Signal[bool] // 放弃未保存表单确认框
	initial           taskFormSnap
}

type taskFormSnap struct {
	name, prompt, cwd string
	kind              int
	every             string
	at                time.Time
	weekday           time.Weekday
	model, thinking   string
}

func (f *taskForm) snapshot() taskFormSnap {
	return taskFormSnap{
		name: f.name.Get(), prompt: f.prompt.Get(), cwd: f.cwd.Get(),
		kind: f.kind.Get(), every: f.every.Get(), at: f.at.Get(),
		weekday: f.weekday.Get(), model: f.model.Get(), thinking: f.thinking.Get(),
	}
}

func (f *taskForm) dirty() bool {
	if f == nil {
		return false
	}
	cur := f.snapshot()
	return cur.name != f.initial.name || cur.prompt != f.initial.prompt ||
		cur.cwd != f.initial.cwd || cur.kind != f.initial.kind ||
		cur.every != f.initial.every || !cur.at.Equal(f.initial.at) ||
		cur.weekday != f.initial.weekday || cur.model != f.initial.model ||
		cur.thinking != f.initial.thinking
}

// newTaskForm 是新建任务的表单：每天早上 9 点，在默认的工作目录。
func newTaskForm(cwd string, now time.Time) *taskForm {
	f := &taskForm{
		name:        ui.NewSignal(""),
		prompt:      ui.NewSignal(""),
		cwd:         ui.NewSignal(cwd),
		kind:        ui.NewSignal(1),
		every:       ui.NewSignal("60"),
		at:          ui.NewSignal(time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, now.Location())),
		weekday:     ui.NewSignal(time.Monday),
		model:       ui.NewSignal(""),
		thinking:    ui.NewSignal(""),
		err:         ui.NewSignal(""),
		dateOpen:    ui.NewSignal(false),
		discardOpen: ui.NewSignal(false),
	}
	f.initial = f.snapshot()
	return f
}

// formOf 是编辑 task 的表单。
func formOf(task schedule.Task, now time.Time) *taskForm {
	f := newTaskForm(task.Cwd, now)
	f.id = task.ID
	f.name.Set(task.Name)
	f.prompt.Set(task.Prompt)
	f.model.Set(task.Model)
	f.thinking.Set(task.Thinking)
	for i, k := range ruleKinds {
		if k.kind == task.Rule.Kind {
			f.kind.Set(i)
		}
	}
	r := task.Rule
	switch r.Kind {
	case schedule.Interval:
		f.every.Set(strconv.Itoa(r.Every))
	case schedule.Daily, schedule.Weekly:
		if tm, err := time.Parse("15:04", r.At); err == nil {
			f.at.Set(time.Date(now.Year(), now.Month(), now.Day(), tm.Hour(), tm.Minute(), 0, 0,
				now.Location()))
		}
		f.weekday.Set(r.Day)
	case schedule.Once:
		f.at.Set(r.Time)
	}
	f.initial = f.snapshot()
	return f
}

// task 由表单得到任务，不合法时返回原因。规则从保存的这一刻起算：创建时刻记为现在，
// 之前的触发点都不再算。
func (f *taskForm) task(now time.Time) (schedule.Task, error) {
	task := schedule.Task{
		ID:       f.id,
		Name:     strings.TrimSpace(f.name.Peek()),
		Prompt:   strings.TrimSpace(f.prompt.Peek()),
		Cwd:      f.cwd.Peek(),
		Model:    f.model.Peek(),
		Thinking: f.thinking.Peek(),
		Enabled:  true,
		Created:  now,
	}
	if task.ID == "" {
		task.ID = uuid.NewV7().String()
	}
	rule := schedule.Rule{Kind: ruleKinds[f.kind.Peek()].kind}
	at := f.at.Peek()
	switch rule.Kind {
	case schedule.Interval:
		every, err := strconv.Atoi(strings.TrimSpace(f.every.Peek()))
		if err != nil {
			return schedule.Task{}, errors.New("间隔要填整数的分钟数")
		}
		rule.Every = every
	case schedule.Daily:
		rule.At = at.Format("15:04")
	case schedule.Weekly:
		rule.At = at.Format("15:04")
		rule.Day = f.weekday.Peek()
	case schedule.Once:
		rule.Time = at.Truncate(time.Minute)
		if !rule.Time.After(now) {
			return schedule.Task{}, errors.New("触发的时间要晚于现在")
		}
	}
	task.Rule = rule
	return task, task.Validate()
}

// saveForm 保存表单：新建的加到列表末尾，编辑的换掉原来的（启用与否不变）。
func (a *App) saveForm() {
	p := &a.tasks
	if p.form == nil {
		return
	}
	task, err := p.form.task(time.Now())
	if err != nil {
		p.form.err.Set(err.Error())
		return
	}
	if a.worktreeBlocked(task.Cwd) {
		p.form.err.Set("工作树正在维护，请稍后再保存定时任务")
		return
	}
	same := func(old schedule.Task) bool { return old.ID == task.ID }
	if i := slices.IndexFunc(p.list, same); i >= 0 {
		task.Enabled = p.list[i].Enabled
		p.list[i] = task
	} else {
		p.list = append(p.list, task)
	}
	delete(p.errs, task.ID)
	p.form = nil
	a.saveTasks()
}
