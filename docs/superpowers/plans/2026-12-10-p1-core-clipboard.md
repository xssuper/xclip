# P1 核心剪贴板 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** XClip 重写的第一阶段：一个可用的剪贴板管理器——采集管线（与 XClip 逐字节兼容）、SQLite 存储、虚拟滚动主列表窗（搜索/类型筛选/复制粘贴/置顶/删除）、全局快捷键、托盘菜单、系统通知。

**Architecture:** 单进程 Go 应用（`app.RunApplication` + `ui.OpenWindow`）。后台 goroutine 服务（clipwatch 采集、store 存储）经 `Application.Post`/`Invalidator` 把结果交给窗口线程；UI 页面是纯函数 `page(c ui.C)` 读 model。平台缺口用 purego Win32 兜底（CF_HTML 读、SendInput 粘贴、SetWindowPos）。

**Tech Stack:** Go 1.27.5 · Viva v0.6.12（`github.com/vivaui/viva`）· modernc.org/sqlite（纯 Go SQLite）· ebitengine/purego（Win32 调用）· headless 测试（`app.NewDriver` + `headless.Session`）

**Spec:** `docs/superpowers/specs/2026-12-10-xclip-rewrite-design.md`（含构建者审查裁定：全兼容 XClip 数据格式、三语 i18n 从 P1 内建、存储语义照搬）

## Global Constraints

- Go ≥ 1.26（本机 1.27.5，`D:/Hermeswork/go/bin`，每次 terminal 调用 `export PATH="/d/Hermeswork/go/bin:$PATH"`）；Viva 钉 `v0.6.12`。
- Windows 优先：所有平台专属代码走 `_windows.go` / `platform.go` 接口 + 内存 fake，headless 测试不依赖真实 Win32。
- **数据兼容（逐字节）**：SQLite schema 对齐 XClip `database.rs`（clipboard_history 24 列、settings、entry_tags、saved_tags、cloud_sync_tombstones、cloud_sync_local_index、schema_migrations）；内容哈希 = SipHash-1-3 零密钥（Rust `DefaultHasher` 等价），向量 `b"xclip"` → `5379393474178521090`；附件名 `img_<hex>.<ext>`；E2E/同步 wire format P3 再对，但 P1 的 hash 与列名现在就对。
- **i18n**：`internal/i18n` 三语（zh/en/tw），P1 起每个 UI 字符串走 `t(key)`；语言包从 XClip `src/locales.ts`（2834 行）移植对应键。
- 内容类型集合：`text | code | url | rich_text | image | file | video`；`detect_content_type` 规则照搬 XClip `utils.rs:2436`（url 前缀/`://` 判定 → 18 个代码关键词计分 ≥2 → JSON 括号特征 → text）。
- 提交规范：`git commit` 每任务一次，消息 `p1: <task>`。
- 验证循环：`gofmt -w . && go vet ./... && go tool viva vet` → `go test ./... -count=1` → 视觉检查用 `terminal background=true` 跑 exe + `tasklist | grep -i xclip`。

## Review Focus

- **采集风暴**：剪贴板监听在粘贴/程序化写入时也会触发——重复内容必须合并而不是追加（XClip pipeline 的 dedup 阶段语义），否则列表被同一内容刷爆。→ Task 4 测试。
- **空/超长内容**：纯空白、边缘空白、>500 字符的预览截断（`TEXT_PREVIEW_MAX_CHARS=500`，截断加 `...`）、`[Image Content]` 占位——预览规则照搬 `build_entry_preview`。→ Task 3/4 测试。
- **来源应用误判**：前台窗口是 XClip 自己或系统窗口（开始菜单、Toast）时 source_app 应为空/自身，不能把 "Windows 默认" 写进历史。→ Task 5 测试（fake tracker）。
- **i18n 缺键**：任何语言包缺 key 时 `t()` 回退 zh 而不是 panic/空串。→ Task 6 测试。
- **窗口生命周期**：主窗关闭 = 退出还是隐藏到托盘？XClip 语义 = 关窗隐藏（托盘常驻），`OnCloseRequest` 拦截。测错方向用户会以为程序丢了。→ Task 11 手测记录 + Task 12 e2e。

---

### Task 1: stablehash —— SipHash-1-3 兼容哈希

**Files:**
- Create: `internal/stablehash/stablehash.go`
- Create: `internal/stablehash/stablehash_test.go`

