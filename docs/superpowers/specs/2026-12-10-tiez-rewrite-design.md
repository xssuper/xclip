# XClip × Viva 重写设计（2026-12-10）

## 意图

把 tiez-clipboard（Tauri 2 + React + Rust，~9 万行）用 Viva（Go-first GPU 原生桌面框架，无 WebView）整体重写：
**功能不打折**，换掉整个技术栈。用户已确认：全功能、Windows 优先、先设计文档再分阶段实现。

## 为什么

- Viva 无 WebView/无捆绑运行时：小二进制、低空闲占用、直接原生平台能力——对剪贴板工具这类常驻后台应用正中靶心。
- XClip 的痛点（PROJECT_REVIEW.md）：God 文件（cloud_sync.rs 4997 行）、Windows 剪贴板监听近乎失效、MQTT 每消息起线程、同步 stop/restart 语义弱、版本源分裂——Go 重写全部顺手修掉。
- 本机就是 Win11 + D3D11，Viva 可立即构建运行验证（已验证：go1.27.5 + viva v0.6.12 + spike.exe 8.4MB，headless 测试通过）。

## 目标 / 非目标

**目标**：XClip 全部用户可见功能在 Windows 上等价或更好；单一 Go 代码库；无 npm/node/Rust 工具链。
**非目标**：本轮不做 macOS 打磨（Viva darwin 后端存在，代码平台无关，留待 Windows 稳定后）；不做 Linux（X11 后端存在但优先级最低）；不做 Web 部署。
**反目标**：不为「将来可能移动化」牺牲桌面的原生集成。

## 已验证的平台能力映射（XClip 功能 → Viva/Go）

