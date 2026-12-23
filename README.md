# OpenCMA

面向唐都 TD-CMA 复杂模型机实验箱（`57600 8E1`，RTS/DTR）的现代化开源上位机替代工具（`opencma.exe`），集成了 CLI、交互式 TUI 调试器与 C 子集编译器，单文件零运行时依赖。

- 串口协议、35 字节状态帧与微体系结构说明见 [PROTOCOL.md](PROTOCOL.md)
- 内置 C 子集编译器语法与 256 字节内存布局见 [docs/C-SUBSET.md](docs/C-SUBSET.md)
- 已通过真机验证的 `.c` / `.txt` 示例见 `examples/`

## 核心特性

- **零依赖单文件**：纯 Go（`CGO_ENABLED=0`）直接调用 Win32 串口 API，自动扫描系统串口并优先识别 USB 转串口设备。
- **交互式 TUI 调试器（默认模式）**：支持鼠标点击与滚轮，一屏整合寄存器面板、16×16 主存 Hex、64×24 位控存、单步历史回放、实时装载进度条与运行秒表。
- **内置 C 子集编译器与源码级真机调试（`cc/`）**：直接装载或拖入 `.c` 文件即可自动编译、检查 256 字节空间并校验烧录；支持按硬件 `PC` 实时高亮 C 源码行、监控变量 RAM 值、按 `V` 拉起外部编辑器（`$EDITOR`/`nvim`/`vim`/`notepad`）保存即自动重编装载，以及按 `F` 离线仿真预览。
- **完整非交互 CLI**：覆盖串口探测、单拍/单周期/单指令步进、主存/控存读写、在线改字节、导出 `$P`/`$M`、装载校验、连续运行以及离线 C 编译/仿真。

## 编译构建

```sh
go test ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o opencma.exe .
```

## 使用方法

运行前请先关闭 `CMA.exe`、`CommMonitor.exe` 等占用串口的程序。`-port` 默认为 `auto`。

### 交互式 TUI

```powershell
.\opencma.exe
```

- **工具栏 / 快捷键**：`S` 单拍、`C` 单周期、`N` 单指令、`R` 连续运行、`X` 停止并刷新内存、`M` 刷新主存与控存、`E` 在线改字节/微指令、`L` 装载 `.c` 或 `.txt`（支持拖入文件与行内补全）、`D` 导出 `$P`/`$M`、`[` / `]` 回放历史步、`Q` 退出。
- **`3 源码` 页**：装载 `.c` 后自动切入；`V` 外调编辑器改完自动重编装载，`F` 离线仿真预览 `OUT`。

### 命令行 CLI

```powershell
# 串口扫描与状态读取
.\opencma.exe -command ports
.\opencma.exe -command probe
.\opencma.exe -command status

# 单步调试与主存/控存读写
.\opencma.exe -command step
.\opencma.exe -command step-cycle
.\opencma.exe -command step-inst
.\opencma.exe -command read-main [-all]
.\opencma.exe -command read-micro [-all]
.\opencma.exe -command dump -output .\backup.txt
.\opencma.exe -command poke-main -addr F4 -value 05 -execute
.\opencma.exe -command poke-micro -addr 00 -value 000001 -execute

# 装载 .txt 或自动编译装载 .c，并逐地址读回校验
.\opencma.exe -command load -experiment .\examples\hamming_12_8.c -execute [-ext-micro]

# 离线 C 编译与指令级仿真（无需连接实验箱）
.\opencma.exe -command compile -experiment .\examples\sum.c -output .\sum.txt [-ext-micro]
.\opencma.exe -command sim -experiment .\examples\sum.c -in 0x07 [-ext-micro]

# 连续运行前需先按下实验箱物理 CLR 按钮
.\opencma.exe -command run -execute -assume-clr -duration-seconds 120
.\opencma.exe -command stop
```

## 免责声明与许可证

- 本项目为独立开源实现，与西安唐都科教仪器公司无任何官方关联，仓库中不包含任何原厂二进制、固件或受版权保护的资源。
- 本项目采用 [MITNC-1.0](LICENSE)（MIT + NO CLAUDE License）。
