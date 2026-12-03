package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/pterm/pterm"
	"golang.org/x/term"

	"lan-copy/internal/desktop"
)

// Options configures one CLI invocation.
type Options struct {
	Version string
	Stdout  io.Writer
	Stderr  io.Writer
	Getenv  func(string) string
	Exec    func() (string, error)
	Cwd     func() (string, error)
}

// Run handles a CLI command. It returns handled=false when the arguments are
// legacy server flags and the normal startup path should continue.
func Run(args []string, opts Options) (handled bool, code int) {
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Exec == nil {
		opts.Exec = os.Executable
	}
	if opts.Cwd == nil {
		opts.Cwd = os.Getwd
	}
	args, noColor := stripNoColor(args)
	configureColor(opts.Stdout, opts.Getenv, noColor)
	if len(args) == 0 {
		return false, 0
	}
	switch args[0] {
	case "-h", "--help":
		printRootHelp(opts.Stdout, opts.Version)
		return true, 0
	case "-v", "--version":
		if len(args) != 1 {
			return true, fail(opts, "version 命令不接受其他参数")
		}
		printVersion(opts, opts.Version)
		return true, 0
	case "version":
		if len(args) != 1 {
			return true, fail(opts, "version 命令不接受其他参数")
		}
		printVersion(opts, opts.Version)
		return true, 0
	case "help":
		return true, handleHelp(args[1:], opts.Stdout, opts.Stderr, opts.Version)
	case "start":
		return true, handleStart(args[1:], opts)
	case "stop":
		return true, handleStop(args[1:], opts)
	case "restart":
		return true, handleRestart(args[1:], opts)
	}
	if strings.HasPrefix(args[0], "-") {
		return false, 0
	}
	return true, fail(opts, fmt.Sprintf("未知命令 %q，请运行 lancopy help 查看用法", args[0]))
}

func stripNoColor(args []string) ([]string, bool) {
	out := make([]string, 0, len(args))
	noColor := false
	for _, arg := range args {
		if arg == "--no-color" {
			noColor = true
			continue
		}
		out = append(out, arg)
	}
	return out, noColor
}

func configureColor(w io.Writer, getenv func(string) string, noColor bool) {
	pterm.SetDefaultOutput(w)
	if noColor || getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" || !isTerminal(w) {
		pterm.DisableColor()
		return
	}
	pterm.EnableColor()
}

func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

func fail(opts Options, message string) int {
	fmt.Fprintln(opts.Stderr, pterm.Red("✖ ")+message)
	return 1
}

func usage(opts Options, message string) int {
	fmt.Fprintln(opts.Stderr, pterm.Red("✖ ")+message)
	fmt.Fprintln(opts.Stderr, "运行 lancopy help 查看用法。")
	return 2
}

func printVersion(opts Options, version string) {
	if version == "" {
		version = "dev"
	}
	if !isTerminal(opts.Stdout) || opts.Getenv("NO_COLOR") != "" || opts.Getenv("TERM") == "dumb" {
		fmt.Fprintln(opts.Stdout, version)
		return
	}
	pterm.DefaultHeader.WithFullWidth().Println("Lan Copy " + version)
	_ = pterm.DefaultTable.WithWriter(opts.Stdout).WithData([][]string{
		{"版本", version},
		{"平台", runtime.GOOS + "/" + runtime.GOARCH},
		{"Go", runtime.Version()},
	}).Render()
}

func handleHelp(args []string, stdout, stderr io.Writer, version string) int {
	if len(args) == 0 {
		printRootHelp(stdout, version)
		return 0
	}
	if len(args) > 1 {
		fmt.Fprintln(stderr, pterm.Red("✖ ")+"help 只接受一个命令名")
		return 2
	}
	switch args[0] {
	case "start":
		printStartHelp(stdout)
	case "stop":
		printStopHelp(stdout)
	case "restart":
		printRestartHelp(stdout)
	case "version", "-v", "--version":
		fmt.Fprintln(stdout, "用法: lancopy version | lancopy -v | lancopy --version")
	case "flags", "advanced":
		printAdvancedFlags(stdout)
	default:
		fmt.Fprintln(stderr, pterm.Red("✖ ")+fmt.Sprintf("未知帮助主题 %q", args[0]))
		return 2
	}
	return 0
}

