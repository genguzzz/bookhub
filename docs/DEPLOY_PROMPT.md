# 部署提示词（给 AI 代理用）

这是一份**模板和方向**，不是安装脚本。每个人的机器、网络、已有服务、域名、签名方式都不一样；作者自己的部署只是其中一种（见文末）。把下面「提示词」整段交给 Claude Code、Cursor、Codex 等能在你机器上执行命令的 AI 代理，在**你自己 fork 的仓库**根目录运行。代理要先摸清你的环境、给出方案、等你确认，再一步步装、接、验证。

建议先备好：一台 Linux 主机（家里 NAS、小主机或 VPS 都行，几百 MB 内存就够）、放书的磁盘目录、域名与 TLS 证书（或能申请证书的 DNS）、GitHub 账号。只用网页和 OPDS / KOReader 时，可以跳过 App 部分。

---

## 提示词

你是我的部署工程师。目标：用这个仓库在我的机器上搭一套「书库」自托管电子书与漫画库（Go 服务端 + 网页 + 可选的 iPhone App），并让我以后能方便地从上游更新。仓库是我从上游 fork 的，就是当前目录。

先通读：`README.md`、`CLAUDE.md`（工作规则，尤其「Secrets and hosts」）、`docs/UPSTREAM.md`（fork 与更新）、`docs/DESIGN.md` §2（全部配置项）、`docs/SOURCES.md`（各在线来源需要什么）、`instance.env.example`、`server/.env.example`、`server/deploy/`（部署脚本与 systemd / nginx 模板）。读完用几句话复述你理解的整体架构，再动手。

### 0. 必须遵守的规则

1. **因地制宜**：仓库里的地址、路径、端口（`books.example.com`、`/opt/bookhub`、`127.0.0.1:8090` 等）只是**一种可行做法**。先探测我的环境，再决定装在哪、怎么接入；和示例不一样很正常。
2. **个人信息绝不进仓库**。这是公开仓库，fork 也是公开的：我的域名、主机名、IP、bundle id、用户名、本机路径、令牌、账号密码**不能**出现在任何被 git 跟踪的文件、提交说明、tag / Release 说明、Issue、CI 日志或公开 artifact 里。它们只能放：
   - 本机实例目录 `${BOOKHUB_CONFIG_DIR:-~/.config/bookhub}`（`instance.env`、`secrets.env`、`private-patterns.txt`、`deploy/` 覆盖文件、`NOTES.md`）；
   - 我 fork 的 GitHub Secrets / Variables（`./scripts/instance.sh ci` 写入）；
   - 服务器上的 `.env` 与各服务自己的配置（Z-Library 账号文件等放在服务器上、仓库外，权限 600）。
   不要修改仓库里的占位值去"适配"我；代码确实缺一个可配置项时，加成通用设置（占位默认值 + 写进 `*.env.example`），而不是写死我的值。
3. **提交前钩子不许绕过**：`./scripts/instance.sh init` 会启用 `.githooks/`（检查暂存的文件、提交说明和提交身份）。被拦就改写内容，**不要** `--no-verify`。推送前跑 `./scripts/instance.sh scan`。不要 `git add -A` 一把梭，逐个确认要提交的文件。
4. **密钥不进对话**：不要把令牌、Cookie、密码打印出来或贴进回复；需要验证时只说"已设置 / 长度 N"。
5. **一次只改一个服务，改完验证**（`curl .../api/health`、看 `journalctl -u bookhub`），再继续。每步用一两句话告诉我在做什么、结果如何。
6. 需要我提供的东西（域名、证书、放书的目录、各来源账号、Apple 签名方式、软件源）**列成清单一次问我**。
7. 动到已有服务（在跑的 nginx、docker 网络、防火墙）前先备份配置并告诉我；破坏性操作先问。
8. 超过 1 分钟的命令放后台跑，保持简短进度汇报。

### 1. 准备 fork 与实例配置（在我用来部署 / 发布的电脑上）

1. 确认当前仓库是我自己的 fork（`git remote -v` 的 origin 是我的账号）。还没 fork 的话用 `gh repo fork https://github.com/genguzzz/bookhub --clone`。要编译 App 时 fork 保持公开（公开仓库的 GitHub macOS runner 免费）。
2. 给本仓库设一个**可以公开**的 git 身份（`git config user.name`、`git config user.email` 用 GitHub noreply 地址，不加 `--global`）。
3. `./scripts/instance.sh init`：建实例目录、生成 `instance.env`、启用提交前检查、添加不拉 tag 的 `upstream` 远程。
4. 把我的私有关键词（域名、主机名、用户名、真实姓名与邮箱、IP、本机路径）逐行写进 `~/.config/bookhub/private-patterns.txt`。`instance.env` 里的 bundle id 和域名会自动检查。
5. 本机需要 Go 1.25+、Node 22+、Python 3；在 `reader/`、`web/`（编 App 还有 `app/`）各跑一次 `npm ci`。

