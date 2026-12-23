//go:build windows

package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"opencma/cc"
)

func printVariables(values [256]byte) {
	fmt.Println("variables: F0-FB")
	for address := byte(0xF0); address <= 0xFB; address++ {
		fmt.Printf("%02X %02X\n", address, values[address])
	}
	fmt.Printf("result_70: %02X\n", values[0x70])
}

func parseHexByteFlag(s string) (byte, error) {
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(s), "0x"), 16, 8)
	return byte(v), err
}

func main() {
	command := flag.String("command", "", "empty=TUI, or: ports, probe, status, step, step-cycle, step-inst, read-main, read-micro, dump, poke-main, poke-micro, load, run, stop, compile, sim, tui")
	experiment := flag.String("experiment", "", "experiment file (.txt or .c)")
	outputPath := flag.String("output", "", "output file path for dump or compile")
	portName := flag.String("port", "auto", "serial port (default auto-detect USB-serial)")
	modeFlag := flag.Int("mode", 6, "experiment mode ID (default 6 = complex model machine)")
	extMicro := flag.Bool("ext-micro", false, "enable 3BH extended DEC RD microinstruction when compiling .c")
	inStr := flag.String("in", "0x03", "IN port byte for offline sim (hex or decimal)")
	editor := flag.String("editor", "auto", "external editor for TUI C source editing (default auto: $EDITOR/nvim/vim/notepad)")
	execute := flag.Bool("execute", false, "allow writes or run in CLI mode")
	assumeCLR := flag.Bool("assume-clr", false, "hardware CLR was pressed")
	duration := flag.Int("duration-seconds", 120, "run duration for CLI run")
	allMem := flag.Bool("all", false, "dump full 00-FF main memory in read-main")
	addrFlag := flag.String("addr", "", "hex address for poke-main / poke-micro")
	valFlag := flag.String("value", "", "hex value (2 digits for poke-main, 6 digits for poke-micro)")
	flag.Parse()

	cmd := strings.ToLower(strings.TrimSpace(*command))
	mode := byte(*modeFlag)

	if cmd == "compile" || cmd == "sim" {
		if strings.TrimSpace(*experiment) == "" {
			fatal(errors.New("-experiment <file.c> is required"))
		}
		img, err := cc.CompileFile(*experiment, *extMicro)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("compiled: code=%dB tables=%dB vars=%dB free=%dB\n",
			img.CodeSize, img.TableSize, img.VarSize, img.FreeBytes)
		if cmd == "compile" {
			if strings.TrimSpace(*outputPath) != "" {
				if err := os.WriteFile(*outputPath, []byte(img.ASMText), 0644); err != nil {
					fatal(err)
				}
				fmt.Printf("wrote: %s\n", *outputPath)
			} else {
				fmt.Print(img.ASMText)
			}
			return
		}
		inVal, err := strconv.ParseUint(strings.TrimSpace(*inStr), 0, 8)
		if err != nil {
			fatal(fmt.Errorf("invalid -in: %w", err))
		}
		res, err := cc.Simulate(img, byte(inVal), 5000)
		if err != nil {
			fatal(err)
		}
		var outParts []string
		for _, o := range res.Outs {
			outParts = append(outParts, fmt.Sprintf("%02X:%02X", o.Port, o.Value))
		}
		fmt.Printf("sim_in: %02X\nsim_steps: %d\nsim_outs: [%s]\n", inVal, res.Steps, strings.Join(outParts, ", "))
		var names []string
		for k := range img.Vars {
			if !strings.HasPrefix(k, "__") {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			addr := img.Vars[name]
			fmt.Printf("  %-14s @%02X = %02X\n", name, addr, res.Mem[addr])
		}
		return
	}

	if cmd == "ports" {
		ports, err := ListSerialPorts()
		if err != nil {
			fatal(err)
		}
		if len(ports) == 0 {
			fmt.Println("no serial ports found")
			return
		}
		for i, p := range ports {
			tag := ""
			if i == 0 {
				tag = " (auto-selected)"
			}
			fmt.Printf("%s\t%s%s\n", p.Name, p.Device, tag)
		}
		return
	}

	resolvedPort := strings.TrimSpace(*portName)
	if resolvedPort == "" || strings.EqualFold(resolvedPort, "auto") {
		detected, _, err := DetectDefaultPort()
		if err != nil && detected == "" {
			fatal(err)
		}
		resolvedPort = detected
	}

	if (cmd == "load" || cmd == "run" || cmd == "poke-main" || cmd == "poke-micro") && !*execute {
		fatal(errors.New("-execute is required"))
	}
	if cmd == "run" && !*assumeCLR {
		fatal(errors.New("-assume-clr is required after pressing hardware CLR"))
	}

	dev, err := openSerial(resolvedPort)
	if err != nil {
		fatal(err)
	}
	defer dev.Close()

	if cmd == "" || cmd == "tui" {
		if err := runTUI(dev, mode, *extMicro, *editor); err != nil {
			fatal(err)
		}
		return
	}

	hello, err := dev.Handshake()
	if err != nil {
		fatal(err)
	}

	fmt.Printf("port: %s\nhandshake: %s\n", resolvedPort, hello)
	switch cmd {
	case "probe":
		return
	case "status":
		st, err := dev.Status(mode)
		if err != nil {
			fatal(err)
		}
		fmt.Println(formatStatusText(st))
	case "step":
		st, err := dev.StepClock(mode)
		if err != nil {
			fatal(err)
		}
		fmt.Println(formatStatusText(st))
	case "step-cycle":
		st, n, err := dev.StepCycle(mode)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("clocks: %d\n%s\n", n, formatStatusText(st))
	case "step-inst":
		st, n, err := dev.StepInst(mode)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("clocks: %d\n%s\n", n, formatStatusText(st))
	case "dump":
		if strings.TrimSpace(*outputPath) == "" {
			fatal(errors.New("-output is required for dump"))
		}
		mem, err := dev.ReadMain()
		if err != nil {
			fatal(err)
		}
		micro, err := dev.ReadMicro()
		if err != nil {
			fatal(err)
		}
		content := FormatDump(mem, micro)
		if err := os.WriteFile(*outputPath, []byte(content), 0644); err != nil {
			fatal(err)
		}
		fmt.Printf("dumped: %s (256 main + 64 micro)\n", *outputPath)
	case "read-main":
		values, err := dev.ReadMain()
		if err != nil {
			fatal(err)
		}
		if *allMem {
			fmt.Print(formatHexDump(values, 0x00, 0xFF))
		} else {
			printVariables(values)
		}
	case "read-micro":
		values, err := dev.ReadMicro()
		if err != nil {
			fatal(err)
		}
		fmt.Printf("micro_addresses: %d\n", len(values))
		if *allMem {
			for i := 0; i < 64; i++ {
				fmt.Printf("%02X: %02X%02X%02X\n", i, values[i][0], values[i][1], values[i][2])
			}
		}
	case "poke-main":
		addr, err := parseHexByteFlag(*addrFlag)
		if err != nil {
			fatal(fmt.Errorf("invalid -addr: %w", err))
		}
		val, err := parseHexByteFlag(*valFlag)
		if err != nil {
			fatal(fmt.Errorf("invalid -value: %w", err))
		}
		if err := dev.PokeMain(addr, val); err != nil {
			fatal(err)
		}
		fmt.Printf("poke_main: %02X=%02X verified\n", addr, val)
	case "poke-micro":
		addr, err := parseHexByteFlag(*addrFlag)
		if err != nil {
			fatal(fmt.Errorf("invalid -addr: %w", err))
		}
		bs, err := hex.DecodeString(strings.TrimSpace(*valFlag))
		if err != nil || len(bs) != 3 {
			fatal(errors.New("-value must be 6 hex digits for poke-micro"))
		}
		if err := dev.PokeMicro(addr, [3]byte{bs[0], bs[1], bs[2]}); err != nil {
			fatal(err)
		}
		fmt.Printf("poke_micro: %02X=%02X%02X%02X verified\n", addr, bs[0], bs[1], bs[2])
	case "load":
		if *experiment == "" {
			fatal(errors.New("-experiment is required"))
		}
		res, err := dev.LoadAndVerify(*experiment, *extMicro)
		if err != nil {
			fatal(err)
		}
		if res.Compiled != nil {
			fmt.Printf("compiled: code=%dB tables=%dB vars=%dB free=%dB\n",
				res.Compiled.CodeSize, res.Compiled.TableSize, res.Compiled.VarSize, res.Compiled.FreeBytes)
		}
		fmt.Printf("sha256: %s\nrecords: %d\nload_verify_main: %d/%d\nload_verify_micro: %d/%d\n",
			res.SHA256, res.Records, res.MainMatched, res.MainExpected, res.MicroMatched, res.MicroExpected)
	case "run":
		startSt, err := dev.StartRun(mode)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("start_status: PC=%02X IR=%02X (%s)\n", startSt.PC, startSt.IR, DisasmIR(startSt.IR))
		time.Sleep(time.Duration(*duration) * time.Second)
		stopSt, err := dev.StopRun()
		if err != nil {
			fatal(err)
		}
		fmt.Println(formatStatusText(stopSt))
		if _, err := dev.Handshake(); err != nil {
			fatal(err)
		}
		values, err := dev.ReadMain()
		if err != nil {
			fatal(err)
		}
		if *allMem {
			fmt.Print(formatHexDump(values, 0x00, 0xFF))
		} else {
			printVariables(values)
		}
	case "stop":
		st, err := dev.StopRun()
		if err != nil {
			fatal(err)
		}
		fmt.Println(formatStatusText(st))
	default:
		fatal(fmt.Errorf("unknown command %q", cmd))
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
