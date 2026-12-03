# 在线与离线更新

两个主页面的分享按钮左侧都有设置齿轮，弹窗包含“关于”和“更新”。拖入一个发布包即开始上传、校验、替换和重启；也可以点击上传区域选择文件。更新期间请等待其他文件传输完成。程序目录必须可写，无需管理员权限。

支持通过 localhost、局域网 IPv4/IPv6 地址或本地域名打开页面并更新，包括其他局域网设备。更新权限不依赖连接来源 IP，而依赖程序内置的可信公钥：所有包必须通过 Ed25519 验签，未配置或配置无效公钥时禁用更新。仍检查 Origin、Fetch Metadata 和自定义操作头，拒绝跨站浏览器请求。需要关闭更新时可设置 `LAN_COPY_DISABLE_UPDATE=1`。Docker 镜像已默认禁用；开发用的 `go run` 临时程序也禁用。首次使用此功能需手动运行包含更新功能的程序。

## 检查 GitHub 新版本

进入“更新”菜单会由运行 Lan Copy 的电脑访问 GitHub 最新正式 Release，先按 `主版本.次版本.修订号`、再按构建号比较版本号，兼容标签的 `v` 前缀和无构建号的历史版本（按 `build0` 处理）。结果在服务端缓存 5 分钟，重新进入菜单或点击“重新检查”会读取缓存或发起检查。开发版 `dev` 不自动比较或安装线上版本。

发现新版本后提供“下载并更新”和“前往查看”。下载使用运行程序的系统与架构（而非浏览器设备），支持 Windows amd64 和 macOS Apple Silicon。程序会下载完整 Release 附件，复用离线上传的暂存、大小限制、Ed25519 验签、平台和程序校验、安装重启、失败恢复及页面刷新流程；同时要求包内版本与 Release 标签一致。无适用附件或当前启动方式不支持更新时，禁用安装并说明原因，仍可查看 Release。

检查或下载 GitHub 失败时可重试，或继续使用拖入压缩包的离线更新。检查超时为 12 秒，下载请求最长 5 分钟；不会自动安装或重启，需用户点击“下载并更新”。

## 构建更新包

```sh
make build
```

默认自动读取项目的 `.config/update.key` 私钥和 `.config/update.pub` 公钥，不需要手动 export。此目录已被 Git 忽略，不会包含在发布包中。CI 仍可通过 `LAN_COPY_SIGNING_KEY` 环境变量和 `UPDATE_PUBLIC_KEY` 参数覆盖本地密钥。自定义文件位置可设置 `UPDATE_SIGNING_KEY_FILE` 和 `UPDATE_PUBLIC_KEY_FILE`。Windows ZIP 和 macOS tar.gz 包中会包含程序、`update.json` 和 `update.sig`。`make build` 读取项目根目录 `VERSION`，把构建号加一后按 `x.y.z-build{c}` 构建；例如 `0.8.1-build3` 之后是 `0.8.1-build4`。文件不存在时从 `0.1.0-build1` 开始；基础版本升级（如 `0.8.1` → `0.8.2`）后首次构建为 `0.8.2-build1`。所有平台使用同一版本，全部打包成功后才写回 `VERSION`；构建失败不改版本。构建结束打印版本、完成时间、耗时、签名方式及产物绝对路径和大小。可用 `make build VERSION=0.9.0` 开始新基础版本，或 `make build VERSION=0.9.0-build3` 原样指定完整版本（CI 和重跑使用后者）；构建版本不得低于当前 `VERSION`。请将 `VERSION` 随发布代码一起提交。直接执行 `make windows`、`make macos` 或 `make artifacts` 也使用已保存版本且不递增。程序版本通过 `-X main.version=0.8.1-build4` 写入；直接 `go build` 未指定时仍为 `dev`。Make 每次重新生成发布包，防止更换版本或公钥后复用旧包。Windows Authenticode 签名流程 `scripts/release-windows.ps1 -Version 0.8.1-build4` 同样生成清单，清单校验的是最终签名后的程序。

清单格式：

```json
{
  "app": "lan-copy",
  "version": "0.8.1-build4",
  "os": "windows",
  "arch": "amd64",
  "binary": "lan-copy.exe",
  "sha256": "可执行文件的 SHA-256 小写十六进制值"
}
```

包内支持一个顶层文件夹；只提取已知文件，不将归档路径直接写入磁盘。校验系统、架构、SHA-256、Go 可执行程序的模块路径与平台，并拒绝重复目标、特殊文件和非法路径。上传及解压总大小上限为 128 MiB，最多 256 个归档条目。旧发布包没有清单，无法直接使用。更新不限制版本号升降，文件内容相同的程序会被拒绝。

