package cc

import (
	"os"
	"testing"
)

func TestCompileAndSimSumStandardAndExtMicro(t *testing.T) {
	src, err := os.ReadFile("examples/sum.c")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := parse(string(src))
	if err != nil {
		t.Fatal(err)
	}

	for _, ext := range []bool{false, true} {
		img, err := compile(prog, ext)
		if err != nil {
			t.Fatalf("ext=%v compile: %v", ext, err)
		}
		t.Logf("sum.c (ext=%v): code=%dB vars=%dB free=%dB", ext, img.CodeSize, img.VarSize, img.FreeBytes)
		for x := byte(0); x <= 15; x++ {
			res, err := Simulate(img, x, 500)
			if err != nil {
				t.Fatalf("ext=%v x=%d: %v", ext, x, err)
			}
			want := byte(int(x) * (int(x) + 1) / 2)
			if len(res.Outs) != 1 || res.Outs[0].Value != want {
				t.Fatalf("ext=%v x=%d: outs=%+v want %02X", ext, x, res.Outs, want)
			}
		}
	}
}

func TestCompileAndSimHamming128Exhaustive(t *testing.T) {
	src, err := os.ReadFile("examples/hamming_12_8.c")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := parse(string(src))
	if err != nil {
		t.Fatal(err)
	}
	img, err := compile(prog, false)
	if err != nil {
		t.Fatalf("compile hamming_12_8.c: %v", err)
	}
	t.Logf("hamming_12_8.c: code=%dB tables=%dB vars=%dB free=%dB", img.CodeSize, img.TableSize, img.VarSize, img.FreeBytes)

	// Check 03H / ERR_POS=5 checkpoints
	res, err := Simulate(img, 0x03, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if res.Mem[img.Vars["enc_p"]] != 0x06 ||
		res.Mem[img.Vars["corr_d"]] != 0x01 ||
		res.Mem[img.Vars["synd"]] != 0x05 ||
		res.Mem[img.Vars["recov_d"]] != 0x03 {
		t.Fatalf("03H checkpoints failed: enc=%02X corr=%02X synd=%02X recov=%02X",
			res.Mem[img.Vars["enc_p"]], res.Mem[img.Vars["corr_d"]], res.Mem[img.Vars["synd"]], res.Mem[img.Vars["recov_d"]])
	}

	// Exhaustive 256 x 13 = 3328 check
	errAddr := img.Vars["err_pos"]
	for d := 0; d < 256; d++ {
		for e := 0; e <= 12; e++ {
			img.VarInits[errAddr] = byte(e)
			r, err := Simulate(img, byte(d), 5000)
			if err != nil {
				t.Fatalf("d=%02X e=%d: %v", d, e, err)
			}
			if r.Mem[img.Vars["recov_d"]] != byte(d) || r.Mem[img.Vars["synd"]] != byte(e) {
				t.Fatalf("FAIL d=%02X e=%d: synd=%02X recov=%02X", d, e, r.Mem[img.Vars["synd"]], r.Mem[img.Vars["recov_d"]])
			}
		}
	}
}