**Interfaces:**
- Produces: `func Bytes(data []byte) uint64`、`func Text(s string) uint64`（两者都 = Rust StableHasher 输出；`Text` 走 `write_usize(len)` 前缀 + 字节，对齐 Rust `str` 的 Hash 派生：先写长度再写字节——**注意**：Rust `String::hash` 写的是 `write_length_prefix(len)` 即 `write_usize`，随后字节。以向量测试为准绳，若 `b"xclip"` 向量对不上就按 Rust 派生规则修正 `Text`）。

- [ ] **Step 1: 写失败测试** `stablehash_test.go`：`TestFrozenVector` 断言 `Bytes([]byte("xclip")) == 5379393474178521090`；`TestLengths` 对 0/1/7/8/9/15/16/17/63/64/65/1000/10000 长度字节各断言一个已知值（先用 Step 3 实现跑出来钉住，值来自实现后 Rust 侧对照——本任务以冻结向量 + 确定性为验收：同一输入两次调用相等、不同输入不相等、10000 字节确定性）。
- [ ] **Step 2: 跑测试确认失败** `go test ./internal/stablehash/ -run TestFrozenVector` → FAIL（package 不存在）。
- [ ] **Step 3: 实现** 移植 `src-tauri/src/infrastructure/stable_hash.rs`（122 行）：SipHash-1-3 零密钥，`write` 的 tail 处理、`write_usize`（LE 8 字节）、`finish`（length&0xff<<56 | tail，v2^=0xff，3 rounds d=3）。逐行对照移植，别重写算法。
- [ ] **Step 4: 跑测试确认通过**；再加一个对照测试：对 `Text("C:\\attachments\\img.png")` 与 Rust 测试同款字符串断言确定值。
- [ ] **Step 5: 提交** `git add internal/stablehash && git commit -m "p1: stablehash (SipHash-1-3, Rust-compatible)"`

### Task 2: store —— SQLite 存储层

**Files:**
- Create: `internal/store/store.go`（DB 打开/迁移/连接管理）
- Create: `internal/store/clipboard.go`（clipboard_history CRUD）
- Create: `internal/store/settings.go`（settings KV）
- Create: `internal/store/tags.go`（entry_tags、saved_tags）
- Create: `internal/store/store_test.go`、`clipboard_test.go`、`tags_test.go`
- Modify: `go.mod`（modernc.org/sqlite 已在）

**Interfaces:**
- Consumes: `internal/stablehash`（Task 1）
- Produces:
  - `type Store struct`；`func Open(path string) (*Store, error)`（path 为空 → `:memory:`；建目录；跑迁移）
  - `type Entry struct { ID int64; ContentType, Content string; HTMLContent *string; SourceApp string; SourceAppPath *string; Timestamp, CreatedAt, LastUsedAt, SortAt int64; Preview string; IsPinned bool; ContentHash int64; Tags []string; Note string; UseCount int32; IsExternal bool; PinnedOrder int64; ItemHotkey string; ItemHotkeyGlobal bool; MoveToGroupHotkey string; MoveToGroupHotkeyGlobal bool; FilePreviewExists bool }`（对齐 XClip `ClipboardEntry` + 24 列表）
  - `func (s *Store) Insert(e *Entry) (int64, error)`（id=0 自增；created_at/sort_at/timestamp 由调用方给）
  - `func (s *Store) Update(e *Entry) error`、`Delete(id int64) error`、`Get(id int64) (Entry, error)`
  - `func (s *Store) List(filter ListFilter) ([]Entry, int, error)`——`ListFilter{Query string; ContentType string; TagOnly bool; NoteOnly bool; Offset, Limit int}`；返回 (页, 总数)；排序 `is_pinned DESC, sort_at DESC`；Query 匹配 preview/content（FTS 后置，P1 用 LIKE）
  - `func (s *Store) SetPinned(id int64, pinned bool, order int64) error`、`BumpUse(id int64, at int64) error`、`SetNote(id int64, note string) error`、`SetTags(id int64, tags []string) error`
  - `func (s *Store) SettingGet(key string) (string, bool, error)`、`SettingSet(key, value string) error`
  - `func (s *Store) TagInfo() ([]TagInfo, error)`——`TagInfo{Name string; Color string; Count int}`（saved_tags 表 + entry_tags 计数；P1 先建 saved_tags(name TEXT PRIMARY KEY, color TEXT)）
  - 迁移：`schema_migrations(version INTEGER PRIMARY KEY, applied_at INTEGER)`；v1 = XClip 全表结构（照抄 `database.rs` CREATE TABLE 语句，列名列序一致）
