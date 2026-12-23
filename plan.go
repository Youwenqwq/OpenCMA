package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"opencma/cc"
)

type record struct {
	kind byte
	addr byte
	data []byte
	wire []byte
}

var recordPattern = regexp.MustCompile(`^\s*\$(P|M)\s+([0-9A-Fa-f]{2})\s+([0-9A-Fa-f]+)`)

func parsePlan(path string) ([]record, string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	return parsePlanBytes(raw)
}

func parsePlanBytes(raw []byte) ([]record, string, error) {
	sum := sha256.Sum256(raw)
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	seen := make(map[string]bool)
	var result []record
	for lineNumber, line := range lines {
		match := recordPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		addr64, err := strconv.ParseUint(match[2], 16, 8)
		if err != nil {
			return nil, "", fmt.Errorf("line %d address: %w", lineNumber+1, err)
		}
		dataText := match[3]
		kind := match[1][0]
		digits := 2
		opcode := byte('F')
		if kind == 'M' {
			digits = 6
			opcode = 'H'
		}
		if len(dataText) != digits {
			return nil, "", fmt.Errorf("line %d invalid %c data length", lineNumber+1, kind)
		}
		key := fmt.Sprintf("%c:%02X", kind, addr64)
		if seen[key] {
			return nil, "", fmt.Errorf("duplicate record %s", key)
		}
		seen[key] = true
		data := make([]byte, len(dataText)/2)
		for i := range data {
			value, err := strconv.ParseUint(dataText[i*2:i*2+2], 16, 8)
			if err != nil {
				return nil, "", fmt.Errorf("line %d data: %w", lineNumber+1, err)
			}
			data[i] = byte(value)
		}
		wire := append([]byte{opcode, byte(addr64)}, data...)
		result = append(result, record{kind: kind, addr: byte(addr64), data: data, wire: wire})
	}
	if len(result) == 0 {
		return nil, "", errors.New("no $P/$M records found")
	}
	return result, hex.EncodeToString(sum[:]), nil
}

// loadExperimentPlan loads either a .txt $P/$M file or compiles a .c file on the fly.
func loadExperimentPlan(path string, extMicro bool) ([]record, string, *cc.CompiledImage, error) {
	if strings.EqualFold(filepath.Ext(path), ".c") {
		img, err := cc.CompileFile(path, extMicro)
		if err != nil {
			return nil, "", nil, fmt.Errorf("compile %s: %w", path, err)
		}
		recs, hash, err := parsePlanBytes([]byte(img.ASMText))
		if err != nil {
			return nil, "", nil, err
		}
		return recs, hash, img, nil
	}
	recs, hash, err := parsePlan(path)
	return recs, hash, nil, err
}