func handleStart(args []string, opts Options) int {
	if hasHelp(args) {
		printStartHelp(opts.Stdout)
		return 0
	}
	listen, err := scanListen(args)
	if err != nil {
		return usage(opts, err.Error())
	}
	client, err := newInstanceClient(listen)
	if err != nil {
		return usage(opts, err.Error())
	}
	defer client.close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	found, _ := client.probe(ctx)
	cancel()
	if found {
		fmt.Fprintln(opts.Stdout, pterm.Green("✔ ")+"Lan Copy 已在运行")
		fmt.Fprintln(opts.Stdout, pterm.Cyan("→ "+localhostURL(client.base)))
		return 0
	}
	executable, err := opts.Exec()
	if err != nil {
		return fail(opts, "无法定位当前程序: "+err.Error())
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return fail(opts, "无法定位当前程序: "+err.Error())
	}
	cwd, err := opts.Cwd()
	if err != nil {
		return fail(opts, "无法读取当前工作目录: "+err.Error())
	}
	logPath, err := desktop.LaunchLogPath()
	if err != nil {
		return fail(opts, err.Error())
	}
	lines, err := desktop.LaunchDetached(desktop.LaunchSpec{
		Executable: executable,
		Args:       desktop.BackgroundArgs(args),
		Dir:        cwd,
		LogPath:    logPath,
		HealthURL:  client.base,
	})
	if err != nil {
		return fail(opts, err.Error())
	}
	fmt.Fprintln(opts.Stdout, pterm.Green("✔ ")+"Lan Copy 已启动")
	for _, line := range lines {
		fmt.Fprintln(opts.Stdout, "  "+line)
	}
	if len(lines) == 0 {
		fmt.Fprintln(opts.Stdout, "  "+pterm.Cyan("访问 "+localhostURL(client.base)))
	}
	fmt.Fprintln(opts.Stdout, "  "+pterm.Gray("日志 "+logPath))
	return 0
}

func handleStop(args []string, opts Options) int {
	if hasHelp(args) {
		printStopHelp(opts.Stdout)
		return 0
	}
	fs, listen, force, timeout, ok := parseControlFlags("stop", args, opts)
	if !ok {
		return 2
	}
	_ = fs
	client, err := newInstanceClient(listen)
	if err != nil {
		return usage(opts, err.Error())
	}
	defer client.close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	found, _ := client.probe(ctx)
	if !found {
		fmt.Fprintln(opts.Stdout, pterm.Yellow("! ")+"Lan Copy 未运行")
		return 0
	}
	counts, err := client.shutdown(ctx, force)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.requiresConfirmation {
			fmt.Fprintln(opts.Stderr, pterm.Red("✖ ")+apiErr.message)
			fmt.Fprintf(opts.Stderr, "  在途上传 %d 个、下载 %d 个；确认后使用 lancopy stop --force。\n", apiErr.counts.Uploads, apiErr.counts.Downloads)
			return 1
		}
		return fail(opts, friendlyRequestError(err, "stop"))
	}
	if counts.Uploads > 0 || counts.Downloads > 0 {
		fmt.Fprintf(opts.Stdout, "%s 正在停止（上传 %d 个、下载 %d 个）\n", pterm.Yellow("…"), counts.Uploads, counts.Downloads)
	}
	if err := waitUntilStopped(ctx, client); err != nil {
		return fail(opts, err.Error())
	}
	fmt.Fprintln(opts.Stdout, pterm.Green("✔ ")+"Lan Copy 已停止")
	return 0
}

