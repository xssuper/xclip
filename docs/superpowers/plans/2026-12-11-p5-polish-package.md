# P5 打磨与打包 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** XClip 重写的第五阶段：把 P1–P3 的功能打磨到可发布——边缘停靠、桌面贴图、复制/粘贴提示音、防休眠、Ditto 导入、密码保护的数据导出/导入、配置二维码、Ed25519 签名 feed 的自动更新、NSIS/zip 打包、关于面板，并以 headless e2e 补全验收。

**Architecture:** 全部接在既有装配上，不新起服务框架。提示音/防休眠/停靠走 viva 的 `app.PlaySystemSound`、`app.PreventSleep`、`Config.OnFrameChange` + `Window.Hide/Show`；导入器是新包 `internal/imps`（Ditto.db 只读遍历 + 去重入库），数据导出/导入是新包 `internal/xfer`（TIEZXFR 容器：pbkdf2-HMAC-SHA256 600k 派生密钥 + AES-256-GCM，header 作 AAD，逐字节对齐上游 secure_transfer.rs）；二维码用 `github.com/skip2/go-qrcode`（已入 go.mod）编码进 `gfx.Bitmap`；自动更新用 viva 的 `update` 包（`update.Client.Check/Download` + `update.Install`，Ed25519 feed）；打包用 `go tool viva package`（NSIS/zip）+ `go tool viva feed`（签名 latest.json）。版本号经 `-ldflags -X main.version=` 注入，`viva.toml` 补 `[app] version`。

**Tech Stack:** Go 1.27.5、modernc/sqlite、`github.com/skip2/go-qrcode`（二维码）、`golang.org/x/crypto/pbkdf2`（导出密钥派生）、viva `app`（PlaySystemSound/PreventSleep/OnFrameChange/Hide/Show/OpenFiles/SaveFile/Monitors）、viva `update`（Check/Download/Install/Compare/ParsePublicKey）、viva `headless`（Open/Session/Expect/Screenshot/WaitFor）、viva `cmd/viva`（package/feed/build）。

**Spec:** `docs/superpowers/specs/2026-12-10-xclip-rewrite-design.md`（P5 行 + 平台能力映射表 + 缺口 #3 `Window.MoveTo` + 裁定 #6 更新 feed）；上游参考 `D:/Hermeswork/githubs/tiez-clipboard`（`services/importers/`、`app/commands/secure_transfer.rs`、`app/window_manager.rs` 边缘停靠、`services/ui_sound.rs` + `infrastructure/bundled_sound.rs`、`features/settings/components/ConfigShareQr.tsx`）。

## Global Constraints

- 提交身份一律 `git -c user.name=shrs -c user.email=shrs@local commit`；每任务一提交 `p5: ...`；i18n 三语键随任务加（zh/en/tw 同键——P5 所需键已全部移植自 XClip locales.ts，见各任务的键名）。
- 测试全 headless：UI 用 `app.Driver`（Snapshot/Hits/Click/Paint，点击前先 Paint）；数据/格式用纯函数单测；e2e 验收用 `headless.Open` + `Session`（ClickLabel/Type/Expect/Screenshot/WaitFor）。
- 逐字节对齐上游的线上格式：TIEZXFR 容器（magic `TIEZXFR\x01` 8 字节、header 36 字节 = magic‖salt16‖nonce12、AAD = 整个 header、pbkdf2-HMAC-SHA256 迭代 600_000、密码 12–1024 UTF-8 字节、明文上限 64 MiB、行数上限 50_000、只导出 `text/code/url/rich_text` 且非 external，其余计入 excluded）。
- 提示音用 viva `app.PlaySystemSound(app.SystemSound)`（Windows = MessageBeep，无需自带 wav）；音量/开关走设置键 `app.sound_enabled`、`app.sound_paste_enabled`、`app.sound_volume`（0–1，>1 视为旧的 0–100 百分比，照上游 `sound_volume_from_setting`）。
- 停靠检测走 `Config.OnFrameChange`（Windows 上 wmMove/wmExitSizeMove 都触发，报告逻辑像素的内容矩形）；`*app.Window` 暂无 `MoveTo`（缺口 #3）——本阶段停靠 = 检测贴边 + `Hide`/`Show` 原位收展，`MoveTo` 留作 viva PR 后的升级（Ruling #27）。
- 防休眠走 `app.PreventSleep(reason) (release func(), err error)`，在同步/导出导入期间持有，结束释放。
- 二维码：`go-qrcode` 的 `qrcode.Encode(content, level, size)` 出 PNG 字节 → `image/png` 解码 → `gfx.Bitmap`（与 thumbs 同一 BGRA 约定）；隐藏直到点「显示二维码」（密码在码里）。
- 自动更新：`update.Config{FeedURL, PublicKeys, App, Channel, Current}`；`Check` 返回 `(nil,nil)` 表示不新于当前；Windows `Install` 要求 `FormatNSIS`（zip/便携版 → `ErrManagedExternally`，提示手动下载）；`update.Compare` 做 semver 比较；feed URL = `https://xclip.name666.top/api/v1/latest.json`（spec 裁定 #6：name666.top 加签名 feed 端点，`viva feed` 签名，密钥归用户/服务器——客户端只内置公钥）。
- 版本：`cmd/xclip/main.go` 加 `var version string`（`-X main.version=` 注入，缺省 "devel"）；`viva.toml` 补 `version = "0.1.0"` 与 `icon`。
- 死代码清理（上轮审计遗留，并入本阶段首个任务）：删 `clipops.CalcImageHashFromBytes`、`store.AttachmentsRoot`、`webdav.BlobPath`、`uiapp.FilterChanged`、`uiapp.RequestRecovery` 五个零调用导出函数（或接上调用者，见 Task 1）。
- `go-qrcode` 与 `x/crypto` 现为 indirect；被直接 import 后跑 `go mod tidy` 转正。

