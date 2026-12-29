package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/store"
)

const (
	defaultListLimit   = 50
	defaultSearchLimit = 20
	defaultShowLimit   = 200
	maxOutputBytes     = 10 << 10
	previewMaxRunes    = 80
	snippetMaxRunes    = 240
	snippetsPerMessage = 3
)

var defaultExcludeKinds = []string{"system_prompt", "mask"}

type commonOpts struct {
	sessionID string
	dbPath    string
	jsonOut   bool
}

type historyItem struct {
	Seq        int64                 `json:"seq"`
	Kind       string                `json:"kind"`
	Timestamp  time.Time             `json:"timestamp,omitzero"`
	Calls      []string              `json:"calls,omitempty"`
	ToolName   string                `json:"tool_name,omitempty"`
	ToolCallID string                `json:"tool_call_id,omitempty"`
	IsError    bool                  `json:"is_error,omitzero"`
	Bytes      int                   `json:"bytes,omitzero"`
	Lines      int                   `json:"lines,omitzero"`
	Images     int                   `json:"images,omitzero"`
	Subagent   *agent.SubagentResult `json:"subagent,omitempty"`
	Preview    string                `json:"preview,omitempty"`
}

type searchMatch struct {
	historyItem
	Snippets []string `json:"snippets"`
}

const (
	listUsage   = "用法：atlas history list [--from N] [--to M] [--offset N] [--limit N] [--all]"
	searchUsage = "用法：atlas history search <关键词> [--from N] [--to M] [--limit N]"
	showUsage   = "用法：atlas history show <seq|from..to> [--offset N] [--byte-offset N] [--limit N]"
	toolUsage   = "用法：atlas history tool <call_id> [--offset N] [--byte-offset N] [--limit N]"
)

func runHistory(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printHistoryUsage(stdout)
		return 0
	}
	switch args[0] {
	case "list":
		return runHistoryList(args[1:], stdout, stderr)
	case "search":
		return runHistorySearch(args[1:], stdout, stderr)
	case "show":
		return runHistoryShow(args[1:], stdout, stderr)
	case "tool":
		return runHistoryTool(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "未知 history 子命令 %q，请运行 atlas history --help 查看用法\n", args[0])
		return 2
	}
}

func printHistoryUsage(w io.Writer) {
	fmt.Fprintln(w, `用法：atlas history <子命令> [参数]

子命令：
  list    列出历史消息目录（--from N --to M --offset N --limit N --all）
  search  在历史消息中检索关键词（<query> --from N --to M --limit N）
  show    查看指定序号或区间的消息正文（<seq|from..to> --offset N --byte-offset N --limit N）
  tool    查看指定工具调用结果正文（<call_id> --offset N --byte-offset N --limit N）

通用参数：
  --session <id>   会话标识（默认读取 $ATLAS_SESSION_ID）
  --db <path>      数据库路径（默认读取 $ATLAS_DB 或 ~/.atlas/atlas.db）
  --json           以 JSON 格式输出`)
}

func newHistoryFlags(name string, opts *commonOpts) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.sessionID, "session", os.Getenv("ATLAS_SESSION_ID"), "会话标识")
	fs.StringVar(&opts.dbPath, "db", os.Getenv("ATLAS_DB"), "数据库路径")
	fs.BoolVar(&opts.jsonOut, "json", false, "JSON 输出")
	return fs
}

func handleParseErr(err error, usage string, stdout, stderr io.Writer) int {
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "参数错误：%v\n", err)
	return 2
}

func validSeqRange(from, to int64) bool {
	return from >= 0 && to >= 0 && (to == 0 || from <= to)
}

// parseFlags 支持位置参数与标志参数混排，避免模型按不同顺序传参时解析失败。
func parseFlags(fs *flag.FlagSet, args []string) error {
	valueFlags := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		bf, ok := f.Value.(interface{ IsBoolFlag() bool })
		valueFlags[f.Name] = !(ok && bf.IsBoolFlag())
	})
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			posArgs = append(posArgs, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if strings.Contains(name, "=") {
			flagArgs = append(flagArgs, arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
		if valueFlags[name] && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	// 位置参数前显式插入 "--"，避免形如 "-- -race" 的位置参数在重排后再次被当作标志解析。
	if len(posArgs) > 0 {
		flagArgs = append(flagArgs, "--")
		flagArgs = append(flagArgs, posArgs...)
	}
	return fs.Parse(flagArgs)
}

func explicitCommonFlags(fs *flag.FlagSet, opts commonOpts) string {
	var parts []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "session":
			parts = append(parts, "--session "+formatShellArg(opts.sessionID))
		case "db":
			parts = append(parts, "--db "+formatShellArg(opts.dbPath))
		}
	})
	return strings.Join(parts, " ")
}