## 固定发布签名公钥

在受信环境生成专用于更新包的 Ed25519 密钥（与 Windows 代码签名证书分开）。基础版和后续更新版都必须固定同一可信公钥；私钥仅用于发布签名，不放入程序：

```sh
mkdir -p .config
go run ./scripts/update-manifest -generate-key .config/update.key
```

命令以独占方式创建权限为 0600 的私钥文件，向标准输出打印 Base64 公钥，将输出的公钥保存到 `.config/update.pub`。私钥不要放入仓库或发布包。将私钥内容作为 CI 的 `LAN_COPY_SIGNING_KEY` 秘密环境变量，构建时传入公钥：

```sh
make artifacts VERSION=1.2.3-build4 UPDATE_PUBLIC_KEY='<上一步输出的 Base64 公钥>'
```

打包工具要求配置可信公钥，以及对应的私钥文件或 `LAN_COPY_SIGNING_KEY` 环境变量（环境变量优先），会对 **update.json 原始字节** 签名，并写出 Base64 `update.sig`。缺少公钥、私钥或密钥不匹配时，拒绝生成发布包；程序更新时必须验证签名，不能通过上传无签名包绕过。之后的发布应继续固定同一公钥；更换公钥需要设计受信迁移流程或手动替换程序。

Windows PowerShell 发布流程使用 `LAN_COPY_UPDATE_PUBLIC_KEY` 环境变量或 `-UpdatePublicKey` 参数，以及同样的 `LAN_COPY_SIGNING_KEY` 秘密环境变量。清单签名在 Authenticode 签名之后生成。

## 替换与失败恢复

1. 在当前可执行文件的目录内创建随机临时目录，保存上传包与校验后的候选程序。校验失败不退出服务。
2. 复制当前可信程序作为临时辅助进程，并等待它就绪。该进程脱离原进程的控制台/会话；不执行更新包中的任何辅助脚本。
3. 返回更新标识，旧服务尝试优雅退出（最多 5 秒）；辅助进程等待旧进程结束，备份旧程序，再替换可执行文件。
4. 使用原参数、原工作目录和明确的监听地址、共享目录启动新程序。重启不额外打开浏览器或等待控制台按键。
5. 通过回环 HTTP 检查新进程的随机更新标识（最多 25 秒），不以旧服务仍可访问判断成功。成功后删除旧程序备份；浏览器确认标识后刷新。
6. 新进程启动或就绪检查失败时，停止新进程、恢复并重启旧程序。页面识别恢复标识并显示失败提示，不把恢复当作更新成功。

程序目录中的 `lan-copy-update.log` 记录最近一次辅助更新结果。Windows 无法删除正在执行的辅助程序，因此成功后会保留只包含辅助程序的 `.lan-copy-update-*` 目录；服务恢复后可手动删除。失败时保留临时目录及诊断信息；如果恢复也失败，日志记录备份位置，可手动恢复。断电或系统强制终止不保证自动恢复。

## 命令行重启

从 `v0.18.1-build1` 起，可用 `lancopy restart` 请求本机实例使用原可执行文件、原启动参数和原工作目录重启。它只重启当前二进制，不下载或替换文件，因此与「下载并更新」不同：

- `lancopy start` 后台启动并等待就绪；`lancopy stop` 优雅停止；`lancopy restart` 在旧实例退出后拉起新实例，等待 `/api/app` 的 `restartID` 匹配后才报告成功。
- 默认只接受本机回环请求，使用专用动作头和传输门控。有上传或下载时返回 409 和数量；确认后使用 `--force`，可能中断传输。
- 重启不打开浏览器，也不等待控制台按键；日志写入对应平台的后台日志文件。插件随服务停止，新实例按保存的网络设置重建需要的容器。
- `lan-copy --version`、`lancopy version`、`-v` 均可显示版本；Windows 无参数双击 `lan-copy.exe` 的原有前台行为不变。

## GitHub 自动构建

代码提交后，可在 `main` 上执行 `make publish`，自动完成签名构建、构建号递增、版本提交、标签和推送；有未提交文件时会停止并提示先 commit。默认在同一基础版本上把构建号加一，例如 `0.8.1-build3` → `v0.8.1-build4`；`VERSION=0.9.0` 会开始新基础版本并重置为 `0.9.0-build1`。`make publish` 的递增独立于直接执行 `make artifacts`。最终 Release 由 GitHub Actions 测试通过后发布。

