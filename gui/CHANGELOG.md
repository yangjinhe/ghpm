# ghpm-gui changelog

## v0.6.1-gui (2026-12-25)

- 同步核心修复：Linux 应用菜单图标支持（归档与 AppImage 内嵌图标）
- 使用修复后的核心重新构建原生 UI

## v0.6.0-gui (2026-12-21)

- 同步核心更新：Linux/Windows 应用菜单项、版本保留默认只留当前版本，以及
  `prune` / `clean` 清理命令
- 使用更新后的核心重新构建原生 UI

## v0.5.1-gui (2026-11-19)

- 同步核心修复：同仓库多个应用的软链冲突，以及 `remove` 误删其他应用软链的问题
- 使用修复后的安装逻辑重新构建原生 UI

## v0.5.0-gui (2026-11-19)

首个原生桌面界面版本，使用 MyGo 原生 UI（纯 Go、无 cgo、无 WebView）：

- 应用表格、搜索过滤、检查更新、全部更新
- 添加应用、安装/升级、pin、回滚、详情、卸载（保留或删除配置）
- 实时下载/检查进度面板
- 原生菜单、桌面通知、单实例
- macOS 发布 universal dmg；Linux 发布 tar.gz 与 deb，原生 UI 不依赖 WebKitGTK
- 与 CLI/TUI/Web 共用 `internal/app` 和 SQLite 状态
