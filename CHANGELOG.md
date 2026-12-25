# Changelog

## v0.6.1 (2026-12-25)

### 修复

- **Linux 应用菜单图标**：此前生成的 `.desktop` 没有 `Icon=`，桌面环境只能
  显示默认图标。现在会解析归档内 `.desktop` 的 `Name`/`Comment`/`Categories`/
  `Icon`，把相邻或按名称匹配的图标复制到 `<data_dir>/icons/ghpm-<id>.<ext>`
  并写入绝对图标路径；AppImage 通过纯 Go 读取内嵌 squashfs 里的 `.desktop`
  与图标（不执行 AppImage）。升级、回滚会保留/更新图标，`install.menu: never`
  与 `remove` 会删除图标。已验证 `yangjinhe/notepadx` 归档和 FlClash AppImage。

## v0.6.0 (2026-12-21)

### 变更

- **版本保留默认改为不保留旧版本**：`defaults.prune_keep` 默认值从 3 改为 0，
  升级成功后只保留当前版本，避免旧版本目录长期堆积；需要回滚时设为 `N`
  保留最近 N 个版本（另加当前版本），或设为 `-1` 全部保留。清理逻辑现在
  保留“最新 N 个 + 当前版本”，回滚到旧版本后不会误删较新的目录。
- **旧版本清理**：`ghpm prune` 可指定 app id / `owner/repo` / URL，也可不带
  参数一键清理全部（别名 `ghpm clean`）；不带 id 时还会删除既不在配置、也不在
  `state.db` 里的残留版本目录。`--keep` 临时覆盖保留数量。

### 新增

- **Linux / Windows 应用菜单项**：此前只有 macOS 会把 `.app` 放到
  `/Applications`，Linux 的 AppImage/归档和 Windows 的 portable zip 安装后
  在启动器里找不到入口。现在 Linux 写入 freedesktop
  `$XDG_DATA_HOME/applications/ghpm-<id>.desktop`（可用 `defaults.menu_dir` /
  `GHPM_MENU_DIR` 覆盖），Windows 在开始菜单 Programs 下创建 `.lnk`。
  `install.type: appimage`、带 `.desktop` 文件的归档和 Windows GUI 子系统
  （PE subsystem 2）exe 默认自动创建；`install.menu: auto|always|never`
  可强制开关，`install.menu_name` 覆盖显示名。升级、回滚同步更新条目，
  `remove` 删除条目并记录到 state.db（schema 2，旧库自动迁移）。
- **Windows 构建兼容**：状态数据库文件锁在 Windows 上改用 `LockFileEx`，
  替换仅 Unix 可用的 `syscall.Flock`。
- **多产品仓库与带前缀 tag**：像 `bitwarden/clients` 一样在一个仓库里按
  `desktop-v*`、`cli-v*`、`web-v*` 分别发布多个产品的仓库，现在可以用
  `tag_prefix` 配置或 `ghpm add --tag-prefix <prefix>`、`ghpm assets
  --tag-prefix <prefix>` 只跟踪指定产品线。`ghpm add` 还会从
  `desktop-v2026.11.2` 这类 tag 自动推断并记住 `tag_prefix`。
- **从带前缀的 tag 提取版本号**：`desktop-v2026.11.2`、`release-1.2.3`
  等 tag 现在会提取出 `2026.11.2` / `1.2.3`，`{version}` 模板、语义化版本
  比较、更新检查和回滚都能正常工作；此前生成的资产名会写死当前版本号，
  升级时找不到资产。

### 修复

- 资产打分不再把 `.blockmap`、`.appx`、`.msix`、`.msi`、`.zsync` 当作可安装
  程序，避免在 Electron 类 release 中误选或干扰排序。

## v0.5.1 (2026-11-19)

### 修复

- **同仓库多应用的软链冲突**：两个 app 从同一个归档安装时，默认软链名都取
  包内二进制名，第二个会覆盖第一个，删除时又会把共享软链删掉。现在默认
  链接名已被其他 app 占用时自动回退为 app id 并给出 warning；显式配置的
  `install.link` 冲突则直接报错。
- **`remove` 误删其他应用的软链**：只删除目标位于该 app 自己版本目录下的
  软链，不再按整个 data 目录判断，避免 `remove testghpm` 把 `ghpm` 的命令
  一起删掉。
- **`doctor` 软链诊断**：检查已安装 app 的软链是否缺失、悬空或指向其他 app
  的版本目录，并提示运行 `ghpm install <id>` 修复。