推送 `vx.y.z-buildN` 版本标签才会启动 GitHub Actions，执行测试、签名构建并发布 Release。CI 需要一次性配置与本地相同的签名密钥，使用已提交的完整 `VERSION` 且不递增。详见 [GitHub 自动构建与发布](GITHUB-ACTIONS.md)。

## 验证

`go test ./...` 包含压缩包、强制签名、局域网更新和跨站请求限制测试，并在当前系统上构建和启动真实程序，验证更新成功、启动失败恢复及共享数据保留。`go test -short ./...` 跳过真实进程测试。Windows 和 macOS 的完整进程测试需要分别在对应系统运行；交叉编译只能验证平台代码可编译。

## 本地脚本自动部署（CD）

首次需手动安装包含部署接口的版本。之后可在设置弹窗的“部署”页直接粘贴令牌保存，接口立即启用，不需要重启；任何能打开该页面的人都可以设置、修改或删除令牌。令牌只保存 SHA-256 摘要，不写入共享目录，也不在页面回显。删除页面令牌后，如果启动时配置了 `LAN_COPY_DEPLOY_TOKEN`，会继续使用该环境变量作为后备令牌。

在项目根目录执行 `make deploytoken` 生成独立随机令牌；命令会显示令牌并保存到 `.config/deploy.token`（权限 0600，Git 忽略）。如需替换已有令牌，执行 `make deploytoken ROTATE=1`，然后到目标页面重新保存新令牌。

页面保存的令牌优先于启动环境变量；未保存且未配置环境变量时接口关闭。更新后启动的新进程会继续读取保存的令牌。由于该页面不做来源限制，请只在可信局域网内开放服务；发布包仍必须通过内置公钥的 Ed25519 验签。

本地发布入口为 `scripts/release-local.mjs`（Node.js 18+），顶部 `DEPLOY_URL` 默认配置为 `http://192.168.2.88:8080/`。它复用现有构建与 Python 部署脚本，需要 Make、Go、Python 3 及前端构建环境。本地设置与目标页面相同的令牌，然后执行：

```sh
export LAN_COPY_DEPLOY_TOKEN='<目标机器配置的令牌>'
node scripts/release-local.mjs --package release/Lan-Copy-Windows-amd64.zip
```

可用 `--dry-run` 预览，`--url` 临时覆盖地址，`--version x.y.z` 或 `--version x.y.z-build{c}` 指定构建版本，`--skip-build` 直接部署现有包。默认先执行 `make build` 并递增构建号，不提交或推送 Git。`--skip-build` 与 `--version` 不能同时使用。脚本从任意工作目录启动均使用仓库根目录解析包路径。Node 入口测试命令为 `node --test scripts/test-release-local.mjs`。

已安装个人 skill `lan-copy-release-deploy`，可通过 `$lan-copy-release-deploy` 调用本地发布入口；它会按目标 `/api/app` 返回的平台选择压缩包。

上传包必须匹配目标机器平台；macOS Apple Silicon 使用 `release/Lan-Copy-macOS-Apple-Silicon.tar.gz`。也可在 `make publish` 成功后调用该脚本上传本地产物，无需等待 GitHub Release。脚本使用递增后的构建版本，不修改 Git 或自动重试部署；可以纳入自己的发布脚本。重启确认默认等待 90 秒，可用 `--timeout` 调整。退出码 0 表示观察到本次更新标识及目标版本，非 0 表示拒绝、回滚、连接失败或未确认成功；超时请检查日志。

发布后可直接执行 `make deploy`：它会读取目标的 `/api/app` 自动选择 Windows amd64 或 macOS Apple Silicon 包，使用 `.config/deploy.token` 的令牌构建并部署。`DEPLOY_URL` 可覆盖目标地址，`DEPLOY_PACKAGE` 可覆盖发布包，`DRY_RUN=1` 只打印构建与部署命令。

接口为 `POST /api/deploy`，请求头 `Authorization: Bearer <令牌>`，请求体直接发送 ZIP 或 tar.gz 字节（非 multipart）。令牌只负责部署访问认证，发布包仍须通过原有的签名、平台和程序身份校验，并受更新禁用开关、128 MiB 上限和并发更新限制约束。接口返回 202 和 `{ "status": "restarting", "version": "...", "updateID": "..." }` 仅表示开始更新；需轮询 `GET /api/app` 核对 `updateID` 和 `version`，`rollback-<updateID>` 表示恢复旧版。未配置令牌返回 503，认证失败返回 401，其他安装错误与页面上传接口一致。

令牌不要提交到仓库；跨不可信网络请使用 HTTPS（例如通过现有反向代理），HTTP 会明文传输令牌。脚本支持 HTTPS 并验证证书，拒绝自动跟随重定向。