## Review Focus

1. **空/坏输入**：Ditto.db 缺失或无 `Main` 表 → discover 返回空、import 报「无法识别」而非 panic；TIEZXFR 密码 <12 字节或 >1024 → 报错；错密码 unseal → 「密码错误或档案损坏」；archive 超 64 MiB / 超 50_000 行 → 截断并计入 excluded/warning。
2. **提示音边界**：`sound_volume=0` → 静音不播；`sound_enabled=false` → 全静音；paste 音只在 `sound_paste_enabled` 时播；音量 >1 按旧百分比换算（100 → 1.0）。
3. **停靠状态机**：窗口贴边 → 收（Hide 或记录 dock）；移开/唤出 → 展（Show + 取消 dock）；最大化/最小化/DPI 变化期间 OnFrameChange 被抑制 → 不误判收展；多显示器 → 以当前显示器边界判定。
4. **更新边界**：feed 签名不匹配 → 拒收；feed.App/Channel 不符 → 拒收；`Current >= Latest` → `(nil,nil)` 不提示；便携版（zip）Install → `ErrManagedExternally` 走「手动下载」提示；feed 不可达 → 静默（不打断使用）。
5. **二维码内容**：WebDAV/MQTT/E2E 配置 JSON 含密码 → 码里带密码，故默认隐藏；配置不全（缺 URL/topic）→ 显示 emptyHint 而非空码；点「显示」后才渲染。

---

### Task 1: 死代码清理 + 版本号注入 + viva.toml 补全

**Files:**
- Modify: `internal/clipops/classify.go`（删 `CalcImageHashFromBytes`）、`internal/store/attachments.go`（删 `AttachmentsRoot`）、`internal/webdav/webdav.go`（删 `BlobPath`）、`internal/uiapp/model.go`（删 `FilterChanged`）、`internal/uiapp/recovery.go`（删 `RequestRecovery`）
- Modify: `cmd/xclip/main.go`（加 `var version string`，传入 `uiapp.Options.Version`）
- Modify: `internal/uiapp/app.go`（`Options.Version` 字段；`App.version`）
- Modify: `viva.toml`（补 `version = "0.1.0"`、`executable = "xclip"`、`icon`）
- Create: `assets/icon.png`（≥128×128，可先占位）

**Interfaces:**
- Consumes: 现有 `uiapp.Run(opts Options)`、`cmd/xclip/main.go`
- Produces:
  - `uiapp.Options.Version string`（空 = "devel"）；`App.Version() string`
  - `cmd/xclip` 的 `var version string`（`-ldflags "-X main.version=v0.1.0"` 注入）
  - `viva.toml` 的 `[app] version`/`executable`/`icon`（`go tool viva build/package` 读取）

- [ ] **Step 1: 删五个死函数** 逐个删（先 `grep -rn "<name>" --include=*.go` 确认零调用者，含测试）；若 `FilterChanged`/`RequestRecovery` 有测试引用，把测试改为直接调内联逻辑或删测试。
- [ ] **Step 2: 失败测试** `cmd/xclip/main_test.go`：`TestVersionDefaultsToDevel`——`version==""` 时 `uiapp.Options{}` 的 Version 为空、`App.Version()` 返回 "devel"。
- [ ] **Step 3: 跑测试确认失败** Run: `go test ./cmd/xclip/ -run TestVersionDefaultsToDevel -v` Expected: FAIL（Options 无 Version 字段）。
- [ ] **Step 4: 实现** `Options.Version`；`main.go` 把 `version` 传入；`App.Version()` 空则回 "devel"。`go mod tidy` 转正 qrcode/crypto（此任务先不做，留 Task 9）。
- [ ] **Step 5: 跑测试确认通过 + viva.toml** Run: `go test ./cmd/xclip/ -run TestVersion -v` Expected: PASS；手写 `viva.toml` 三字段 + `assets/icon.png` 占位。
- [ ] **Step 6: 全量门** Run: `gofmt -w . && go vet ./... && go tool viva vet && go test ./... -count=1` Expected: 全绿。
- [ ] **Step 7: 提交** `git add -A && git -c user.name=shrs -c user.email=shrs@local commit -m "p5: dead code, version injection, viva.toml"`

