# XClip

**让复制与粘贴，保持有序。**

剪贴板管理器：采集、管理、同步剪贴板历史。用 [Viva](https://github.com/vivaui/viva)
（Go-first GPU 原生桌面框架，无 WebView）构建的单一 Go 代码库——小二进制、低空闲占用、
直接调用原生平台能力。

- 官网与下载：<https://xssuper.github.io/xclip/>
- 更新 feed：[`latest.json`](https://xssuper.github.io/xclip/latest.json)（Ed25519 签名）
- 许可：GPL-3.0

## 特性

**采集与历史** — 文本 / 代码 / URL / 图片 / 文件 / 富文本全类型监听；去重、置顶、标签、
备注、搜索、类型筛选、虚拟滚动列表。

**粘贴** — 全局快捷键唤出、顺序粘贴、纯文本粘贴、数字快速粘贴、点击复制。

**管理** — 标签系统、Emoji 面板（含收藏）、隐私打码、图片缩略图、外部编辑器协作、
桌面贴纸窗、边缘停靠。

**云同步** — WebDAV 同步（E2E 加密、tombstone、断点续传）、MQTT 通知、
Ditto / Maccy 导入、XCLIPFR 导出 / 导入。

**外观与系统** — 深色 / 浅色 / 自动（跟随系统）主题；提示音、防休眠、开机自启、
托盘、自动更新（Ed25519 签名 feed）、无障碍。快捷键点击录制，全部可改。

## 下载

| 平台 | 文件 |
|---|---|
| Windows（安装版，NSIS） | [xclip-0.1.1-windows-amd64-setup.exe](https://xssuper.github.io/xclip/xclip-0.1.1-windows-amd64-setup.exe) |
| Windows（便携版，zip） | [xclip-0.1.1-windows-amd64.zip](https://xssuper.github.io/xclip/xclip-0.1.1-windows-amd64.zip) |

自动更新走签名 feed，无需手动换包。

## 构建

需要 Go 工具链与 [viva](https://github.com/vivaui/viva) CLI。

```bash
go tool viva build                                        # → build/xclip.exe
go tool viva package --target windows --format zip        # 便携版 zip
bash scripts/make-feed.sh --zip --pages --readme --release  # 打包 + feed + 发布 + README + tag/release
```

`make-feed.sh --pages --readme --release` 一条命令完成：打包 → 用 `update.key`
签名 `latest.json` → 把 feed、归档、icon 与官网页发布到 `gh-pages` 分支（即上面的
官网）→ 按标记渲染本 README 并提交（标记模板在 `README.tpl.md`）→ 按 `viva.toml`
版本打 tag 并建/更新 GitHub release（传 `build/` 归档）。版本与下载链接随 build
自动更新，发版无需手改任何文件。

构建坑、质量门与 feed 部署细节见 [`docs/BUILD.md`](docs/BUILD.md)。

## 架构

单一 Go 代码库（module `xclip`），Viva 渲染，`cmd/xclip` 入口：

| 包 | 职责 |
|---|---|
| `store` | SQLite（modernc）剪贴板条目 + 设置 |
| `clipwatch` / `clipops` | 剪贴板监听、内容管线（分类 / 预览 / 打码） |
| `platwin` | Win32 平台能力（purego 绑定：剪贴板、热键、窗口） |
| `uiapp` | 全部页面与装配（主窗、设置、标签、Emoji、贴纸、关于…） |
| `syncsvc` / `webdav` / `mqttsvc` / `e2e` | 云同步、WebDAV、MQTT、E2E 加密 |
| `imps` / `xfer` | Ditto 导入、XCLIPFR 导出 / 导入 |
| `thumbs` / `emojidata` | 缩略图、Emoji 数据 |
| `web/` | 官网页模板（`publish-pages.sh` 注入版本与下载链接后发布） |

设计与分阶段计划：[`docs/superpowers/specs/`](docs/superpowers/specs/) 与
[`docs/superpowers/plans/`](docs/superpowers/plans/)。

## 许可

GPL-3.0，见 [LICENSE](LICENSE)。
