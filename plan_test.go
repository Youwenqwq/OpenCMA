package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func writePlanFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "experiment.txt")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParsePlanBuildsWireRecordsAndHash(t *testing.T) {
	content := "; comment\r\n$P 0A FF\r\n$M 3F 010203\r\n"
	path := writePlanFile(t, content)

	records, hash, err := parsePlan(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2", len(records))
	}
	if got, want := records[0].wire, []byte{'F', 0x0A, 0xFF}; string(got) != string(want) {
		t.Fatalf("main wire = % X, want % X", got, want)
	}
	if got, want := records[1].wire, []byte{'H', 0x3F, 0x01, 0x02, 0x03}; string(got) != string(want) {
		t.Fatalf("micro wire = % X, want % X", got, want)
	}
	sum := sha256.Sum256([]byte(content))
	if hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash = %s, want %x", hash, sum)
	}
}

func TestParsePlanRejectsDuplicateAddressByKind(t *testing.T) {
	path := writePlanFile(t, "$P 0A FF\n$P 0A 00\n")
	if _, _, err := parsePlan(path); err == nil {
		t.Fatal("parsePlan accepted duplicate main-memory address")
	}
}

func TestParsePlanRejectsInvalidMicroprogramWidth(t *testing.T) {
	path := writePlanFile(t, "$M 0A 0102\n")
	if _, _, err := parsePlan(path); err == nil {
		t.Fatal("parsePlan accepted short microprogram data")
	}
}