---

### Task 2: 提示音（复制/粘贴）

**Files:**
- Create: `internal/uiapp/sound.go`
- Modify: `internal/uiapp/settings.go`（`Settings.SoundEnabled/SoundPasteEnabled/SoundVolume` + 键 `app.sound_enabled`/`app.sound_paste_enabled`/`app.sound_volume` + Load/Save）
- Modify: `internal/uiapp/app.go`（`onCaptured` 播复制音；`a.main.Paste`/`pasteNextSequential` 播粘贴音）
- Modify: `internal/uiapp/settings.go`（设置页「剪贴板」组加声音开关 + 音量）

**Interfaces:**
- Consumes: `app.PlaySystemSound(app.SystemSound)`、`Settings` 持久化、`onCaptured(entry, merged)`、`a.main.Paste`
- Produces:
  - `Settings.SoundEnabled bool`（默认 true）、`Settings.SoundPasteEnabled bool`（默认 true）、`Settings.SoundVolume float64`（默认 1.0；`soundVolumeFromSetting` 把 >1 的值 /100）
  - `func (a *App) playCopySound()` / `func (a *App) playPasteSound()`（读设置，音量 0 或开关关 → 不播；否则 `app.PlaySystemSound(app.SoundDefault)`，paste 音受 `SoundPasteEnabled` 门控）
  - 设置页控件：`sound_effects`/`sound_effects_hint`/`paste_sound`/`paste_sound_hint`/`sound_volume` 键（已存在）

- [ ] **Step 1: 失败测试** `internal/uiapp/sound_test.go`：
  - `TestSoundVolumeFromSetting`：`"1.0"→1.0`、`"0.5"→0.5`、`"80"→0.8`（旧百分比）、`"0"→0`、`""→1.0`（默认）、`"abc"→1.0`。
  - `TestPlaySoundRespectsSwitches`：构造 App + settings；`SoundEnabled=false` → 不播（用可注入的 sounder 接口记录调用）；`SoundPasteEnabled=false` 时 paste 不播、copy 播；`SoundVolume=0` → 不播。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/uiapp/ -run "TestSound" -v` Expected: FAIL（字段/函数未定义）。
- [ ] **Step 3: 实现** Settings 三字段 + Load/Save + `soundVolumeFromSetting`；`sound.go` 的 `playCopySound/playPasteSound`（声音播放器做成包级变量 `var playSound = app.PlaySystemSound` 以便测试注入）；接线 `onCaptured`（复制音）与 paste 路径（粘贴音，照上游 `schedule_paste_sound` 在模拟按键后播——本阶段直接在 `a.main.Paste` 成功后播）。
- [ ] **Step 4: 设置页控件** 「剪贴板」组（`sectionHeader(clipboard_settings)` 之后）加 `sound_effects` 开关、`paste_sound` 开关、`sound_volume` 数字（0–100，存时 /100）；走 `m.toggle`/`numberSetting` 声明快照模式，翻转置 `changed`。
- [ ] **Step 5: 跑测试确认通过** Run: `go test ./internal/uiapp/ -run "TestSound|TestSettingsPage" -v` Expected: PASS（含既有设置页测试不回归）。
- [ ] **Step 6: 全量门 + 提交** `gofmt -w . && go vet ./... && go test ./... -count=1`；`git ... commit -m "p5: copy/paste sounds"`

---

### Task 3: 防休眠（同步/传输期间）

**Files:**
- Create: `internal/uiapp/keepawake.go`
- Modify: `internal/uiapp/network.go`（`SyncOnce` 周期/`syncNow` 期间持有）、`internal/uiapp/app.go`（`quit` 释放）

**Interfaces:**
- Consumes: `app.PreventSleep(reason string) (release func(), err error)`
- Produces:
  - `type keepAwake struct{ release func() }`；`func (a *App) holdAwake(reason string) func()`（引用计数：首次持有调 PreventSleep，返回的 release 减到 0 时真正释放；PreventSleep 出错 → 静默 no-op）
  - App 字段 `awakeHold func()` + `awakeCount int` + mutex

- [ ] **Step 1: 失败测试** `internal/uiapp/keepawake_test.go`：`TestHoldAwakeRefCount`——注入 fake PreventSleep（记录 acquire/release 次数）；两次 holdAwake → acquire 1；释放一次 → 仍持有；释放第二次 → release 1。`TestHoldAwakeErrorNoOp`——PreventSleep 返回 err → holdAwake 返回 no-op，不 panic。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/uiapp/ -run TestHoldAwake -v` Expected: FAIL。
- [ ] **Step 3: 实现** keepawake.go（引用计数 + fake 注入点 `var preventSleep = app.PreventSleep`）；`wireNetwork` 的引擎 `OnStatus` 进入 "syncing" 时 holdAwake("sync")、离开时 release；`syncNow` 同理；`quit` 释放残留。
- [ ] **Step 4: 跑测试确认通过 + 全量门 + 提交** Run: `go test ./internal/uiapp/ -run TestHoldAwake -v` PASS；`go test ./... -count=1` 全绿；`git ... commit -m "p5: prevent sleep during sync"`

