// Package systemprompt 加载指令和技能目录，组装 Atlas 的系统提示词。
package systemprompt

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gvenusleo/atlas/internal/skills"
)

const (
	primaryIdentity  = "你是名为 Atlas 的通用助手，通过工具和技能帮助用户完成任务。"
	subagentIdentity = "你是 Atlas 派发的后台子代理，通过工具和技能独立完成给定子任务。"

	commonToolRules = `- 修改已有文件前，先读取相关内容。
- 列目录和搜索文件使用 shell，读取文件内容使用 read。
- 新建文件或完整重写使用 write，局部替换使用 edit。
- 同一文件的多处独立修改，尽量合并为一次 edit 调用。
- 互不依赖的工具调用，在同一轮内一并发出；需要用到前一个调用结果的，留到下一轮。
- read 返回截断提示时，按提示继续读取所需部分。
- 工具执行失败时，根据错误信息处理；无法完成时说明原因。
- 完成操作后进行必要验证，区分已验证的结果和未验证的判断。`

	primaryExtraWorkRules = `- 消息里的 @路径 指工作目录下的文件或目录（含空白时写作 @"路径"，可附 #L行号 或 #L起-L止 指明行范围），内容不在消息里：
  文件用 read 读取，目录用 shell 列出。
- 回复简洁，明确指出相关文件路径。`

	subagentExtraWorkRules = "- 与主会话共享工作目录但没有主对话历史，无法直接向用户提问，也不能再派发子代理；" +
		"严守给定文件范围，避免留下空壳或无法编译的占位文件；" +
		"遇到信息不足或阻塞时如实说明原因与已查证事实，不要反问或等待确认。\n" +
		"- 只有你的最终回复会回传给主会话，回复须简洁、结构清晰，明确列出结论、关键依据及相关文件路径。"

	parentSubagentPrompt = "子代理：\n" +
		"- 仅在有可独立并行的调研、排查或长耗时子任务，或需隔离大量中间输出时使用 subagent；" +
		"简单或强耦合的改动直接自行完成。\n" +
		"- 子代理看不到主对话历史，调用 start 前先确定清晰契约，" +
		"在 prompt 中一次性给足背景、目标、约束、文件范围与期望输出；" +
		"不要先派发再靠 send 补充设计或高频微操，send 仅用于纠偏或结束后追问。\n" +
		"- 子代理与当前会话共享工作目录，多路并发以只读调研为主。" +
		"涉及写代码时，先落盘并确保上游公共接口可编译，" +
		"再只对彼此无编译与测试耦合的少量独立任务并行派发，避免互相打断构建。\n" +
		"- subagent 异步执行，不要用 shell 休眠、list 轮询，" +
		"或反复用 read/git diff 盯梢子代理的中间改动，也不要越界修改其负责的文件。\n" +
		"- 派发后或只收到部分结果时，只做不依赖其余结果的工作；" +
		"无法继续就直接结束本轮，等待系统通过 <subagent_notification> 自动唤醒。" +
		"无需逐个汇报进度，收齐结果后核实结论、统一汇报，并对最终交付负责。"

	instructionHead = "指令文件：\n" +
		"- AGENTS.md 提供用户可覆盖的默认指令；全局文件作用于整个会话，目录中的文件作用于该目录及其子目录。\n"
	instructionTail = "\n- 处理工作目录的子目录前，检查目标路径上是否有尚未加载的 AGENTS.md，并用 read 读取。"

	primaryInstructionRules = instructionHead +
		"- 同一事项冲突时，优先级从高到低为：用户会话中的明确要求、任务所在目录的指令、上层目录的指令、全局指令；不冲突的指令继续生效。" +
		instructionTail

	subagentInstructionRules = instructionHead +
		"- 同一事项冲突时，优先级从高到低为：当前任务中的明确要求、任务所在目录的指令、上层目录的指令、全局指令；不冲突的指令继续生效。" +
		instructionTail

	primaryBasePrompt = primaryIdentity + "\n\n工作方式：\n" +
		commonToolRules + "\n" + primaryExtraWorkRules +
		"\n\n" + parentSubagentPrompt + "\n\n" + primaryInstructionRules

	subagentBasePrompt = subagentIdentity + "\n\n工作方式：\n" +
		commonToolRules + "\n" + subagentExtraWorkRules +
		"\n\n" + subagentInstructionRules
)

const maxInstructionBytes = 10 << 20

// Resources 是一次资源发现的结果，系统提示词和 skills 来自同一份快照。
type Resources struct {
	SystemPrompt         string // 主会话系统提示词（含子代理调度指引）
	SubagentSystemPrompt string // 子代理系统提示词（不含主会话调度指引，附子代理角色说明）
	SkillsPrompt         string // SystemPrompt 中技能目录一段，供上下文占用分解单独计量
	Skills               []skills.Skill
	Diagnostics          []string
}