| XClip 能力 | XClip 现状 | Viva/Go 方案 | 状态 |
|---|---|---|---|
| 窗口/面板/托盘弹窗 | Tauri window | `WindowPanel`（失焦自动关）+ `StatusItemConfig.Menu`（NSMenu/Win32 popup）+ `WindowNotification` | ✅ 内置 |
| 托盘图标+菜单 | tauri tray-icon | `Application.AddStatusItem`（Win32 通知区 + dbusmenu） | ✅ 内置 |
| 剪贴板监听 | AddClipboardFormatListener(Rust) | `app.OnClipboardChange`（Windows 已接 AddClipboardFormatListener） | ✅ 内置 |
| 读/写剪贴板 文本/HTML/图片/文件 | arboard+windows_api | `ClipboardText/Files/ImagePNG`、`SetClipboardText/HTML/Image/Files`、`SetSensitiveClipboardText`、file promise | ✅ 内置（**读 HTML 缺公开 API**，需给 Viva 提 PR 或 cgo 补 CF_HTML 读取） |
| 全局快捷键 | tauri hotkey | `RegisterGlobalShortcut`（Win/mac/X11 同步后端） | ✅ 内置 |
| 通知 | tauri notification | `SendNotification` | ✅ 内置 |
| 开机自启 | macos login item / win 注册表 | `SetAutostart/AutostartEnabled` | ✅ 内置 |
| 密钥串（AI key、WebDAV 密码） | Rust keychain | `StoreSecret/LoadSecret`（Keychain/Credential Manager/Secret Service） | ✅ 内置 |
| 防休眠（传输中） | iowatcher | `PreventSleep(reason)` | ✅ 内置 |
| 文件拖入/拖出 | tauri drag-drop | `Config.OnFileDrop`、`StartFileDrag` | ✅ 内置 |
| 文件图标/缩略图 | tauri | `FileIcon(path, px)`（Windows shell icon） | ✅ 内置 |
| 目录监听（图床/数据目录） | notify crate | `WatchDirectory/WatchTree` | ✅ 内置 |
| 系统声音 | bundlesound | `PlaySystemSound` + 自带 PCM 播放（audio 包，AudioUnit/WASAPI/ALSA） | ✅ 内置 |
| 无边框/自定义标题栏/透明/毛玻璃 | tauri | `WindowFrameless/WindowCustomTitlebar/Transparent/WindowBackdrop`（Mica/Acrylic） | ✅ 内置 |
| 窗口置顶/隐藏/置前 | tauri | `SetAlwaysOnTop/Hide/Show/RequestAttention` | ✅ 内置 |
| 多窗口（贴纸窗、紧凑预览窗、详情窗） | tauri 多 window | `app.RunApplication` + `ui.OpenWindow`，每窗独立 paint/focus | ✅ 内置 |
| 无障碍 | webview 自带 | 原生 NSAccessibility/UIA/AT-SPI 镜像树 | ✅ 超出 |
| 主题（8 套 CSS 主题） | React CSS | `gfx.Theme` token + `PageConfig.Theme` 每页注入；主题=数据（Go struct），不需要 CSS | ✅ 内置 |
| 长列表虚拟化 | react-virtuoso | `ui.List`（只声明可见行，1000 行虚拟化） | ✅ 内置 |
| SQLite 存储 | rusqlite | `modernc.org/sqlite`（纯 Go，无 cgo） | 选型已定 |
| WebDAV 同步 | reqwest 手写 | `studio-b12/gowebdav` | 选型已定 |
| MQTT | rumqttc | `eclipse/paho.mqtt.golang` | 选型已定 |
| AI 调用（OpenAI 兼容） | reqwest | `net/http` + SSE 流式 | 直接写 |
| E2E 加密 | aes-gcm Rust | `crypto/aes` + `crypto/cipher` GCM（标准库） | 直接写 |
| 边缘停靠 | Rust window_manager | `Config.OnFrameChange` + 内部 `MoveTo`（Windows `SetWindowPos` 已实现于 nativeWindow）+ 定时器动画 | ✅ 可行 |
| 隐私打码/敏感词 | Rust regex | Go `regexp` | 直接写 |
| 验证码(OTP)提取 | Rust regex | Go regexp + 6/4 位数字启发式 | 直接写 |
| 顺序粘贴/快速粘贴队列 | paste_queue.rs | Go goroutine + channel | 直接写 |
| 图片缩略图缓存 | image crate | `golang.org/x/image` + 标准库 decode（png/jpeg/bmp/gif/webp：需 `golang.org/x/image` 系） | 直接写 |
| 二维码（配置分享） | qrcode.react | 纯 Go qrcode 库或自绘 | 小库 |

**缺口（需自补，均非阻塞）**：
1. 读剪贴板 HTML：Viva 只有 Set 无公开 Get（CF_HTML）→ 应用内 cgo/Win32 直读（Windows），macOS 用 NSPasteboard public.html。
2. 顺序粘贴模拟按键：Viva 有 `SetClipboardText` + 全局快捷键，但「粘贴后恢复上一条」需要模拟 Cmd/Ctrl+V → Win32 `SendInput`（cgo 或 purego），macOS CGEvent。purego 已在依赖里（Viva 自己用），优先 purego 免 cgo。
3. 边缘停靠动画：`MoveTo` 在 `*app.Window` 上未导出（只有 resultWindow 内部有）→ 给 Viva 提 PR 导出 `Window.MoveTo`，或应用层 purego 调 SetWindowPos。**倾向提 PR**（框架本就支持，属遗漏）。

## 架构