- Test 用 `t.TempDir()` 下真文件库 + `:memory:` 两态各跑一遍关键路径。

- [ ] **Step 1: 失败测试** `store_test.go`：`TestOpenCreatesSchema`（开库后 `sqlite_master` 含 7 张表）、`TestMigrationsIdempotent`（Open 两次不报错、migrations 表 1 行）；`clipboard_test.go`：`TestInsertGetRoundTrip`、`TestListOrderPinnedFirst`、`TestListFilterByType`、`TestListSearch`、`TestListPagination`、`TestBumpUseUpdatesSortAtAndCount`、`TestSetTagsRoundTrip`；`tags_test.go`：`TestTagInfoCounts`。
- [ ] **Step 2: 跑确认失败** `go test ./internal/store/ -count=1` → FAIL。
- [ ] **Step 3: 实现** store.go（modernc/sqlite `sql.Open("sqlite", path)`；WAL；busy_timeout；迁移表驱动）。剪贴板 SQL 照 XClip `clipboard_repo.rs` 语义移植（尤其 List 的 WHERE 组合与 pinned/sort_at 排序）。
- [ ] **Step 4: 跑确认通过** `go test ./internal/store/ -count=1 -v`。
- [ ] **Step 5: 提交** `git commit -am "p1: store (sqlite, xclip-compatible schema)"`

### Task 3: attachments —— 内容寻址附件存储

**Files:**
- Create: `internal/store/attachments.go`
- Create: `internal/store/attachments_test.go`

**Interfaces:**
- Consumes: `stablehash.Bytes`
- Produces:
  - `func ImageExtensionFromMagic(b []byte) string`（GIF8→gif、PNG→png、FFD8FF→jpg、RIFF..WEBP→webp、BM→bmp、其余 ""；照搬 `database.rs:75`）
  - `func WriteAttachment(dir string, data []byte, ext string) (string, error)`（`img_<hex>.<ext>`；先写 `.name.pid.tmp` 再 rename；已存在且大小相同→直接复用；照搬 `write_attachment`）
  - `func (s *Store) SweepSessionAttachments(keep map[int64]struct{}) (int, error)`——删 `session/` 下不被引用附件，返回删除数（sweeper 语义，P1 只做文件层）
  - `func SessionRoot(dataDir string) string`（`dataDir/session`）；`func AttachmentsRoot(dataDir string) string`（`dataDir/attachments`）

- [ ] **Step 1: 失败测试** `TestImageExtensionFromMagic`（5 种魔数 + 未知）、`TestWriteAttachmentContentAddressed`（同字节两次→同一路径；改名 `img_<hex>.<ext>`；坏文件（大小不符）重写）、`TestSweepSessionRemovesUnreferenced`。
- [ ] **Step 2: 跑确认失败**。
- [ ] **Step 3: 实现**（逐行对照 `database.rs:69-115` + `clipboard_repo.rs` session 目录逻辑）。
- [ ] **Step 4: 跑确认通过**。
- [ ] **Step 5: 提交** `git commit -am "p1: attachments (content-addressed, session sweep)"`

### Task 4: clipops —— 采集管线（分类/预览/去重/入库）

**Files:**
- Create: `internal/clipops/classify.go`（detect_content_type、preview 构建、空白规范化）
- Create: `internal/clipops/pipeline.go`（Capture → Entry 管线：去重合并、rich 保形、附件落盘、hash、入库）
- Create: `internal/clipops/classify_test.go`、`pipeline_test.go`
- Create: `internal/clipops/testdata/`（需要的固定样本）

