# Fork 维护与从上游更新

给**在自己 fork 里部署、构建、发布书库**的人（以及替你操作的 AI 代理）看：仓库与个人配置怎么分工、怎么跟进上游、怎么发自己的版本。首次部署请先按 [`DEPLOY_PROMPT.md`](DEPLOY_PROMPT.md) 走完。

## 1. 仓库只有占位值，你的版本 = 上游代码 + 你的实例配置

| 值 | 放在哪 | 用在哪 |
|---|---|---|
| `APP_BUNDLE_ID`、`APP_SERVER` | `~/.config/bookhub/instance.env` → fork 的 GitHub Secrets | 编译进 IPA：bundle id、OTA 地址 `$APP_SERVER/updates/manifest`、首次打开的默认服务器 |
| `DEPLOY_HOST`、`DEPLOY_DIR`、`DEPLOY_ARCH`、`NGINX_SITE_PATH` | `instance.env` | `server/deploy/deploy.sh` |
| `IPA_PASSPHRASE`、`BOOKHUB_ADMIN_TOKEN` | `instance.env` / `secrets.env`（600） | 加密 IPA artifact、推 OTA |
| 服务端配置与各来源账号 | 服务器上的 `.env`（模板 `server/.env.example`）与仓库外的账号文件 | 服务端 |
| systemd 单元、nginx 站点的修改版 | `~/.config/bookhub/deploy/` | `deploy.sh` 优先用它们 |
| 你的域名、主机名、IP 等 | `~/.config/bookhub/private-patterns.txt` | 提交前检查（文件、提交说明、提交身份） |

只要不改仓库里被跟踪的文件，跟进上游就不会冲突。上游 Release 附带的是公共版 IPA（不含服务器地址，首次打开时填写；bundle id 取仓库变量 `PUBLIC_BUNDLE_ID`）；要把你的 bundle id、服务器地址和 OTA 地址编译进去，App 必须在你自己的 fork 上编译。

> 要编译 App 的话 fork 请保持公开：GitHub 对公开仓库的 macOS runner 免费，私有仓库按 10 倍分钟计费。

## 2. 一次性设置（每台用来部署 / 发布的电脑）

```bash
gh repo fork https://github.com/genguzzz/bookhub --clone
cd bookhub
./scripts/instance.sh init    # 实例目录、配置模板、提交前泄漏检查、upstream 远程（不拉 tag）
$EDITOR ~/.config/bookhub/instance.env
./scripts/instance.sh ci      # 写入 fork 的 Secrets / Variables（编 App 才需要）
./scripts/instance.sh check   # 看配置和缺项
```

- fork 的 Actions 默认关闭：到 fork 的 Actions 页启用一次。
- 换电脑：把整个 `~/.config/bookhub` 拷过去（它是这套部署的全部私有状态，建议备份到私有仓库或密码管理器），clone fork，再跑 `init`（不会覆盖已有文件）。
- `upstream` 远程不拉 tag：上游的 `v0.x.y` 不会进你的仓库，你的版本由你自己的 `release.sh` 打。

## 3. 跟进上游

```bash
git fetch upstream main
git log --oneline HEAD..upstream/main          # 看上游有什么新提交
git diff --stat HEAD...upstream/main           # 改了哪些部分
git merge upstream/main && ./scripts/instance.sh scan && git push
```

| 上游改了 | 你要做 |
|---|---|
| `server/`、`web/`、`reader/` | `./server/deploy/deploy.sh`（网页和阅读器内嵌在服务端二进制里，一起部署） |
| `server/internal/db/migrations/` | 部署前备份服务器上的 `data/bookhub.db`；新迁移在启动时自动执行 |
| `server/deploy/` 模板 | `./server/deploy/deploy.sh --dry-run` 看差异；有覆盖文件就把模板的变化手动并进 `~/.config/bookhub/deploy/` |
| `server/.env.example`、`docs/DESIGN.md` §2 | 新配置项默认关闭；需要时写进服务器 `.env` 并重启 |
| `app/` 只有 JS | `./scripts/ota.sh "说明"`，手机下次启动即更新 |
| `app/app.config.ts` 的 `RUNTIME_VERSION` 变了 | 必须出新 IPA：`./scripts/release.sh <版本> "说明"`，再 `publish.sh` |
| `.github/workflows/`、`instance.env.example` | 看是否有新的 Secret / Variable / 配置项，需要时 `instance.sh ci` |

## 4. 发自己的版本

- **服务端**：`./server/deploy/deploy.sh`，失败时 `--rollback` 回到上一个二进制。
- **OTA**：`./scripts/ota.sh "说明"`，只含 JS，不改原生依赖。
- **IPA**：`./scripts/release.sh X.Y.Z "说明"` 打 tag 触发 fork 的 Actions；`./scripts/publish.sh X.Y.Z --out <目录>` 解密下载，或发布到你的软件源。第一次发上游已有的版本号要加 `--retag`。

## 5. 只属于自己的定制

- 只是值不同：放实例配置，不改仓库。
- 代码缺一个可配置项：加成通用设置（占位默认值，写进 `*.env.example` 和 `docs/DESIGN.md` §2），这样也能提给上游。
- 真要改代码：在自己的分支上改，合并上游时自己解决冲突；改得通用的话欢迎提 PR。提 PR 前跑 `./scripts/instance.sh scan`，确认没有你的私有值。
