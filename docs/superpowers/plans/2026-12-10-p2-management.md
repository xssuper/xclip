# P2 管理与增强 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** XClip 重写的第二阶段：条目管理增强——标签系统、emoji 面板、隐私打码、富文本/图片预览、缩略图、文件/视频条目、外部编辑器协作、顺序粘贴、快速粘贴、详情面板、设置页全量。

**Architecture:** 延续 P1：服务在 goroutine，UI 页面纯函数读 model，平台缺口走 platwin/purego。新包 `internal/emojidata`（数据）、`internal/thumbs`（缩略图）；标签/隐私/顺序粘贴扩展现有 `store`/`clipops`/`clipwatch`/`uiapp`。详情面板 = 主窗右侧分栏（`ui.Splitter`），不是第二窗。

**Tech Stack:** 同 P1（Go 1.27.5 · Viva v0.6.12 · modernc/sqlite · purego）+ `golang.org/x/image`（缩略图解码缩放）。

**Spec:** `docs/superpowers/specs/2026-12-10-xclip-rewrite-design.md`（含 2026-12-10 范围裁剪：无 AI、无局域网传输、无验证码同步）

## Global Constraints

- 数据兼容：settings 键名照 XClip（`app.privacy_protection`、`app.privacy_protection_kinds`、`app.delete_after_paste`、`app.move_to_top_after_paste`、`app.click_copy_only`、`app.sequential_mode`、`app.sequential_hotkey`、`app.plain_paste_hotkey`、`app.quick_paste_modifier`、`app.emoji_favorites`、`app.arrow_key_selection`、`app.capture_files`、`app.capture_rich_text`…）；emoji 收藏文件 `fav_<hash>.<ext>` 在 `<data>/emoji_favorites/`（DefaultHasher=SipHash-1-3，与 stablehash 同源）。
- 隐私打码规则照搬 `utils.rs contains_sensitive_info`：>5000 字符或 data: 开头跳过；kinds = url/phone/idcard/email/secret/password + 自定义正则；命中打 `sensitive` 标签。
- 顺序粘贴照 `paste_queue.rs`：队列存 id 列表，按序写剪贴板+模拟按键，`queue-finished` 语义；粘贴锁（一次一项）。
- 快速粘贴：`quick_paste_modifier`（ctrl/alt/shift/win/disabled）+ 键 1-0 → 前 N 条直接粘贴。
- i18n：新键全部进三语包（929 键已有，缺的补）。
- 验证循环同 P1：`gofmt -w . && go vet ./... && go tool viva vet` → `go test ./... -count=1` → 真机 background 跑 exe。
- 提交规范：`p2: <task>`。

## Review Focus

- **打码误伤**：短密码（8-64 字符、四类齐全、无空格）判 sensitive 但普通英文句子不能误判；自定义正则非法时跳过不 panic。→ Task 5 测试。
- **emoji 收藏去重与删除**：收藏同图不重复落盘；移除收藏删文件；fav 文件名哈希与 XClip DefaultHasher 一致。→ Task 6 测试。
- **顺序粘贴回声抑制**：队列粘贴写回的剪贴板不得再入库（echo），XClip 的 SequentialEchoStage 语义。→ Task 8 测试。
- **缩略图缓存失效**：附件被 sweep/删除后缓存缩略图同步清理（remove_cached_thumbnails 语义）。→ Task 7 测试。
- **详情面板与列表同步**：选中条目变化、备注/标签编辑后面板即时反映；split view 宽度记忆（window 尺寸持久化 P5，P2 只保证分栏可用）。→ Task 10 测试。

---

### Task 1: 设置键扩展（Settings 结构体扩容）

**Files:**
- Modify: `internal/uiapp/settings.go`（Settings 结构体 + Load/Save + 键常量）
- Modify: `internal/uiapp/settingspage_test.go`