## v0.5.0 (2026-11-19)

### 新增

- **原生桌面界面 `ghpm-gui`**：基于 MyGo 原生 UI（纯 Go、无 cgo、无
  WebView），复用 `internal/app` 与 SQLite 状态。提供应用表格/筛选、
  检查更新、全部更新、添加、安装/升级、pin、回滚、详情、卸载（保留或删除
  配置）、实时进度、原生菜单、桌面通知和单实例。独立 `gui/` 模块使用 Go
  1.27.3，核心仍保持 Go 1.25；界面可在内存中无窗口测试，CI 交叉编译
  Linux/macOS 目标。

- **GUI 独立发布通道**：`vX-gui` tag 触发独立的 GUI release，
  `make_latest=false`，不占用 CLI 的 latest，也不与 CLI 资产混在一个
  release 中；macOS 发布 dmg，Linux 发布 tar.gz/deb。

### 修复

- **`ghpm add` 多候选选择**：多个资产同分时，终端下列出候选并交互选择；
  非交互环境报错并给出 `--asset` 与候选名。
- **同一仓库多应用**：允许用不同 `--id` 从同一仓库添加多个条目（如 CLI 与
  GUI）；按 `owner/repo` 解析到多个应用时提示改用 app id。

## v0.4.0 (2026-11-18)

### 变更

- **安装元数据迁移到 SQLite**：`state.json` 改为 `state.db`（SQLite 单文件 +
  busy_timeout，纯 Go 驱动，保持 CGO-free 交叉编译）。首次启动自动导入旧
  JSON 的全部字段，成功后删除 `state.json` 与 `state.json.lock`；JSON 损坏
  时中止并保留文件，修复后可重试。数据库位于数据目录，支持并发 CLI/TUI/Web
  访问。

### 修复

- **命令行参数统一**：`install`/`check`/`update`/`remove`/`pin`/`rollback`/
  `prune` 现在都接受 app id、`owner/repo` 或 GitHub URL。
  `ghpm remove Minireel/HGhub` 会被解析到配置里的 id。
- **Web 进度面板无法关闭**：`.drawer { display:flex }` 覆盖了浏览器对
  `[hidden]` 的默认样式，导致右上角 × 无效。新增全局
  `[hidden] { display:none !important }`，并补充回归测试。
- **universal 资产映射**：`ghpm add` 之前会把 darwin 平台映射到架构专属的
  `.dmg`，即使 release 里同时有评分更高的 universal `.app.tar.gz`。现在胖
  二进制会注册到每个支持的架构。
- **dmg 资产路由**：旧配置里 `install.type: archive` 配上 `.dmg` 资产时会
  错误地尝试解包；安装器现在按资产后缀路由到 DMG 流程。

## v0.3.1 (2026-11-18)

macOS 应用包与 DMG 支持。

### 新增

- **DMG 支持**：只有 `.dmg` 的 release 也可安装。macOS 上只读挂载镜像、
  用 `ditto` 取出 `.app`（保留执行位、符号链接与签名数据）后 detach；
  release 同时提供 zip/tar.gz 时优先归档。镜像内没有 `.app`、或不在
  macOS 上执行 dmg 安装时会给出明确错误。
- **自动识别 `.app`**：归档里只有 macOS 应用包（如 `Motty.app`）时，安装为
  application bundle 而不是把 `Contents/MacOS` 里的可执行文件软链到
  `~/.local/bin`。版本保存在数据目录，`/Applications` 中创建指向当前版本的
  软链；升级和回滚原子切换软链，`ghpm remove` 会一并删除应用链接。
  `/Applications` 不可写时回退到 `~/Applications` 并给出 warning。
- **`install.type: app`**：可显式要求应用包安装；归档同时包含 CLI 与 `.app`
  时仍默认安装 CLI，设置 `install.bin` 可强制选择包内可执行文件。
- **应用目录配置**：`defaults.apps_dir` / `GHPM_APPS_DIR`（macOS 默认
  `/Applications`）；`ghpm doctor` 会显示。
- **符号链接解包**：保留归档内的相对符号链接（Electron 等应用包需要），
  绝对路径、越界目标以及通过符号链接写入后续条目的归档一律拒绝。
- **bundle 可执行位修复**：ZIP 丢失执行位时恢复 `Contents/MacOS/*` 的 0755，
  避免 LaunchServices 无法启动。