func handleRestart(args []string, opts Options) int {
	if hasHelp(args) {
		printRestartHelp(opts.Stdout)
		return 0
	}
	_, listen, force, timeout, ok := parseControlFlags("restart", args, opts)
	if !ok {
		return 2
	}
	client, err := newInstanceClient(listen)
	if err != nil {
		return usage(opts, err.Error())
	}
	defer client.close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	found, _ := client.probe(ctx)
	if !found {
		return fail(opts, "Lan Copy 未运行；请使用 lancopy start 启动")
	}
	token, err := newToken()
	if err != nil {
		return fail(opts, "无法生成重启标识: "+err.Error())
	}
	counts, err := client.restart(ctx, token, force)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.requiresConfirmation {
			fmt.Fprintln(opts.Stderr, pterm.Red("✖ ")+apiErr.message)
			fmt.Fprintf(opts.Stderr, "  在途上传 %d 个、下载 %d 个；确认后使用 lancopy restart --force。\n", apiErr.counts.Uploads, apiErr.counts.Downloads)
			return 1
		}
		return fail(opts, friendlyRequestError(err, "restart"))
	}
	_ = counts
	fmt.Fprintln(opts.Stdout, pterm.Yellow("…")+" 正在重启 Lan Copy")
	info, err := waitUntilRestarted(ctx, client, token)
	if err != nil {
		return fail(opts, err.Error())
	}
	fmt.Fprintln(opts.Stdout, pterm.Green("✔ ")+"Lan Copy 已重启")
	fmt.Fprintln(opts.Stdout, "  "+pterm.Cyan("版本 "+info.Version+" · "+info.OS+"/"+info.Arch))
	fmt.Fprintln(opts.Stdout, "  "+pterm.Cyan("访问 "+localhostURL(client.base)))
	return 0
}

func parseControlFlags(command string, args []string, opts Options) (*flag.FlagSet, string, bool, time.Duration, bool) {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listen := fs.String("listen", ":8080", "监听地址")
	force := fs.Bool("force", false, "传输进行中时强制操作")
	timeout := fs.Duration("timeout", 30*time.Second, "等待超时")
	fs.Usage = func() {}
	err := fs.Parse(args)
	if err != nil {
		fmt.Fprintln(opts.Stderr, pterm.Red("✖ ")+err.Error())
		fs.SetOutput(opts.Stderr)
		fs.PrintDefaults()
		return fs, "", false, 0, false
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(opts.Stderr, pterm.Red("✖ ")+fmt.Sprintf("%s 不接受位置参数 %q", command, fs.Arg(0)))
		return fs, "", false, 0, false
	}
	if *timeout <= 0 {
		fmt.Fprintln(opts.Stderr, pterm.Red("✖ ")+"timeout 必须大于 0")
		return fs, "", false, 0, false
	}
	return fs, *listen, *force, *timeout, true
}

func hasHelp(args []string) bool {
	return slices.Contains(args, "-h") || slices.Contains(args, "--help")
}

func scanListen(args []string) (string, error) {
	listen := ":8080"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-listen" || arg == "--listen":
			if i+1 >= len(args) {
				return "", errors.New("-listen 缺少地址")
			}
			listen = args[i+1]
			i++
		case strings.HasPrefix(arg, "-listen="):
			listen = strings.TrimPrefix(arg, "-listen=")
		case strings.HasPrefix(arg, "--listen="):
			listen = strings.TrimPrefix(arg, "--listen=")
		}
	}
	if _, err := instanceURL(listen); err != nil {
		return "", err
	}
	return listen, nil
}

func newToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func friendlyRequestError(err error, action string) string {
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		switch apiErr.status {
		case http.StatusNotFound, http.StatusMethodNotAllowed:
			if action == "restart" {
				return "当前运行的 Lan Copy 不支持命令重启；请停止后重新启动程序"
			}
		case http.StatusForbidden:
			return "仅运行 Lan Copy 的电脑可以执行该操作"
		}
		return apiErr.message
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "操作超时，请检查运行日志"
	}
	return err.Error()
}

func localhostURL(base string) string {
	return base
}
