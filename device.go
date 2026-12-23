package main

import (
	"fmt"
	"strings"

	"opencma/cc"
)

// LoadResult summarizes a verified $P/$M download (or compiled .c download).
type LoadResult struct {
	SourcePath    string
	SHA256        string
	Records       int
	MainMatched   int
	MainExpected  int
	MicroMatched  int
	MicroExpected int
	Compiled      *cc.CompiledImage
}

// Device defines the hardware operations shared by both the CLI and TUI.
type Device interface {
	PortName() string
	Identity() string
	Handshake() (string, error)
	ReadMain() ([256]byte, error)
	ReadMicro() ([64][3]byte, error)
	PokeMain(addr, value byte) error
	PokeMicro(addr byte, data [3]byte) error
	LoadAndVerify(path string, extMicro bool) (LoadResult, error)
	LoadAndVerifyProgress(path string, extMicro bool, onProgress func(stage string, done, total int)) (LoadResult, error)
	Status(mode byte) (CPUStatus, error)
	StepClock(mode byte) (CPUStatus, error)
	StepCycle(mode byte) (CPUStatus, int, error)
	StepInst(mode byte) (CPUStatus, int, error)
	StartRun(mode byte) (CPUStatus, error)
	StopRun() (CPUStatus, error)
	Close()
}

// FormatDump formats full 256B main memory and 64x24-bit microprogram as a
// standard TD-CMA $P/$M text file.
func FormatDump(mem [256]byte, micro [64][3]byte) string {
	var b strings.Builder
	b.WriteString("; Exported by OpenCMA\n")
	b.WriteString("; //****** Start Of Main Memory Data ******//\n")
	for addr := 0; addr < 256; addr++ {
		fmt.Fprintf(&b, "$P %02X %02X\n", addr, mem[addr])
	}
	b.WriteString("; //***** End Of Main Memory Data *****//\n")
	b.WriteString("; //** Start Of MicroController Data **//\n")
	for addr := 0; addr < 64; addr++ {
		u := micro[addr]
		fmt.Fprintf(&b, "$M %02X %02X%02X%02X\n", addr, u[0], u[1], u[2])
	}
	b.WriteString("; //** End Of MicroController Data **//\n")
	return b.String()
}

func formatHexDump(mem [256]byte, from, to int) string {
	if from < 0 {
		from = 0
	}
	if to > 255 {
		to = 255
	}
	var b strings.Builder
	b.WriteString("     00 01 02 03 04 05 06 07  08 09 0A 0B 0C 0D 0E 0F\n")
	startRow := from &^ 0x0F
	endRow := to &^ 0x0F
	for row := startRow; row <= endRow; row += 16 {
		fmt.Fprintf(&b, "%02X: ", row)
		for col := 0; col < 16; col++ {
			if col == 8 {
				b.WriteByte(' ')
			}
			addr := row + col
			if addr < from || addr > to {
				b.WriteString("   ")
			} else {
				fmt.Fprintf(&b, " %02X", mem[addr])
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func formatStatusText(st CPUStatus) string {
	haltTag := ""
	if st.IsHalted() {
		haltTag = " [HALTED]"
	}
	return fmt.Sprintf(
		"PC=%02X  AR=%02X  IR=%02X (%s)%s  MEM=%02X\n"+
			"R0=%02X  R1=%02X  R2=%02X  R3=%02X\n"+
			"A=%02X   B=%02X   ALU=%02X\n"+
			"IN=%02X  OUT=%02X uINST=%06X  MODE=%02X PHASE=%02X\n"+
			"raw: %s",
		st.PC, st.AR, st.IR, DisasmIR(st.IR), haltTag, st.MEM,
		st.R0, st.R1, st.R2, st.R3,
		st.A, st.B, st.ALU,
		st.IN, st.OUT, st.Micro, st.Mode, st.Phase,
		st.RawHex(),
	)
}