---

### Task 4: 边缘停靠（检测 + 收展）

**Files:**
- Create: `internal/uiapp/edgedock.go`
- Modify: `internal/uiapp/app.go`（`Config.OnFrameChange` 接线；`App` 加 dock 状态）
- Modify: `internal/uiapp/settings.go`（`Settings.EdgeDocking bool` + 键 `app.edge_docking` + 设置页「常规」组开关 `edge_docking`/`edge_docking_hint`）

**Interfaces:**
- Consumes: `Config.OnFrameChange func(gfx.Rect)`、`Window.Frame() (gfx.Rect,bool)`、`Window.Hide()/Show()/Hidden()`、`Window.Monitors() ([]Monitor,error)`、`Monitor{X,Y,Width,Height}`
- Produces:
  - `Settings.EdgeDocking bool`（默认 false）
  - `type dockEdge int; const (DockNone/DockTop/DockLeft/DockRight)`；`func edgeTuck(frame gfx.Rect, mon app.Monitor, slack int) dockEdge`（纯函数：frame 任一边超出显示器 ≤slack 像素 → 对应边；照上游 `offscreen_tuck_edge`，slack=10）
  - `func (a *App) onFrameChanged(frame gfx.Rect)`（EdgeDocking 开 + 非最大化/最小化 → 判 edgeTuck；贴边 → 记 `a.docked` 并 `Hide`（或留 3px 缝，见 Ruling #27）；离开 → `Show` + 清 dock）
  - 状态：`a.docked dockEdge`、`a.dockHidden bool`

- [ ] **Step 1: 失败测试** `internal/uiapp/edgedock_test.go`：`TestEdgeTuck`——1920 宽屏 + 400 宽窗口：`edgeTuck({0,0,400,600}, mon, 10)==DockLeft`；`{1520,0,400,600}==DockRight`；`{0,0,1920,600}==DockNone`（满宽不算）；`{-397,0,400,600}==DockLeft`（露 3px）。`TestOnFrameChangedTogglesDock`——fake window（记录 Hide/Show）+ EdgeDocking 开：喂贴边 frame → Hidden；喂屏内 frame → !Hidden；EdgeDocking 关 → 不动。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/uiapp/ -run "TestEdgeTuck|TestOnFrameChanged" -v` Expected: FAIL。
- [ ] **Step 3: 实现** edgedock.go（纯函数 edgeTuck + onFrameChanged）；app.go 的 `Config.OnFrameChange = a.onFrameChanged`；Settings 字段 + 键 + 设置页开关（`edge_docking` 键已存在）。
- [ ] **Step 4: 跑测试确认通过 + 全量门 + 提交** Run: `go test ./internal/uiapp/ -run "TestEdgeTuck|TestOnFrameChanged|TestSettingsPage" -v` PASS；`go test ./... -count=1`；`git ... commit -m "p5: edge docking (detect + tuck/expand)"`

---

### Task 5: 桌面贴图（贴纸窗）

**Files:**
- Create: `internal/uiapp/sticker.go`、`internal/uiapp/sticker_test.go`
- Modify: `internal/uiapp/app.go`（`openSticker(e store.Entry)`；详情面板/列表菜单加「桌面贴图」项）
- Modify: `internal/uiapp/detailpane.go`（图片条目的操作行加贴图按钮，键 `pin_sticker`）

**Interfaces:**
- Consumes: `ui.OpenWindow(app, app.Config{...}, ui.PageConfig{View})`、`Window.SetAlwaysOnTop(bool)`、`Window.SetDecorated(bool, done)`、`thumbs.Thumbnail(path, maxSide)`、`app.FileIcon`
- Produces:
  - `type StickerModel struct{ Store *store.Store; Entry store.Entry; OnClose func() }`；`func (m *StickerModel) Page(c ui.C)`（无边框窗：图片缩略图居中、Esc/双击关闭、可调整大小）
  - `func (a *App) openSticker(e store.Entry)`（仅 image 条目；`OpenWindow` 带 `Title:"XClip Sticker"`、无边框、置顶；window.Close 接 OnClose）
  - 详情面板按钮键 `pin_sticker`/`pin_sticker_desc`/`close_sticker`（已存在）

- [ ] **Step 1: 失败测试** `internal/uiapp/sticker_test.go`：`TestStickerRendersImage`——seed 一个 image 条目（附件路径用 testdata 小 png）；`NewStickerModel` + headless driver Paint → Snapshot 含图片 hit/标签；`TestStickerOnlyForImages`——text 条目 → openSticker no-op（不开窗）。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/uiapp/ -run TestSticker -v` Expected: FAIL。
- [ ] **Step 3: 实现** sticker.go（StickerModel.Page：图片 + 关闭提示）；app.go openSticker（OpenWindow + SetAlwaysOnTop(true) + SetDecorated(false)）；detailpane 图片操作行加按钮（`d.Copy` 同款钩子 `d.Sticker func(e)`，app 接线 openSticker）。
- [ ] **Step 4: 跑测试确认通过 + 全量门 + 提交** Run: `go test ./internal/uiapp/ -run TestSticker -v` PASS；`go test ./... -count=1`；`git ... commit -m "p5: desktop sticker window"`