```
xclip-rewrite/
  cmd/xclip/            main：RunApplication，装配服务，开主窗/托盘
  internal/
    store/             SQLite（modernc）：clipboard_history、entry_tags、saved_tags、settings、cloud_sync_*，迁移框架（对齐 XClip schema_migrations）
    domain/            ClipboardEntry、Tag、Settings、TransferMessage 等模型（纯 Go struct）
    clipwatch/         OnClipboardChange → 采集管线（文本/HTML/图片/文件路径分类、去重、打码、缩略图）
    clipops/           搜索、分页、标签、置顶、顺序粘贴队列、快速粘贴
    aisvc/             AI 预设/供应商、连通性检查、流式润色、结果回填
    syncsvc/           WebDAV 同步（local index + tombstones，对齐 XClip 语义）+ MQTT 订阅 + 验证码同步 + E2E 加密
    lan/               局域网文件传输（HTTP server + 发现）
    themes/            8 套主题 = gfx.Theme token 数据 + 材质开关（Mica/Acrylic/毛玻璃）
    emoji/             emoji 数据 + 收藏
    privacy/           敏感信息打码（身份证/手机号/自定义规则）
    imps/              Ditto/Maccy 导入器
    plat_windows/      Win32 缺口：CF_HTML 读、SendInput 粘贴、窗口移动（purego）
    plat_darwin/       同上 macOS 版（后置）
    ui/                页面：主列表窗、详情面板、设置、标签、emoji、传输、贴纸窗、紧凑预览窗
```

关键决定：
- **单进程多窗口**（RunApplication）：主窗、贴纸窗（PinStickerWindow）、紧凑预览窗（CompactPreviewWindow）、文件传输窗都是同一应用的 window，各自 PageConfig。
- **服务全部 goroutine + channel**，UI 线程只经 `Application.Post`/`Invalidator` 收结果——修掉 XClip 的线程风暴与锁问题。
- **数据目录**：`%APPDATA%/xclip`（对齐 XClip data 便携版语义：exe 旁 data/ 可选）。
- **设置**：settings 表 + `StoreSecret` 存密钥（AI key、WebDAV 密码、MQTT 密码不进 SQLite 明文）。

## 分阶段计划（每阶段可独立验证）

- **P0 骨架**（已完成大半）：仓库、go.mod、viva 工具链、headless 测试跑通、窗口+列表+计数 spike。
- **P1 核心剪贴板**：store/schema、clipwatch 采集管线、主窗列表（虚拟滚动、搜索、类型筛选）、复制/粘贴/置顶/删除、全局快捷键（唤出/搜索）、托盘菜单、通知。→ 达到「可用剪贴板管理器」。
- **P2 管理与增强**：标签系统、emoji 面板、隐私打码、OTP 提取、富文本/HTML 预览、图片缩略图、文件路径条目、外部编辑器协作、顺序粘贴。
- **P3 网络（裁剪后）**：WebDAV 同步（含 E2E 加密、tombstone）、MQTT、网络恢复。~~验证码同步~~、~~局域网文件传输~~、~~AI~~ 按用户 2026-12-10 指示移除。
- **P4 主题**：8 套主题+材质（Mica/Acrylic）、深浅色跟随、自定义主题色。（AI 三协议/11 预设随裁剪移除。）
- **P5 打磨与打包**：边缘停靠、贴纸窗、紧凑预览窗、开机自启、防休眠、Ditto/Maccy 导入、数据导入导出、`viva build/package`（NSIS/zip）、自动更新（viva update 包，Ed25519 feed）、无障碍审查、e2e headless 测试补全。
- **P6（后置）**：macOS parity、Linux、Web 部署。

## 范围裁剪（用户指示，2026-12-10）

不要：AI 功能（三协议/预设/润色）、局域网文件传输、验证码同步（MQTT 短信转发）。
保留：剪贴板核心 + 管理增强（标签/emoji/隐私/缩略图/外部编辑器/顺序粘贴）+ WebDAV 云同步 + 主题 + 打包打磨。
影响：P3 缩为 WebDAV+MQTT；P4 缩为纯主题；设计文档「Key Features」映射表中 AI/LAN/OTP 三行作废。

## 测试策略

- 每个 internal 包：表驱动单测（store/clipops/privacy/sync 语义）。
- 每个 UI 页面：headless driver 测试（init 模式：NewPage+Configure+NewDriver，clickLabel/shows），关键流程用 headless.Session（Expect/Screenshot）。
- 平台缺口（CF_HTML、SendInput、MoveTo）：Windows 上 `viva dev` 手测 + headless 能测多少测多少。
- 性能：对照 XClip 指标（空闲内存、启动时间）用 viva 的 benchmarks 方式实测记录。