func formatShellArg(s string) string {
	if s == "" {
		return `""`
	}
	for _, r := range s {
		if r <= ' ' || strings.ContainsRune(`"'\$`+"`", r) {
			return strconv.Quote(s)
		}
	}
	return s
}

func appendFlagSuffix(base, suffix string) string {
	if suffix == "" {
		return base
	}
	return base + " " + suffix
}

func listNextCmd(common string, from, to int64, all bool) string {
	parts := []string{"atlas history list"}
	if from > 0 {
		parts = append(parts, fmt.Sprintf("--from %d", from))
	}
	if to > 0 {
		parts = append(parts, fmt.Sprintf("--to %d", to))
	}
	if all {
		parts = append(parts, "--all")
	}
	if common != "" {
		parts = append(parts, common)
	}
	return strings.Join(parts, " ")
}

func openHistoryDB(ctx context.Context, opts commonOpts) (*store.DB, string, error) {
	if strings.TrimSpace(opts.sessionID) == "" {
		return nil, "", errors.New("缺少会话标识：请传入 --session 或设置 ATLAS_SESSION_ID")
	}
	dbPath := strings.TrimSpace(opts.dbPath)
	if dbPath == "" {
		dir, err := config.Dir()
		if err != nil {
			return nil, "", err
		}
		dbPath = filepath.Join(dir, "atlas.db")
	}
	db, err := store.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return nil, "", err
	}
	return db, opts.sessionID, nil
}

func runHistoryList(args []string, stdout, stderr io.Writer) int {
	var opts commonOpts
	var from, to int64
	var offset, limit int
	var all bool
	fs := newHistoryFlags("history list", &opts)
	fs.Int64Var(&from, "from", 0, "起始序号")
	fs.Int64Var(&to, "to", 0, "结束序号")
	fs.IntVar(&offset, "offset", 0, "偏移条数")
	fs.IntVar(&limit, "limit", defaultListLimit, "最大返回条数")
	fs.BoolVar(&all, "all", false, "包含内部记录")
	if err := parseFlags(fs, args); err != nil {
		return handleParseErr(err, listUsage, stdout, stderr)
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, listUsage)
		return 2
	}
	if offset < 0 || limit <= 0 || !validSeqRange(from, to) {
		fmt.Fprintln(stderr, "参数错误：from/to/offset 不能为负，from 不能大于 to，limit 必须大于 0")
		return 2
	}
	ctx := context.Background()
	db, sessionID, err := openHistoryDB(ctx, opts)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()

	var exclude []string
	if !all {
		exclude = defaultExcludeKinds
	}
	records, total, err := db.RangePage(ctx, sessionID, from, to, exclude, offset, limit)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	page, err := summarizeRecords(records)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	start := min(offset, total)
	end := start + len(page)
	if opts.jsonOut {
		return writeJSONOut(stdout, stderr, struct {
			SessionID string        `json:"session_id"`
			Total     int           `json:"total"`
			Offset    int           `json:"offset"`
			Limit     int           `json:"limit"`
			Items     []historyItem `json:"items"`
		}{SessionID: sessionID, Total: total, Offset: start, Limit: limit, Items: page})
	}
	nextCmd := listNextCmd(explicitCommonFlags(fs, opts), from, to, all)
	printListText(stdout, sessionID, page, total, start, end, limit, nextCmd)
	return 0
}

func summarizeRecords(records []store.Record) ([]historyItem, error) {
	items := make([]historyItem, 0, len(records))
	for _, r := range records {
		m, err := agent.UnmarshalMessage([]byte(r.Body))
		if err != nil {
			return nil, fmt.Errorf("记录 #%d 解码失败：%w", r.Seq, err)
		}
		items = append(items, summarizeRecord(r, m))
	}
	return items, nil
}