---

### Task 6: Ditto 导入器（internal/imps）

**Files:**
- Create: `internal/imps/imps.go`、`internal/imps/imps_test.go`、`internal/imps/testdata/ditto.db`（最小夹具：Main 表几行）
- Modify: `internal/uiapp/settings.go`（数据组加「导入记录」按钮 + 导入报告；键 `third_party_import*` 已存在）
- Modify: `internal/uiapp/app.go`（`openImport`：`app.OpenFiles` 选 .db → imps.Import）

**Interfaces:**
- Consumes: `modernc/sqlite`（只读打开 Ditto.db）、`clipops.DetectContentType`、`clipops.BuildEntryPreview`、`store.Store.Insert/FindByContent`、`app.OpenFiles(OpenFileOptions)`
- Produces:
  - `type Report struct{ Source string; Scanned, Imported, Duplicates, Unsupported, Failed int; Warnings []string }`
  - `func DiscoverSources() []Source`（Source{Name,Path,ModifiedAt}；Windows 探测 `%APPDATA%/Ditto/Ditto.db`、`%LOCALAPPDATA%/Ditto_WindowsApp/Ditto.db`、`%LOCALAPPDATA%/Ditto_ChocolateyApp/Ditto.db`、`ProgramFiles/Ditto/Ditto.db`、`ProgramFiles(x86)/Ditto/Ditto.db`、`%ChocolateyInstall%/lib/ditto/tools/Ditto.db`；存在且含 `Main` 表者入选，按 ModifiedAt 降序）
  - `func CanImport(path string) bool`（sqlite 打开 + `Main` 表存在 + 含 `lID/mText/oodata` 列）
  - `func Import(s *store.Store, dataDir, path string, onProgress func(Report)) (Report, error)`（遍历 Main 表 `WHERE lID>cursor ORDER BY lID LIMIT 250` 分页；每行 → content_type 探测 + preview + 去重（`FindByContent`，重复计 Duplicates 并合并结构化元数据）→ Insert；返回 Report）

- [ ] **Step 1: 失败测试** `internal/imps/imps_test.go`：
  - `TestCanImport`：夹具 ditto.db → true；空 sqlite / 无 Main 表 → false。
  - `TestImportDedups`：夹具含 2 行（1 行与库中既有内容重复）→ Imported=1, Duplicates=1。
  - `TestImportDetectsTypes`：url 行 → content_type "url"；纯文本 → "text"。
  - `TestDiscoverSources`：把夹具路径放进临时 APPDATA 结构 → DiscoverSources 找到它（测试注入根目录，不读真环境变量）。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/imps/ -v` Expected: FAIL（包未建）。
- [ ] **Step 3: 实现** imps.go（只读 sqlite + 分页遍历 + 去重入库 + Report）；测试夹具用 `modernc/sqlite` 现造（CREATE TABLE Main + INSERT 几行），不必二进制夹具。
- [ ] **Step 4: UI 接线** 数据组「导入记录」按钮 → `app.OpenFiles`（过滤 `*.db`）→ `imps.Import`（onProgress 经 `a.invalid.Post` 回 UI 线程刷新报告行）；报告渲染 Imported/Duplicates/Unsupported/Failed + warnings。
- [ ] **Step 5: 跑测试确认通过 + 全量门 + 提交** Run: `go test ./internal/imps/ ./internal/uiapp/ -v` PASS；`go test ./... -count=1`；`git ... commit -m "p5: Ditto importer"`

---

### Task 7: 数据导出/导入（TIEZXFR，internal/xfer）

**Files:**
- Create: `internal/xfer/xfer.go`、`internal/xfer/xfer_test.go`
- Modify: `internal/uiapp/settings.go`（数据组加「导出数据」/「导入数据」按钮 + 密码输入 + 报告；键 `secure_transfer*`/`export_data`/`import_data` 已存在）
- Modify: `internal/uiapp/app.go`（`app.SaveFile`/`app.OpenFiles` 接线；传输期间 holdAwake）

**Interfaces:**
- Consumes: `golang.org/x/crypto/pbkdf2`、`crypto/aes`+`crypto/cipher`（GCM）、`crypto/rand`、`crypto/sha256`（hmac）、`store.Store.List/Insert`、`app.SaveFile/OpenFiles`
- Produces:
  - `const Magic = "TIEZXFR\x01"; HeaderLen = 36; MaxPlain = 64<<20; MaxRows = 50000`
  - `type Report struct{ Transferred, Excluded int }`
  - `func Seal(plain []byte, password string) ([]byte, error)`（header=magic‖rand16‖rand12；key=pbkdf2(password, salt16, 600000, 32)；body=AES-GCM(key, nonce=header[24:36], AAD=header, plain)；输出 header‖body‖tag16）
  - `func Unseal(data []byte, password string) ([]byte, error)`（长度/magic 校验；错密码/损坏 → error）
  - `func Export(s *store.Store, path, password string) (Report, error)`（快照 text/code/url/rich_text 且非 external 的条目 → JSON Archive{entries,excluded} → Seal → 写文件）
  - `func ImportXfer(s *store.Store, path, password string, acknowledgePlaintext bool) (Report, error)`（Unseal → JSON → 逐条 Insert，去重）
  - `func supported(e store.Entry) bool`（`!IsExternal && type ∈ {text,code,url,rich_text}`）

- [ ] **Step 1: 失败测试** `internal/xfer/xfer_test.go`：
  - `TestSealUnsealRoundTrip`：Seal→Unseal 回环；错密码 → error；篡改一字节 → error；短于 36+16 → error；magic 不符 → error。
  - `TestSealHeaderShape`：`len(header)==36`、前 8 字节 == Magic、nonce 在 [24:36]。
  - `TestExportImportRoundTrip`：seed 3 text + 1 image + 1 external → Export → Report{Transferred:3, Excluded:2}；新库 ImportXfer → 3 条回来、image/external 不在。
  - `TestPasswordBounds`：<12 字节、>1024 字节 → error。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/xfer/ -v` Expected: FAIL（包未建）。