**Interfaces:**
- Consumes: `store.Store`（Task 2）、`stablehash`（Task 1）、`attachments`（Task 3）
- Produces:
  - `func DetectContentType(text string) string`（url/code/text 规则，照搬 `utils.rs:2436-2500`）
  - `func BuildEntryPreview(contentType, content string, html *string) string`（`[Image Content]`；空白规范化 `visible_whitespace_preview`；rich_text 派生；500 字符截断 + `...`；照搬 `build_entry_preview` + 常量 `TextPreviewMaxChars=500`、`HTMLPreviewMaxChars=5000`、`HTMLPreviewMaxRows=10`、`RemoteImageMaxBytes=8MB`）
  - `type CaptureInput struct { Kind CaptureKind; Text string; HTML string; ImageBytes []byte; ImagePath string; Files []string; SourceApp string; SourceAppPath string; Timestamp int64 }`、`type CaptureKind int`（`CaptureText/CaptureRichText/CaptureImage/CaptureFiles`）
  - `type Pipeline struct{ Store *store.Store; DataDir string; Dedup bool }`；`func (p *Pipeline) Capture(in CaptureInput) (store.Entry, bool, error)`——第二返回值 merged=true 表示并入已有条目（更新 sort_at/use 语义按 XClip dedup 阶段）
  - 去重语义（照搬 pipeline.rs Stage 3-5）：相同 content_hash 且非 pinned → 更新已有（sort_at=now，rich 互保：plain 再捕保留已有 html；rich 再捕 plain 升级 content_type 为 rich_text）；图片文件路径 → 拷贝字节进 attachments（persistent）或 session/（persistence off 时）
  - `func (p *Pipeline) SweepSession()`（调 attachments.SweepSessionAttachments，keep=当前 session 条目引用集）

- [ ] **Step 1: 失败测试** `classify_test.go`：url（`www.x`、`https://...`、非 ascii scheme 拒绝）、code（`function f()`、`pub fn`、JSON `{...}`、分号+花括号计分）、text；preview：500 截断、`[Image Content]`、纯空白可见化、rich_text 回退。`pipeline_test.go`：`TestCaptureTextInserts`、`TestCaptureDedupMerges`（同文本两次→1 条、sort_at 更新）、`TestCaptureRichPreservesHTML`（plain 再捕不丢 html）、`TestCaptureImageWritesAttachment`（persistent 路径 + 文件名 = img_hash.ext）、`TestCaptureFilesClassifies`（.gif→image、.mp4→video、多文件→file、其余→file）。
- [ ] **Step 2: 跑确认失败**。
- [ ] **Step 3: 实现**（对照 `pipeline.rs` 100-600 行逐阶段移植；stages 顺序 = Discovery→Transformation→Dedup→Persist）。
- [ ] **Step 4: 跑确认通过**。
- [ ] **Step 5: 提交** `git commit -am "p1: clipops pipeline (classify, preview, dedup, attachments)"`

### Task 5: platwin —— Win32 平台缺口（purego）

**Files:**
- Create: `internal/platwin/doc.go`（接口定义 + fake）
- Create: `internal/platwin/platwin.go`（接口 + 默认实现选择）
- Create: `internal/platwin/win32_windows.go`（purego 实现）
- Create: `internal/platwin/win32_test.go`（接口一致性 + fake 行为）

**Interfaces:**
- Produces:
  - `type ForegroundApp interface { Source() (name string, path string, ok bool) }`——前台窗口进程名/路径；XClip 自身窗口与系统窗口（无标题/系统类）返回 ok=false
  - `type PasteInput interface { Paste(ctrlKey bool) error }`——向焦点应用发送 Ctrl+V（`SendInput` KEYEVENTF）；`PlainPaste` 变体后续 P2 加
  - `type WindowMover interface { MoveTo(x, y int) }`——SetWindowPos NOSIZE|NOZORDER|NOACTIVATE（0x15）
  - `type ClipboardHTMLReader interface { ReadHTML() (html string, ok bool) }`——CF_HTML 读取（GetClipboardData + 解析 HTML Format 头偏移取 Fragment）
  - `func Current() Platform`——windows 返回 purego 实现，其余返回 fake（no-op + 空值）；`type Platform struct { Foreground ForegroundApp; Paste PasteInput; Mover WindowMover; HTMLReader ClipboardHTMLReader }`
  - fake：`NewFake() *Platform`（测试注入：Source 返回固定值、Paste 记录调用、MoveTo 记录坐标、ReadHTML 返回固定 html）
- 注：purego 调 user32（GetForegroundWindow、GetWindowThreadProcessId、QueryProcessImageFileNameW/psapi、SendInput、SetWindowPos、GetClipboardData、OpenClipboard、IsClipboardFormatAvailable）。`//go:build windows`。

