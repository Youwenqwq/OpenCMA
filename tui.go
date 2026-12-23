package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"opencma/cc"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type inputMode int

const (
	inputNone inputMode = iota
	inputPokeMain
	inputPokeMicro
	inputLoad
	inputDump
)

type rightTab int

const (
	tabMem rightTab = iota
	tabMicro
	tabSource
	tabLog
)

type tuiHandshakeMsg struct {
	id  string
	err error
}

type tuiInitMainMsg struct {
	mem [256]byte
	err error
}

type tuiInitMicroMsg struct {
	micro [64][3]byte
	err   error
}

type tuiInitStatusMsg struct {
	st  CPUStatus
	err error
}

type tuiStatusMsg struct {
	action string
	clocks int
	st     CPUStatus
	err    error
}

type tuiDumpMsg struct {
	path string
	err  error
}

type tuiRefreshMsg struct {
	action string
	mem    [256]byte
	micro  [64][3]byte
	err    error
}

type tuiStopMsg struct {
	st  CPUStatus
	mem [256]byte
	err error
}

type tuiLoadProgressMsg struct {
	stage string
	done  int
	total int
}

type tuiRunTickMsg time.Time

type tuiLoadMsg struct {
	res   LoadResult
	mem   [256]byte
	micro [64][3]byte
	err   error
}

type actionBtn struct {
	id    string
	label string
	key   string
	x1    int
	x2    int
}

type tuiEditorDoneMsg struct {
	err error
}

type tuiModel struct {
	dev        Device
	mode       byte
	extMicro   bool
	editor     string
	sourcePath string
	editHash   string
	compiled   *cc.CompiledImage
	srcTop     int
	st         CPUStatus
	prevSt     CPUStatus
	hasPrev    bool
	history    []CPUStatus
	histIdx    int // -1 or len(history)-1 = live
	mem        [256]byte
	prevMem    [256]byte
	hasMem     bool
	micro      [64][3]byte
	hasMicro   bool
	cursor     byte
	microCur   byte
	microTop   int
	tab        rightTab
	running    bool
	runStart   time.Time
	loadCh     chan tea.Msg
	busy       bool
	msg        string
	logs       []string
	logScroll  int
	inMode     inputMode
	inBuf      string
	cands      []pathCandidate
	candIdx    int
	tabActive  bool
	width      int
	height     int
	buttons    []actionBtn
}

const (
	leftColWidth = 30
	headerHeight = 1
	toolbarRow   = 1
	bodyTopRow   = 2
)

var (
	styleTopBar = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("255")).
			Background(lipgloss.Color("24"))

	styleTopSep = lipgloss.NewStyle().
			Foreground(lipgloss.Color("110")).
			Background(lipgloss.Color("24"))

	styleToolbarBg = lipgloss.NewStyle().
			Background(lipgloss.Color("236")).
			Foreground(lipgloss.Color("252"))

	styleBtnKey = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("81")).
			Background(lipgloss.Color("239"))

	styleBtnLabel = lipgloss.NewStyle().
			Foreground(lipgloss.Color("255")).
			Background(lipgloss.Color("239"))

	styleBtnDisabled = lipgloss.NewStyle().
				Foreground(lipgloss.Color("242")).
				Background(lipgloss.Color("237"))

	stylePanel = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("240")).
			Padding(0, 1)

	styleSection = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("75"))

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("16")).
			Background(lipgloss.Color("75")).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(lipgloss.Color("250")).
				Background(lipgloss.Color("238")).
				Padding(0, 1)

	styleDim       = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleRule      = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	styleChanged   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220"))
	stylePC        = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("51"))
	styleCursor    = lipgloss.NewStyle().Reverse(true).Bold(true)
	styleReady     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255")).Background(lipgloss.Color("28")).Padding(0, 1)
	styleHalt      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("42")).Padding(0, 1)
	styleRun       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("214")).Padding(0, 1)
	styleBusy      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("75")).Padding(0, 1)
	styleErr       = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Background(lipgloss.Color("235"))
	styleFooter    = lipgloss.NewStyle().Background(lipgloss.Color("235")).Foreground(lipgloss.Color("252"))
	styleFooterDim = lipgloss.NewStyle().Background(lipgloss.Color("235")).Foreground(lipgloss.Color("244"))
	styleInput     = lipgloss.NewStyle().Background(lipgloss.Color("24")).Foreground(lipgloss.Color("255"))
	styleGhost     = lipgloss.NewStyle().Background(lipgloss.Color("24")).Foreground(lipgloss.Color("110"))
	styleInputHint = lipgloss.NewStyle().Background(lipgloss.Color("24")).Foreground(lipgloss.Color("153"))
)

func detectDefaultEditor() string {
	if env := strings.TrimSpace(os.Getenv("EDITOR")); env != "" {
		return env
	}
	for _, cand := range []string{"nvim", "vim", "nano"} {
		if _, err := exec.LookPath(cand); err == nil {
			return cand
		}
	}
	return "notepad"
}

func newTUIModel(dev Device, mode byte, extMicro bool, editor string) tuiModel {
	if strings.TrimSpace(editor) == "" || strings.EqualFold(strings.TrimSpace(editor), "auto") {
		editor = detectDefaultEditor()
	}
	m := tuiModel{
		dev:      dev,
		mode:     mode,
		extMicro: extMicro,
		editor:   editor,
		busy:     true,
		width:    100,
		height:   28,
		msg:      fmt.Sprintf("[1/4] 正在握手 %s...", dev.PortName()),
	}
	m.buildButtons()
	return m
}

func (m *tuiModel) buildButtons() {
	defs := []struct{ id, key, label string }{
		{"step", "S", "单拍"},
		{"cycle", "C", "单周期"},
		{"inst", "N", "单指令"},
		{"run", "R", "运行"},
		{"stop", "X", "停止"},
		{"refresh", "M", "刷新"},
		{"edit", "E", "改字节"},
		{"load", "L", "装载"},
		{"dump", "D", "导出"},
		{"quit", "Q", "退出"},
	}
	m.buttons = make([]actionBtn, 0, len(defs))
	x := 1
	for _, d := range defs {
		text := fmt.Sprintf(" %s %s ", d.key, d.label)
		w := lipgloss.Width(text)
		m.buttons = append(m.buttons, actionBtn{
			id: d.id, key: d.key, label: d.label,
			x1: x, x2: x + w - 1,
		})
		x += w + 1
	}
}