func runHistorySearch(args []string, stdout, stderr io.Writer) int {
	var opts commonOpts
	var from, to int64
	var limit int
	fs := newHistoryFlags("history search", &opts)
	fs.Int64Var(&from, "from", 0, "起始序号")
	fs.Int64Var(&to, "to", 0, "结束序号")
	fs.IntVar(&limit, "limit", defaultSearchLimit, "最多返回消息数")
	if err := parseFlags(fs, args); err != nil {
		return handleParseErr(err, searchUsage, stdout, stderr)
	}
	if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" || limit <= 0 {
		fmt.Fprintln(stderr, searchUsage)
		return 2
	}
	if !validSeqRange(from, to) {
		fmt.Fprintln(stderr, "参数错误：from/to 不能为负且 from 不能大于 to")
		return 2
	}
	query := fs.Arg(0)
	ctx := context.Background()
	db, sessionID, err := openHistoryDB(ctx, opts)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()

	matches, total, err := scanSearchMatches(ctx, db, sessionID, from, to, query, limit)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if opts.jsonOut {
		return writeJSONOut(stdout, stderr, struct {
			SessionID string        `json:"session_id"`
			Query     string        `json:"query"`
			Total     int           `json:"total"`
			Matches   []searchMatch `json:"matches"`
		}{SessionID: sessionID, Query: query, Total: total, Matches: matches})
	}
	if total == 0 {
		fmt.Fprintf(stdout, "未找到包含 %q 的历史记录\n", query)
		return 0
	}
	fmt.Fprintf(stdout, "匹配 %q 的记录（共 %d 条，显示 %d 条）：\n", query, total, len(matches))
	for _, match := range matches {
		printSearchMatch(stdout, match.historyItem, match.Snippets)
	}
	fmt.Fprintln(stdout, "提示：查看原文请运行 atlas history show <seq> 或 atlas history tool <call_id>")
	return 0
}

func scanSearchMatches(
	ctx context.Context, db *store.DB, sessionID string, from, to int64, query string, limit int,
) ([]searchMatch, int, error) {
	var matches []searchMatch
	total := 0
	lowerQuery := strings.ToLower(query)
	err := db.ScanRange(ctx, sessionID, from, to, defaultExcludeKinds,
		func(r store.Record) (bool, error) {
			m, err := agent.UnmarshalMessage([]byte(r.Body))
			if err != nil {
				return false, fmt.Errorf("记录 #%d 解码失败：%w", r.Seq, err)
			}
			snippets := findSnippets(messageSearchText(m), lowerQuery)
			if len(snippets) == 0 {
				return true, nil
			}
			total++
			if len(matches) < limit {
				matches = append(matches, searchMatch{
					historyItem: summarizeRecord(r, m),
					Snippets:    snippets,
				})
			}
			return true, nil
		})
	return matches, total, err
}

func runHistoryShow(args []string, stdout, stderr io.Writer) int {
	var opts commonOpts
	var offset, byteOffset, limit int
	fs := newHistoryFlags("history show", &opts)
	fs.IntVar(&offset, "offset", 1, "起始行号（从 1 开始）")
	fs.IntVar(&byteOffset, "byte-offset", 0, "行内起始字节偏移（超长单行续读用）")
	fs.IntVar(&limit, "limit", defaultShowLimit, "最大返回行数")
	if err := parseFlags(fs, args); err != nil {
		return handleParseErr(err, showUsage, stdout, stderr)
	}
	if fs.NArg() != 1 || offset < 1 || byteOffset < 0 || limit <= 0 {
		fmt.Fprintln(stderr, showUsage)
		return 2
	}
	from, to, err := parseSeqSpec(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "参数错误：%v\n", err)
		return 2
	}
	ctx := context.Background()
	db, sessionID, err := openHistoryDB(ctx, opts)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()

	records, err := db.Range(ctx, sessionID, from, to)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(records) == 0 {
		fmt.Fprintln(stderr, "指定区间内没有历史记录")
		return 1
	}
	var sections []string
	for _, r := range records {
		m, err := agent.UnmarshalMessage([]byte(r.Body))
		if err != nil {
			fmt.Fprintf(stderr, "记录 #%d 解码失败：%v\n", r.Seq, err)
			return 1
		}
		sections = append(sections, formatFullRecord(r, m))
	}
	header := fmt.Sprintf("历史记录 seq %d..%d", from, to)
	if from == to {
		header = fmt.Sprintf("历史记录 #%d", from)
	}
	nextCmd := appendFlagSuffix("atlas history show "+fs.Arg(0), explicitCommonFlags(fs, opts))
	return writePagedBody(stdout, stderr, opts.jsonOut, pagedPayload{
		SessionID:  sessionID,
		Header:     header,
		Body:       strings.Join(sections, "\n\n---\n\n"),
		Offset:     offset,
		ByteOffset: byteOffset,
		Limit:      limit,
		NextCmd:    nextCmd,
	})
}