- [ ] **Step 1: 失败测试** `win32_test.go`：`TestFakeRecordsPaste`、`TestFakeRecordsMoveTo`、`TestCurrentOnThisPlatform`（Windows 上 Current().Paste != nil；非 Windows 全 fake）、`TestReadHTMLParsesFragment`（喂固定 CF_HTML 头+fragment 字节串→取回 fragment；此测试对 fake 的解析函数跑，Win32 取数另测）。
- [ ] **Step 2: 跑确认失败**。
- [ ] **Step 3: 实现** purego：`user32.NewProc("GetForegroundWindow")` 等；CF_HTML 解析函数平台无关放 `platwin.go`（`ParseCFHTML(block []byte) string`——Header 行 `StartHTML:/EndHTML:/StartFragment:/EndFragment:` 字节偏移）。
- [ ] **Step 4: 跑确认通过**（Windows 真机上加 `TestWin32ForegroundNotSelf`：手动跑，记入提交消息）。
- [ ] **Step 5: 提交** `git commit -am "p1: platwin (purego win32 gaps)"`

### Task 6: i18n —— 三语语言包

**Files:**
- Create: `internal/i18n/i18n.go`（Locale 类型、T() 查找 + zh 回退、Set/Current 全局）
- Create: `internal/i18n/zh.go`、`en.go`、`tw.go`（从 `src/locales.ts` 移植 P1 用到的键：header、search、settings、tray、item 菜单、通知、清空确认等；**只移植 P1–P2 会用到的键**，P3+ 的键随阶段补，键名与 XClip 完全一致）
- Create: `internal/i18n/i18n_test.go`

**Interfaces:**
- Consumes: 无
- Produces: `type Locale string`（`LocaleZh/LocaleEn/LocaleTw`）；`func T(key string) string`（当前语言查表，缺键回退 zh，再缺回退 key 本身）；`func Set(l Locale)`、`func Current() Locale`、`func Load(l Locale) error`（整包切换）；键名 = XClip locales.ts 的 key（如 `search_placeholder`、`clear_history`、`settings`、`emoji_panel`…）

- [ ] **Step 1: 失败测试** `TestFallbackToZh`（en 包缺的键返回 zh 值）、`TestMissingKeyReturnsKey`、`TestSwitchLocale`、`TestP1KeysPresent`（三语各断言 ≥30 个 P1 键非空且三语同键集）。
- [ ] **Step 2: 跑确认失败**。
- [ ] **Step 3: 实现 + 移植**（从 locales.ts 抄 zh/en/tw 三段中 P1 键；`go:embed` 不需要，直接 Go map）。
- [ ] **Step 4: 跑确认通过**。
- [ ] **Step 5: 提交** `git commit -am "p1: i18n (zh/en/tw, xclip keys)"`

### Task 7: clipwatch —— 剪贴板监听服务

**Files:**
- Create: `internal/clipwatch/watch.go`
- Create: `internal/clipwatch/watch_test.go`

**Interfaces:**
- Consumes: `app.OnClipboardChange`、`app.ClipboardText/ClipboardFiles/ClipboardImagePNG/HasClipboardImage`、platwin `ClipboardHTMLReader`（CF_HTML 读取）、`clipops.Pipeline`、`platwin.ForegroundApp`
- Produces: `type Watcher struct{ ... }`；`func New(p *clipops.Pipeline, plat platwin.Platform, onData func(entry store.Entry, merged bool)) *Watcher`；`func (w *Watcher) Start() error`（注册 OnClipboardChange + 首次采集当前剪贴板）、`func (w *Watcher) Stop()`、`func (w *Watcher) Trigger()`（测试/手动注入一次采集）；内部：变更 → 读剪贴板（优先级：files > image > html+text(rich) > text，对齐 XClip listener 语义）→ source_app 经 ForegroundApp → pipeline.Capture → onData 回调（**在窗口线程外**，调用方负责 Post）；防抖：连续相同通知合并（XClip listener 注释里的 busy 场景）；`SetSelfWindow(hwnd uintptr)` 排除自身窗口触发。
- 平台注入：测试用 fake Platform + 内存 Pipeline（store :memory:）+ 手动触发 `w.Trigger()`。

