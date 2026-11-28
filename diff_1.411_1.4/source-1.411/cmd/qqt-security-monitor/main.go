// qqt-security-monitor reads local structured logs. It never adjudicates or
// modifies players, sends gameplay packets, or attaches to the game process.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const readBudget = 1 << 20 // per file/poll; four rotating files only
const maxLine = 128 << 10
const maxRows = 500

type entry struct {
	Time    string `json:"time"`
	Event   string `json:"event"`
	Account string `json:"account_id"`
	Room    string `json:"room_id"`
	Result  string `json:"result"`
	Scope   string `json:"aggregate_scope"`
}

type row struct {
	entry
	Category    string `json:"category"`
	Attribution string `json:"attribution"`
	File        string `json:"file"`
	Offset      int64  `json:"byte_offset"`
}

type cursor struct {
	info    os.FileInfo
	offset  int64
	pending []byte
	discard bool
	anchor  []byte
}

type report struct {
	Updated      string `json:"updated_at"`
	Started      string `json:"started_at"`
	LogDirectory string `json:"log_directory"`
	Files        int    `json:"files_found"`
	Matched      uint64 `json:"matched_log_records"`
	Rejected     uint64 `json:"rejection_log_records"`
	Observed     uint64 `json:"observation_log_records"`
	RuleBans     uint64 `json:"rule_ban_log_records"`
	Malformed    uint64 `json:"malformed_or_oversize_lines"`
	Partial      bool   `json:"coverage_partial"`
	Backlog      bool   `json:"reader_backlog"`
	Status       string `json:"status"`
	Rows         []row  `json:"rows"`
}

type monitor struct {
	report
	cursors []*cursor
}

func clipped(value string, size int) string {
	r := []rune(value)
	if len(r) > size {
		return string(r[:size]) + "…"
	}
	return value
}

func category(event string) string {
	if event == "team_step_rule_banned" {
		return "玩法规则封禁"
	}
	if strings.HasPrefix(event, "team_step_rule_") {
		return "规则记录"
	}
	if event == "room_peer_input_observation" || strings.HasPrefix(event, "room_peer_udp_input_limit_observed") {
		return "观察记录"
	}
	if event == "match_input_rejected_summary" || event == "game_event_rejected" || event == "room_fast_packet_rejected" || event == "datagram_rejected" || event == "legacy_udp_control_rejected" {
		return "输入已拒绝"
	}
	if (strings.HasPrefix(event, "room_peer_udp_") || strings.HasPrefix(event, "competitive_ai_")) && (strings.HasSuffix(event, "_rejected") || strings.HasSuffix(event, "_rejected_summary")) {
		return "输入已拒绝"
	}
	return ""
}

func (m *monitor) ingest(line []byte, file string, offset int64) {
	var e entry
	if json.Unmarshal(line, &e) != nil {
		m.Malformed++
		return
	}
	c := category(e.Event)
	if c == "" {
		return
	}
	if _, err := time.Parse(time.RFC3339Nano, e.Time); err != nil {
		m.Malformed++
		return
	}
	e.Time, e.Event = clipped(e.Time, 64), clipped(e.Event, 96)
	e.Account, e.Room, e.Result, e.Scope = clipped(e.Account, 32), clipped(e.Room, 32), clipped(e.Result, 220), clipped(e.Scope, 80)
	attribution := "日志账号；身份及作弊归属待核"
	if e.Account == "" {
		attribution = "未记录账号，无法归属"
	}
	if e.Scope != "" || strings.HasSuffix(e.Event, "_summary") {
		attribution = "汇总记录；账号仅为样本，不能按此分摊次数"
	}
	if c == "玩法规则封禁" {
		attribution = "服务器已提交全队低步数规则封禁；不是独立外挂认定"
	}
	m.Matched++
	if c == "玩法规则封禁" {
		m.RuleBans++
	} else if c == "输入已拒绝" {
		m.Rejected++
	} else {
		m.Observed++
	}
	m.Rows = append(m.Rows, row{entry: e, Category: c, Attribution: attribution, File: file, Offset: offset})
	if len(m.Rows) > maxRows {
		copy(m.Rows, m.Rows[len(m.Rows)-maxRows:])
		m.Rows = m.Rows[:maxRows]
	}
}

