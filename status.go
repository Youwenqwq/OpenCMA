package main

import (
	"encoding/hex"
	"fmt"
	"strings"
)

const statusFrameLength = 35

// CPUStatus holds the verified register and bus fields decoded from a 35-byte
// TD-CMA complex-machine status frame (20 21 <32 payload bytes> 20).
type CPUStatus struct {
	Mode  byte
	Phase byte
	AR    byte
	MEM   byte
	Micro uint32 // 24-bit microinstruction (d0<<16 | d1<<8 | d2)
	OUT   byte
	IN    byte
	IR    byte
	PC    byte
	R0    byte
	R1    byte
	R2    byte
	R3    byte
	ALU   byte
	A     byte
	B     byte
	Raw   []byte
}

// IsHalted reports whether the CPU is sitting in the HLT (50H) micro-loop.
func (s CPUStatus) IsHalted() bool {
	return s.IR == 0x50 && s.Micro == 0x000035
}

// RawHex returns the uppercase hex string of the 35-byte raw frame.
func (s CPUStatus) RawHex() string {
	return strings.ToUpper(hex.EncodeToString(s.Raw))
}

func validateStatusFrame(data []byte) error {
	if len(data) != statusFrameLength || data[0] != 0x20 || data[1] != 0x21 || data[statusFrameLength-1] != 0x20 {
		return fmt.Errorf("invalid status frame length or marker: %d", len(data))
	}
	return nil
}

func extractStatusFrame(data []byte) ([]byte, error) {
	for start := 0; start+statusFrameLength <= len(data); start++ {
		candidate := data[start : start+statusFrameLength]
		if validateStatusFrame(candidate) == nil {
			return append([]byte(nil), candidate...), nil
		}
	}
	return nil, fmt.Errorf("status frame not found in %d bytes", len(data))
}

// DecodeStatus decodes a validated 35-byte status frame into CPUStatus.
func DecodeStatus(frame []byte) (CPUStatus, error) {
	if err := validateStatusFrame(frame); err != nil {
		return CPUStatus{}, err
	}
	return CPUStatus{
		Mode:  frame[2],
		Phase: frame[3],
		AR:    frame[7],
		MEM:   frame[8],
		Micro: uint32(frame[11])<<16 | uint32(frame[10])<<8 | uint32(frame[9]),
		OUT:   frame[17],
		IN:    frame[18],
		IR:    frame[19],
		PC:    frame[20],
		R3:    frame[21],
		R2:    frame[22],
		R1:    frame[23],
		R0:    frame[24],
		ALU:   frame[25],
		B:     frame[26],
		A:     frame[27],
		Raw:   append([]byte(nil), frame...),
	}, nil
}

// DisasmIR returns the TD-CMA complex-machine instruction mnemonic for an opcode byte.
func DisasmIR(ir byte) string {
	op := (ir >> 4) & 0x0F
	rs := (ir >> 2) & 0x03
	rd := ir & 0x03
	modes := [4]string{"DIR", "IND", "IDX", "REL"}
	switch op {
	case 0x0:
		return fmt.Sprintf("ADD R%d, R%d", rd, rs)
	case 0x1:
		return fmt.Sprintf("AND R%d, R%d", rd, rs)
	case 0x2:
		return fmt.Sprintf("IN R%d, port", rd)
	case 0x3:
		return fmt.Sprintf("OUT port, R%d", rs)
	case 0x4:
		return fmt.Sprintf("MOV R%d, R%d", rd, rs)
	case 0x5:
		return "HLT"
	case 0x6:
		return fmt.Sprintf("LDI R%d, imm", rd)
	case 0x7:
		return fmt.Sprintf("INC R%d", rd)
	case 0x8:
		return fmt.Sprintf("SUB R%d, R%d", rd, rs)
	case 0x9:
		return fmt.Sprintf("OR R%d, R%d", rd, rs)
	case 0xA:
		return fmt.Sprintf("RR R%d, R%d", rd, rs)
	case 0xC:
		return fmt.Sprintf("LAD %s R%d", modes[rs], rd)
	case 0xD:
		return fmt.Sprintf("STA %s R%d", modes[rs], rd)
	case 0xE:
		return fmt.Sprintf("JMP %s", modes[rs])
	case 0xF:
		return fmt.Sprintf("BZC %s", modes[rs])
	default:
		return fmt.Sprintf("OP_%02X", ir)
	}
}

func validateMainFrame(data []byte) error {
	if len(data) != 514 || data[0] != 0x20 || data[513] != 0x20 {
		return fmt.Errorf("invalid main frame length or marker: %d", len(data))
	}
	for i, address := 0, 0xFF; i < 256; i, address = i+1, address-1 {
		if int(data[1+i*2]) != address {
			return fmt.Errorf("invalid main address at %d", i)
		}
	}
	return nil
}

func validateMicroFrame(data []byte) error {
	if len(data) != 258 || data[0] != 0x20 || data[257] != 0x20 {
		return fmt.Errorf("invalid micro frame length or marker: %d", len(data))
	}
	for i, address := 0, 0x3F; i < 64; i, address = i+1, address-1 {
		if int(data[1+i*4]) != address {
			return fmt.Errorf("invalid micro address at %d", i)
		}
	}
	return nil
}

func extractMainFrame(data []byte) ([]byte, error) {
	for start := 0; start+514 <= len(data); start++ {
		candidate := data[start : start+514]
		if validateMainFrame(candidate) == nil {
			return candidate, nil
		}
	}
	return nil, fmt.Errorf("main frame not found in %d bytes", len(data))
}

func extractMicroFrame(data []byte) ([]byte, error) {
	for start := 0; start+258 <= len(data); start++ {
		candidate := data[start : start+258]
		if validateMicroFrame(candidate) == nil {
			return candidate, nil
		}
	}
	return nil, fmt.Errorf("micro frame not found in %d bytes", len(data))
}
