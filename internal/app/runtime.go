package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"lan-copy/internal/backup"
	"lan-copy/internal/cli"
	"lan-copy/internal/deploytoken"
	"lan-copy/internal/desktop"
	"lan-copy/internal/httpserver"
	"lan-copy/internal/plugin"
	"lan-copy/internal/printing"
	"lan-copy/internal/processstats"
	"lan-copy/internal/tablestore"
	"lan-copy/internal/updater"
)

func Run(webFiles fs.FS, version, updatePublicKey string) {
	backgroundChild := desktop.IsBackgroundChild()
	if len(os.Args) == 2 && os.Args[1] == "--internal-autostart" {
		desktop.HideStartupConsole()
		args, err := desktop.StartupLaunchArgs()
		if err != nil {
			log.Fatal(err)
		}
		os.Args = append(os.Args[:1], args...)
	}
	if len(os.Args) == 3 && os.Args[1] == "--internal-updater" {
		if err := updater.RunHelper(os.Args[2]); err != nil {
			log.Print(err)
			os.Exit(1)
		}
		return
	}
	desktop.SetupConsole()
	if handled, code := cli.Run(os.Args[1:], cli.Options{Version: version}); handled {
		if code != 0 {
			os.Exit(code)
		}
		return
	}
	airDev := flag.Bool("air-dev", false, "Air 开发模式：首页显示前端调试启动提示")
	listen := flag.String("listen", ":8080", "监听地址")
	dir := flag.String("dir", DefaultStorageName(desktop.SystemLanguage()), "文件存储目录")
	maxGB := flag.Int64("max-gb", 10, "单次上传总大小上限（GiB）")
	pluginNetworkMode := flag.String("plugin-network-mode", "loopback", "插件网络模式（loopback 或 container）")
	pluginNetwork := flag.String("plugin-network", "plugin-network", "插件专用 Docker 网络名称")
	pluginAPIURL := flag.String("plugin-api-url", "", "注入插件的 Lan Copy API 地址（留空自动推断）")
	autostart := flag.Bool("autostart", false, "登录后静默启动（供系统启动项使用）")
	workingDir := flag.String("working-dir", "", "启动工作目录（供系统启动项使用）")
	flag.Usage = func() { cli.PrintUsage(os.Stderr, version) }
	flag.Parse()
	if *autostart {
		desktop.HideStartupConsole()
	}
	if *workingDir != "" {
		if err := os.Chdir(*workingDir); err != nil {
			log.Fatal(err)
		}
	}

	explicitFlags := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { explicitFlags[f.Name] = true })
	customDir := explicitFlags["dir"]
	// A bare `lancopy` on macOS moves itself to the background before the
	// listener is acquired. Explicit flags and the lan-copy binary stay in the
	// foreground, and other platforms never take this branch.
	if !backgroundChild && desktop.ShouldStartBackground() {
		if address, found := runningInstanceAddress(*listen); found {
			fmt.Printf("Lan Copy 已在运行: %s\n", address)
			return
		}
		if err := desktop.StartBackground(); err != nil {
			log.Fatal(err)
		}
		return
	}
	desktop.SetupConsole()
	// Acquire the listener before moving any legacy storage. A second launch must
	// never rename a directory that an already-running instance is using.
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		if *autostart {
			if found, _ := OpenRunningInstance(*listen, func(string) error { return nil }); found {
				return
			}
		} else if desktop.NotifyAlreadyRunning(func() (bool, error) { return OpenRunningInstance(*listen, desktop.OpenBrowser) }) {
			return
		}
		log.Fatal(err)
	}
	listenAddress := listener.Addr().String()
	if !customDir {
		if err := MigrateDefaultStorage(*dir); err != nil {
			log.Fatal(err)
		}
	}
	components, err := PrepareWithMax(*dir, *maxGB)
	if err != nil {
		log.Fatal(err)
	}
	webRoot, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatal(err)
	}
	updateService := updater.Configure(listener.Addr().String(), *dir)
	updateService.CleanupHistory()
	printService, err := printing.New(components.DataDir)
	if err != nil {
		log.Fatal(err)
	}
	deployAuth, err := deploytoken.New(components.DataDir, os.Getenv("LAN_COPY_DEPLOY_TOKEN"))
	if err != nil {
		log.Fatal("无法读取自动部署令牌: ", err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	pluginSettings := plugin.DefaultSettings()
	savedPluginSettings, savedPluginSettingsFound, err := plugin.LoadSettings(components.DataDir)
	if err != nil {
		log.Fatalf("加载插件网络设置失败: %v", err)
	}
	if savedPluginSettingsFound {
		pluginSettings = savedPluginSettings
	} else {
		if explicitFlags["plugin-network-mode"] {
			pluginSettings.NetworkMode = *pluginNetworkMode
		}
		if explicitFlags["plugin-network"] {
			pluginSettings.Network = *pluginNetwork
		}
		if explicitFlags["plugin-api-url"] {
			pluginSettings.APIBaseURL = strings.TrimSpace(*pluginAPIURL)
		}
	}
	pluginManager, err := preparePlugins(components.DataDir, port, pluginSettings.NetworkMode, pluginSettings.Network, pluginSettings.APIBaseURL)
	if err != nil {
		log.Printf("插件管理不可用: %v", err)
	}
	appliedPluginFingerprint := pluginSettings.Fingerprint()
	if savedPluginSettingsFound && savedPluginSettings.AppliedFingerprint != "" {
		appliedPluginFingerprint = savedPluginSettings.AppliedFingerprint
	}
	if pluginManager != nil && savedPluginSettingsFound && savedPluginSettings.AppliedFingerprint != pluginSettings.Fingerprint() {
		if err := pluginManager.MarkAllConfigDirty(); err != nil {
			log.Printf("标记插件重建失败: %v", err)
		} else {
			appliedPluginFingerprint = pluginSettings.Fingerprint()
			if err := plugin.SaveSettings(components.DataDir, pluginSettings.WithAppliedFingerprint(appliedPluginFingerprint)); err != nil {
				log.Printf("保存插件网络设置状态失败: %v", err)
			}
		}
	}
	tables := tablestore.New(components.Files)
	if err := tables.LoadMarks(components.DataDir); err != nil {
		log.Fatalf("加载表格标记失败: %v", err)
	}
	backups, err := backup.New(components.Files, components.UploadResources, components.DataDir)
	if err != nil {
		log.Fatalf("加载备份设置失败: %v", err)
	}
	defer backups.Close()
	service := httpserver.New(httpserver.Config{
		Backup: backups,
		Dir:    components.Dir, DataDir: components.DataDir,
		Files: components.Files, Tables: tables, Texts: components.Texts,
		UploadResources: components.UploadResources, UploadPreflight: components.UploadPreflight,
		Releases: components.Releases, Web: webRoot, AirDev: *airDev,
		Version: version, UpdatePublicKey: updatePublicKey, MaxUpload: *maxGB << 30,
		DeployAuth:            deployAuth,
		Updater:               updateService,
		Printing:              printService,
		Plugins:               pluginManager,
		PluginSettings:        pluginSettings,
		PluginSettingsApplied: appliedPluginFingerprint,
		System:                processstats.New(),
		Autostart:             desktop.ConfigureAutostart(listener.Addr().String(), *dir),
	})
	ready := desktop.ReadyWriter()
	for _, line := range startupSummary(*dir, port) {
		log.Print(line)
		if ready != nil {
			if _, err := fmt.Fprintln(ready, line); err != nil {
				ready.Close()
				ready = nil
			}
		}
	}
	browserHint := fmt.Sprintf("请在浏览器打开 http://localhost:%s 查看功能。", port)
	fmt.Printf("\n%s\n", browserHint)
	if ready != nil {
		_, _ = fmt.Fprintln(ready, browserHint)
		ready.Close()
	}
	httpServer := &http.Server{
		Handler:           service.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	signalContext, stopSignals := signal.NotifyContext(context.Background(), ShutdownSignals()...)
	defer stopSignals()
	serveErrors := make(chan error, 1)
	go func() {
		serveErrors <- httpServer.Serve(listener)
	}()
	backups.Start()
	if pluginManager != nil {
		pluginManager.StartBackground()
	}
	if !*autostart && os.Getenv("LAN_COPY_UPDATE_ID") == "" && os.Getenv("LAN_COPY_RESTART_ID") == "" && desktop.OpenBrowserOnLaunch() {
		if err := desktop.OpenBrowser(fmt.Sprintf("http://localhost:%s", port)); err != nil {
			log.Printf("无法自动打开浏览器，请手动访问 http://localhost:%s（%v）", port, err)
		}
	}
	if !*autostart && os.Getenv("LAN_COPY_UPDATE_ID") == "" && os.Getenv("LAN_COPY_RESTART_ID") == "" {
		go desktop.WaitForAnyKeyToCloseConsole()
	}

	select {
	case err := <-serveErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
		return
	case <-signalContext.Done():
		service.RequestShutdown("system signal")
	case <-service.ShutdownRequested():
	}
	log.Printf("正在停止 Lan Copy（%s）", service.ShutdownReason())
	shutdownContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownContext); err != nil {
		log.Printf("优雅关闭失败: %v", err)
		uploads, downloads := service.TransferCounts()
		log.Printf("关闭期限到达；强制终止时仍有上传 %d 个、下载 %d 个", uploads, downloads)
		if closeErr := httpServer.Close(); closeErr != nil {
			log.Printf("强制关闭失败: %v", closeErr)
		}
	}
	if err := <-serveErrors; !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	if pluginManager != nil {
		pluginContext, pluginCancel := context.WithTimeout(context.Background(), 15*time.Second)
		pluginManager.Shutdown(pluginContext)
		pluginCancel()
	}
	if token := service.RestartToken(); token != "" {
		if err := restartProcess(token, listenAddress); err != nil {
			log.Fatalf("无法启动重启后的实例: %v", err)
		}
		log.Printf("已启动重启后的实例")
	}
}

// startupSummary holds the lines shown on every launch and mirrored to the
// background parent. Plugin details stay in the log file only.
func startupSummary(dir, port string) []string {
	lines := []string{
		fmt.Sprintf("Lan Copy 已启动，文件保存在 %s", dir),
		fmt.Sprintf("本机访问: http://localhost:%s", port),
	}
	for _, address := range httpserver.LocalURLs(fmt.Sprintf(":%s", port)) {
		lines = append(lines, "局域网访问: "+address)
	}
	return lines
}

// runningInstanceAddress probes the listen address once: a bare background
// launch must not wait two seconds when nothing is listening.
func runningInstanceAddress(listen string) (string, bool) {
	address, err := instanceURL(listen)
	if err != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   300 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	found, _ := probeRunningInstance(ctx, client, address)
	return address, found
}