func runHistoryTool(args []string, stdout, stderr io.Writer) int {
	var opts commonOpts
	var offset, byteOffset, limit int
	fs := newHistoryFlags("history tool", &opts)
	fs.IntVar(&offset, "offset", 1, "起始行号（从 1 开始）")
	fs.IntVar(&byteOffset, "byte-offset", 0, "行内起始字节偏移（超长单行续读用）")
	fs.IntVar(&limit, "limit", defaultShowLimit, "最大返回行数")
	if err := parseFlags(fs, args); err != nil {
		return handleParseErr(err, toolUsage, stdout, stderr)
	}
	if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" ||
		offset < 1 || byteOffset < 0 || limit <= 0 {
		fmt.Fprintln(stderr, toolUsage)
		return 2
	}
	callID := fs.Arg(0)
	ctx := context.Background()
	db, sessionID, err := openHistoryDB(ctx, opts)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()

	res, err := findToolResult(ctx, db, sessionID, callID)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !res.found {
		fmt.Fprintf(stderr, "未找到 call_id = %q 的工具结果\n", callID)
		return 1
	}
	body := formatContentBlocks(res.msg.Content)
	status := ""
	if res.msg.IsError {
		status = " [error]"
	}
	header := fmt.Sprintf("工具结果 #%d：%s%s (call_id=%s, %s, %d 行)",
		res.rec.Seq, res.msg.ToolName, status, res.msg.ToolCallID,
		formatBytes(len(body)), countLines(body))
	extraNote := formatDuplicateCallNote(res.extraSeqs)
	nextCmd := appendFlagSuffix(
		"atlas history tool "+formatShellArg(callID), explicitCommonFlags(fs, opts),
	)
	return writePagedBody(stdout, stderr, opts.jsonOut, pagedPayload{
		SessionID:  sessionID,
		Header:     header,
		Body:       body,
		Offset:     offset,
		ByteOffset: byteOffset,
		Limit:      limit,
		NextCmd:    nextCmd,
		ExtraNote:  extraNote,
	})
}

type toolLookup struct {
	rec       store.Record
	msg       agent.ToolResultMessage
	extraSeqs []int64
	found     bool
}

func findToolResult(
	ctx context.Context, db *store.DB, sessionID, callID string,
) (toolLookup, error) {
	var res toolLookup
	err := db.ScanKind(ctx, sessionID, "tool_result", func(r store.Record) (bool, error) {
		m, uerr := agent.UnmarshalMessage([]byte(r.Body))
		if uerr != nil {
			return false, fmt.Errorf("记录 #%d 解码失败：%w", r.Seq, uerr)
		}
		tr, ok := m.(agent.ToolResultMessage)
		if !ok || tr.ToolCallID != callID {
			return true, nil
		}
		if !res.found {
			res.rec, res.msg, res.found = r, tr, true
			return true, nil
		}
		res.extraSeqs = append(res.extraSeqs, r.Seq)
		return true, nil
	})
	return res, err
}

func formatDuplicateCallNote(extraSeqs []int64) string {
	if len(extraSeqs) == 0 {
		return ""
	}
	parts := make([]string, len(extraSeqs))
	for i, seq := range extraSeqs {
		parts[i] = fmt.Sprintf("#%d", seq)
	}
	return fmt.Sprintf("提示：会话中另有同 call_id 记录（%s），可用 atlas history show <seq> 查看",
		strings.Join(parts, ", "))
}