- [ ] **Step 1: 失败测试** `TestCaptureTextOnTrigger`、`TestCaptureImagePriority`（同时有图片和文本→image）、`TestSourceAppFromFake`、`TestDedupAcrossTriggers`（同内容两次 trigger→merged=true 且库中 1 条）、`TestStopIdempotent`。
- [ ] **Step 2: 跑确认失败**。
- [ ] **Step 3: 实现**。注意 `app.OnClipboardChange` 的回调在事件循环线程——Capture 里的 IO（附件落盘）要 Post 到工作 goroutine（带缓冲 channel + 单 worker，修掉 XClip 每消息起线程的问题）。
- [ ] **Step 4: 跑确认通过**。
- [ ] **Step 5: 提交** `git commit -am "p1: clipwatch (clipboard listener service)"`

### Task 8: mainlist 页面 —— 主窗列表 UI

**Files:**
- Create: `internal/uiapp/mainpage.go`（主窗 page：搜索框、类型筛选、列表、条目行、详情操作）
- Create: `internal/uiapp/mainpage_test.go`
- Create: `internal/uiapp/model.go`（AppState：条目缓存、筛选、选中、分页）

**Interfaces:**
- Consumes: `store.Store.List/BumpUse/SetPinned/Delete/SetNote`、`i18n.T`、`ui.List`（虚拟滚动）、`ui.TextField`、`ui.Choice/Select`、`ui.ContextMenu`
- Produces:
  - `type MainModel struct { Store *store.Store; List ui.ListState; Search string; TypeFilter string; Selected int; ... }`
  - `func (m *MainModel) Page(c ui.C)`——布局：顶栏（搜索框 + 类型筛选 Select + 清空按钮）+ 列表（`ui.List`，行 = 类型图标 + preview 单行 + 时间 + 标签 chips + 置顶图钉）+ 空态文案
  - 行交互：单击=选中；Enter/双击=复制该条（写剪贴板 + BumpUse + 关窗/隐藏按设置）；右键菜单=复制/置顶切换/加备注/删除/打开文件（file 类型）；`m.list.Reorder` 拖拽 = 更新 sort_at（pinned 区置顶排序）
  - 搜索：TextField 绑定 `&m.Search`，Changed 时防抖 150ms 重查（`c.After` + Invalidate）；类型筛选 = `ui.Select`（全部/文本/代码/URL/富文本/图片/文件/视频）
  - 分页：`ui.Scroll` + `AtEnd()` 时 LoadMore（Limit=100 页）
  - `func (m *MainModel) Refresh()`（重查 List 并更新计数）
- 主题：P1 用 `gfx.DarkTheme()/LightTheme()` 跟随系统（`FollowSystemTheme: true`）；主题系统在 P4。

- [ ] **Step 1: 失败测试**（headless driver 模式，Task 模式同 spike）：`TestListShowsEntries`（种 3 条→页面含 preview 文本）、`TestSearchFilters`（输入 "abc"→只剩匹配行）、`TestTypeFilter`、`TestClickCopiesAndBumps`（点行→ClipboardText 相等 + use_count+1 + sort_at 前移）、`TestPinMovesToTop`、`TestDeleteRemoves`、`TestEmptyState`（0 条→空态文案 i18n 键）、`TestPaginationLoadsMore`（150 条→滚到底变 150 行可点）。
- [ ] **Step 2: 跑确认失败**。
- [ ] **Step 3: 实现**。行渲染注意：image 行显示缩略图占位（P2 真缩略图，P1 显示 `[Image Content]` + 图标）；时间格式 `time.Since` 人性化（今天=HH:MM，昨天=昨天，其余=日期）——i18n 键。
- [ ] **Step 4: 跑确认通过** + `go tool viva vet`。
- [ ] **Step 5: 提交** `git commit -am "p1: mainlist page (virtual list, search, filter, pin, delete)"`

### Task 9: 快捷键 + 托盘 + 通知（应用装配）

**Files:**
- Create: `internal/uiapp/app.go`（RunApplication 装配：主窗、StatusItem、快捷键、通知、数据目录）
- Create: `cmd/xclip/main.go`（main 入口：`uiapp.Run(dataDir)`）
- Create: `viva.toml`（`[app] name=XClip id=name.xclip package=./cmd/xclip`）
- Create: `internal/uiapp/app_test.go`