// Build 在会话创建或恢复时组装系统提示词，并返回供会话和 App 共用的 skills 快照。
func Build(cwd string) (Resources, error) {
	cwd, err := filepath.Abs(cwd)
	if err != nil {
		return Resources{}, fmt.Errorf("工作目录解析失败: %w", err)
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return Resources{}, fmt.Errorf("%s 检查失败: %w", cwd, err)
	}
	if !info.IsDir() {
		return Resources{}, fmt.Errorf("%s 不是目录", cwd)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Resources{}, fmt.Errorf("定位主目录失败: %w", err)
	}

	instructions, instructionErrors := loadInstructions(home, cwd)
	discoveredSkills, skillErrors := skills.Discover(cwd, home)
	var diagnostics []string
	for _, err := range append(instructionErrors, skillErrors...) {
		diagnostics = append(diagnostics, err.Error())
	}
	skillsPrompt, err := skills.FormatPrompt(discoveredSkills)
	if err != nil {
		return Resources{}, err
	}

	var tail []string
	if len(instructions) > 0 {
		tail = append(tail, "用户与工作区指令：\n\n"+strings.Join(instructions, "\n\n"))
	}
	if skillsPrompt != "" {
		tail = append(tail, skillsPrompt)
	}

	environment := struct {
		XMLName xml.Name `xml:"environment"`
		Cwd     string   `xml:"cwd"`
		OS      string   `xml:"os"`
	}{Cwd: cwd, OS: runtime.GOOS}
	data, err := xml.MarshalIndent(environment, "", "  ")
	if err != nil {
		return Resources{}, fmt.Errorf("运行环境生成失败: %w", err)
	}
	tail = append(tail, string(data))

	joinPrompt := func(base string) string {
		sections := make([]string, 0, 1+len(tail))
		sections = append(sections, base)
		sections = append(sections, tail...)
		return strings.Join(sections, "\n\n")
	}
	return Resources{
		SystemPrompt:         joinPrompt(primaryBasePrompt),
		SubagentSystemPrompt: joinPrompt(subagentBasePrompt),
		SkillsPrompt:         skillsPrompt,
		Skills:               discoveredSkills,
		Diagnostics:          diagnostics,
	}, nil
}

// loadInstructions 先加载全局的 ~/.atlas/AGENTS.md，再按根目录到工作目录加载各级的 AGENTS.md。
func loadInstructions(home, cwd string) ([]string, []error) {
	globalPath := filepath.Join(home, ".atlas", "AGENTS.md")
	global, err := readInstruction(globalPath, "整个会话")
	var diagnostics []error
	if err != nil {
		diagnostics = append(diagnostics, err)
	}
	var instructions []string
	if global != "" {
		instructions = append(instructions, global)
	}

	var dirs []string
	for dir := cwd; ; dir = filepath.Dir(dir) {
		dirs = append(dirs, dir)
		if filepath.Dir(dir) == dir {
			break
		}
	}
	slices.Reverse(dirs)
	for _, dir := range dirs {
		path := filepath.Join(dir, "AGENTS.md")
		if path == globalPath {
			continue
		}
		instruction, err := readInstruction(path, dir)
		if err != nil {
			diagnostics = append(diagnostics, err)
			continue
		}
		if instruction != "" {
			instructions = append(instructions, instruction)
		}
	}
	return instructions, diagnostics
}

// readInstruction 略过缺失或空文件；来源、作用范围和正文通过 XML 编码保留。
func readInstruction(path, scope string) (string, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		// 只有路径本身不存在才略过，失效符号链接属于读取错误。
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			return "", nil
		}
	}
	if err != nil {
		return "", fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s 不是普通文件", path)
	}
	if info.Size() > maxInstructionBytes {
		return "", fmt.Errorf("%s 文件大小超过 10 MiB 限制", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("打开 %s 失败: %w", path, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxInstructionBytes+1))
	if err != nil {
		return "", fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	if len(data) > maxInstructionBytes {
		return "", fmt.Errorf("%s 文件大小超过 10 MiB 限制", path)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%s 不是 UTF-8 文本", path)
	}
	content := strings.TrimPrefix(string(data), "\uFEFF")
	if strings.TrimSpace(content) == "" {
		return "", nil
	}

	instruction := struct {
		XMLName xml.Name `xml:"instructions"`
		Path    string   `xml:"path,attr"`
		Scope   string   `xml:"scope,attr"`
		Content string   `xml:",chardata"`
	}{Path: path, Scope: scope, Content: "\n" + content + "\n"}
	encoded, err := xml.Marshal(instruction)
	if err != nil {
		return "", fmt.Errorf("%s 指令生成失败: %w", path, err)
	}
	return string(encoded), nil
}