### 变更

- `ghpm rollback` 在旧版本 bundle 名不同时通过 `.app` 探测定位，而不是退回
  包内裸可执行文件。

## v0.3.0 (2026-11-18)

macOS 支持与 Gatekeeper 兼容。

### 新增

- **macOS 构建与发布**：新增 darwin/amd64、darwin/arm64 的 release 包；
  CI 增加 macos-latest 作业，单元测试在 Linux 与 macOS 上同时运行。
- **平台路径**：macOS 使用 `~/Library/Application Support/ghpm`（配置与数据）、
  `~/Library/Caches/ghpm`、`~/Library/Logs/ghpm`；软链仍在 `~/.local/bin`。
  显式设置 `XDG_*` 时仍然优先。
- **资产匹配**：识别 `macos`/`osx`/`apple-darwin`、`x86_64h`、`arm64e`、
  `universal`/`universal2`；`.pkg` 纳入可安装格式，`.dmg` 在评分中明确排除
  （`ghpm assets` 仍会显示）。
- **install.type pkg**：macOS 上调用 `installer -pkg ... -target /`，
  与 deb/rpm 共用包缓存和 sudo 策略；非 macOS 上给出明确错误。
- **通知**：macOS 使用 `osascript display notification`；新增 launchd 模板
  `contrib/launchd/io.github.ghpm.check.plist`。
- **归档清理**：解包和主二进制选择会忽略 `__MACOSX/`、`._*`、`.DS_Store`
  等 AppleDouble/Finder 元数据。
- **Gatekeeper**：安装、升级和回滚后会递归清除 `com.apple.quarantine`
  （darwin 下使用原生 `Removexattr`/`Lremovexattr`，其他平台为空操作），
  避免下载的程序被 macOS 拒绝执行；清理失败会作为 warning 返回。

### 变更

- 测试夹具改为按 `runtime.GOOS/GOARCH` 生成资产名，便于在 macOS 上运行同一套测试。
- 版本号开发标记提升到 0.3.0-dev。

## v0.2.0 (2026-11-17)

界面、供应链与工程化。

### 新增

- **本地 Web 界面**：`ghpm web` 提供列表、筛选、批量安装/升级、添加、
  固定、回滚、移除；下载与安装进度通过 SSE 实时推送。默认只监听
  `127.0.0.1:8787`，校验 Host 头并强制 JSON 写入，静态资源内嵌在二进制中。
- **清单签名校验**：可为每个应用配置 `signature`，校验 checksum 清单的
  分离签名。minisign 使用原生 Ed25519/BLAKE2b 实现；OpenPGP 交给系统
  `gpg`，支持公钥文件、内联公钥、指纹和临时 keyring。签名通过后才信任
  清单里的 SHA-256；若 GitHub API 同时提供 digest，还会交叉核对。
- **GraphQL 批量检查**：有 token 且应用多于一个时，`check`/`update` 用
  一次 GraphQL 请求查询 50 个仓库的最新 tag，失败时自动回退 REST。
- **man page 生成**：`make docs` / `ghpm doc`，发布包内附带手册页。
- **CLI 集成测试**：覆盖 install → list → update → pin → rollback → remove
  的完整流程，并新增 Web API/SSE、签名校验、配置往返等测试。

### 变更

- `ghpm update --json` 不再把人类可读的升级计划混进 JSON 输出。
- GitHub 客户端的 User-Agent 改为按实例保存，消除全局变量在并发检查下的
  数据竞争。
- README 与示例配置补充 Web、签名、批量检查与新目录结构。

### 修复

- 签名校验失败会删除缓存并在安装前中止，不会留下半成品软链。
- 签名与 checksum 清单缺失时，`required` 模式给出明确错误，`if-available`
  仅告警。

## v0.1.3 (2026-11-17)

- `add`/`install`/`update` 强制重新校验 release 元数据（条件请求，
  304 不消耗配额），刚发布的 release 立即可见。

## v0.1.2 (2026-11-17)

- 多可执行文件归档按执行位、扩展名、目录深度和 app/asset 提示选主二进制，
  忽略文档与 helper 脚本。

## v0.1.1 (2026-11-17)

- 私有仓库下载鉴权、桌面通知、systemd timer 模板与发布工作流。

## v0.1.0 (2026-11-17)

- 首个可用版本：配置、资产匹配、下载校验、原子安装、更新/回滚/pin、
  TUI、私有仓库与镜像前缀。