## 遗留风险

1. `Window.MoveTo` 未导出（边缘停靠/贴纸窗需要）→ 提 PR 给 Viva（上游 541 star、活跃维护），或 purego SetWindowPos 兜底。
2. 读剪贴板 HTML 无公开 API → 同上，Win32 CF_HTML 直读不难。
3. 模拟粘贴按键（顺序粘贴）→ purego SendInput/CGEvent；X11 后置。
4. modernc/sqlite 性能弱于 rusqlite，但剪贴板库写入频率低，预计够用；不够再换。
5. Viva v0.6.12 较新（2026-10 发布），API 可能微调——go.mod 钉版本，升级走测试。

---

## 构建者审查结论与裁定（2026-12-10）

独立 subagent 审查提出 6 问。逐条核实 XClip 源码后裁定如下：

### 已答（审查后查证 XClip 源码直接定案）

1. **存量兼容边界** → **全兼容，逐字节对齐**。E2E 文档明写对端是 `xclip-mobile/src/lib/e2e.ts`；cloud_sync 有 head.json、ops_path、cursor map、snapshot digests、`last_snapshot_push_at` 等既定线上格式；E2E 向量文件（e2e_vector_snapshot.hex）就是跨实现测试向量。**决定**：store schema、blob/hash 命名、op/snapshot 游标语义、sealed 消息格式从 P1 起按旧格式设计；E2E 向量 hex 文件直接当 Go 单测夹具。旧 XClip SQLite 导入放 P5（数据设置组本来就有导入导出）。
2. **i18n** → **P1 内建三语（zh/en/tw）**。`src/shared/types/locale.ts` = `"zh" | "en" | "tw"`，locales.ts 2834 行（zh 943 / en 944 / tw 947）。**决定**：`internal/i18n` 包 = 同样的三语言 map + `t(key)`，每页面从第一天走 i18n，语言包逐段移植；emoji 名、主题名、时间格式按语言分支照搬。
3. **AI 协议范围** → **三协议全移植**。aiProviders.ts：11 个供应商预设（deepseek/openai/anthropic/gemini/qwen/zhipu/moonshot/siliconflow/openrouter/ollama/custom），3 种请求协议（OpenAI chat/completions、Anthropic messages、Gemini generateContent），4 种思考模式（effort/budget/toggle/model）+ reasoning 显示开关 + host→provider 自动识别。**决定**：aisvc 按 provider 预设表驱动设计，P4 工作量按三协议估。
4. **上游 PR 通道** → **双轨：先兜底，PR 并行**。本机有 GitHub 推送通道（github-auth skill），但合并节奏不可控。**决定**：CF_HTML 读、SendInput 模拟粘贴、MoveTo 全部先以应用层 purego/Win32 实现保进度；同时给 vivaui/viva 提 PR（导出 `Window.MoveTo`、公开剪贴板 HTML 读 API），合并后切上游、删兜底。
5. **存储语义** → **照搬 XClip，不借重写改产品**。session/persistent 分流（persistence 关 → 附件落 `session/`，sweeper 清理；置顶/打标签即升 persistent）与 cleanup_rules（settings `app.cleanup_rules` JSON）原样移植。**PROJECT_REVIEW 指出的「持久库无界增长」是产品决策未决**——重写保持行为一致，修不修留给用户日后定。
6. **更新 feed** → **复用现有基础设施**。XClip 已有 `https://xclip.name666.top/api/v1/latest-version` + minisign pubkey（tauri.conf updater 块）。viva update 包要 Ed25519 签名 feed（latest.json + .sig）。**决定**：P5 在 name666.top 加一个签名 feed 端点（`viva feed` 签名，密钥归用户/服务器），客户端接 `update` 包；feed 基础设施算 P5 的一部分，不阻塞 P1–P4。

### 留给用户的（不阻塞排计划）

- 无。6 问全部可裁定或已有答案；「持久库增长是否修」是唯一产品决策，默认=与 XClip 一致。