**Interfaces:**
- Produces: `Settings` 新字段：`DeleteAfterPaste, MoveToTopAfterPaste, ClickCopyOnly, PrivacyProtection bool; PrivacyKinds []string; PrivacyCustomRules []string; SequentialMode bool; SequentialHotkey, PlainPasteHotkey, QuickPasteModifier string; ArrowKeySelection, CaptureFiles, CaptureRichText bool; EmojiFavorites []string`；键名照 XClip（`app.delete_after_paste`、`app.move_to_top_after_paste`、`app.click_copy_only`、`app.privacy_protection`、`app.privacy_protection_kinds`（JSON 数组）、`app.privacy_protection_custom_rules`（JSON 数组）、`app.sequential_mode`、`app.sequential_hotkey`、`app.plain_paste_hotkey`、`app.quick_paste_modifier`、`app.arrow_key_selection`、`app.capture_files`、`app.capture_rich_text`、`app.emoji_favorites`（JSON 数组））。布尔默认照 XClip setup.rs（delete_after_paste=false、move_to_top=true、click_copy_only=false、privacy_protection=false、sequential_mode=false、arrow_key_selection=true、capture_files=true、capture_rich_text=true；quick_paste_modifier="ctrl"；sequential_hotkey="Alt+V"；plain_paste_hotkey="Alt+Shift+V"）。

- [ ] **Step 1: 失败测试** `TestSettingsP2RoundTrip`（每字段写读回）、`TestSettingsP2Defaults`（默认值表）。
- [ ] **Step 2–4: RED→GREEN**（Load/Save 扩字段；JSON 数组用 encoding/json）。
- [ ] **Step 5: 提交** `p2: settings keys (paste/privacy/sequential/quick-paste/capture)`

### Task 2: 标签系统（store 层补全 + 条目打标）

**Files:**
- Modify: `internal/store/tags.go`（CreateTag、RenameTag、DeleteTagFromAll、GetEntriesByTag、SetTagColor 已有部分）
- Modify: `internal/store/clipboard.go`（ListFilter.Tag 已有；补 tag 计数进 TagInfo）
- Create: `internal/store/tags_ext_test.go`

**Interfaces:**
- Consumes: store.TagInfo/SetTagColor（P1）
- Produces: `func (s *Store) CreateTag(name string) error`（saved_tags INSERT OR IGNORE）、`RenameTag(oldName, newName string) error`（saved_tags + entry_tags 同步改）、`DeleteTagFromAll(name string) (int, error)`（删 saved_tags 行 + entry_tags 行，返回受影响条目数）、`GetEntriesByTag(tag string) ([]Entry, error)`、`TagColors() (map[string]string, error)`

- [ ] **Step 1: 失败测试** `TestCreateTagIdempotent`、`TestRenameTagSyncsEntries`、`TestDeleteTagFromAllCounts`、`TestGetEntriesByTag`。
- [ ] **Step 2–4: RED→GREEN**。
- [ ] **Step 5: 提交** `p2: tag store ops (create/rename/delete-global/by-tag)`

### Task 3: 标签 UI（条目打标 + 标签管理器窗）

**Files:**
- Create: `internal/uiapp/tagmanager.go`（标签管理窗：列表+计数+颜色+重命名+删除+新建）
- Create: `internal/uiapp/tagmanager_test.go`
- Modify: `internal/uiapp/mainpage.go`（行 context menu 补「标签」子菜单：现有标签打勾、添加）

**Interfaces:**
- Consumes: Task 2 store 标签操作、`ui.Modal/Menu/ColorSwatch`
- Produces: `type TagManagerModel struct{ Store *store.Store; ... }` + `Page(c ui.C)`；主窗行菜单 tag 子菜单（`menu.Sub(i18n.T("tags"), ...)`）

- [ ] **Step 1: 失败测试** `TestTagManagerRenders`（列表含已有标签+计数）、`TestTagManagerCreateRenameDelete`（driver 点击流）、`TestEntryTagMenuToggles`（行菜单打标→Get 验证）。
- [ ] **Step 2–4: RED→GREEN**。
- [ ] **Step 5: 提交** `p2: tag UI (entry tagging, tag manager window)`

### Task 4: emoji 数据 + 面板

**Files:**
- Create: `internal/emojidata/data.go`（从 `public/emoji-data.json` 移植：groups+emojis；`go:embed` emoji-data.json）
- Create: `internal/emojidata/names.go`（EMOJI_NAMES 三语名，从 emojiNames.ts 移植——1799 行数据）
- Create: `internal/emojidata/data_test.go`
- Create: `internal/uiapp/emojipanel.go`（emoji 面板窗/抽屉：分组浏览、点击复制+可选模拟粘贴、收藏 tab）
- Create: `internal/uiapp/emojipanel_test.go`

