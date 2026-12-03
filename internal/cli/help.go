package cli

import (
	"fmt"
	"io"

	"github.com/pterm/pterm"
)

func printRootHelp(w io.Writer, version string) {
	if version == "" {
		version = "dev"
	}
	pterm.DefaultHeader.WithWriter(w).WithFullWidth().Println("Lan Copy " + version)
	fmt.Fprintln(w, "一个文件，整个局域网互传。")
	fmt.Fprintln(w)
	_ = pterm.DefaultTable.WithWriter(w).WithHasHeader().WithData([][]string{
		{"命令", "说明"},
		{"version", "显示版本、平台和 Go 版本"},
		{"start", "后台启动 Lan Copy，并等待服务就绪"},
		{"stop", "停止本机正在运行的 Lan Copy"},
		{"restart", "使用原程序、参数和工作目录重启"},
		{"help", "显示帮助；help flags 查看高级参数"},
	}).Render()
	fmt.Fprintln(w)
	fmt.Fprintln(w, pterm.Bold.Sprint("常用参数"))
	_ = pterm.DefaultTable.WithWriter(w).WithData([][]string{
		{"-listen 地址", "监听地址，默认 :8080"},
		{"-dir 目录", "共享文件目录"},
		{"-h, --help", "显示帮助"},
		{"-v, --version", "显示版本"},
	}).Render()
	fmt.Fprintln(w)
	fmt.Fprintln(w, pterm.Gray("示例: lancopy start -listen :9000 -dir ~/共享"))
	fmt.Fprintln(w, pterm.Gray("停止或重启只操作本机实例；传输进行中默认拒绝，可加 --force。"))
}

func printStartHelp(w io.Writer) {
	fmt.Fprintln(w, pterm.Bold.Sprint("用法: lancopy start [启动参数]"))
	fmt.Fprintln(w, "在后台启动 Lan Copy，等待服务就绪后返回。已在运行时只显示现有地址。")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "常用参数:")
	fmt.Fprintln(w, "  -listen 地址   监听地址，默认 :8080")
	fmt.Fprintln(w, "  -dir 目录      共享文件目录")
	fmt.Fprintln(w, "  -h, --help     显示本帮助")
	fmt.Fprintln(w)
	fmt.Fprintln(w, pterm.Gray("高级参数请运行 lancopy help flags。"))
}

func printStopHelp(w io.Writer) {
	fmt.Fprintln(w, pterm.Bold.Sprint("用法: lancopy stop [-listen 地址] [--force] [--timeout 时长]"))
	fmt.Fprintln(w, "请求本机 Lan Copy 优雅停止；未运行时视为成功。")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  -listen 地址     实例监听地址，默认 :8080")
	fmt.Fprintln(w, "  --force          有文件传输时强制停止")
	fmt.Fprintln(w, "  --timeout 时长   等待停止的时间，默认 30s")
}

func printRestartHelp(w io.Writer) {
	fmt.Fprintln(w, pterm.Bold.Sprint("用法: lancopy restart [-listen 地址] [--force] [--timeout 时长]"))
	fmt.Fprintln(w, "请求本机 Lan Copy 使用原可执行文件、原参数和工作目录重启。")
	fmt.Fprintln(w, "新实例就绪后才返回；未运行时会提示使用 start。")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  -listen 地址     实例监听地址，默认 :8080")
	fmt.Fprintln(w, "  --force          有文件传输时强制重启")
	fmt.Fprintln(w, "  --timeout 时长   等待旧实例停止和新实例就绪的时间，默认 30s")
}

func printAdvancedFlags(w io.Writer) {
	fmt.Fprintln(w, pterm.Bold.Sprint("高级与兼容参数"))
	fmt.Fprintln(w, "这些参数继续解析以兼容旧脚本和旧自启动配置，通常由网页设置代替。")
	fmt.Fprintln(w)
	_ = pterm.DefaultTable.WithWriter(w).WithHasHeader().WithData([][]string{
		{"参数", "说明"},
		{"-max-gb N", "默认单次上传总大小上限，单位 GiB（网页资源配置优先）"},
		{"-plugin-network-mode 模式", "插件网络模式 loopback 或 container"},
		{"-plugin-network 名称", "插件专用容器网络名称"},
		{"-plugin-api-url 地址", "注入插件的 Lan Copy API 地址"},
		{"-autostart", "登录后静默启动（系统启动项使用）"},
		{"-working-dir 目录", "启动工作目录（系统启动项使用）"},
		{"-air-dev", "Air 开发模式提示"},
	}).Render()
	fmt.Fprintln(w)
	fmt.Fprintln(w, pterm.Gray("网页保存的插件和上传设置优先于这些参数。"))
}

// PrintUsage renders the common server usage used by the standard flag parser.
func PrintUsage(w io.Writer, version string) {
	if !isTerminal(w) {
		pterm.DisableColor()
	}
	printRootHelp(w, version)
}