- [ ] **Step 3: 实现** xfer.go（Seal/Unseal/supported/Export/ImportXfer；Archive 的 entries 用 `store.Entry` 的 JSON 投影，字段名照上游 ClipboardEntry 的 serde 命名以便与上游/XClip-mobile 互通——至少 content_type/content/preview/html_content/source_app/timestamp/created_at/last_used_at/sort_at/is_pinned/tags/note/use_count/is_external/pinned_order）。
- [ ] **Step 4: UI 接线** 数据组「导出数据」→ 密码输入（secretSetting）→ `app.SaveFile`（默认名 `xclip-transfer.tiezxfr`）→ Export → 报告；「导入数据」→ `app.OpenFiles` → 密码 → ImportXfer（acknowledgePlaintext 走 `secure_transfer_ack` 确认）；两者期间 `a.holdAwake("transfer")`。
- [ ] **Step 5: 跑测试确认通过 + 全量门 + 提交** Run: `go test ./internal/xfer/ ./internal/uiapp/ -v` PASS；`go test ./... -count=1`；`git ... commit -m "p5: TIEZXFR export/import"`

---

### Task 8: 配置二维码（WebDAV / MQTT / E2E）

**Files:**
- Create: `internal/uiapp/qrcode.go`、`internal/uiapp/qrcode_test.go`
- Modify: `internal/uiapp/syncgroup.go`（WebDAV 组与 MQTT 组各加一个 ConfigShareQr 面板；E2E 面板加共享码）
- Modify: `go.mod`（`go mod tidy` 把 go-qrcode 转正）

**Interfaces:**
- Consumes: `github.com/skip2/go-qrcode`（`qrcode.Encode(content, level, size) ([]byte,error)`、`qrcode.Medium`）、`image/png`、`gfx.Bitmap`、`ui.Image`
- Produces:
  - `func qrBitmap(content string, size int) (*ui.Bitmap, error)`（Encode→png decode→BGRA bitmap；与 thumbs 同约定）
  - `type configQR struct{ ready bool; value string }`；`func webdavQR(st *Settings, pass string) configQR`（URL+user+base_path+password 的 JSON；缺 URL → not ready）、`func mqttQR(st *Settings, pass string) configQR`（server+port+topic+user+password；缺 server/topic → not ready）、`func e2eQR(key string) configQR`
  - `func (m *SettingsModel) configQRPanel(c ui.C, qr configQR, titleKey, hintKey, emptyKey string)`（未 ready → emptyHint；ready 且未reveal → 「显示二维码」按钮（`config_qr_reveal`）；reveal 后 → 渲染码 + `config_qr_reveal_hint`）；reveal 状态存模型（`m.qrRevealed map[string]bool`）