**Interfaces:**
- Consumes: `clipops.Paste`（写回+模拟）、`store`（`app.emoji_favorites` JSON）
- Produces: `emojidata.Groups() []Group`、`emojidata.Name(emoji string, locale i18n.Locale) string`；`type EmojiPanelModel struct{...}` + `Page(c)`；收藏存 `<data>/emoji_favorites/fav_<hash>.<ext>`（stablehash.Bytes）+ settings JSON

- [ ] **Step 1: 失败测试** `TestDataGroupsParse`（组数/首组名「常用」）、`TestEmojiNameLookup`（😀 zh=大笑 en=Grinning Face；未知 emoji 回退空）、`TestEmojiPanelCopies`（driver 点 😀→剪贴板写回）、`TestFavoriteAddDedup`（同图收藏两次→1 文件）、`TestFavoriteRemoveDeletesFile`。
- [ ] **Step 2–4: RED→GREEN**。
- [ ] **Step 5: 提交** `p2: emoji panel (groups, names, favorites)`

### Task 5: 隐私打码（contains_sensitive_info 移植 + 管线接入）

**Files:**
- Create: `internal/clipops/sensitive.go`
- Create: `internal/clipops/sensitive_test.go`
- Modify: `internal/clipops/pipeline.go`（transform 阶段：privacy on 且命中文本类→tags += "sensitive"）

**Interfaces:**
- Consumes: Settings（Task 1 的 PrivacyProtection/Kinds/CustomRules）——pipeline 加 `Privacy PrivacyConfig` 字段（`Enabled bool; Kinds []string; CustomRules []string`），app 在 applyPipelineSettings 同步
- Produces: `func ContainsSensitiveInfo(text string, kinds, customRules []string) bool`（照搬 utils.rs:2502：>5000 跳过、data: 跳过、url/phone/idcard/email/secret/password 七类正则 + 自定义正则逐个 try）

- [ ] **Step 1: 失败测试** `TestSensitivePhone`（`13812345678`、`+86 138-1234-5678` 命中；`12345` 不中）、`TestSensitiveIDCard`、`TestSensitiveEmail`、`TestSensitiveSecret`（`sk-` 长串、`password=...`）、`TestSensitivePassword`（`Abc123!@#` 中、`abcdefg` 不中）、`TestSensitiveURL`、`TestSensitiveCustomRule`（非法正则不 panic）、`TestSensitiveSkipsLong`（>5000）、`TestPipelineTagsSensitive`（开关 on→capture 带 sensitive 标签；off→不带）。
- [ ] **Step 2–4: RED→GREEN**（正则逐条对照 rust：phone `(?:\+?86)?[-\s\(]*1[3-9]\d{1}[-\s\)]*\d{4}[-\s]*\d{4}` 等）。
- [ ] **Step 5: 提交** `p2: privacy masking (sensitive detection + pipeline tagging)`

### Task 6: 缩略图（thumbs 包 + 行内图片）

**Files:**
- Create: `internal/thumbs/thumbs.go`（`func Thumbnail(path string, maxSide int) (gfx.Bitmap, error)`——解码 png/jpeg/bmp/gif/webp（x/image + x/image/draw 缩放），320px 上限照 `THUMBNAIL_MAX_SIDE`；缓存 `<data>/thumbs/<hash>.png`，命中直接读）
- Create: `internal/thumbs/thumbs_test.go`
- Modify: `internal/uiapp/mainpage.go`（image 行显示缩略图 `ui.Image`；file/video 行显示文件图标 `app.FileIcon`）

**Interfaces:**
- Consumes: `store.WriteAttachment` 的产物路径、`app.FileIcon`
- Produces: `thumbs.Thumbnail(path string, maxSide int) (gfx.Bitmap, error)`、`thumbs.RemoveCached(path string)`（sweep 时清缓存）、`thumbs.FitWithin(w, h, maxSide int) (int, int)`

- [ ] **Step 1: 失败测试** `TestThumbnailSizes`（1000×800 → 320×256）、`TestThumbnailCacheHit`（二次调用同路径→同 bitmap ID/字节一致、不重复解码——用 mtime 断言）、`TestThumbnailGIF`（gif 取首帧）、`TestFitWithin`、`TestRemoveCached`。
- [ ] **Step 2–4: RED→GREEN**（go get golang.org/x/image）。
- [ ] **Step 5: 提交** `p2: thumbnails (320px cache, row images, file icons)`

### Task 7: 文件/视频条目 + 外部编辑器协作