// Feed consumes complete lines only. It never turns an incomplete write into
// evidence; oversize lines are discarded until their newline, with a gap count.
func (m *monitor) feed(c *cursor, data []byte, file string) {
	base := c.offset - int64(len(c.pending))
	c.offset += int64(len(data))
	if len(data) > 0 {
		c.anchor = append(c.anchor, data...)
		if len(c.anchor) > 64 {
			c.anchor = append([]byte(nil), c.anchor[len(c.anchor)-64:]...)
		}
	}
	data = append(c.pending, data...)
	c.pending = nil
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			if len(data) > maxLine {
				if !c.discard {
					m.Malformed++
				}
				c.discard = true
			} else if !c.discard {
				c.pending = append([]byte(nil), data...)
			}
			return
		}
		if !c.discard {
			if i > maxLine {
				m.Malformed++
			} else if len(bytes.TrimSpace(data[:i])) > 0 {
				m.ingest(bytes.TrimSpace(data[:i]), file, base)
			}
		}
		c.discard = false
		base += int64(i + 1)
		data = data[i+1:]
	}
}

func (m *monitor) poll() {
	m.Files, m.Backlog = 0, false
	m.Status = "等待服务端日志；没有记录不代表没有使用外挂"
	next := make([]*cursor, 0, 4)
	readError := false
	for _, name := range []string{"server-local.jsonl.3", "server-local.jsonl.2", "server-local.jsonl.1", "server-local.jsonl"} {
		path := filepath.Join(m.LogDirectory, name)
		li, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !li.Mode().IsRegular() {
			readError = true
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			readError = true
			continue
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			readError = true
			continue
		}
		var c *cursor
		for _, old := range m.cursors {
			if os.SameFile(old.info, info) {
				c = old
				break
			}
		}
		duplicate := false
		for _, seen := range next {
			if os.SameFile(seen.info, info) {
				duplicate = true
				break
			}
		}
		if duplicate {
			f.Close()
			continue
		}
		if c == nil {
			c = &cursor{info: info}
			if info.Size() > readBudget {
				c.offset = info.Size() - readBudget
				c.discard = true
				m.Partial = true
			}
		} else if info.Size() < c.offset {
			c.offset, c.pending, c.discard, c.anchor = 0, nil, false, nil
			m.Partial = true
		}
		// Detect truncate-and-regrow between polls even when size exceeds the
		// previous offset. Identity alone would silently skip the new prefix.
		if len(c.anchor) > 0 {
			check := make([]byte, len(c.anchor))
			_, err = f.ReadAt(check, c.offset-int64(len(check)))
			if err != nil || !bytes.Equal(check, c.anchor) {
				c.offset, c.pending, c.discard, c.anchor = 0, nil, false, nil
				m.Partial = true
			}
		}
		c.info = info
		next = append(next, c)
		m.Files++
		_, err = f.Seek(c.offset, io.SeekStart)
		if err != nil {
			f.Close()
			readError = true
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, readBudget))
		f.Close()
		if err != nil {
			readError = true
			continue
		}
		m.feed(c, data, name)
		if c.offset < info.Size() {
			m.Backlog = true
		}
	}
	for _, old := range m.cursors {
		found := false
		for _, c := range next {
			if os.SameFile(old.info, c.info) {
				found = true
				break
			}
		}
		if !found && (old.offset < old.info.Size() || len(old.pending) > 0) {
			m.Partial = true
		}
	}
	m.cursors = next
	if m.Files > 0 {
		m.Status = "正在读取本机日志；已有拦截记录也不等于已确认外挂"
	}
	if readError {
		m.Partial = true
		m.Status = "部分日志无法读取或路径不是普通文件，请检查目录权限"
	}
	m.Updated = time.Now().Format(time.RFC3339)
}