- [ ] **Step 1: 失败测试** `internal/uiapp/qrcode_test.go`：`TestQRBitmap`——`qrBitmap("https://x",128)` 成功、位图非空、尺寸合理；`TestQRNotReadyWhenIncomplete`——webdavQR 缺 URL → ready=false；mqttQR 缺 topic → ready=false；e2eQR("") → ready=false。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/uiapp/ -run "TestQR" -v` Expected: FAIL。
- [ ] **Step 3: 实现** qrcode.go（qrBitmap + 三个 configQR 构造 + configQRPanel）；syncgroup 三个面板插入（WebDAV 组 contentPrefsRow 后、MQTT 组 topic 后、E2E 面板后）；reveal 状态走模型字段。
- [ ] **Step 4: `go mod tidy` 转正 go-qrcode** Run: `go mod tidy && grep qrcode go.mod` Expected: 不再标 `// indirect`。
- [ ] **Step 5: 跑测试确认通过 + 全量门 + 提交** Run: `go test ./internal/uiapp/ -run "TestQR|TestSyncGroup" -v` PASS；`go test ./... -count=1`；`git ... commit -m "p5: config-share QR codes"`

---

### Task 9: 自动更新（viva update 包 + Ed25519 feed）

**Files:**
- Create: `internal/uiapp/update.go`、`internal/uiapp/update_test.go`
- Modify: `internal/uiapp/app.go`（`App.checkForUpdate()`；托盘「检查更新」项接上——现为 `Disabled:true`）
- Modify: `internal/uiapp/settings.go`（可选：关于/数据组加「检查更新」）

**Interfaces:**
- Consumes: `update.New(update.Config)`、`(*update.Client).Check(ctx) (*update.Feed,error)`、`(*update.Client).Download(ctx, asset, dir, progress) (string,error)`、`update.Install(update.InstallOptions, quit)`、`update.Compare(a,b)`、`update.ParsePublicKey(text)`、`update.FormatNSIS/FormatZIP`、`App.Version()`
- Produces:
  - `const feedURL = "https://xclip.name666.top/api/v1/latest.json"`；`feedPublicKey string`（内置公钥，base64/hex；空 = 不校验签名的开发态）
  - `func (a *App) updateClient() *update.Client`（Config{FeedURL, PublicKeys, App:"name.xclip.xclip", Channel:"stable", Current:a.Version()}）
  - `func (a *App) checkForUpdate()`（Check → nil 则无操作/提示「已是最新」；有则通知 `new_version_found` + 托盘项变为可点 → Download(NSIS asset) → Install(quit=a.quit)；`ErrManagedExternally` → 提示 `update_error_message` 手动下载；网络错 → 静默 log）
  - 托盘「检查更新」`Disabled:false` + OnSelect=a.checkForUpdate

- [ ] **Step 1: 失败测试** `internal/uiapp/update_test.go`：`TestUpdateClientConfig`——updateClient 的 Current==Version()、App/Channel 正确；`TestCheckForUpdateNoFeed`——注入 fake http（httptest 服务一个签好名的 latest.json）：版本不新 → 无通知；版本新 → 通知 `new_version_found`；`TestInstallManagedExternally`——zip asset → Install 返回 ErrManagedExternally → 走手动下载提示（fake install 记录）。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/uiapp/ -run "TestUpdate|TestCheckForUpdate|TestInstall" -v` Expected: FAIL。
- [ ] **Step 3: 实现** update.go（updateClient + checkForUpdate + 托盘接线）；公钥常量留空（开发态），feed 端点上 Task 11 部署时填。
- [ ] **Step 4: 跑测试确认通过 + 全量门 + 提交** Run: `go test ./internal/uiapp/ -run "TestUpdate|TestCheckForUpdate|TestInstall" -v` PASS；`go test ./... -count=1`；`git ... commit -m "p5: auto-update via viva update package"`

---

### Task 10: 打包（viva package NSIS/zip）+ 关于面板

**Files:**
- Modify: `viva.toml`（确认 version/icon/executable/windows 节）
- Create: `internal/uiapp/about.go`、`internal/uiapp/about_test.go`（关于窗：版本 + 链接 + 恢复默认）
- Modify: `internal/uiapp/app.go`（托盘/设置加「关于」）
- Create: `docs/BUILD.md`（构建/打包/feed 命令备忘）

**Interfaces:**
- Consumes: `go tool viva build`、`go tool viva package --format nsis,zip`、`go tool viva feed`、`App.Version()`、`app.OpenURL`
- Produces:
  - `type AboutModel struct{ Version string; OnReset func(); OnClose func() }`；`func (m *AboutModel) Page(c ui.C)`（`about_version` + 版本、`about_links`（github/website/feedback，OpenURL）、`about_reset_desc` + 恢复默认按钮）
  - `func (a *App) openAbout()`
  - `docs/BUILD.md`：`go tool viva build`、`go tool viva package -format nsis,zip`、`go tool viva feed -base-url ... -key ...` 的确切命令

- [ ] **Step 1: 失败测试** `internal/uiapp/about_test.go`：`TestAboutRenders`——headless driver Paint → Snapshot 含版本号 + `about_links` + 恢复默认按钮；`TestAboutReset`——点恢复默认 → OnReset 被调。
- [ ] **Step 2: 跑测试确认失败** Run: `go test ./internal/uiapp/ -run TestAbout -v` Expected: FAIL。
- [ ] **Step 3: 实现** about.go（AboutModel.Page + openAbout；OnReset = 清设置回默认 + persist）；托盘/设置加入口。
- [ ] **Step 4: 打包验证** Run: `go tool viva build && go tool viva package --format nsis,zip` Expected: build/ 下出 .exe + NSIS 安装器 + zip（无 icon 时 viva 会警告——确认 assets/icon.png 就位）。
- [ ] **Step 5: 跑测试确认通过 + 全量门 + 提交** Run: `go test ./internal/uiapp/ -run TestAbout -v` PASS；`go test ./... -count=1`；写 `docs/BUILD.md`；`git ... commit -m "p5: about panel + packaging docs"`

---

### Task 11: feed 部署脚本 + 公钥落位

**Files:**
- Create: `scripts/make-feed.sh`（或 .ps1：`viva feed` 的封装，读 `$VIVA_UPDATE_KEY`）
- Modify: `internal/uiapp/update.go`（`feedPublicKey` 填真公钥）
- Modify: `docs/BUILD.md`（feed 部署步骤）

**Interfaces:**
- Consumes: `go tool viva feed -dir build -base-url https://xclip.name666.top/api/v1 -key $VIVA_UPDATE_KEY -version <v> -app name.xclip.xclip -channel stable`
- Produces: `build/latest.json` + `build/latest.json.sig`；`feedPublicKey` 常量

