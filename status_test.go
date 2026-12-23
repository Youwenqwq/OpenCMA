package main

import (
	"encoding/hex"
	"testing"
)

func TestExtractStatusFrameWithAsyncBytes(t *testing.T) {
	frame := make([]byte, statusFrameLength)
	frame[0] = 0x20
	frame[1] = 0x21
	frame[len(frame)-1] = 0x20
	for i := 2; i < len(frame)-1; i++ {
		frame[i] = byte(i)
	}
	stream := append([]byte{0x00, 0xFF}, frame...)
	stream = append(stream, 0x01)

	got, err := extractStatusFrame(stream)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(frame) {
		t.Fatalf("frame = % X, want % X", got, frame)
	}
}

func TestExtractStatusFrameRejectsMissingFrame(t *testing.T) {
	if _, err := extractStatusFrame([]byte{0x20, 0x01, 0x20}); err == nil {
		t.Fatal("extractStatusFrame accepted a short stream")
	}
}

func TestDecodeStatusHaltedHammingFrame(t *testing.T) {
	// Real COM9 capture from halted Hamming-12-8 acceptance run.
	raw, err := hex.DecodeString("20210007AA00C45050350000F5FF1410070303505100090003F800F80001000077F820")
	if err != nil {
		t.Fatal(err)
	}
	st, err := DecodeStatus(raw)
	if err != nil {
		t.Fatal(err)
	}
	if st.PC != 0x51 || st.AR != 0x50 || st.IR != 0x50 || st.MEM != 0x50 {
		t.Fatalf("unexpected PC/AR/IR/MEM: %02X %02X %02X %02X", st.PC, st.AR, st.IR, st.MEM)
	}
	if st.R0 != 0x03 || st.R1 != 0x00 || st.R2 != 0x09 || st.R3 != 0x00 {
		t.Fatalf("unexpected R0-R3: %02X %02X %02X %02X", st.R0, st.R1, st.R2, st.R3)
	}
	if st.IN != 0x03 || st.OUT != 0x03 || st.Micro != 0x000035 || !st.IsHalted() {
		t.Fatalf("unexpected IN/OUT/Micro/Halted: %02X %02X %06X %v", st.IN, st.OUT, st.Micro, st.IsHalted())
	}
	if got := DisasmIR(0xAD); got != "RR R1, R3" {
		t.Fatalf("DisasmIR(0xAD) = %q, want RR R1, R3", got)
	}
}