**Files:**
- Create: `internal/uiapp/fileops.go`（打开文件/文件夹/默认应用、`app.RevealPath`、文本文件预览 `read_text_file_preview` 语义：≤100KB UTF-8）
- Create: `internal/uiapp/fileops_test.go`
- Modify: `internal/uiapp/mainpage.go`（file/video 行：双击=打开、右键=打开方式/所在文件夹/复制路径；文本文件预览进详情面板）

**Interfaces:**
- Consumes: `app.OpenPath/OpenFiles/RevealPath/OpenWith`、`app.WatchDirectory`（外部编辑器回写：watch 条目文件，变化→Refresh 预览）
- Produces: `func ReadTextFilePreview(path string) (text string, truncated bool, err error)`（100KB 截断）、`func (a *App) OpenEntry(e store.Entry) error`（按类型分发）、`func (a *App) WatchEntryFile(id int64, path string)`（watch 回调→Refresh）

- [ ] **Step 1: 失败测试** `TestReadTextFilePreview`（正常/截断/非 UTF-8/缺失）、`TestOpenEntryDispatch`（file→OpenPath、image→OpenPath、text→无操作）、`TestWatchEntryFileRefreshes`（写文件→watch 回调触发 Refresh——fake wake）。
- [ ] **Step 2–4: RED→GREEN**。
- [ ] **Step 5: 提交** `p2: file entries (open, reveal, text preview, external-editor watch)`

### Task 8: 顺序粘贴 + 快速粘贴

**Files:**
- Create: `internal/clipops/seqpaste.go`（PasteQueue：id 列表、Next、echo 抑制标记）
- Create: `internal/clipops/seqpaste_test.go`
- Modify: `internal/uiapp/app.go`（注册 `app.sequential_hotkey`（Alt+V）与 `app.plain_paste_hotkey`（Alt+Shift+V）；quick paste：modifier+1..0 → 前 10 条）
- Modify: `internal/uiapp/model.go`（paste 后按 settings：delete_after_paste / move_to_top_after_paste / click_copy_only）

**Interfaces:**
- Consumes: `clipops.Paste`、platwin.Paste、Settings（Task 1）
- Produces: `type SeqQueue struct{ IDs []int64 }` + `func (q *SeqQueue) Next() (int64, bool)`、`func (q *SeqQueue) MarkEcho()`；`func (m *MainModel) AfterPaste(e store.Entry)`（delete/move-to-top/click-copy-only 三开关行为）；quick paste 注册（`quick_paste_modifier_prefix` + keys 1-0）

- [ ] **Step 1: 失败测试** `TestSeqQueueOrder`、`TestSeqQueueEchoSuppressed`（MarkEcho 后 capture 不入库——接 clipwatch 测试）、`TestAfterPasteDeletes`、`TestAfterPasteMovesTop`、`TestClickCopyOnlyNoSimulate`、`TestQuickPasteIndexes`（modifier+key→index 映射照 hotkey_cmd.rs）。
- [ ] **Step 2–4: RED→GREEN**。
- [ ] **Step 5: 提交** `p2: sequential + quick paste (queue, echo, post-paste policies)`

### Task 9: 富文本预览（HTML 渲染决策 + 表格/电子表格位图回退）

**Files:**
- Create: `internal/clipops/richpreview.go`（`RichHTMLLooksTabular`、`IsSpreadsheetLikeSource`、`PreferRichImageFallback`、`IsAnimatedGifSrc`——照 richPreview.ts 42 行）
- Create: `internal/clipops/richpreview_test.go`
- Modify: `internal/uiapp/mainpage.go` + 详情面板（rich_text 行/详情：有文本显文本；表格+电子表格来源或 GIF 动图→位图回退占位（P2 不做真渲染，位图=附件缩略图或图标占位，真 HTML 渲染 P4 主题期评估））

**Interfaces:**
- Produces: 上述四函数 + `func (m *MainModel) RichDisplay(e store.Entry) RichDisplay`（`{Mode: text|image; ...}`）

- [ ] **Step 1: 失败测试** `TestRichHtmlLooksTabular`、`TestSpreadsheetSource`（excel.exe/wps/soffice 路径）、`TestPreferRichImageFallback`（GIF→true、无文本→true、表格+excel→true、普通→false）、`TestRichDisplayDecision`。
- [ ] **Step 2–4: RED→GREEN**。
- [ ] **Step 5: 提交** `p2: rich preview decisions (tabular/spreadsheet/gif fallback)`

### Task 10: 详情面板（分栏 + 全动作）