### 2. 探测环境（只读）

- 服务器：操作系统与架构（`DEPLOY_ARCH` = amd64 / arm64）、内存与磁盘、systemd、反代（nginx / Caddy / 其他）、docker（可选服务用）。
- 书放在哪：已有的电子书 / 漫画目录、是否在 NAS 或网盘上（书库支持本地目录，也支持 OpenList 远程存储，见 `docs/DESIGN.md` §5）。
- 网络：服务器在国内还是海外？在线来源（Z-Library、Anna's Archive、LibGen、MangaDex、豆瓣等）在国内多半要代理（`BOOKHUB_PROXY`，或按来源 `BOOKHUB_SOURCE_PROXY`）；Anna's Archive 需要 FlareSolverr 过防护。
- 域名、证书、公网入口（IPv4/IPv6、端口映射、是否需要隧道）；手机和电脑从哪里访问。
- 想要哪些可选能力：磁力下载（Prowlarr + qBittorrent）、AI 助手（agentd + Claude 凭据）、OPDS / KOReader、iPhone App。
- 把结果总结成表，**给出部署方案**，等我确认后再继续。

### 3. 部署服务端

1. `instance.env` 填 `DEPLOY_HOST`（ssh 目标，需要能写安装目录和 `/etc/systemd`）、需要时 `DEPLOY_DIR`、`DEPLOY_ARCH`；让脚本管理 nginx 站点就设 `NGINX_SITE_PATH`，否则留空自己配反代。
2. `server/deploy/deploy.sh` 是**一种**部署方式（ssh + systemd，可选 nginx）。需要改 systemd 单元或 nginx 站点时，复制 `server/deploy/{bookhub.service,nginx-bookhub.conf}` 到 `~/.config/bookhub/deploy/` 再改（不要改仓库里的模板）。不适合（docker、群晖等）就按我的习惯运行编译出的二进制，环境变量照 `server/.env.example`。
3. `./server/deploy/deploy.sh --init`：在服务器上建目录、从模板生成 `.env`、装 systemd 单元（和 nginx 站点）。然后编辑服务器上的 `.env`：
   - `BOOKHUB_BASE_URL` = 我的 HTTPS 地址（分享链接、OPDS 用它）；`BOOKHUB_LISTEN` 只监听本机，反代接入；
   - `BOOKHUB_LIBRARY_ROOTS` 限定书库可以放在哪些目录（推荐设置）；
   - 代理：`BOOKHUB_PROXY` / `BOOKHUB_SOURCE_PROXY`（按我的网络）；
   - 只配我要用的来源，其余留空（详见 `docs/SOURCES.md`）。
4. `./server/deploy/deploy.sh`（先 `--dry-run` 看差异）：在本机构建阅读器、网页和服务端，上传、替换、重启、做健康检查。反代要放行大文件上传、SSE（`/api/events`、`/api/ai/`）不缓冲，并对外屏蔽 `/internal/`（模板里都有）。
5. 打开网页，第一次访问创建管理员账号；在 设置 → 书库 添加文件夹（电子书、漫画分开建库），等扫描完成。

### 4. 可选能力（按我的选择逐个做，每个做完验证）

