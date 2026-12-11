# TieZ（Go × Viva 重写）

剪贴板管理器：采集、管理、同步剪贴板历史。`tiez-clipboard`（Tauri 2 + React + Rust）的
整体重写——功能不打折，换掉整个技术栈为 [Viva](https://github.com/vivaui/viva)（Go-first
GPU 原生桌面框架，无 WebView）。

## 特性

- **采集与历史**：剪贴板监听（文本/代码/URL/图片/文件/富文本）、去重、置顶、标签、备注、搜索、类型筛选、虚拟滚动列表。
- **粘贴**：全局快捷键唤出、顺序粘贴、纯文本粘贴、数字快速粘贴、点击复制。
- **管理**：标签系统、Emoji 面板（含收藏）、隐私打码、图片缩略图、外部编辑器协作、桌面贴纸窗、边缘停靠。
- **同步**：WebDAV 云同步（E2E 加密、tombstone、断点续传）、MQTT 通知、Ditto/Maccy 导入、TIEZXFR 导出/导入。
- **打磨**：深/浅/自动主题、提示音、防休眠、开机自启、自动更新（Ed25519 签名 feed）、自动更新、托盘、无障碍。
- **主题**：深色 / 浅色 / 自动（跟随系统），设置即选即生效。
- **快捷键**：点击录制（含冲突提示），全部可改。

## 构建

```bash
go tool viva build                      # → build/tiez.exe
go tool viva package --target windows --format zip   # 便携版 zip
scripts/make-feed.sh                    # 打包 + 签名更新 feed
```

详见 [`docs/BUILD.md`](docs/BUILD.md)。质量门：`gofmt -l .`、`go vet ./...`、
`go tool viva vet`、`go test ./...`。

## 架构

单一 Go 代码库（module `tiez`），Viva 渲染。`cmd/tiez` 入口，`internal/` 分包：

| 包 | 职责 |
|---|---|
| `store` | SQLite（modernc）剪贴板条目 + 设置 |
| `clipwatch` / `clipops` | 剪贴板监听、内容管线（分类/预览/打码） |
| `platwin` | Win32 平台能力（purego 绑定：剪贴板、热键、窗口） |
| `uiapp` | 全部页面与装配（主窗、设置、标签、Emoji、贴纸、关于…） |
| `syncsvc` / `webdav` / `mqttsvc` / `e2e` | 云同步、WebDAV、MQTT、E2E 加密 |
| `imps` / `xfer` | Ditto 导入、TIEZXFR 导出/导入 |
| `thumbs` / `emojidata` | 缩略图、Emoji 数据 |

设计与分阶段计划：[`docs/superpowers/specs/`](docs/superpowers/specs/) 与
[`docs/superpowers/plans/`](docs/superpowers/plans/)（P1 核心 → P2 管理 → P3 网络 →
P5 打磨打包 → P4 主题）。

## 许可

GPL-3.0（与上游 tiez-clipboard 一致）。