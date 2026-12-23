//go:build windows

package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	genericRead         = 0x80000000
	genericWrite        = 0x40000000
	openExisting        = 3
	fileAttributeNormal = 0x80
	purgeRxclear        = 0x0008
	purgeTxclear        = 0x0004
	setRTS              = 3
	setDTR              = 5
)

type dcb struct {
	DCBlength  uint32
	BaudRate   uint32
	Flags      uint32
	wReserved  uint16
	XonLim     uint16
	XoffLim    uint16
	ByteSize   byte
	Parity     byte
	StopBits   byte
	XonChar    byte
	XoffChar   byte
	ErrorChar  byte
	EofChar    byte
	EvtChar    byte
	wReserved1 uint16
}

type commTimeouts struct {
	ReadIntervalTimeout         uint32
	ReadTotalTimeoutMultiplier  uint32
	ReadTotalTimeoutConstant    uint32
	WriteTotalTimeoutMultiplier uint32
	WriteTotalTimeoutConstant   uint32
}

type serialDevice struct {
	h        syscall.Handle
	portName string
	identity string
	inDebug  bool
}

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	createFileW        = kernel32.NewProc("CreateFileW")
	getCommState       = kernel32.NewProc("GetCommState")
	setCommState       = kernel32.NewProc("SetCommState")
	setCommTimeouts    = kernel32.NewProc("SetCommTimeouts")
	setupComm          = kernel32.NewProc("SetupComm")
	purgeComm          = kernel32.NewProc("PurgeComm")
	escapeCommFunction = kernel32.NewProc("EscapeCommFunction")
	readFile           = kernel32.NewProc("ReadFile")
	writeFile          = kernel32.NewProc("WriteFile")
	closeHandle        = kernel32.NewProc("CloseHandle")
)

func lastError(name string) error {
	err := syscall.GetLastError()
	if err == syscall.Errno(0) {
		return fmt.Errorf("%s failed", name)
	}
	return fmt.Errorf("%s failed: %w", name, err)
}