**Interfaces:**
- Consumes: Task 7 Watcher、Task 8 MainModel、`app.RegisterGlobalShortcut`、`Application.AddStatusItem`、`SendNotification`、`SetAutostart`
- Produces:
  - 全局快捷键（默认值照 XClip Windows 侧）：唤出/隐藏主窗 `Alt+C`（设置键 `app.hotkey`）、搜索模式 `Alt+F`（`app.search_hotkey`）、顺序粘贴 `Alt+V`（P2 实现行为，P1 先注册）、纯文本粘贴 `Alt+Shift+V`（P2）；快捷键串解析 `"Alt+C"` → `gfx.Modifiers|Key`（写 `parseHotkey(s string) (app.GlobalShortcut, error)`，支持 Ctrl/Alt/Shift/Super+键，大小写不敏感）
  - 托盘：`StatusItemConfig{Tooltip: "XClip", Icon: <logo RGBA 32px>, Menu: 打开 XClip / 设置…(P4 占位 disabled) / 清空记录 / 退出 XClip}`；菜单图标语言跟随（P1 中文即可，键进 i18n）；左键=切换主窗显隐
  - 关窗行为：`OnCloseRequest` → Hide（托盘常驻）；退出仅托盘菜单
  - 通知：粘贴成功/清空/同步事件发 `SendNotification`（键进 i18n；P1 只接清空与「已复制」两处，行为照 XClip）
  - 数据目录：`%APPDATA%/xclip`（`os.UserConfigDir()/xclip`；便携版语义 P5）；首启建库跑迁移
  - `func Run(dataDir string) error`——测试可注入 `headless` driver（`RunApplication` + `app.UseApplicationRunner` 模式，参照 headless/ui_open_window_test.go）

- [ ] **Step 1: 失败测试** `TestParseHotkey`（"Alt+C"→{Alt,"c"}；"ctrl+shift+v"；裸键报错）、`TestTrayMenuBuilt`（driver 下 AddStatusItem 被调、菜单 4 项、i18n 标题）、`TestCloseHidesWindow`（OnCloseRequest→Hide 而非 Close）、`TestAppBootsHeadless`（Run 在 driver runner 下开主窗+托盘不报错）。
- [ ] **Step 2: 跑确认失败**。
- [ ] **Step 3: 实现**（图标：从 XClip `src-tauri/icons` 拷 logo 生成 32px RGBA——写个一次性 `go:generate` 或直接把 PNG 解码内嵌；P1 允许纯色 placeholder 图标 + TODO 注释，P5 换正式图标）。
- [ ] **Step 4: 跑确认通过**；真机 `go run ./cmd/xclip` 看窗口+托盘（background=true + tasklist）。
- [ ] **Step 5: 提交** `git commit -am "p1: app assembly (tray, hotkeys, notifications, close-hides)"`

### Task 10: 设置页（P1 最小组）

**Files:**
- Create: `internal/uiapp/settingspage.go`（设置窗：常规=语言/快捷键/去重开关/持久化开关；数据=打开数据目录/清空历史）
- Create: `internal/uiapp/settingspage_test.go`

**Interfaces:**
- Consumes: `store.SettingGet/Set`、`i18n`、`app.SetAutostart`、`platwin`（打开目录用 `app.OpenPath`）
- Produces: `func (m *SettingsModel) Page(c ui.C)`；设置项（键名照 XClip）：`app.language`（zh/en/tw，改后即时重建托盘菜单+页面文案）、`app.hotkey`、`app.search_hotkey`、`app.deduplication`（bool）、`app.persistence`（bool，session/persistent 分流开关）、`app.autostart`（bool）、`app.max_history`（int，cleanup 上限——P1 只存不强制执行，P5 接 cleanup_rules）；`Settings` 结构体集中读写 + `func LoadSettings(s *store.Store) Settings`
- 从主窗顶栏齿轮按钮或托盘「设置…」打开（`ui.OpenWindow` 第二窗，`WindowTitled`）。

- [ ] **Step 1: 失败测试** `TestSettingsRoundTrip`（改语言→SettingGet 相等）、`TestLanguageSwitchRebuilds`（切 en 后 T() 返回英文）、`TestSettingsPageRenders`（headless：页面含各控件 label）、`TestAutostartToggle`（driver 下 SetAutostart 被调）。
- [ ] **Step 2–4: 跑失败→实现→跑通过**（同上模式）。
- [ ] **Step 5: 提交** `git commit -am "p1: settings page (language, hotkeys, dedup, persistence)"`

