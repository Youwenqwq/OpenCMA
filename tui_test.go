package main

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

type mockDevice struct {
	mem   [256]byte
	micro [64][3]byte
	st    CPUStatus
}

func (m *mockDevice) PortName() string               { return "COM9" }
func (m *mockDevice) Identity() string               { return "TD-CM3P1004" }
func (m *mockDevice) Handshake() (string, error)     { return "TD-CM3P1004", nil }
func (m *mockDevice) ReadMain() ([256]byte, error)   { return m.mem, nil }
func (m *mockDevice) ReadMicro() ([64][3]byte, error) { return m.micro, nil }
func (m *mockDevice) PokeMain(addr, val byte) error  { m.mem[addr] = val; return nil }
func (m *mockDevice) PokeMicro(addr byte, d [3]byte) error {
	m.micro[addr] = d
	return nil
}
func (m *mockDevice) LoadAndVerify(path string, extMicro bool) (LoadResult, error) {
	return LoadResult{SourcePath: path, MainMatched: 1, MainExpected: 1}, nil
}
func (m *mockDevice) LoadAndVerifyProgress(path string, extMicro bool, onProgress func(string, int, int)) (LoadResult, error) {
	if onProgress != nil {
		onProgress("write", 1, 1)
	}
	return m.LoadAndVerify(path, extMicro)
}
func (m *mockDevice) Status(byte) (CPUStatus, error) { return m.st, nil }
func (m *mockDevice) StepClock(byte) (CPUStatus, error) {
	m.st.Phase++
	return m.st, nil
}
func (m *mockDevice) StepCycle(byte) (CPUStatus, int, error) {
	m.st.Phase = 0
	return m.st, 4, nil
}
func (m *mockDevice) StepInst(byte) (CPUStatus, int, error) {
	m.st.PC++
	return m.st, 8, nil
}
func (m *mockDevice) StartRun(byte) (CPUStatus, error) { return m.st, nil }
func (m *mockDevice) StopRun() (CPUStatus, error)      { return m.st, nil }
func (m *mockDevice) Close()                           {}

func TestTUIRenderMouseAndTabs(t *testing.T) {
	dev := &mockDevice{
		st: CPUStatus{PC: 0x51, AR: 0x50, IR: 0x50, Micro: 0x000035, R0: 0x03, OUT: 0x03, IN: 0x03},
	}
	dev.mem[0x50] = 0x50
	dev.micro[0x35] = [3]byte{0x00, 0x00, 0x35}
	m := newTUIModel(dev, 0x06, false, "notepad")

	// Drive the 4-step async init pipeline (Handshake -> ReadMain -> ReadMicro -> Status)
	cmd := m.Init()
	for step := 0; step < 4; step++ {
		if cmd == nil {
			t.Fatalf("init pipeline stopped early at step %d", step)
		}
		var updated tea.Model
		updated, cmd = m.Update(cmd())
		m = updated.(tuiModel)
	}

	view := m.View()
	if !strings.Contains(view, "TD-CM3P1004") || !strings.Contains(view, "HLT") || !strings.Contains(view, "HALTED") {
		t.Fatalf("unexpected TUI view:\n%s", view)
	}

	// Mouse click on first toolbar button ([S 单拍])
	btn := m.buttons[0]
	updated, cmd := m.Update(tea.MouseMsg{X: btn.x1 + 1, Y: toolbarRow, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	m = updated.(tuiModel)
	if cmd == nil {
		t.Fatal("expected mouse click on step button to return a command")
	}
	updated, _ = m.Update(cmd())
	m = updated.(tuiModel)
	if m.st.Phase != 1 {
		t.Fatalf("Phase = %d, want 1", m.st.Phase)
	}

	// Mouse click on memory cell (row 1, col 2 -> addr 0x12)
	rightInnerX := leftColWidth + 3 + 2
	gridY := bodyTopRow + 1 + 3
	updated, _ = m.Update(tea.MouseMsg{X: rightInnerX + 4 + 2*3 + 1, Y: gridY + 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	m = updated.(tuiModel)
	if m.cursor != 0x12 {
		t.Fatalf("cursor = %02X, want 12", m.cursor)
	}

	// Mouse click on uROM tab ("2 控存 00-3F")
	updated, _ = m.Update(tea.MouseMsg{X: rightInnerX + 18, Y: bodyTopRow + 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	m = updated.(tuiModel)
	if m.tab != tabMicro {
		t.Fatalf("tab = %d, want tabMicro", m.tab)
	}
	if !strings.Contains(m.View(), "MICRO-24") {
		t.Fatal("expected MICRO-24 header in uROM tab")
	}

	// History replay: '[' steps back to initial snapshot, ']' returns to live
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'['}})
	m = updated.(tuiModel)
	if m.histIdx != 0 {
		t.Fatalf("histIdx = %d, want 0", m.histIdx)
	}
	if !strings.Contains(m.View(), "HIST 1/2") {
		t.Fatal("expected HIST 1/2 indicator when viewing history")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	m = updated.(tuiModel)
	if m.histIdx != 1 {
		t.Fatalf("histIdx = %d, want 1", m.histIdx)
	}
}

func TestFormatDumpRoundTrip(t *testing.T) {
	var mem [256]byte
	var micro [64][3]byte
	mem[0x00] = 0x20
	mem[0xF4] = 0x05
	micro[0x00] = [3]byte{0x00, 0x00, 0x01}
	micro[0x3F] = [3]byte{0x00, 0x6D, 0x6C}

	dump := FormatDump(mem, micro)
	path := writePlanFile(t, dump)
	records, _, err := parsePlan(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 256+64 {
		t.Fatalf("records = %d, want 320", len(records))
	}
}

func TestTUIDragDropAndTabComplete(t *testing.T) {
	dir := t.TempDir()
	f1 := dir + string(os.PathSeparator) + "hamming_12_8.txt"
	f2 := dir + string(os.PathSeparator) + "hamming_12_8_c0.txt"
	if err := os.WriteFile(f1, []byte("$P 00 50\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("$P 00 50\n"), 0600); err != nil {
		t.Fatal(err)
	}

	dev := &mockDevice{}
	m := newTUIModel(dev, 0x06, false, "notepad")
	cmd := m.Init()
	for i := 0; i < 4; i++ {
		var u tea.Model
		u, cmd = m.Update(cmd())
		m = u.(tuiModel)
	}

	// Simulate dragging a quoted file path directly onto the TUI while idle
	quoted := `"` + f1 + `" `
	u, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(quoted), Paste: true})
	m = u.(tuiModel)
	if m.inMode != inputLoad || m.inBuf != f1 {
		t.Fatalf("drag-drop failed: inMode=%d inBuf=%q want %q", m.inMode, m.inBuf, f1)
	}

	// Tab cycling between hamming_12_8.txt and hamming_12_8_c0.txt
	m.inBuf = dir + string(os.PathSeparator) + "hamming"
	m.tabActive = false
	m.refreshCandidates()
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = u.(tuiModel)
	if m.inBuf != f1 {
		t.Fatalf("1st Tab: got %q, want %q", m.inBuf, f1)
	}
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = u.(tuiModel)
	if m.inBuf != f2 {
		t.Fatalf("2nd Tab: got %q, want %q", m.inBuf, f2)
	}
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = u.(tuiModel)
	if m.inBuf != f1 {
		t.Fatalf("3rd Tab wrap: got %q, want %q", m.inBuf, f1)
	}
}