**Files:**
- Create: `internal/uiapp/detailpane.go`（右侧详情：完整内容/图片/文件预览、备注编辑、标签编辑、复制/置顶/删除/打开/贴纸占位）
- Create: `internal/uiapp/detailpane_test.go`
- Modify: `internal/uiapp/mainpage.go`（`ui.Splitter` 分栏；选中行→详情；设置键 `app.split_view`（P2 新增，XClip 是宽度阈值自动）——P2 做手动开关+选中即显）

**Interfaces:**
- Consumes: Task 2/3 标签、Task 7 文件预览、Task 9 富文本决策、NoteModel
- Produces: `type DetailModel struct{...}` + `Page(c)`；MainModel 加 `Selected int` + `SplitView bool`；动作集照 DetailPaneActions（paste/togglePin/tags/note/open/remove/reveal——AI 动作随裁剪移除）

- [ ] **Step 1: 失败测试** `TestDetailShowsSelected`（选中→详情含 content）、`TestDetailNoteEdit`、`TestDetailTagEdit`、`TestDetailActions`（置顶/删除/复制按钮各生效）、`TestSplitViewToggle`。
- [ ] **Step 2–4: RED→GREEN**。
- [ ] **Step 5: 提交** `p2: detail pane (split view, full actions)`

### Task 11: 设置页全量（P2 组）

**Files:**
- Modify: `internal/uiapp/settings.go`（Page 扩组：剪贴板=delete_after_paste/move_to_top/click_copy_only/paste_method 显示/quick_paste_modifier；隐私=privacy 开关+kinds 多选+自定义规则；快捷键=顺序/纯文本粘贴热键显示；数据=打开数据目录+清空历史+导入导出占位）
- Modify: `internal/uiapp/settingspage_test.go`

**Interfaces:**
- Consumes: Task 1 键、`app.OpenPath(DataDir)`、ClearHistory
- Produces: 设置页分组渲染 + 每控件 Changed→Save→OnSave 链

- [ ] **Step 1: 失败测试** `TestSettingsClipboardGroup`、`TestSettingsPrivacyGroup`、`TestSettingsDataGroup`（打开数据目录按钮存在）、`TestSettingsHotkeyDisplay`。
- [ ] **Step 2–4: RED→GREEN**。
- [ ] **Step 5: 提交** `p2: settings full page (clipboard/privacy/shortcuts/data)`

### Task 12: P2 验收 e2e + Minor 清偿

**Files:**
- Create: `internal/uiapp/e2e2_test.go`
- Modify: ledger（Final minors 逐条处理或显式推迟）

**Interfaces:**
- Consumes: 全部 P2 包
- Produces: `TestE2ETagFlow`（打标→按标签筛→管理器重命名→条目同步）、`TestE2EEmojiFlow`（面板→收藏→复制）、`TestE2EPrivacyFlow`（密码捕获→sensitive 标签→列表标记）、`TestE2ESeqPasteFlow`（队列两项→顺序粘贴→echo 不入库）、`TestE2EDetailFlow`（选中→备注→标签→删除全链）；Minor 清偿：双 BumpUse（生产 Paste 钩子去重）、strftime('%%s')、tags N+1、GetClipboardSequenceNumber、GetClipboardOwner 优先、capture 错误日志、死代码清理、托盘补「清空记录/暂停记录」、Alt+V/Alt+Shift+V 注册（Task 8 已含）、设置数据组（Task 11 已含）

- [ ] **Step 1: 写 e2e2 五测试**（RED）。
- [ ] **Step 2–3: 修接缝**。
- [ ] **Step 4: 全量验证** `gofmt -w . && go vet ./... && go tool viva vet && go test ./... -count=1` + 真机冒烟（标签/emoji/打码/顺序粘贴/详情面板手测）。
- [ ] **Step 5: Minor 清偿提交**（每条或推迟都记 ledger）+ 验收清单提交消息。

---

## 后续（P2 收尾时写计划）

- P3：WebDAV 同步（head.json/游标/tombstone/E2E 向量夹具）+ MQTT + 网络恢复（验证码同步、局域网传输已裁剪）
- P4：8 主题 + 材质（Mica/Acrylic）+ 深浅色 + 自定义色（AI 已裁剪）
- P5：边缘停靠/贴纸窗/紧凑预览窗/自启/防休眠/Ditto·Maccy 导入/导入导出/viva package/update feed/正式图标
- P6：macOS parity、Linux、Web