### Task 11: 粘贴链路（写回剪贴板 + 模拟 Ctrl+V）

**Files:**
- Create: `internal/clipops/paste.go`
- Create: `internal/clipops/paste_test.go`
- Modify: `internal/uiapp/mainpage.go`（行 Enter/双击 → Paste 链路）

**Interfaces:**
- Consumes: `app.SetClipboardText/HTML/Image/Files`、platwin `PasteInput`、`store.BumpUse`
- Produces: `func Paste(plat platwin.Platform, s *store.Store, e store.Entry, plainText bool) error`——按 content_type 写回：text/code/url→SetClipboardText；rich_text→SetClipboardHTML(html, text)；image→SetClipboardImage(附件字节)；file/video→SetClipboardFiles(paths)；`plainText` 时一律 SetClipboardText；写回后 BumpUse(id, now)；`simulatePaste` 可选（plat.Paste(ctrl)——把 Ctrl+V 发给焦点应用，XClip「粘贴到光标处」语义；P1 默认关，设置键 `app.auto_paste`）
- 注意：写剪贴板会触发自己的 watcher → `SetSelfWindow`/内容相同防抖已在 Task 7 处理，这里断言 merged。

- [ ] **Step 1: 失败测试** `TestPasteTextWritesClipboard`、`TestPasteRichWritesHTML`（fake reader 读回 html）、`TestPasteImageWritesPNG`、`TestPasteBumpsUse`、`TestPlainPasteForcesText`。
- [ ] **Step 2–4: 跑失败→实现→跑通过**。
- [ ] **Step 5: 提交** `git commit -am "p1: paste chain (write-back + bump + simulated ctrl+v)"`

### Task 12: P1 验收 e2e（headless 全链路）

**Files:**
- Create: `internal/uiapp/e2e_test.go`
- Modify: `docs/superpowers/plans/2026-12-10-p1-core-clipboard.md`（勾选验收清单）

**Interfaces:**
- Consumes: 全部 P1 包（经 `app.UseApplicationRunner` + headless session）
- Produces: `TestE2ECoreFlow`：启动应用（driver runner，内存库 + t.TempDir 数据目录）→ 模拟剪贴板文本进入（watch.Trigger 注入）→ 主窗列表出现该条 → 搜索过滤 → 点击复制 → 剪贴板内容相等 → 置顶 → 重开后仍在顶部（重开 store）→ 删除 → 空态。`TestE2EImageFlow`：图片字节 → attachments 落盘 `img_<hash>.png` → 列表 image 行 → 复制 → `ClipboardImagePNG` 相等。`TestE2EPersistence`：persistence off → session/ 附件；sweep 后孤儿删除。

- [ ] **Step 1: 写三个 e2e 测试**（断言如上）。
- [ ] **Step 2: 跑失败**（预期大部分已绿——e2e 是组装验证，红了说明包间接缝有错）。
- [ ] **Step 3: 修接缝**（通常缺：Post 时序、Invalidate、迁移顺序）。
- [ ] **Step 4: 全量验证** `gofmt -w . && go vet ./... && go tool viva vet && go test ./... -count=1`；真机冒烟：`go run ./cmd/xclip`，手工过一遍（复制文本/图片/文件、搜索、置顶、删除、托盘、快捷键、关窗隐藏、设置语言切换）。
- [ ] **Step 5: 提交 + 验收清单**（把 Review Focus 五条逐条在提交消息里注明测试名）。

---

## 后续计划（每阶段一份，P1 收尾时写）

- P2：标签/emoji/隐私打码/OTP/富文本预览/缩略图/外部编辑器/顺序粘贴（paste.go 扩展 + SendInput 完善）
- P3：WebDAV 同步（head.json/游标/tombstone/E2E 向量夹具）+ MQTT + 验证码 + LAN 传输
- P4：AI 三协议 + 11 预设 + 8 主题（gfx.Theme 移植 + Mica/Acrylic 材质）+ 自定义色
- P5：边缘停靠（MoveTo PR/兜底）/贴纸窗/紧凑预览窗/自启/防休眠/Ditto·Maccy 导入/导入导出/viva package/update feed/图标
- P6：macOS parity（NSPasteboard html 读、CGEvent 粘贴、login item）
