# XClip 构建与打包备忘

Go 工具链在 `D:\Hermeswork\go\bin`（不在 PATH 时先 `export PATH="/d/Hermeswork/go/bin:$PATH"`）。
所有命令在仓库根目录执行。

## 构建

```bash
go tool viva build            # → build/xclip.exe（windows/amd64，stripped）
# 或手动：
go build -o build/xclip.exe ./cmd/xclip
```

版本通过 ldflags 注入（`viva build` 自动从 viva.toml 读 `[app] version`）；
从 checkout 直接 `go build` 时 `App.Version()` 返回 `devel`。

## 打包

```bash
# Windows zip（便携版）：
go tool viva package --target windows --format zip
#   → build/xclip-<version>-windows-amd64.zip

# Windows NSIS 安装器（需要 makensis；本机未装 NSIS 时跳过）：
go tool viva package --target windows --format nsis
#   → build/XClip-<version>-windows-amd64.exe
```

`viva.toml` 的 `[app]` 节定义 name/id/version/executable/package/icon；
icon 为 `assets/icon.png`（128×128 RGB PNG；若出现 `bad filter type` 警告，
用 filter-0 重新编码即可，见 git 历史）。

## 更新 feed

```bash
# 一次性：生成 Ed25519 私钥（写入 update.key，已 gitignore）：
go tool viva update-keygen

# 为 build/ 下的归档签名生成 latest.json + latest.json.sig：
go tool viva feed -base-url https://xssuper.github.io/xclip -key update.key

# 或一键（package + feed）：
bash scripts/make-feed.sh          # nsis+zip
bash scripts/make-feed.sh --zip    # 仅 zip（无 NSIS 时）

# 发布到 GitHub Pages（gh-pages 分支 = feed + 归档 + 官网页）：
bash scripts/make-feed.sh --zip --pages
#   或单独：bash scripts/publish-pages.sh
# 加 --readme 同时按标记渲染仓库 README（模板 README.tpl.md）并提交：
bash scripts/make-feed.sh --zip --pages --readme
# 再加 --release 打 tag（viva.toml 版本）并建/更新 GitHub release（传 build/ 归档）：
bash scripts/make-feed.sh --zip --pages --readme --release
# Pages 站点 = https://xssuper.github.io/xclip/（feedURL 常量指向其 latest.json）。
# gh-pages 分支是真空 orphan（只含构建产物，无 master 历史）。
```

feed 的公钥是 `update.key`（64 字节 Ed25519 私钥：seed ‖ 公钥）的后 32 字节，
`scripts/make-feed.sh` 结束时会打印它，并在与 `internal/uiapp/update.go` 的
`feedPublicKey` 不一致时告警（装好的客户端会忽略用别的密钥签的 feed）；换密钥
时把它写进 `feedPublicKey`。feed URL 是 `feedURL` 常量
（`https://xssuper.github.io/xclip/latest.json`，GitHub Pages 的 gh-pages 分支；换域名时改 `feedURL` 常量与 `make-feed.sh` 的 `BASE_URL`）。`update.New` 要求至少一把
公钥并总是验签——公钥与 feed 不匹配时 `Check` 记日志并保持静默，不崩溃。

## 质量门（提交前必跑）

```bash
gofmt -l .                          # 空输出
go vet ./...                        # 无输出
go tool viva vet                    # 无输出
go test ./... -count=1 -timeout 600s
go build -o xclip.exe ./cmd/xclip
```

## 提交

```bash
git -c user.name=shrs -c user.email=shrs@local commit -m "..."
```