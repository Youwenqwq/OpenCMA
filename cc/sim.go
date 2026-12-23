package cc

import "fmt"

type SimOutput struct {
	Port  byte
	Value byte
}

type SimResult struct {
	Mem   [256]byte
	Outs  []SimOutput
	Steps int
}

// Simulate executes a compiled TD-CMA image with the given IN port byte.
func Simulate(img *CompiledImage, inVal byte, maxSteps int) (SimResult, error) {
	var mem [256]byte
	copy(mem[:], img.Code)
	for addr, val := range img.TableBytes {
		mem[addr] = val
	}
	for addr, val := range img.VarInits {
		mem[addr] = val
	}

	var reg [4]byte
	var pc byte
	fz := false
	fc := false
	var outs []SimOutput

	for steps := 1; steps <= maxSteps; steps++ {
		ir := mem[pc]
		pc++
		op := (ir >> 4) & 0x0F
		rs := (ir >> 2) & 0x03
		rd := ir & 0x03
		switch op {
		case 0x0: // ADD RD, RS
			v := int(reg[rd]) + int(reg[rs])
			fc = v > 0xFF
			reg[rd] = byte(v)
			fz = reg[rd] == 0
		case 0x1: // AND RD, RS
			reg[rd] &= reg[rs]
			fz = reg[rd] == 0
		case 0x2: // IN RD, port
			_ = mem[pc]
			pc++
			reg[rd] = inVal
		case 0x3: // OUT port, RS
			port := mem[pc]
			pc++
			outs = append(outs, SimOutput{Port: port, Value: reg[rs]})
		case 0x4: // MOV RD, RS
			reg[rd] = reg[rs]
		case 0x5: // HLT
			return SimResult{Mem: mem, Outs: outs, Steps: steps}, nil
		case 0x6: // LDI RD, imm
			reg[rd] = mem[pc]
			pc++
		case 0x7: // INC RD
			v := int(reg[rd]) + 1
			fc = v > 0xFF
			reg[rd] = byte(v)
			fz = reg[rd] == 0
		case 0x8: // SUB RD, RS
			v := int(reg[rd]) - int(reg[rs])
			fc = v < 0
			reg[rd] = byte(v)
			fz = reg[rd] == 0
		case 0x9: // OR RD, RS
			reg[rd] |= reg[rs]
			fz = reg[rd] == 0
		case 0xA: // RR RD, RS
			n := reg[rs] & 7
			v := reg[rd]
			reg[rd] = (v >> n) | (v << (8 - n))
			fz = reg[rd] == 0
		case 0xB: // Extended DEC RD (only when ExtMicro)
			if !img.ExtMicro {
				return SimResult{}, fmt.Errorf("opcode 0x%02X (ext DEC) used without --ext-micro", ir)
			}
			v := int(reg[rd]) - 1
			fc = v < 0
			reg[rd] = byte(v)
			fz = reg[rd] == 0
		case 0xC, 0xD, 0xE, 0xF:
			mode := (ir >> 2) & 0x03
			arg := mem[pc]
			pc++
			var ea byte
			switch mode {
			case 0:
				ea = arg
			case 1:
				ea = mem[arg]
			case 2:
				ea = arg + reg[2]
			case 3:
				ea = arg + pc
			}
			switch op {
			case 0xC:
				reg[rd] = mem[ea]
			case 0xD:
				mem[ea] = reg[rd]
			case 0xE:
				pc = ea
			case 0xF:
				if fz || fc {
					pc = ea
				}
			}
		default:
			return SimResult{}, fmt.Errorf("unknown opcode %02X at %02X", ir, pc-1)
		}
	}
	return SimResult{}, fmt.Errorf("simulation did not halt within %d steps", maxSteps)
}