- [ ] **Step 1: 生成密钥对** Run: `go tool viva update-keygen`（或 viva feed 的 keygen）Expected: 出私钥（存 `$VIVA_UPDATE_KEY` / 文件）+ 公钥。
- [ ] **Step 2: 写 make-feed 脚本** 封装 `viva package` + `viva feed`，参数取自 viva.toml。
- [ ] **Step 3: 公钥落位** `feedPublicKey` = 生成的公钥（base64 或 hex）；`TestUpdateClientConfig` 断言公钥可被 `update.ParsePublicKey` 解析。
- [ ] **Step 4: 跑测试 + 全量门 + 提交** Run: `go test ./internal/uiapp/ -run TestUpdate -v` PASS；`go test ./... -count=1`；`git ... commit -m "p5: update feed key + make-feed script"`

---

### Task 12: 无障碍审查 + headless e2e 补全（验收）

**Files:**
- Create: `internal/uiapp/e2e5_test.go`（P5 验收 e2e）
- Modify: 各 P5 页面（审查中发现的无障碍缺口：图标按钮缺 Tooltip/Label、hit 缺 Label）

**Interfaces:**
- Consumes: `headless.Open(app.Config, nil, headless.Options)` → `*headless.Session`（ClickLabel/Type/Expect/Screenshot/WaitFor/Close）
- Produces:
  - `TestE2EP5Sound`：headless 开设置 → 拨声音开关 → 持久化
  - `TestE2EP5Import`：headless 触发导入（注入 fake OpenFiles 结果）→ 报告渲染
  - `TestE2EP5QR`：headless 开同步组 → 点「显示二维码」→ 码渲染
  - `TestE2EP5About`：headless 开关于 → 版本 + 链接 + 恢复默认
  - 无障碍：每个新图标按钮有 Tooltip 或 Label（hit.Label 非空）

- [ ] **Step 1: 写 e2e5 四测试**（RED）Run: `go test ./internal/uiapp/ -run TestE2EP5 -v` Expected: FAIL。
- [ ] **Step 2: 实现/修缺口至 GREEN** 各页面补 Tooltip/Label；headless.Session 驱动。
- [ ] **Step 3: Screenshot 留档** 每个 e2e 测试 `session.Screenshot("build/e2e-p5-<name>.png")`（人工抽查）。
- [ ] **Step 4: 全量门** Run: `gofmt -w . && go vet ./... && go tool viva vet && go test ./... -count=1` Expected: 全绿。
- [ ] **Step 5: 提交** `git ... commit -m "p5: e2e acceptance + accessibility pass"`

---

## 后续（P5 收尾时写）

- Ruling #27（边缘停靠）：`*app.Window.MoveTo` 未导出（缺口 #3）→ 本阶段停靠 = OnFrameChange 检测 + Hide/Show 原位收展；viva PR 导出 `MoveTo` 后升级为「贴边自动推入 + 悬停拉回」（上游 `expand_from_edge_dock` 的 set_position 语义）。
- Maccy 导入器：上游仅 macOS 路径（`Storage.sqlite`）；Windows-first 本阶段只做 Ditto，Maccy 留 P6（mac parity）。
- 紧凑预览窗（CompactPreview）：上游为 macOS 面板特性（Windows 上 `configure_compact_preview_window` 直接返回 true）；本阶段不做，留 P6 或裁定砍掉。
- OTP 提取：spec P2 列了但上游无独立实现（仅 locales 文案）；随范围裁剪归 P6 复核。