func (m *tuiModel) pushHistory(st CPUStatus) {
	m.history = append(m.history, st)
	if len(m.history) > 256 {
		m.history = m.history[len(m.history)-256:]
	}
	m.histIdx = len(m.history) - 1
}

func (m tuiModel) viewStatus() (CPUStatus, CPUStatus, bool) {
	if len(m.history) == 0 {
		return m.st, m.prevSt, m.hasPrev
	}
	idx := m.histIdx
	if idx < 0 || idx >= len(m.history) {
		idx = len(m.history) - 1
	}
	cur := m.history[idx]
	if idx > 0 {
		return cur, m.history[idx-1], true
	}
	return cur, CPUStatus{}, false
}

func (m *tuiModel) addLog(entry string) {
	ts := time.Now().Format("15:04:05")
	m.logs = append(m.logs, fmt.Sprintf("[%s] %s", ts, entry))
	if len(m.logs) > 200 {
		m.logs = m.logs[len(m.logs)-200:]
	}
	m.logScroll = len(m.logs)
}

func (m tuiModel) Init() tea.Cmd {
	return func() tea.Msg {
		id, err := m.dev.Handshake()
		return tuiHandshakeMsg{id: id, err: err}
	}
}

func (m tuiModel) triggerAction(id string) (tuiModel, tea.Cmd) {
	switch id {
	case "quit":
		return m, tea.Quit
	case "step":
		if m.busy || m.running {
			return m, nil
		}
		m.busy = true
		m.msg = "Stepping one clock (K)..."
		return m, func() tea.Msg {
			st, err := m.dev.StepClock(m.mode)
			return tuiStatusMsg{action: "step", clocks: 1, st: st, err: err}
		}
	case "cycle":
		if m.busy || m.running {
			return m, nil
		}
		m.busy = true
		m.msg = "Stepping one cycle..."
		return m, func() tea.Msg {
			st, n, err := m.dev.StepCycle(m.mode)
			return tuiStatusMsg{action: "cycle", clocks: n, st: st, err: err}
		}
	case "inst":
		if m.busy || m.running {
			return m, nil
		}
		m.busy = true
		m.msg = "Stepping one instruction..."
		return m, func() tea.Msg {
			st, n, err := m.dev.StepInst(m.mode)
			return tuiStatusMsg{action: "inst", clocks: n, st: st, err: err}
		}
	case "dump":
		if m.busy || m.running {
			return m, nil
		}
		m.inMode = inputDump
		m.inBuf = "cma_dump.txt"
		m.refreshCandidates()
		m.msg = "Export:"
		return m, nil
	case "run":
		if m.busy || m.running {
			return m, nil
		}
		m.busy = true
		m.msg = "Starting continuous run (O/M/Y)..."
		return m, func() tea.Msg {
			st, err := m.dev.StartRun(m.mode)
			return tuiStatusMsg{action: "run", st: st, err: err}
		}
	case "stop":
		if m.busy {
			return m, nil
		}
		m.busy = true
		m.msg = "Stopping (N) and reading main memory..."
		return m, func() tea.Msg {
			st, err := m.dev.StopRun()
			if err != nil {
				return tuiStopMsg{err: err}
			}
			if _, err := m.dev.Handshake(); err != nil {
				return tuiStopMsg{st: st, err: err}
			}
			mem, err := m.dev.ReadMain()
			return tuiStopMsg{st: st, mem: mem, err: err}
		}
	case "refresh":
		if m.busy || m.running {
			return m, nil
		}
		m.busy = true
		m.msg = "Refreshing main & micro memory..."
		return m, func() tea.Msg {
			if _, err := m.dev.Handshake(); err != nil {
				return tuiRefreshMsg{action: "Refresh", err: err}
			}
			mem, err := m.dev.ReadMain()
			if err != nil {
				return tuiRefreshMsg{action: "Refresh", err: err}
			}
			micro, err := m.dev.ReadMicro()
			return tuiRefreshMsg{action: "Refresh", mem: mem, micro: micro, err: err}
		}
	case "edit":
		if m.busy || m.running {
			return m, nil
		}
		if m.tab == tabMicro {
			m.inMode = inputPokeMicro
			u := m.micro[m.microCur]
			m.inBuf = fmt.Sprintf("%02X%02X%02X", u[0], u[1], u[2])
			m.msg = fmt.Sprintf("Set uROM[%02X] (6 hex digits):", m.microCur)
		} else {
			m.tab = tabMem
			m.inMode = inputPokeMain
			m.inBuf = fmt.Sprintf("%02X", m.mem[m.cursor])
			m.msg = fmt.Sprintf("Set MEM[%02X] (2 hex digits):", m.cursor)
		}
		return m, nil
	case "load":
		if m.busy || m.running {
			return m, nil
		}
		m.inMode = inputLoad
		m.inBuf = ""
		m.refreshCandidates()
		m.msg = "Load:"
		return m, nil
	}
	return m, nil
}