func openSerial(name string) (*serialDevice, error) {
	path, err := syscall.UTF16PtrFromString(`\\.\` + name)
	if err != nil {
		return nil, err
	}
	h, _, callErr := createFileW.Call(
		uintptr(unsafe.Pointer(path)), genericRead|genericWrite, 0, 0,
		openExisting, fileAttributeNormal, 0,
	)
	if h == uintptr(syscall.InvalidHandle) {
		if callErr != syscall.Errno(0) {
			return nil, fmt.Errorf("open %s: %w", name, callErr)
		}
		return nil, lastError("CreateFileW")
	}
	p := &serialDevice{h: syscall.Handle(h), portName: name}
	if err := p.configure(); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (p *serialDevice) PortName() string { return p.portName }
func (p *serialDevice) Identity() string { return p.identity }

func (p *serialDevice) configure() error {
	if _, _, err := setupComm.Call(uintptr(p.h), 4096, 4096); err != syscall.Errno(0) {
		return lastError("SetupComm")
	}
	var state dcb
	if r, _, _ := getCommState.Call(uintptr(p.h), uintptr(unsafe.Pointer(&state))); r == 0 {
		return lastError("GetCommState")
	}
	state.DCBlength = uint32(unsafe.Sizeof(state))
	state.BaudRate = 57600
	state.Flags |= 1 | (1 << 1)
	state.Flags = (state.Flags &^ (3 << 4)) | (1 << 4)
	state.Flags = (state.Flags &^ (3 << 12)) | (1 << 12)
	state.ByteSize = 8
	state.Parity = 2
	state.StopBits = 0
	if r, _, _ := setCommState.Call(uintptr(p.h), uintptr(unsafe.Pointer(&state))); r == 0 {
		return lastError("SetCommState")
	}
	timeouts := commTimeouts{ReadIntervalTimeout: 50, ReadTotalTimeoutConstant: 100, WriteTotalTimeoutConstant: 1000}
	if r, _, _ := setCommTimeouts.Call(uintptr(p.h), uintptr(unsafe.Pointer(&timeouts))); r == 0 {
		return lastError("SetCommTimeouts")
	}
	for _, code := range []uintptr{setRTS, setDTR} {
		if r, _, _ := escapeCommFunction.Call(uintptr(p.h), code); r == 0 {
			return lastError("EscapeCommFunction")
		}
	}
	if r, _, _ := purgeComm.Call(uintptr(p.h), purgeRxclear|purgeTxclear); r == 0 {
		return lastError("PurgeComm")
	}
	return nil
}

func (p *serialDevice) Close() {
	if p != nil && p.h != syscall.InvalidHandle {
		_, _, _ = closeHandle.Call(uintptr(p.h))
		p.h = syscall.InvalidHandle
	}
}

func (p *serialDevice) purgeRx() error {
	if r, _, _ := purgeComm.Call(uintptr(p.h), purgeRxclear); r == 0 {
		return lastError("PurgeComm")
	}
	return nil
}

func (p *serialDevice) writeBytes(data []byte, gap time.Duration) error {
	for _, value := range data {
		var written uint32
		if r, _, _ := writeFile.Call(uintptr(p.h), uintptr(unsafe.Pointer(&value)), 1, uintptr(unsafe.Pointer(&written)), 0); r == 0 {
			return lastError("WriteFile")
		}
		if written != 1 {
			return fmt.Errorf("short serial write: %d", written)
		}
		if gap > 0 {
			time.Sleep(gap)
		}
	}
	return nil
}

func (p *serialDevice) readWindow(duration time.Duration) ([]byte, error) {
	deadline := time.Now().Add(duration)
	result := make([]byte, 0, 1024)
	buffer := make([]byte, 1024)
	for time.Now().Before(deadline) {
		var read uint32
		if r, _, _ := readFile.Call(uintptr(p.h), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), uintptr(unsafe.Pointer(&read)), 0); r == 0 {
			return nil, lastError("ReadFile")
		}
		if read > 0 {
			result = append(result, buffer[:read]...)
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
	return result, nil
}

func (p *serialDevice) readUntilFrame(timeout time.Duration, extract func([]byte) ([]byte, error)) ([]byte, []byte, error) {
	deadline := time.Now().Add(timeout)
	result := make([]byte, 0, 1024)
	buffer := make([]byte, 1024)
	for time.Now().Before(deadline) {
		var read uint32
		if r, _, _ := readFile.Call(uintptr(p.h), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), uintptr(unsafe.Pointer(&read)), 0); r == 0 {
			return result, nil, lastError("ReadFile")
		}
		if read > 0 {
			result = append(result, buffer[:read]...)
			if frame, err := extract(result); err == nil {
				return result, frame, nil
			}
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
	frame, err := extract(result)
	return result, frame, err
}

func cleanASCII(data []byte) string {
	var b strings.Builder
	for _, c := range data {
		if c >= 0x20 && c <= 0x7E {
			b.WriteByte(c)
		}
	}
	return strings.TrimSpace(b.String())
}

func extractIdentity(data []byte) string {
	s := cleanASCII(data)
	if idx := strings.Index(s, "TD-CM3P"); idx >= 0 {
		return s[idx:]
	}
	return s
}

func (p *serialDevice) readHello(timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	result := make([]byte, 0, 128)
	buffer := make([]byte, 256)
	var lastData time.Time
	hasID := false
	for time.Now().Before(deadline) {
		var read uint32
		if r, _, _ := readFile.Call(uintptr(p.h), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), uintptr(unsafe.Pointer(&read)), 0); r == 0 {
			return result, lastError("ReadFile")
		}
		if read > 0 {
			result = append(result, buffer[:read]...)
			lastData = time.Now()
			if strings.Contains(cleanASCII(result), "TD-CM3P100") {
				hasID = true
			}
		} else {
			if hasID && time.Since(lastData) >= 120*time.Millisecond {
				return result, nil
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return result, nil
}

func (p *serialDevice) Handshake() (string, error) {
	p.inDebug = false
	for attempt := 0; attempt < 2; attempt++ {
		if err := p.purgeRx(); err != nil {
			return "", err
		}
		if err := p.writeBytes([]byte{0x41, 0x26, 0x7B, 0xA4}, 15*time.Millisecond); err != nil {
			return "", err
		}
		time.Sleep(1500 * time.Millisecond)
		if err := p.purgeRx(); err != nil {
			return "", err
		}
		if err := p.writeBytes([]byte{0x42}, 15*time.Millisecond); err != nil {
			return "", err
		}
		hello, err := p.readHello(1500 * time.Millisecond)
		if err != nil {
			return "", err
		}
		id := extractIdentity(hello)
		if strings.Contains(id, "TD-CM3P100") {
			p.identity = id
			return p.identity, nil
		}
		p.identity = id
	}
	return p.identity, nil
}

func (p *serialDevice) sessionSetup() error {
	p.inDebug = false
	if err := p.purgeRx(); err != nil {
		return err
	}
	if err := p.writeBytes([]byte{0x41, 0x26, 0x81, 0xAC}, 15*time.Millisecond); err != nil {
		return err
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := p.ReadMain(); err != nil {
		return fmt.Errorf("session main frame: %w", err)
	}
	return nil
}

func (p *serialDevice) ReadMain() ([256]byte, error) {
	var values [256]byte
	if err := p.purgeRx(); err != nil {
		return values, err
	}
	if err := p.writeBytes([]byte{0x43}, 15*time.Millisecond); err != nil {
		return values, err
	}
	_, frame, err := p.readUntilFrame(3*time.Second, extractMainFrame)
	if err != nil {
		return values, err
	}
	for i := 0; i < 256; i++ {
		values[frame[1+i*2]] = frame[2+i*2]
	}
	return values, nil
}

func (p *serialDevice) ReadMicro() ([64][3]byte, error) {
	var values [64][3]byte
	if err := p.purgeRx(); err != nil {
		return values, err
	}
	if err := p.writeBytes([]byte{0x44}, 15*time.Millisecond); err != nil {
		return values, err
	}
	_, frame, err := p.readUntilFrame(3*time.Second, extractMicroFrame)
	if err != nil {
		return values, err
	}
	for i := 0; i < 64; i++ {
		addr := frame[1+i*4]
		values[addr] = [3]byte{frame[2+i*4], frame[3+i*4], frame[4+i*4]}
	}
	return values, nil
}

func (p *serialDevice) PokeMain(addr, value byte) error {
	if !strings.Contains(p.identity, "TD-CM3P100") {
		return errors.New("device identity TD-CM3P100 not observed, refusing to write")
	}
	if err := p.sessionSetup(); err != nil {
		return err
	}
	if err := p.writeBytes([]byte{'F', addr, value}, 15*time.Millisecond); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	mem, err := p.ReadMain()
	if err != nil {
		return err
	}
	if mem[addr] != value {
		return fmt.Errorf("poke main %02X: got %02X, want %02X", addr, mem[addr], value)
	}
	return nil
}

func (p *serialDevice) PokeMicro(addr byte, data [3]byte) error {
	if addr > 0x3F {
		return fmt.Errorf("micro address out of range: %02X", addr)
	}
	if !strings.Contains(p.identity, "TD-CM3P100") {
		return errors.New("device identity TD-CM3P100 not observed, refusing to write")
	}
	if err := p.sessionSetup(); err != nil {
		return err
	}
	if err := p.writeBytes([]byte{'H', addr, data[0], data[1], data[2]}, 15*time.Millisecond); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	micro, err := p.ReadMicro()
	if err != nil {
		return err
	}
	if micro[addr] != data {
		return fmt.Errorf("poke micro %02X: got %X, want %X", addr, micro[addr], data)
	}
	return nil
}

func (p *serialDevice) LoadAndVerify(path string, extMicro bool) (LoadResult, error) {
	return p.LoadAndVerifyProgress(path, extMicro, nil)
}

func (p *serialDevice) LoadAndVerifyProgress(path string, extMicro bool, onProgress func(stage string, done, total int)) (LoadResult, error) {
	if !strings.Contains(p.identity, "TD-CM3P100") {
		return LoadResult{}, errors.New("device identity TD-CM3P100 not observed, refusing to load")
	}
	plan, hash, compiled, err := loadExperimentPlan(path, extMicro)
	if err != nil {
		return LoadResult{}, err
	}
	report := func(stage string, done, total int) {
		if onProgress != nil {
			onProgress(stage, done, total)
		}
	}
	report("setup", 0, len(plan))
	if err := p.sessionSetup(); err != nil {
		return LoadResult{}, err
	}
	for index, item := range plan {
		if err := p.writeBytes(item.wire, 15*time.Millisecond); err != nil {
			return LoadResult{}, fmt.Errorf("write %d: %w", index+1, err)
		}
		time.Sleep(50 * time.Millisecond)
		if (index+1)%4 == 0 || index+1 == len(plan) {
			report("write", index+1, len(plan))
		}
	}
	report("verify", len(plan), len(plan))
	mainValues, err := p.ReadMain()
	if err != nil {
		return LoadResult{}, err
	}
	microValues, err := p.ReadMicro()
	if err != nil {
		return LoadResult{}, err
	}
	res := LoadResult{SourcePath: path, SHA256: hash, Records: len(plan), Compiled: compiled}
	for _, item := range plan {
		if item.kind == 'P' {
			res.MainExpected++
			if mainValues[item.addr] == item.data[0] {
				res.MainMatched++
			}
		}
		if item.kind == 'M' {
			res.MicroExpected++
			if strings.EqualFold(hex.EncodeToString(microValues[item.addr][:]), hex.EncodeToString(item.data)) {
				res.MicroMatched++
			}
		}
	}
	if res.MainMatched != res.MainExpected || res.MicroMatched != res.MicroExpected {
		return res, errors.New("load verification failed")
	}
	return res, nil
}

func (p *serialDevice) ensureDebug(mode byte) error {
	if p.inDebug {
		return nil
	}
	if err := p.purgeRx(); err != nil {
		return err
	}
	if err := p.writeBytes([]byte{'O', mode}, 15*time.Millisecond); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	if err := p.purgeRx(); err != nil {
		return err
	}
	p.inDebug = true
	return nil
}

func (p *serialDevice) Status(mode byte) (CPUStatus, error) {
	if err := p.ensureDebug(mode); err != nil {
		return CPUStatus{}, err
	}
	if err := p.purgeRx(); err != nil {
		return CPUStatus{}, err
	}
	if err := p.writeBytes([]byte{'L', mode}, 15*time.Millisecond); err != nil {
		return CPUStatus{}, err
	}
	_, frame, err := p.readUntilFrame(2*time.Second, extractStatusFrame)
	if err != nil {
		return CPUStatus{}, err
	}
	return DecodeStatus(frame)
}

func (p *serialDevice) StepClock(mode byte) (CPUStatus, error) {
	if err := p.ensureDebug(mode); err != nil {
		return CPUStatus{}, err
	}
	if err := p.purgeRx(); err != nil {
		return CPUStatus{}, err
	}
	if err := p.writeBytes([]byte{'K', mode}, 15*time.Millisecond); err != nil {
		return CPUStatus{}, err
	}
	_, frame, err := p.readUntilFrame(2*time.Second, extractStatusFrame)
	if err != nil {
		return CPUStatus{}, err
	}
	return DecodeStatus(frame)
}

func (p *serialDevice) StepCycle(mode byte) (CPUStatus, int, error) {
	first, err := p.StepClock(mode)
	if err != nil {
		return CPUStatus{}, 0, err
	}
	if first.IsHalted() {
		return first, 1, nil
	}
	cur := first
	for steps := 2; steps <= 8; steps++ {
		next, err := p.StepClock(mode)
		if err != nil {
			return cur, steps - 1, err
		}
		if next.IsHalted() || next.Phase == 0 || next.Phase <= cur.Phase || next.Micro != first.Micro {
			return next, steps, nil
		}
		cur = next
	}
	return cur, 8, nil
}

func (p *serialDevice) StepInst(mode byte) (CPUStatus, int, error) {
	first, err := p.StepClock(mode)
	if err != nil {
		return CPUStatus{}, 0, err
	}
	if first.IsHalted() {
		return first, 1, nil
	}
	startPC := first.PC
	cur := first
	for steps := 2; steps <= 64; steps++ {
		next, err := p.StepClock(mode)
		if err != nil {
			return cur, steps - 1, err
		}
		if next.IsHalted() {
			return next, steps, nil
		}
		// Stop once PC has advanced and we reach the fetch microinstruction (low 16 bits 6D43 or 0001)
		low16 := next.Micro & 0xFFFF
		if next.PC != startPC && (low16 == 0x6D43 || low16 == 0x0001) {
			return next, steps, nil
		}
		cur = next
	}
	return cur, 64, nil
}

func (p *serialDevice) StartRun(mode byte) (CPUStatus, error) {
	p.inDebug = false
	if err := p.ensureDebug(mode); err != nil {
		return CPUStatus{}, err
	}
	if err := p.purgeRx(); err != nil {
		return CPUStatus{}, err
	}
	if err := p.writeBytes([]byte{'M', mode}, 15*time.Millisecond); err != nil {
		return CPUStatus{}, err
	}
	_, frame, err := p.readUntilFrame(2*time.Second, extractStatusFrame)
	if err != nil {
		return CPUStatus{}, fmt.Errorf("M %02X status: %w", mode, err)
	}
	st, err := DecodeStatus(frame)
	if err != nil {
		return CPUStatus{}, err
	}
	if err := p.writeBytes([]byte{'Y'}, 15*time.Millisecond); err != nil {
		return st, err
	}
	return st, nil
}

func (p *serialDevice) StopRun() (CPUStatus, error) {
	if err := p.purgeRx(); err != nil {
		return CPUStatus{}, err
	}
	if err := p.writeBytes([]byte{'N'}, 15*time.Millisecond); err != nil {
		return CPUStatus{}, err
	}
	_, frame, err := p.readUntilFrame(2*time.Second, extractStatusFrame)
	if err != nil {
		return CPUStatus{}, fmt.Errorf("stop status: %w", err)
	}
	return DecodeStatus(frame)
}