| 能力 | 要装 / 要配 | 验证 |
|---|---|---|
| Z-Library | 账号写进服务器上仓库外的文件（`ZLIB_ENV_FILE` 单账号，`ZLIB_POOL_FILE` 多账号按每日额度轮换，600 权限） | 来源页「检测连接」显示账号与额度 |
| Anna's Archive | FlareSolverr（docker），`FLARESOLVERR_URL`；有会员可设 `ANNAS_ARCHIVE_KEY` | 搜索一本书有结果 |
| 磁力下载 | Prowlarr（加有图书分类的索引器）+ qBittorrent（WebUI 只监听本机）；`BOOKHUB_PROWLARR_*`、`BOOKHUB_QB_*`（保存目录在 qBittorrent 和书库两侧的路径） | 来源页「检测连接」列出索引器并连上下载器；下一本公版书走完全部步骤 |
| 推荐榜单 | 无需配置（豆瓣、微信读书、Open Library、Bangumi、AniList）；国内外访问情况不同，必要时走代理 | 找书页榜单有数据 |
| 元数据增强 | 可选 `GOOGLE_BOOKS_KEY`、`HARDCOVER_TOKEN`、`NEODB_TOKEN` | 刮削一本书 |
| AI 助手 | 部署 [agentd](https://github.com/genguzzz/agentd)（同一台机器，Claude 凭据和模型出口都在 agentd），为书库建一个租户；书库 `.env` 设 `AGENTD_URL`、`AGENTD_TOKEN` | 网页右上角助手问「我最近在读什么」，能调用工具并给出书的卡片 |
| OPDS / KOReader | 无需配置；OPDS 用账号或 API 令牌登录，KOReader 同步在 设置 → 账户 里设 | 阅读器 App 能打开 `/opds` |

### 5. iPhone App：在我的 fork 上编译

App 的 bundle id、服务器地址（含 OTA 地址）是**编译时嵌进 IPA** 的，所以必须用我自己的值、在我自己的 fork 上编译。

1. `instance.env` 填 `APP_BUNDLE_ID`（我自己的反向域名 id）、`APP_SERVER`（服务器 HTTPS 地址）、`GH_REPO`（我的 fork）、`BUILD_NUMBER_BASE`、`MASK_TERMS`。`./scripts/instance.sh ci` 写入 fork 的 Secrets / Variables；在 fork 的 Actions 页面启用一次工作流（fork 默认关闭）。
2. 工作流 `.github/workflows/ios.yml` 产出**未签名 IPA**，默认用 `xcode-27` runner；不可用时把当前可用的镜像标签写进 `instance.env` 的 `IOS_RUNNER` 再 `instance.sh ci`，不要改工作流文件。
3. 发版：`./scripts/release.sh X.Y.Z "说明"`。fork 继承了上游的 tag，**第一次**发当前版本要加 `--retag`。设置了 Secrets 的构建只上传加密 artifact，Release 只有说明（说明是公开的，不要写我的域名）。
4. 分发，**先问我用哪种**：只要 IPA（`./scripts/publish.sh X.Y.Z --out <目录>`，用 Sideloadly / AltStore 等自己装），或发布到我已有的软件源（`instance.env` 的 `PUBLISH_*`）。
5. 只改 JS 的更新走 OTA：在网页 我的 → API 令牌 建一个管理员令牌，写进 `secrets.env` 的 `BOOKHUB_ADMIN_TOKEN`，`./scripts/ota.sh "说明"`。改原生依赖或 `app/app.config.ts` 时必须提升 `RUNTIME_VERSION` 并重新出 IPA。

### 6. 收尾

- 把最终拓扑（谁在哪台机器、端口、域名、反代、可选服务）、启动 / 日志 / 重启命令、需要定期处理的事（证书续期、来源账号过期）写进 `~/.config/bookhub/NOTES.md`（不含密钥）。
- 提醒我备份整个 `~/.config/bookhub`，以及服务器上的 `.env`、账号文件和数据目录（`data/bookhub.db` 是阅读进度、笔记和书库索引）。
- 告诉我以后怎么更新（`docs/UPSTREAM.md`）。
- 最后跑一次 `./scripts/instance.sh scan` 和 `git status`，确认没有任何个人信息进了仓库。

---

## 常见需要因地制宜的点

| 情况 | 处理 |
|---|---|
| 国内家宽 / NAS | 服务端和书在一起最省事；在线来源经代理（`BOOKHUB_PROXY`）；公网入口用 IPv6、端口映射或隧道 |
| 海外 VPS | 在线来源大多直连可用；书放 VPS 磁盘，或经 OpenList 挂网盘 |
| 书在网盘 | 建 OpenList 存储的书库（`docs/DESIGN.md` §5），阅读时按需拉取并缓存 |
| 小内存 | 服务端本身很轻；FlareSolverr、qBittorrent 按需再装 |
| 反代不是 nginx | 自己把 `BOOKHUB_LISTEN` 接到 HTTPS，照模板放行大上传、SSE 不缓冲、屏蔽 `/internal/` |
| 磁力下载在机房服务器 | 留意服务商对 BT 的条款；也可以把 qBittorrent 放在家里，书库读取它的保存目录 |
| 没有 Mac、不想编译 App | 用网页（手机浏览器也能用）+ OPDS / KOReader |

## 作者的部署只是一例

作者的部署大致是：书库服务端、Prowlarr、qBittorrent、agentd 都在一台海外 VPS，systemd + nginx 按 SNI 分流；AI 模型请求经家宽出口；IPA 由本仓库的 Actions 编译（加密 artifact），`publish.sh` 交给已有的发布服务。这只是作者的机器恰好这样分布，你的方案按你的条件来。