var page = template.Must(template.New("page").Parse(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta http-equiv="refresh" content="5"><meta name="viewport" content="width=device-width,initial-scale=1"><title>QQ堂 · 本地防护监测</title><style>body{font:16px/1.6 "Microsoft YaHei",sans-serif;background:#eff4fa;color:#17304b;margin:24px}h1{margin-bottom:4px}.card{background:white;padding:18px;margin:16px 0;border-radius:12px}.warn{border-left:5px solid #e9a225}table{width:100%;border-collapse:collapse;font-size:14px}td,th{text-align:left;border-bottom:1px solid #dce4ed;padding:10px;vertical-align:top;overflow-wrap:anywhere}.scroll{overflow:auto}code{color:#305b85}small{color:#516276}a{color:#1466b8}</style><h1>QQ堂 · 本地防护监测</h1><div>{{.Status}}</div><small>更新：{{.Updated}} · 启动：{{.Started}} · 每5秒刷新 · <a href="report.json">查看本次JSON报告</a></small><div class="card">输入拒绝日志 <b>{{.Rejected}}</b> 条　｜　观察日志 <b>{{.Observed}}</b> 条　｜　规则封禁日志 <b>{{.RuleBans}}</b> 条　｜　日志文件 {{.Files}} 个<br><small>这是日志记录条数，不是独立攻击次数、包数、玩家数或已确认外挂数。首次样本与后续汇总可能覆盖同一批输入，不累计两者为攻击次数。</small></div><div class="card warn"><b>如何判断测试是否被记录</b><br>核对测试时间、事件原因、日志账号、房间和文件偏移。低步数项记录全队不足5格击杀BOSS的玩法规则；合法高伤害也可能触发，不能据此认定每人都使用外挂。Unknown或提交失败不代表已经封禁。<br>普通网络迟到、旧连接、丢包及异常布局均可能产生拒绝。账号可能是未认证声明或汇总样本，不能据此封号。<br>合法房主伪造伤害／秒怪、无限泡／加速／穿墙及主辅互检尚不具备完整独立事实；本工具不把它们标为“已检测通过”。没有匹配日志＝无法判断。<br>仅显示已落盘事件；限量日志未刷出的尾部、历史轮转窗口之外、缺失或未启用的观察项不在覆盖内。</div><div class="card"><code>{{.LogDirectory}}</code><br>初始只读取每个文件末尾最多1MiB，随后增量读取；显示最近500条。部分覆盖：{{.Partial}}；追赶积压：{{.Backlog}}；无效/超长行：{{.Malformed}}。重启工具后计数重新开始，旧日志不是完整历史证据库。<br><small>只读日志；不联网、不注入、不写玩家库、不启用封禁。</small></div><div class="card scroll"><table><thead><tr><th>时间 / 类别</th><th>日志账号 / 房间</th><th>事件 / 原因</th><th>归属和证据位置</th></tr></thead><tbody>{{range .Rows}}<tr><td>{{.Time}}<br>{{.Category}}</td><td>{{.Account}}<br>房间 {{.Room}}</td><td><code>{{.Event}}</code><br>{{.Result}}</td><td>{{.Attribution}}<br><small>{{.File}} @ {{.Offset}}</small></td></tr>{{else}}<tr><td colspan="4">暂无匹配记录。请确认本地服务端已启动、日志目录正确；不要据此认定外挂未使用。</td></tr>{{end}}</tbody></table></div></html>`))

func (m *monitor) save(output string) error {
	if err := os.MkdirAll(output, 0700); err != nil {
		return err
	}
	r := m.report
	r.Rows = append([]row(nil), m.Rows...)
	sort.SliceStable(r.Rows, func(i, j int) bool { return r.Rows[i].Time > r.Rows[j].Time })
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(output, "report.json"), b, 0600); err != nil {
		return err
	}
	var html bytes.Buffer
	if err = page.Execute(&html, r); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(output, "report.html"), html.Bytes(), 0600)
}

func main() {
	exe, _ := os.Executable()
	root := filepath.Clean(filepath.Join(filepath.Dir(exe), "..", ".."))
	logs := flag.String("logs", filepath.Join(root, "runtime", "logs"), "local server log directory (read only)")
	output := flag.String("out", filepath.Join(root, "runtime", "security-monitor"), "report output directory")
	once := flag.Bool("once", false, "read one bounded tail snapshot and exit")
	flag.Parse()
	absLogs, err := filepath.Abs(*logs)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	absOut, err := filepath.Abs(*output)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if absLogs == absOut {
		fmt.Fprintln(os.Stderr, "report output must differ from input log directory")
		os.Exit(1)
	}
	m := &monitor{report: report{Started: time.Now().Format(time.RFC3339), LogDirectory: absLogs}}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	fmt.Println("Read-only QQTang log monitor. Report:", filepath.Join(absOut, "report.html"))
	for {
		m.poll()
		if err = m.save(absOut); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if *once {
			return
		}
		select {
		case <-stop:
			return
		case <-time.After(3 * time.Second):
		}
	}
}