func (m *tuiModel) refreshCandidates() {
	if m.inMode != inputLoad && m.inMode != inputDump {
		m.cands = nil
		m.candIdx = 0
		return
	}
	m.cands = listPathCandidates(m.inBuf, 6)
	if m.candIdx >= len(m.cands) {
		m.candIdx = 0
	}
}

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tuiHandshakeMsg:
		if msg.err != nil {
			m.busy = false
			m.msg = "Handshake error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.addLog(fmt.Sprintf("Handshake OK: %s", msg.id))
		m.msg = "[2/4] 读取主存 (00-FF)..."
		return m, func() tea.Msg {
			mem, err := m.dev.ReadMain()
			return tuiInitMainMsg{mem: mem, err: err}
		}

	case tuiInitMainMsg:
		if msg.err != nil {
			m.busy = false
			m.msg = "ReadMain error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.mem = msg.mem
		m.prevMem = msg.mem
		m.hasMem = true
		m.msg = "[3/4] 读取控存 (00-3F)..."
		return m, func() tea.Msg {
			micro, err := m.dev.ReadMicro()
			return tuiInitMicroMsg{micro: micro, err: err}
		}

	case tuiInitMicroMsg:
		if msg.err != nil {
			m.busy = false
			m.msg = "ReadMicro error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.micro = msg.micro
		m.hasMicro = true
		m.msg = "[4/4] 读取 CPU 状态..."
		return m, func() tea.Msg {
			st, err := m.dev.Status(m.mode)
			return tuiInitStatusMsg{st: st, err: err}
		}

	case tuiInitStatusMsg:
		m.busy = false
		if msg.err != nil {
			m.msg = "Status error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.st = msg.st
		m.pushHistory(msg.st)
		m.msg = "Ready. Press physical CLR before [R] Run."
		m.addLog(fmt.Sprintf("Ready %s (%s), PC=%02X IR=%02X (%s)", m.dev.PortName(), m.dev.Identity(), m.st.PC, m.st.IR, DisasmIR(m.st.IR)))
		return m, nil

	case tuiStatusMsg:
		m.busy = false
		if msg.err != nil {
			m.msg = msg.action + " error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.prevSt = m.st
		m.hasPrev = true
		m.st = msg.st
		m.pushHistory(msg.st)
		if msg.action == "run" {
			m.running = true
			m.runStart = time.Now()
			m.msg = "Running 0s - 观察实验箱停稳后按 X 停止并刷新内存"
			m.addLog(fmt.Sprintf("Run started at PC=%02X IR=%02X", m.st.PC, m.st.IR))
			return m, tea.Tick(time.Second, func(t time.Time) tea.Msg { return tuiRunTickMsg(t) })
		} else {
			m.msg = fmt.Sprintf("%s (%d clk) -> PC=%02X IR=%02X (%s) PH=%02X", msg.action, msg.clocks, m.st.PC, m.st.IR, DisasmIR(m.st.IR), m.st.Phase)
			m.addLog(m.msg)
		}
		return m, nil

	case tuiRunTickMsg:
		if !m.running {
			return m, nil
		}
		elapsed := int(time.Since(m.runStart).Seconds())
		m.msg = fmt.Sprintf("Running %ds - 观察实验箱停稳后按 X 停止并刷新内存", elapsed)
		return m, tea.Tick(time.Second, func(t time.Time) tea.Msg { return tuiRunTickMsg(t) })

	case tuiLoadProgressMsg:
		switch msg.stage {
		case "setup":
			m.msg = "[1/3] 进入编程态..."
		case "write":
			pct := 0
			if msg.total > 0 {
				pct = msg.done * 100 / msg.total
			}
			filled := pct * 20 / 100
			if filled > 20 {
				filled = 20
			}
			bar := strings.Repeat("#", filled) + strings.Repeat(".", 20-filled)
			m.msg = fmt.Sprintf("[2/3] 装载 [%s] %d/%d (%d%%)", bar, msg.done, msg.total, pct)
		case "verify":
			m.msg = "[3/3] 读回校验主存与控存..."
		}
		if m.loadCh != nil {
			return m, waitLoadMsg(m.loadCh)
		}
		return m, nil

	case tuiStopMsg:
		m.busy = false
		m.running = false
		if msg.err != nil {
			m.msg = "Stop error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.prevSt = m.st
		m.hasPrev = true
		m.st = msg.st
		m.pushHistory(msg.st)
		m.prevMem = m.mem
		m.mem = msg.mem
		m.hasMem = true
		m.msg = fmt.Sprintf("Stopped -> PC=%02X IR=%02X (%s) OUT=%02X", m.st.PC, m.st.IR, DisasmIR(m.st.IR), m.st.OUT)
		m.addLog(m.msg)
		return m, nil

	case tuiDumpMsg:
		m.busy = false
		if msg.err != nil {
			m.msg = "Dump error: " + msg.err.Error()
		} else {
			m.msg = fmt.Sprintf("Exported 256 main + 64 micro -> %s", msg.path)
		}
		m.addLog(m.msg)
		return m, nil

	case tuiRefreshMsg:
		m.busy = false
		if msg.err != nil {
			m.msg = msg.action + " error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.prevMem = m.mem
		m.mem = msg.mem
		m.hasMem = true
		m.micro = msg.micro
		m.hasMicro = true
		m.msg = msg.action + " complete."
		m.addLog(m.msg)
		return m, nil

	case tuiLoadMsg:
		m.busy = false
		m.loadCh = nil
		if msg.err != nil {
			m.msg = "Load error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.prevMem = m.mem
		m.mem = msg.mem
		m.hasMem = true
		m.micro = msg.micro
		m.hasMicro = true
		if msg.res.Compiled != nil {
			m.sourcePath = msg.res.SourcePath
			m.compiled = msg.res.Compiled
			m.srcTop = 0
			m.tab = tabSource
			m.msg = fmt.Sprintf("Compiled (%dB, free %dB) & Loaded %d/%d main, %d/%d micro. Press CLR before [R].",
				msg.res.Compiled.CodeSize, msg.res.Compiled.FreeBytes,
				msg.res.MainMatched, msg.res.MainExpected, msg.res.MicroMatched, msg.res.MicroExpected)
		} else {
			m.msg = fmt.Sprintf("Loaded %d/%d main, %d/%d micro. Press physical CLR before [R].",
				msg.res.MainMatched, msg.res.MainExpected, msg.res.MicroMatched, msg.res.MicroExpected)
		}
		m.addLog(m.msg)
		return m, nil

	case tuiEditorDoneMsg:
		if msg.err != nil {
			m.msg = "Editor error: " + msg.err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		if m.sourcePath == "" {
			return m, nil
		}
		if afterHash := fileQuickDigest(m.sourcePath); afterHash != "" && afterHash == m.editHash {
			m.msg = "No changes to " + m.sourcePath + "."
			return m, nil
		}
		img, err := cc.CompileFile(m.sourcePath, m.extMicro)
		if err != nil {
			m.msg = "Recompile error: " + err.Error()
			m.addLog(m.msg)
			return m, nil
		}
		m.compiled = img
		m.addLog(fmt.Sprintf("Recompiled %s (code=%dB free=%dB), auto-loading...", m.sourcePath, img.CodeSize, img.FreeBytes))
		return m, m.startLoad(m.sourcePath)

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		if m.inMode != inputNone {
			return m.handleInputKey(msg)
		}
		// Detect drag-and-drop or pasted file path anywhere in the TUI
		if (msg.Paste || len(msg.Runes) > 3) && !m.busy && !m.running {
			if dropped, ok := isExistingRegularFile(string(msg.Runes)); ok {
				m.inMode = inputLoad
				m.inBuf = dropped
				m.refreshCandidates()
				m.msg = "已识别拖入文件，按 Enter 装载:"
				return m, nil
			}
		}
		switch msg.String() {
		case "ctrl+c", "q":
			return m.triggerAction("quit")
		case "tab":
			m.tab = (m.tab + 1) % 4
		case "1":
			m.tab = tabMem
		case "2":
			m.tab = tabMicro
		case "3":
			m.tab = tabSource
		case "4":
			m.tab = tabLog
		case "v":
			if m.busy || m.running {
				return m, nil
			}
			if m.sourcePath == "" {
				m.msg = "No .c file loaded yet. Press [L] to load a .c file first."
				return m, nil
			}
			m.editHash = fileQuickDigest(m.sourcePath)
			c := exec.Command(m.editor, m.sourcePath)
			return m, tea.ExecProcess(c, func(err error) tea.Msg {
				return tuiEditorDoneMsg{err: err}
			})
		case "f":
			if m.compiled == nil {
				m.msg = "No compiled .c image loaded. Press [L] to load a .c file first."
				return m, nil
			}
			res, err := cc.Simulate(m.compiled, m.st.IN, 5000)
			if err != nil {
				m.msg = "Sim error: " + err.Error()
			} else {
				var outs []string
				for _, o := range res.Outs {
					outs = append(outs, fmt.Sprintf("%02X:%02X", o.Port, o.Value))
				}
				m.msg = fmt.Sprintf("Sim(IN=%02X): %d steps, OUT=[%s]", m.st.IN, res.Steps, strings.Join(outs, ", "))
			}
			m.addLog(m.msg)
			return m, nil
		case "left":
			if m.tab == tabMem {
				m.cursor--
			}
		case "right":
			if m.tab == tabMem {
				m.cursor++
			}
		case "up":
			m.moveUp()
		case "down":
			m.moveDown()
		case "s":
			return m.triggerAction("step")
		case "c":
			return m.triggerAction("cycle")
		case "n":
			return m.triggerAction("inst")
		case "r":
			return m.triggerAction("run")
		case "x":
			return m.triggerAction("stop")
		case "m":
			return m.triggerAction("refresh")
		case "e":
			return m.triggerAction("edit")
		case "l":
			return m.triggerAction("load")
		case "d":
			return m.triggerAction("dump")
		case "[":
			if m.histIdx > 0 {
				m.histIdx--
				m.msg = fmt.Sprintf("History %d/%d (press ] to advance)", m.histIdx+1, len(m.history))
			}
		case "]":
			if m.histIdx < len(m.history)-1 {
				m.histIdx++
				if m.histIdx == len(m.history)-1 {
					m.msg = fmt.Sprintf("History %d/%d (live)", m.histIdx+1, len(m.history))
				} else {
					m.msg = fmt.Sprintf("History %d/%d", m.histIdx+1, len(m.history))
				}
			}
		}
	}
	return m, nil
}

func (m *tuiModel) moveUp() {
	switch m.tab {
	case tabMem:
		m.cursor -= 16
	case tabMicro:
		if m.microCur > 0 {
			m.microCur--
			if int(m.microCur) < m.microTop {
				m.microTop = int(m.microCur)
			}
		}
	case tabSource:
		if m.srcTop > 0 {
			m.srcTop--
		}
	case tabLog:
		if m.logScroll > 1 {
			m.logScroll--
		}
	}
}

func (m *tuiModel) moveDown() {
	switch m.tab {
	case tabMem:
		m.cursor += 16
	case tabMicro:
		if m.microCur < 63 {
			m.microCur++
			vis := m.microVisibleRows()
			if int(m.microCur) >= m.microTop+vis {
				m.microTop = int(m.microCur) - vis + 1
			}
		}
	case tabSource:
		if m.compiled != nil && m.srcTop+1 < len(m.compiled.SourceLines) {
			m.srcTop++
		}
	case tabLog:
		if m.logScroll < len(m.logs) {
			m.logScroll++
		}
	}
}

func (m tuiModel) microVisibleRows() int {
	h := m.bodyHeight() - 6
	if h < 8 {
		return 8
	}
	return h
}

func (m tuiModel) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.inMode != inputNone {
		return m, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.moveUp()
		return m, nil
	case tea.MouseButtonWheelDown:
		m.moveDown()
		return m, nil
	case tea.MouseButtonLeft:
		if msg.Action != tea.MouseActionPress {
			return m, nil
		}
		// 1. Toolbar click (row == toolbarRow)
		if msg.Y == toolbarRow {
			for _, btn := range m.buttons {
				if msg.X >= btn.x1 && msg.X <= btn.x2 {
					return m.triggerAction(btn.id)
				}
			}
			return m, nil
		}
		// Right panel inner origin:
		// Left panel outer width = leftColWidth + 2 (border) + 1 (gap) = leftColWidth + 3
		rightPanelX := leftColWidth + 3
		rightInnerX := rightPanelX + 2 // border (1) + padding (1)
		rightInnerY := bodyTopRow + 1  // top border (1)

		// 2. Right panel tab bar click (y == rightInnerY)
		if msg.Y == rightInnerY && msg.X >= rightInnerX {
			relX := msg.X - rightInnerX
			// Tabs: " 1 主存 00-FF " (14) + " " + " 2 控存 00-3F " (14) + " " + " 3 源码 " (8) + " " + " 4 日志 " (8)
			switch {
			case relX >= 0 && relX < 14:
				m.tab = tabMem
			case relX >= 15 && relX < 29:
				m.tab = tabMicro
			case relX >= 30 && relX < 38:
				m.tab = tabSource
			case relX >= 39 && relX < 48:
				m.tab = tabLog
			}
			return m, nil
		}

		// 3. Click inside Main Memory 16x16 grid
		if m.tab == tabMem {
			// Grid rows start at rightInnerY + 3 (tab row, blank, header row)
			gridY := rightInnerY + 3
			if msg.Y >= gridY && msg.Y < gridY+16 && msg.X >= rightInnerX+4 {
				row := msg.Y - gridY
				relX := msg.X - (rightInnerX + 4)
				// Cols 0..7 at relX 0..23 (3 chars each: " XX"), gap at 24, cols 8..15 at 25..48
				col := -1
				if relX >= 0 && relX < 24 {
					col = relX / 3
				} else if relX >= 25 && relX < 49 {
					col = 8 + (relX-25)/3
				}
				if col >= 0 && col < 16 {
					m.cursor = byte(row*16 + col)
				}
			}
		}

		// 4. Click inside Microprogram list
		if m.tab == tabMicro {
			listY := rightInnerY + 3
			vis := m.microVisibleRows()
			if msg.Y >= listY && msg.Y < listY+vis && msg.X >= rightInnerX {
				idx := m.microTop + (msg.Y - listY)
				if idx >= 0 && idx < 64 {
					m.microCur = byte(idx)
				}
			}
		}
	}
	return m, nil
}

func (m tuiModel) handleInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	isPathInput := m.inMode == inputLoad || m.inMode == inputDump
	switch msg.String() {
	case "esc":
		m.inMode = inputNone
		m.inBuf = ""
		m.cands = nil
		m.candIdx = 0
		m.tabActive = false
		m.msg = "Cancelled."
		return m, nil
	case "up":
		if isPathInput && len(m.cands) > 0 {
			m.candIdx = (m.candIdx - 1 + len(m.cands)) % len(m.cands)
			if m.tabActive {
				m.inBuf = m.cands[m.candIdx].Display
			}
			return m, nil
		}
	case "down":
		if isPathInput && len(m.cands) > 0 {
			m.candIdx = (m.candIdx + 1) % len(m.cands)
			if m.tabActive {
				m.inBuf = m.cands[m.candIdx].Display
			}
			return m, nil
		}
	case "tab":
		if isPathInput && len(m.cands) > 0 {
			if !m.tabActive {
				m.tabActive = true
				m.inBuf = m.cands[m.candIdx].Display
			} else {
				m.candIdx = (m.candIdx + 1) % len(m.cands)
				m.inBuf = m.cands[m.candIdx].Display
			}
			// If we completed into a single directory, enter it immediately so next Tab lists its files.
			if len(m.cands) == 1 && m.cands[0].IsDir {
				m.tabActive = false
				m.refreshCandidates()
			}
			return m, nil
		}
	case "shift+tab":
		if isPathInput && len(m.cands) > 0 {
			m.tabActive = true
			m.candIdx = (m.candIdx - 1 + len(m.cands)) % len(m.cands)
			m.inBuf = m.cands[m.candIdx].Display
			return m, nil
		}
	case "right":
		if isPathInput && len(m.cands) > 0 {
			m.tabActive = false
			m.inBuf = m.cands[m.candIdx].Display
			m.refreshCandidates()
			return m, nil
		}
	case "backspace":
		if len(m.inBuf) > 0 {
			runes := []rune(m.inBuf)
			m.inBuf = string(runes[:len(runes)-1])
			m.tabActive = false
			m.refreshCandidates()
		}
		return m, nil
	case "enter":
		val := strings.TrimSpace(m.inBuf)
		if isPathInput {
			val = cleanDroppedPath(val)
			// If empty input and a candidate is highlighted, use that candidate.
			if val == "" && len(m.cands) > 0 {
				val = m.cands[m.candIdx].Display
			}
			// If the path is a directory (trailing slash or stat is dir), enter it instead of loading.
			if info, err := os.Stat(val); err == nil && info.IsDir() {
				if !strings.HasSuffix(val, `/`) && !strings.HasSuffix(val, `\`) {
					val += string(os.PathSeparator)
				}
				m.inBuf = val
				m.refreshCandidates()
				return m, nil
			}
		}
		mode := m.inMode
		m.inMode = inputNone
		m.inBuf = ""
		m.cands = nil
		m.candIdx = 0
		m.tabActive = false
		if val == "" {
			m.msg = "Empty input."
			return m, nil
		}
		if mode == inputPokeMain {
			parsed, err := strconv.ParseUint(val, 16, 8)
			if err != nil {
				m.msg = "Invalid hex byte: " + val
				return m, nil
			}
			addr := m.cursor
			bval := byte(parsed)
			m.busy = true
			m.msg = fmt.Sprintf("Writing MEM[%02X] = %02X...", addr, bval)
			return m, func() tea.Msg {
				if _, err := m.dev.Handshake(); err != nil {
					return tuiRefreshMsg{action: "PokeMain", err: err}
				}
				if err := m.dev.PokeMain(addr, bval); err != nil {
					return tuiRefreshMsg{action: "PokeMain", err: err}
				}
				mem, err := m.dev.ReadMain()
				return tuiRefreshMsg{action: fmt.Sprintf("Poke MEM[%02X]=%02X", addr, bval), mem: mem, micro: m.micro, err: err}
			}
		}
		if mode == inputPokeMicro {
			bs, err := hex.DecodeString(val)
			if err != nil || len(bs) != 3 {
				m.msg = "Invalid 6-hex-digit microinstruction: " + val
				return m, nil
			}
			addr := m.microCur
			uval := [3]byte{bs[0], bs[1], bs[2]}
			m.busy = true
			m.msg = fmt.Sprintf("Writing uROM[%02X] = %02X%02X%02X...", addr, uval[0], uval[1], uval[2])
			return m, func() tea.Msg {
				if _, err := m.dev.Handshake(); err != nil {
					return tuiRefreshMsg{action: "PokeMicro", err: err}
				}
				if err := m.dev.PokeMicro(addr, uval); err != nil {
					return tuiRefreshMsg{action: "PokeMicro", err: err}
				}
				micro, err := m.dev.ReadMicro()
				return tuiRefreshMsg{action: fmt.Sprintf("Poke uROM[%02X]=%02X%02X%02X", addr, uval[0], uval[1], uval[2]), mem: m.mem, micro: micro, err: err}
			}
		}
		if mode == inputDump {
			path := val
			content := FormatDump(m.mem, m.micro)
			m.busy = true
			m.msg = "Exporting to " + path + "..."
			return m, func() tea.Msg {
				err := os.WriteFile(path, []byte(content), 0644)
				return tuiDumpMsg{path: path, err: err}
			}
		}
		if mode == inputLoad {
			return m, m.startLoad(val)
		}
	default:
		if len(msg.Runes) > 0 {
			chunk := string(msg.Runes)
			if isPathInput && (msg.Paste || len(msg.Runes) > 1) {
				cleaned := cleanDroppedPath(chunk)
				if m.inBuf == "" {
					m.inBuf = cleaned
				} else {
					m.inBuf += cleaned
				}
			} else {
				m.inBuf += chunk
			}
			m.tabActive = false
			m.refreshCandidates()
		}
	}
	return m, nil
}

func (m tuiModel) bodyHeight() int {
	// Strictly fit inside terminal height: header(1) + toolbar(1) + footer(1) = 3
	h := m.height - 3
	if h < 10 {
		return 10
	}
	return h
}

func (m tuiModel) rightWidth() int {
	w := m.width - (leftColWidth + 3)
	if w < 58 {
		return 58
	}
	return w
}

func (m tuiModel) fmtReg(label string, cur, prev byte) string {
	val := fmt.Sprintf("%02X", cur)
	if m.hasPrev && cur != prev {
		val = styleChanged.Render(val)
	}
	return styleDim.Render(fmt.Sprintf("%-4s", label)) + " " + val
}

func (m tuiModel) renderTopBar() string {
	badge := styleReady.Render("READY")
	switch {
	case m.busy:
		badge = styleBusy.Render("BUSY")
	case m.running:
		badge = styleRun.Render("RUNNING")
	case m.st.IsHalted():
		badge = styleHalt.Render("HALTED")
	}
	id := m.dev.Identity()
	if id == "" {
		id = "CONNECTING..."
	}
	sep := styleTopSep.Render("  |  ")
	left := styleTopBar.Render(" OpenCMA") + sep +
		styleTopBar.Render(m.dev.PortName()) + sep +
		styleTopBar.Render(id) + sep +
		styleTopBar.Render(fmt.Sprintf("MODE %02X", m.mode))
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(badge)
	if gap < 1 {
		gap = 1
	}
	return left + styleTopBar.Render(strings.Repeat(" ", gap)) + badge
}

func (m tuiModel) renderToolbar() string {
	var b strings.Builder
	b.WriteString(styleToolbarBg.Render(" "))
	used := 1
	for _, btn := range m.buttons {
		disabled := false
		switch btn.id {
		case "step", "cycle", "inst", "run", "refresh", "edit", "load", "dump":
			disabled = m.busy || m.running
		case "stop":
			disabled = m.busy
		}
		var seg string
		if disabled {
			seg = styleBtnDisabled.Render(" " + btn.key + " " + btn.label + " ")
		} else {
			seg = styleBtnKey.Render(" "+btn.key) + styleBtnLabel.Render(" "+btn.label+" ")
		}
		b.WriteString(seg)
		b.WriteString(styleToolbarBg.Render(" "))
		used += lipgloss.Width(seg) + 1
	}
	if pad := m.width - used; pad > 0 {
		b.WriteString(styleToolbarBg.Render(strings.Repeat(" ", pad)))
	}
	return b.String()
}

func fmtRegPair(label string, cur, prev byte, hasPrev bool) string {
	val := fmt.Sprintf("%02X", cur)
	if hasPrev && cur != prev {
		val = styleChanged.Render(val)
	}
	return styleDim.Render(fmt.Sprintf("%-4s", label)) + " " + val
}

func (m tuiModel) renderCPUPanel(innerH int) string {
	st, prev, hasPrev := m.viewStatus()
	rule := styleRule.Render(strings.Repeat("-", leftColWidth-4))
	var b strings.Builder
	title := "CONTROL"
	if len(m.history) > 1 && m.histIdx < len(m.history)-1 {
		title = fmt.Sprintf("CONTROL  [HIST %d/%d]", m.histIdx+1, len(m.history))
	}
	b.WriteString(styleSection.Render(title) + "\n")
	b.WriteString(fmt.Sprintf("%s   %s\n", fmtRegPair("PC", st.PC, prev.PC, hasPrev), fmtRegPair("AR", st.AR, prev.AR, hasPrev)))
	b.WriteString(fmt.Sprintf("%s   %s\n", fmtRegPair("IR", st.IR, prev.IR, hasPrev), fmtRegPair("MEM", st.MEM, prev.MEM, hasPrev)))
	b.WriteString(fmt.Sprintf("%s %s\n", styleDim.Render("ASM "), DisasmIR(st.IR)))
	b.WriteString(fmt.Sprintf("%s %06X   %s %02X\n", styleDim.Render("uINS"), st.Micro, styleDim.Render("PH"), st.Phase))
	b.WriteString(rule + "\n")

	b.WriteString(styleSection.Render("REGISTERS") + "\n")
	b.WriteString(fmt.Sprintf("%s   %s\n", fmtRegPair("R0", st.R0, prev.R0, hasPrev), fmtRegPair("R1", st.R1, prev.R1, hasPrev)))
	b.WriteString(fmt.Sprintf("%s   %s\n", fmtRegPair("R2", st.R2, prev.R2, hasPrev), fmtRegPair("R3", st.R3, prev.R3, hasPrev)))
	b.WriteString(rule + "\n")

	b.WriteString(styleSection.Render("ALU / IO") + "\n")
	b.WriteString(fmt.Sprintf("%s   %s\n", fmtRegPair("A", st.A, prev.A, hasPrev), fmtRegPair("B", st.B, prev.B, hasPrev)))
	b.WriteString(fmt.Sprintf("%s\n", fmtRegPair("ALU", st.ALU, prev.ALU, hasPrev)))
	b.WriteString(fmt.Sprintf("%s   %s\n", fmtRegPair("IN", st.IN, prev.IN, hasPrev), fmtRegPair("OUT", st.OUT, prev.OUT, hasPrev)))
	b.WriteString(rule + "\n")

	b.WriteString(styleSection.Render("LEGEND") + "\n")
	b.WriteString(stylePC.Render("XX") + styleDim.Render(" PC   ") + styleChanged.Render("XX") + styleDim.Render(" 变更   ") + styleCursor.Render("XX") + styleDim.Render(" 选中"))
	return stylePanel.Width(leftColWidth).Height(innerH).Render(b.String())
}

func (m tuiModel) renderTabs() string {
	t1 := styleTabInactive.Render("1 主存 00-FF")
	t2 := styleTabInactive.Render("2 控存 00-3F")
	t3 := styleTabInactive.Render("3 源码")
	t4 := styleTabInactive.Render("4 日志")
	switch m.tab {
	case tabMem:
		t1 = styleTabActive.Render("1 主存 00-FF")
	case tabMicro:
		t2 = styleTabActive.Render("2 控存 00-3F")
	case tabSource:
		t3 = styleTabActive.Render("3 源码")
	case tabLog:
		t4 = styleTabActive.Render("4 日志")
	}
	return t1 + " " + t2 + " " + t3 + " " + t4
}

func (m tuiModel) renderRightPanel(w, innerH int) string {
	var b strings.Builder
	b.WriteString(m.renderTabs() + "\n\n")

	switch m.tab {
	case tabMem:
		b.WriteString(styleDim.Render("    00 01 02 03 04 05 06 07  08 09 0A 0B 0C 0D 0E 0F") + "\n")
		for row := 0; row < 256; row += 16 {
			b.WriteString(styleDim.Render(fmt.Sprintf("%02X:", row)))
			for col := 0; col < 16; col++ {
				if col == 8 {
					b.WriteByte(' ')
				}
				addr := byte(row + col)
				cell := fmt.Sprintf("%02X", m.mem[addr])
				switch {
				case addr == m.cursor:
					cell = styleCursor.Render(cell)
				case addr == m.st.PC:
					cell = stylePC.Render(cell)
				case m.hasMem && m.mem[addr] != m.prevMem[addr]:
					cell = styleChanged.Render(cell)
				}
				b.WriteString(" " + cell)
			}
			b.WriteByte('\n')
		}
		v := m.mem[m.cursor]
		b.WriteString(fmt.Sprintf("\n%s [%02X] = %02X  |  DEC %-3d  |  BIN %08b  |  %s",
			styleSection.Render("SEL"), m.cursor, v, v, v, DisasmIR(v)))

	case tabMicro:
		b.WriteString(styleDim.Render("ADDR   MICRO-24   BITS (23..0)") + "\n")
		vis := m.microVisibleRows()
		end := m.microTop + vis
		if end > 64 {
			end = 64
		}
		for i := m.microTop; i < end; i++ {
			u := m.micro[i]
			val := uint32(u[0])<<16 | uint32(u[1])<<8 | uint32(u[2])
			line := fmt.Sprintf(" %02X    %06X     %08b %08b %08b", i, val, u[0], u[1], u[2])
			switch {
			case byte(i) == m.microCur:
				line = styleCursor.Render(line)
			case val == m.st.Micro && val != 0:
				line = stylePC.Render(line)
			}
			b.WriteString(line + "\n")
		}
		b.WriteString(fmt.Sprintf("\n%s uROM[%02X] = %02X%02X%02X  (滚轮/方向键浏览, E 修改)",
			styleSection.Render("SEL"), m.microCur, m.micro[m.microCur][0], m.micro[m.microCur][1], m.micro[m.microCur][2]))

	case tabSource:
		if m.compiled == nil {
			b.WriteString(styleDim.Render("未装载 .c 源码。按 L 选择或拖入 .c 文件即可编译装载并开启源码级调试。") + "\n")
		} else {
			st, _, _ := m.viewStatus()
			curLine := m.compiled.LineMap[st.PC]
			if curLine == 0 && st.PC > 0 {
				curLine = m.compiled.LineMap[st.PC-1]
			}
			vis := m.microVisibleRows() - 1
			if vis < 6 {
				vis = 6
			}
			top := m.srcTop
			if curLine > 0 && (curLine-1 < top || curLine-1 >= top+vis) {
				top = curLine - vis/2
				if top < 0 {
					top = 0
				}
			}
			end := top + vis
			if end > len(m.compiled.SourceLines) {
				end = len(m.compiled.SourceLines)
			}
			maxLineW := w - 12
			if maxLineW < 24 {
				maxLineW = 24
			}
			for i := top; i < end; i++ {
				ln := i + 1
				text := strings.ReplaceAll(m.compiled.SourceLines[i], "\t", "    ")
				if len(text) > maxLineW {
					text = text[:maxLineW]
				}
				marker := "  "
				if ln == curLine {
					marker = "> "
				}
				row := fmt.Sprintf("%s%3d | %s", marker, ln, text)
				if ln == curLine {
					b.WriteString(stylePC.Render(row) + "\n")
				} else {
					b.WriteString(row + "\n")
				}
			}
			// Live C variable watch strip
			var varNames []string
			for name := range m.compiled.Vars {
				if !strings.HasPrefix(name, "__") {
					varNames = append(varNames, name)
				}
			}
			sort.Strings(varNames)
			var watches []string
			for _, name := range varNames {
				addr := m.compiled.Vars[name]
				watches = append(watches, fmt.Sprintf("%s=%02X", name, m.mem[addr]))
			}
			watchStr := strings.Join(watches, "  ")
			if len(watchStr) > maxLineW+4 {
				watchStr = watchStr[:maxLineW+4]
			}
			b.WriteString("\n" + styleSection.Render("VARS ") + watchStr)
			b.WriteString("\n" + styleDim.Render("V:编辑并自动重编装载  F:离线仿真预览  L:装载其他文件"))
		}

	case tabLog:
		vis := m.microVisibleRows() + 1
		end := m.logScroll
		if end > len(m.logs) {
			end = len(m.logs)
		}
		start := end - vis
		if start < 0 {
			start = 0
		}
		if len(m.logs) == 0 {
			b.WriteString(styleDim.Render("No events yet."))
		} else {
			for i := start; i < end; i++ {
				b.WriteString(m.logs[i] + "\n")
			}
		}
	}

	return stylePanel.Width(w - 2).Height(innerH).Render(b.String())
}

func (m tuiModel) ghostSuffix() string {
	if (m.inMode != inputLoad && m.inMode != inputDump) || len(m.cands) == 0 {
		return ""
	}
	cand := m.cands[m.candIdx].Display
	if m.inBuf == "" {
		return cand
	}
	if strings.HasPrefix(strings.ToLower(cand), strings.ToLower(m.inBuf)) {
		return cand[len(m.inBuf):]
	}
	return " -> " + cand
}

func (m tuiModel) renderFooter() string {
	// All glyphs in renderFooter are pure ASCII or standard CJK (no East-Asian-Ambiguous
	// arrows), so exact m.width aligns flush with top bar without triggering ConHost wrap.
	maxW := m.width
	if maxW < 20 {
		maxW = 20
	}
	if m.inMode != inputNone {
		prefix := " " + m.msg + " "
		typed := m.inBuf
		ghost := m.ghostSuffix()
		hint := "  (Enter 确认, Esc 取消)"
		if m.inMode == inputLoad || m.inMode == inputDump {
			if len(m.cands) > 1 {
				hint = fmt.Sprintf("  (Tab 补全, Up/Dn %d/%d, Enter 确认)", m.candIdx+1, len(m.cands))
			} else if len(m.cands) == 1 {
				hint = "  (Tab 补全, Enter 确认, Esc 取消)"
			}
		}
		used := lipgloss.Width(prefix) + lipgloss.Width(typed) + lipgloss.Width(ghost) + lipgloss.Width(hint)
		out := styleInput.Render(prefix+typed) + styleGhost.Render(ghost)
		if used <= maxW {
			out += styleInputHint.Render(hint)
			if pad := maxW - used; pad > 0 {
				out += styleInput.Render(strings.Repeat(" ", pad))
			}
		} else if pad := maxW - lipgloss.Width(prefix) - lipgloss.Width(typed) - lipgloss.Width(ghost); pad > 0 {
			out += styleInput.Render(strings.Repeat(" ", pad))
		}
		return out
	}
	leftText := " " + m.msg
	leftStyled := styleFooter.Render(leftText)
	if strings.Contains(strings.ToLower(m.msg), "error") {
		leftStyled = styleErr.Render(leftText)
	}
	hintText := "Tab 切换 | [/] 回放历史 | 鼠标点击/滚轮 "
	hintStyled := styleFooterDim.Render(hintText)
	gap := maxW - lipgloss.Width(leftText) - lipgloss.Width(hintText)
	if gap < 1 {
		if pad := maxW - lipgloss.Width(leftText); pad > 0 {
			return leftStyled + styleFooter.Render(strings.Repeat(" ", pad))
		}
		return leftStyled
	}
	return leftStyled + styleFooter.Render(strings.Repeat(" ", gap)) + hintStyled
}

func (m tuiModel) View() string {
	innerH := m.bodyHeight() - 2
	if innerH < 8 {
		innerH = 8
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, m.renderCPUPanel(innerH), " ", m.renderRightPanel(m.rightWidth(), innerH))
	return m.renderTopBar() + "\n" + m.renderToolbar() + "\n" + body + "\n" + m.renderFooter()
}

func fileQuickDigest(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(raw)
}

func (m *tuiModel) startLoad(path string) tea.Cmd {
	m.busy = true
	m.msg = "[1/3] 握手并准备装载 " + path + "..."
	ch := make(chan tea.Msg, 16)
	m.loadCh = ch
	dev := m.dev
	extMicro := m.extMicro
	go func() {
		defer close(ch)
		if _, err := dev.Handshake(); err != nil {
			ch <- tuiLoadMsg{err: err}
			return
		}
		res, err := dev.LoadAndVerifyProgress(path, extMicro, func(stage string, done, total int) {
			select {
			case ch <- tuiLoadProgressMsg{stage: stage, done: done, total: total}:
			default:
			}
		})
		if err != nil {
			ch <- tuiLoadMsg{err: err}
			return
		}
		mem, err := dev.ReadMain()
		if err != nil {
			ch <- tuiLoadMsg{res: res, err: err}
			return
		}
		micro, err := dev.ReadMicro()
		ch <- tuiLoadMsg{res: res, mem: mem, micro: micro, err: err}
	}()
	return waitLoadMsg(ch)
}

func waitLoadMsg(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func runTUI(dev Device, mode byte, extMicro bool, editor string) error {
	p := tea.NewProgram(newTUIModel(dev, mode, extMicro, editor), tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err := p.Run()
	return err
}
