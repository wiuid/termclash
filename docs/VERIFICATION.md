# 验证记录

## 2026-12-31 · 0.1.0-dev.6

在 Rocky Linux 10.1 x86_64 上使用 Go 1.27.5，执行 `make verify`。普通测试、go vet、竞态检测、Python 语法检查和两个安装脚本的 Bash 语法检查均通过。

在临时状态目录执行 `scripts/smoke.py`，只使用回环流量。Mihomo v1.19.35 和 sing-box v1.14.10 都通过以下步骤。

- 导入本地配置，启动，保存覆写并验证 pending，重新加载，清除覆写后再加载。
- 使用两个真实二进制检查有、无管理地址排除的 TUN 配置。无 TUN 设备时仅执行配置校验。超时恢复和开发根目录限制由测试覆盖。
- 建立真实 HTTP CONNECT 隧道，传输数据，读取活动连接、总览、模式、诊断、日志和历史流量，关闭指定连接。Mihomo 另验证规则列表。
- 使用临时 HTTP 服务更新 Mihomo 订阅，验证 `--apply` 后活动模式从 rule 变为 direct，且产生备份。离线归档创建、验证和三份配置恢复通过。
- DNS 响应和可选 HTTP 探测使用本地模拟服务。TUI 预览见 [终端记录](TERMINAL.md)。

### 发布与本机升级验收

- 发布构建来自 `750620f`。在 Linux amd64 上执行 `make build bundle`，复用通过锁文件检查的已暂存内核。两个架构的归档均通过外层 SHA-256 校验。amd64 解包后通过内层校验和安装器 `--dry-run`。
- `scripts/stage-release.py` 已刷新相邻部署目录。原先失败的 README 校验已恢复，部署目录校验清单全部通过。开发目录、部署目录、系统安装目录的两份程序逐字节一致。
- Rocky Linux 10.1 上使用 `scripts/deploy-dev.sh --no-build` 从 dev.5 升级到 dev.6，保留旧二进制并恢复活动配置和系统代理。守护进程返回 dev.6，Mihomo v1.19.35 正常，未报告待生效配置。
- 本机只读验证通过 `status`、`dashboard`、`proxy groups`、`proxy mode`、`traffic`、`requests`、`traffic history day`、`rules list`、`logs`、`tun status`。总览无连接读取错误。doctor 返回 6 项 OK 和 0 项 WARN。未访问外部探测地址。
- 隔离伪终端在 60×18、80×24、120×36 三种尺寸下执行数字键 1–9、帮助和退出。离线模式均正常退出、退出备用屏幕并恢复原始终端属性。

| 架构 | 发布归档 SHA-256 |
| --- | --- |
| amd64 | `e0280ac48bd971d32f11511da9ba96d34172ccf36aa278656019c482392cde33` |
| arm64 | `b834c06328da87f33a599a8fb05858c05bed40cba9cc4ae796ecd3b9de2f5929` |

尚未进行真实 TUN 路由接管、远程 SSH 断线恢复、arm64 原生运行或独立安全审计。不可将配置校验作为上述检查的结论。

---

## 历史记录（0.1.0-dev，Windows 构建环境）

记录时间：2026-12-20（Asia/Shanghai）。本文件说明“实际验证了什么”和“还没有验证什么”，避免把单元测试通过等同于真实服务器上的内核验证。

## 1. 环境

| 项 | 值 |
| --- | --- |
| 开发/测试主机 | Windows，amd64 |
| Go | `go1.26.5 windows/amd64` |
| Linux 目标 | `GOOS=linux`，`GOARCH=amd64` 与 `arm64`，`CGO_ENABLED=0` |
| 自动化测试中的内核 | 确定性 fake Adapter + fake Process；安装器测试使用 httptest 假 GitHub Release 与本地 gzip/tar.gz |
| 发布包中的真实内核 | 官方 **Mihomo v1.19.35** 与 **sing-box v1.14.10**，Linux amd64 与 arm64 均已从 GitHub 实际下载，官方 SHA-256 校验通过并打进发布包；**未在 Linux 上执行真实内核**（本机为 Windows） |
| 真实 Rocky Linux 9 VM | 未在本工作区提供 / 未执行 |

## 2. 已执行并通过的命令

```bash
go test ./cmd/... ./internal/... -count=1
go vet ./cmd/... ./internal/...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/termclash ./cmd/termclashd
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build ./cmd/termclash ./cmd/termclashd
GOOS=linux GOARCH=amd64 go vet ./...
python -m py_compile scripts/fetch-cores.py scripts/make-bundles.py
python scripts/fetch-cores.py --arch amd64 --cache-dir .cache/cores
python scripts/fetch-cores.py --arch arm64 --cache-dir .cache/cores
python scripts/make-bundles.py --version 0.1.0-dev
# Git Bash（放行 MSYS 权限后）: bash -n scripts/install.sh 与多布局 --dry-run 测试
```

> Go 测试使用了本机已有的 Go module cache；仓库的 `go.mod` / `go.sum` 已锁定依赖。核心下载在构建时通过 Python `urllib` 直接从官方 GitHub Release 资产完成；版本、URL、SHA-256 都固定在 `packaging/cores.lock.json`。核心下载缓存位于 `.cache/cores/`（被 Git 忽略）。

## 3. 自动化覆盖

### Adapter（`internal/adapter`）

- Mihomo YAML 控制器注入：公网 controller、旧 secret、TLS/Unix/Pipe/UI 入口被替换/移除；其他字段与规则保留；空/非 mapping 配置拒绝。
- sing-box JSON 注入：已有 `experimental.cache_file`、`clash_api.store_selected`、outbounds 保留；控制器改为回环并带新 secret；缺 `experimental` 自动创建；类型错误/非法 JSON/尾随内容拒绝。
- `BuildRuntime` 不修改源 Profile 文件，运行时副本写盘。
- Clash API：`/proxies` 解析、GLOBAL 优先、URLTest 不被标为可手动选择、历史延迟映射、`unknown/alive/failed` 三态（`alive:null`+空 history 为未测，显式 `alive:false` 或最近历史 `0` 为失败）及嵌套策略组类型识别。
- `PUT /proxies/{name}` 请求体与路径转义、404 映射 `failed_precondition`。
- 延迟：`timeout=5000`、测试 URL 编码、`404→not_found`、`504→failed_precondition`、非 http(s) URL 拒绝。
- 健康：`/version` 404 时回退到认证 `/proxies`；401 不回退；认证头检查；非回环 API 地址拒绝。
- 连接 API（新增）：`/connections` 的 totals、metadata（含 `processPath` 回退）、chains/rule/流量/开始时间映射；空连接正规化为 `[]`；按 Start 倒序；请求使用认证头；`DELETE /connections/{id}` 的路径转义、204 成功、404→`not_found`、其他状态→`failed_precondition`。两个适配器都将新方法委托到共享 Clash 客户端。
- 本地代理端点（新增）：Mihomo YAML 的 mixed-port / port+socks-port / 仅一种 / 0 / 非法端口 / 无入站；sing-box JSON 的 mixed/http/socks、首个可用优先、通配/省略 listen 映射到 127.0.0.1、明确非回环 listen 跳过、非法 JSON/无可用入站→`failed_precondition`；返回 URL 仅 `http://127.0.0.1:<port>` 或 `socks5h://127.0.0.1:<port>`。
- 模式控制（新增）：Mihomo 认证 `GET /configs` 的 mode 解析、`PATCH /configs` 请求体与认证头、模式小写规范化、非法模式/非 2xx/解码错误映射；sing-box 明确不实现 `ModeController`（负向断言）。
- 策略组顺序（新增）：Mihomo `ProxyGroupOrder` 从 runtime YAML 读取 `proxy-groups` 声明顺序，sing-box `ProxyGroupOrder` 从 runtime JSON 的 `outbounds` 数组恢复组顺序（筛选 selector/urltest/fallback/load-balance，含缺失/非法文件错误）；核心 `reorderProxyGroups` 验证按订阅顺序重排、未知组保留在 API 顺序、`GLOBAL` 始终最后且不丢组。
- `core.Manager` 的 `Connections/CloseConnection/ProxyEndpoint` 路径与错误（无活动核心、空连接 ID、缺少可选能力、空 runtime 路径）由新增测试覆盖；daemon Service 对三个新 RPC 的正常分发、参数校验/错误传播/无核心错误也有测试。

### Profile Manager（`internal/profile`）

- URL 添加：保存元数据、定时字段、调度时间、目标核心校验一次；resolve by name。
- **HTML 错误页更新**：`<!DOCTYPE html>…502` 被拒绝，旧 config 字节完全不变，成功时间戳不变，记录失败/下次重试，且不产生备份。
- **核心校验失败更新**：fake core 拒绝候选，旧 config 不变，失败记录；之后有效更新成功替换，并保留包含旧内容的备份。
- `Replace` 校验失败不改文件、不产生备份。
- 本地导入、Validate、Replace、Backups、Restore、路径穿越备份 ID 拒绝、Delete 后 `not_found`。
- profile 名称歧义（同名两个 Profile）返回 `invalid_argument`，按 ID 仍可解析。
- 自动更新：关闭/开启保留已保存间隔；显式间隔覆盖；过短间隔拒绝；本地 Profile 开启自动更新返回 `failed_precondition`。
- 调度 `UpdateDue`：未到期不更新；到期只更新 auto URL Profile；失败仍推进下次时间、不阻塞后续；成功更新内容并记录成功。
- 非法名称/URL/core 在 fetch 前拒绝。
- 订阅配额（新增）：`Subscription-Userinfo` 解析的大小写/空格/缺失项/负数/非法值/溢出/逗号/引号/重复项；`HTTPFetcher.FetchWithHeaders` 保留原 `Fetch` 接口；AddURL/成功 Update 保存 upload/download/total/expire，无头或纯 Fetcher 的 Update 重置为零，失败更新保留旧配额，本地导入不伪造配额。

### Core Manager（`internal/core`）

- **Start/Stop**：落盘 active 与 0600 状态、注入的运行时副本、源 Profile 不含密钥、API 仅回环；第二次 Start 被拒绝且不产生第二个进程；Stop 后 Active/State 清空、LastExit 正常、runtime 副本删除；重复 Stop 为 no-op。
- **切换失败回滚**（关键场景）：目标核心配置含 `FAIL_HEALTH`，目标进程启动后健康检查失败。验证：返回 `switch_failed`、`rolled_back=true`、活动核心/Profile 恢复为旧值、**API 端口与密钥保持原值**、启动新旧核心进程、旧配置字节在 rollback runtime 中、进程启动序列为旧→目标→恢复旧；随后可正常 Stop。
- **切换成功**：同一端口、新进程、核心与 Profile 切到目标；成功切换清除旧退出记录。
- **启动健康失败清理**：无残留 active、无残留 runtime 文件、进程被终止。
- **Restart**：同一 Profile、同端口、同密钥、新 PID、两次启动；可正常 Stop。
- **异常退出检测**：模拟子进程错误退出后 Active 清空、`LastExit.Abnormal=true`、原因包含错误、状态文件 Active 清空。
- **切换前校验**：目标运行时校验失败时旧核心保持运行，目标进程从未启动。
- 无活动核心直接 Switch 等于启动目标。
- 实时流量采样（新增）：首样本零速率、第二样本按累计差值/耗时计算 B/s、峰值保持、核心计数回退/重置、间隔过短跳过、历史最多 60 条且顺序正确、活动核心身份变化重置；`Dashboard` 集成快照与模式失败隔离测试。
- 代理组顺序（新增）：Manager 的 `ProxyGroups` 通过可选 `ProxyGroupOrderer` 与核心重排逻辑配合；单元测试覆盖 Mihomo/sing-box 顺序恢复、`GLOBAL` 置尾和无顺序回退。
- 登录 shell 系统代理文件（新增，全部指向临时 `systemProxyPath`，不写真实 `/etc`）：启用且活动核心有回环入站时内容/单引号转义/`TERMCLASH_PROXY_ACTIVE=1` 标记/文件权限 0644/`Applied` 状态正确；停止、异常退出、切换停止与关闭开关都会移除；启用中再次启动/重启/切换/回滚或 daemon 健康 reattach 自动重建；停止且开关仍开启显示 pending 并在下次启动重建；无活动核心/无入站/非回环/写失败返回错误并保留旧状态；`last_profile_id` 持久化在成功启动/切换/回滚后更新、Stop 不清除，旧 state 可回退；daemon 启动 reconcile 清理无健康 active 的过期文件。
- 交互 bash prompt hook（`scripts/install.sh` 的受管 `/etc/bashrc` / `/etc/bash.bashrc` 块）：`bash -n scripts/install.sh` 通过；在 Git Bash 下用临时 bashrc 脚本模拟 source → 写 env 文件 → 执行 `PROMPT_COMMAND` → 删除 env 文件 → 再执行 `PROMPT_COMMAND`，验证变量自动加载与按 marker 自动 unset、重复 source 不重复添加 hook、原有 `PROMPT_COMMAND` 保留；初始已有 bash 需一次性 source 的边界在真实服务器 smoke 中验证。

### Core Installer（`internal/core`）

- 使用 httptest 模拟 GitHub Release API 与资产服务器（不访问外网）：
  - Mihomo `.gz`：验证 release asset digest，解压出二进制，调用可替换的验证 hook，安装结果、版本、SHA-256、列表、BinaryFor 正确；第二次安装 `AlreadyInstalled=true` 且资产下载计数仍为 1。
  - sing-box `.tar.gz`：嵌套目录中的 `sing-box` 被正确提取。
  - 摘要不匹配：返回 `update_failed`，不安装任何版本，临时安装目录清理；未下载缺失摘要的资产。
- 版本参数规范化与白名单、平台/架构白名单、半版本排序、超范围输入拒绝。

### RPC / Daemon（`internal/daemon`）

- 真实 Unix Socket 起 Server → RPC Client 调用 status；未知方法（含 `"rm -rf /"` 字符串作为方法）返回 `invalid_argument`；Linux 上 Socket 权限 `0600`。
- 客户端在 handler 运行中断开连接，handler 仍执行到完成（通过 channel 协同验证）。
- `--socket` 路径若已存在且不是 Unix Socket：拒绝并保留原文件。
- App/Service 对象图：新 root 的 status、core.list、profile.list、无活动核心 stop、无活动核心 proxy.groups 错误、未知 `system.exec` 拒绝、损坏参数 JSON 拒绝。
- `dashboard.snapshot`、`proxy.mode.set`、`system.proxy.set` 的 daemon 分发/参数校验/错误传播/无活动核心路径；`status.get` 返回 `last_profile_id` 与 `system_proxy`；模型/RPC 常量与超时预算测试。

### CLI（`internal/cli`）

- 全局参数位置任意、`--socket`/`--lang` 缺值/非法值拒绝。
- 帮助文本、未知命令退出码 2、`--json` 错误输出解析、退出码映射（2/3/4/5/6/7/8/1）。
- **真实 Unix Socket 的 JSON 端到端**：`status`、`core list`、`profile list`、`core stop`、非法 core 安装（退出 2 + JSON 错误）、无活动核心 `proxy groups`（退出 5 + hint）。
- 不存在的 Socket：退出码 3、JSON `daemon_unavailable` 与 hint、stdout 为空。
- 表格在 CJK 宽度下的对齐（显示宽度，不是字节数）。
- `env` 的 shell 单引号转义单元测试（正常 URL 与含单引号字符串）；`env` RPC 路径由 daemon/adapter 测试覆盖。

### TUI（`internal/tui`）

- 四种尺寸（`80×24`、`60×18`、`100×30`、`120×36`）× 两种语言 × 四个页面：渲染行数精确等于终端高度、每行（剥离 ANSI 后）的显示宽度精确等于终端宽度、没有每帧全屏清屏序列。
- 中文/English 仪表盘包含控制中心、运行中、Profile、核心摘要、订阅与更新、运行记录、下一步；**断言不出现** `KB/s`、`MB/s`、实时流量、活跃连接等未实现数据；URL 中 `TOPSECRET`/`ANOTHER` 不出现。
- Profiles 卡片：已同步/自动间隔、本地、失败错误摘要、URL 脱敏。
- Proxies：Selector 组显示真实延迟与“可手动切换”；第二个真实组为 URLTest 时必须显示“由核心自动选择，不能手动切换”，且不出现“可手动切换”；English 同样检查。
- 无活动核心：代理页显示不可用与启动引导。
- Cores：运行状态、两张内核卡、版本、单核心约束、最近退出。
- 模态：`a` 打开添加订阅 → 输入名称/URL → Tab 到核心 toggle → 空格切 `sing-box` → Esc；`?` 帮助含 FlClash、真实能力边界、CLI 编辑提示；任何键关闭帮助。
- Picker：只列出目标核心的 Profile（数量与名称）、`↓` 选择、Esc；确认框 `n` 取消；`l` 切到中文并重新渲染。
- 连接错误页（daemon offline / systemctl 提示 / 重试）与 `40×10` 的 too-small 提示；宽度精确 40。
- 手动预览入口 `TERMCLASH_PREVIEW=zh|en go test ./internal/tui -run TestPreviewForManualReview -v` 已运行查看过中文与 English 仪表盘/配置/代理/内核布局。
- **语言记忆**：`resolveStartupLang` 的优先级（显式 `--lang` > 已保存 > `TERMCLASH_LANG` > locale）逐表验证；偏好文件原子保存与重新读取、schema/lang JSON、目录内无临时残留；损坏文件按缺失处理且下一次保存会修复；`l` 切换写入文件、模拟下一会话仍沿用、再次切换覆盖保存；保存失败时当前会话仍切换并显示红色错误提示。文件实际位于临时目录（测试不写入真实用户配置）。
- **鼠标**：`parseSGRMouse` 对左键按下/释放、滚轮码、非法序列的解析；通过渲染生成的 hitbox 用真实鼠标事件点击验证——侧栏切页、`?` 行打开/点击帮助内容关闭、`l` 行切换并持久化、配置卡选择、内核卡首次选择/再次打开配置选择器、选择器列表项与取消按钮、节点选择、策略组条下一组、自动组再次点击只提示不可手动切换、表单字段聚焦与核心 toggle、取消/关闭按钮、右键/滚轮/中键忽略、busy 时点击忽略。`Enter`、`q`、`t` 等键盘路径仍由原有测试覆盖。

- **新增三页（请求/流量/工具）**：用样例 `ConnectionSnapshot` 与备份列表验证摘要卡/累计数字、活动连接两行条目、目标/出口聚合条形图（含真实 `█/░`）、空连接、无活动核心、API 错误状态；请求页 `x` 打开关闭确认、确认文案含选中目标、Esc 取消；工具页点击/方向键选择备份、`Enter` 打开恢复确认、`q` 取消、`←→` 切换配置后显示加载态；中文/English 与 `60×18` 最小尺寸下所有新页仍精确等宽等高。
- **模态键盘焦点**：确认框/选择器 `←→` 在 `[ 确认 ]` 与 `[ 取消 ]` 间移动焦点、`Enter` 激活当前按钮；`q` 可取消确认框、选择器、错误框和帮助，但表单文本输入中的 `q` 仍是普通字符；`Enter` 在空表单上触发同样的必填校验并保留弹窗；无注入 client 时确认动作显示错误提示而不发起 RPC。
- **总览 v2（新增）**：电源默认焦点、Space/Enter/点击直接启停且无确认对话框（`x/r` 也直接执行）；停止时优先启动上次/唯一 Profile、无已知 Profile 只打开选择器；`←→/↑↓` 在电源→模式按钮→系统代理→最近连接→策略组间循环；模式按钮鼠标/键盘直调、系统代理开关鼠标/键盘直调；sing-box 不支持模式时显示说明且不注册模式 hitbox；系统代理 `关/开/开(待生效)` 三态；真实速度/峰值/累计/sparkline、套餐配额与出口/最近连接/策略组摘要；点击/Enter 最近连接与策略组卡跳转请求/代理页；停止态提示直接启动；最小 `60×18` 下总览仍精确等宽等高。
- **代理页延迟、排序与显示（新增）**：延迟升序排序（未测/失败置底）且选中节点/滚动保持；`[ 全量测延迟 ]` 按钮 + `T` 键可用；真实 Unix Socket + fake RPC handler 集成测试：3 个节点中 2 个返回延迟、1 个失败 → 3 次 `proxy.test` 调用、成功/失败汇总、节点按 `50/300/—` 排序、失败节点标记为 failed 并置底、选中节点仍为原节点；并发上限 ≤8；无 client 时 `T` 只显示错误提示不弹模态。样例代理组顺序改为订阅式的 `Proxies → Auto → GLOBAL`，验证默认组是 `Proxies` 不再是 `GLOBAL`。新增显示测试覆盖：当前节点 `✓` 与光标 `▸` 区分、进入组时光标落到 `now`、真实节点数与嵌套策略组数分开计数、未测/可用/失败状态符号、`i` 详情框显示完整长名称、节点/组名中的 ANSI/OSC/控制字符在宽度计算与输出前被剥除；`textutil`、`safety.RedactText` 与 CLI 表格各有独立净化单测。节点列表表头改为 `▸/✓/●`，测试断言选中行 `▸ ✓ ●` 三列各自保留空格且节点列固定从第 6 列开始；真实 PTY 抓帧确认列对齐、无 `✓●` 粘连。CLI `proxy nodes` 默认只输出订阅首个策略组（真实服务 34 行，仅 `节点选择`），`--all` 保留全部策略组 102 行，`--group` 仍按名称过滤。

### 安装器与发布包（`scripts/install.sh` / `make bundle`）

- `bash -n scripts/install.sh` 语法检查通过（Windows 上的 Git Bash；在放行 MSYS 所需权限后执行）。
- **开发版滚动部署（`scripts/deploy-dev.sh`）**：`bash -n` 通过；真实 systemd 环境连续执行两次，版本号从 `0.1.0-dev` 自动递增为 `0.1.0-dev.1`、`0.1.0-dev.2`，每次均原子替换 `/usr/local/bin`、备份旧二进制、重启 `termclashd.service`、恢复活动 Profile `p_633c91e4da` 并保持 Mihomo `127.0.0.1:7890` 可用；`make -C dev -n build VERSION=0.1.0-dev.42` 验证显式版本覆盖；`python3 -m py_compile scripts/make-bundles.py` 通过。
- 用一个只返回 `Linux` / `x86_64` 的 fake `uname` 在 Git Bash 下跑 `--dry-run` 布局测试，14 项全部通过（更新为带随包内核后的版本）：
  - 本轮新增：`--dry-run` 额外输出将在 `/etc/bashrc`（及存在时的 `/etc/bash.bashrc`）安装交互 bash 代理 hook 的计划；安装/卸载路径中的受管 hook 块与 env 文件清理已通过 `bash -n` 与临时 bashrc 写入函数幂等 smoke（见 Core Manager 段）。
  - `--from` 指向扁平二进制目录（无 cores，输出 `bundled cores = NONE`）、源码仓库根（内部 `dist/termclash-linux-amd64/`，检测到 cores）、解压后的架构目录、架构目录本身、`--from=...` 形式；
  - 不传 `--from` 时，源码仓库 `scripts/install.sh` 默认找到仓库 `dist/` 的二进制与 cores；
  - 把 `install.sh` 单独复制到只有两个扁平二进制的目录（带 cores，模拟复制到 `/root` 的用户场景），脚本用**内嵌 systemd unit**并检测到 `bundled cores`；
  - 对真实的 amd64 发布包解压目录运行 `bash install.sh --dry-run`：识别同目录二进制、内嵌 unit 与 `cores/`（输出 `bundled cores = ...`）；
  - 仅有源码/文本文件的目录：退出非零，列出搜索过的路径，提示先构建/复制 `dist/`；
  - 两个文件名存在但不是 Linux ELF 的目录：退出非零，明确指出不是 ELF；
  - `--from` 不存在：明确“not a directory”；
  - `--help` 和 `--uninstall --dry-run` 正常。
- 这些是 `--dry-run` 与语法层面的验证；**未在真实 Linux/systemd 主机执行安装或卸载**（见下节）。
- 构建脚本实际运行（Windows 上的 Python 3.14）：
  - `fetch-cores.py` 下载四个官方 Release 资产并按 `packaging/cores.lock.json` 的 SHA-256 全部校验通过：
    - Mihomo amd64：归档 22,748,602 B → 内核 61,939,838 B，binary SHA-256 `0f3f476f…c92f4a`；arm64：内核 57,344,126 B，`482a2c24…29db13`。
    - sing-box amd64：归档 30,345,421 B → 内核 73,609,445 B，binary SHA-256 `ad30edb0…a18de39a`；arm64：内核 68,616,421 B，`cddd50fa…6ece8912`。
  - 解压后的二进制 ELF magic、`meta.json` 的版本/核心/`binary_sha256`/`binary_size` 与磁盘一致。
  - `make-bundles.py` 生成两个 tar.gz（见下节）。解压后内部 `SHA256SUMS` 的 19 条普通文件哈希全部通过；tar 条目的权限/属主检查通过；外层 `dist/SHA256SUMS` 校验通过。
  - 用 Windows 上构建的真实 `termclashd` 指向解压后的 `termclash-linux-amd64` 目录做冒烟：`core list` 返回 `mihomo v1.19.35` 和 `sing-box v1.14.10` 均为 installed，`status` 显示两个版本；证明安装器复制的 `cores/` 元数据布局确实会被 daemon 识别（该冒烟没有执行 Linux ELF 内核）。

## 4. 构建产物

`GOOS=linux GOARCH=amd64` 与 `arm64` 的 `termclash`、`termclashd` 均成功编译（静态、`CGO_ENABLED=0`；`-s -w` 时大小约 amd64 CLI 4.8 MB / daemon 7.5 MB，arm64 CLI 4.5 MB / daemon 6.9 MB）。`go vet` 在 Windows 主机与 `GOOS=linux GOARCH=amd64` 下通过。

当前工作区保留了 `dist/termclash-linux-{amd64,arm64}/` 的原始二进制、其下的 `cores/`，以及包含内核的自包含发布包：

- `dist/termclash-0.1.0-dev-linux-amd64.tar.gz` — 53,716,086 B，SHA-256 `0b95120e85097f0a3d19d86ceafddcc5ca645261a871b26e101011d01644b395`
- `dist/termclash-0.1.0-dev-linux-arm64.tar.gz` — 48,728,839 B，SHA-256 `426d875fd667224d2c3581641ef01f481404c48e100a021fc47e213e96ccf52f`
- `dist/SHA256SUMS`（上面两个 tar.gz 的 SHA-256）

每个 tar.gz 解压后是 `termclash-0.1.0-dev-linux-<arch>/`（20 个普通文件；tar 共 26 个条目含目录），其中包括：

- `termclash`、`termclashd`：TermClash 自身（Linux ELF）；
- `cores/mihomo/v1.19.35/mihomo` + `meta.json`：官方 Mihomo v1.19.35；
- `cores/sing-box/v1.14.10/sing-box` + `meta.json`：官方 sing-box v1.14.10；
- `install.sh`、`README.md`、`LICENSE`、`NOTICE`、`THIRD_PARTY_NOTICES.md`、`licenses/*`、`SHA256SUMS`。

权限与属主：顶层目录/归档目录 0755，`cores/` 目录树 0700，核心与 TermClash 二进制/`install.sh` 0755，`meta.json` 0600，文档/许可证/清单 0644，全部 root:root；内部 `SHA256SUMS` 覆盖 19 个普通文件（除自身）。将**一个** tar.gz 复制到服务器即可：解压后进入目录执行 `bash install.sh --dry-run`（应显示 `bundled cores = ...`），再执行 `sudo bash install.sh`（无需 `--from`；无需 `core install`）。`dist/` 与 `.cache/` 被 `.gitignore` 忽略，不属于源码提交；`Makefile` 的 `make bundle` 可在联网的 Linux 构建机重新生成整包（需要 Go 1.25+ 与 Python 3.10+）。

另外在 Windows 主机上构建并实际启动了真实的 `termclashd` 与 `termclash` 进程做冒烟：

- 初始冒烟（无 cores）：`termclashd --root ... --dev-allow-non-root` 创建 Unix Socket；`status`、`core list`、`profile list` 返回预期结果与退出码 0；强制结束 daemon 后残留 Socket 在再次启动时被替换，第二轮 `status` 仍成功。
- 内置内核冒烟：将 `termclashd` 的 `--root` 指向解压后的 `termclash-0.1.0-dev-linux-amd64/`（其 `cores/` 含两份真实官方内核），`termclash --json core list` 返回 mihomo `installed=true`、versions `["v1.19.35"]`，sing-box `installed=true`、versions `["v1.14.10"]`；`status` 同样显示 `mihomo v1.19.35 · sing-box v1.14.10`。这验证了 `install.sh` 将复制的 `cores/` 元数据布局与 daemon 的读取逻辑兼容。
- 该冒烟不执行 Linux ELF 内核、不启动 Linux systemd 服务，也不覆盖真实 TUI raw-mode/root 权限路径。

## 5. 尚未验证 / 发布前必须补齐

这些缺口是真实存在的，不要在发布说明里省略：

1. **真实 Rocky Linux 9 VM 上未跑过安装脚本/systemd 单元**。脚本语法与 `--dry-run` 多布局发现（含 `cores/` 识别）已在 Git Bash 下验证；但 `install`、随包内核复制后的权限、systemd 启用、服务启动、卸载未在真实 Linux/systemd 主机执行。
2. **未在 Linux 上实际执行真实 Mihomo / sing-box 官方二进制并调用 API**。官方二进制已实际下载并做官方摘要/tar/ELF/元数据校验，但本机是 Windows，无法执行 Linux ELF。Mihomo 的 `-t/-d/-f/-v`、sing-box 的 `check -c/run -c/version` 与 Clash API 端点行为仍基于上游公开文档/约定与适配器 httptest 测试；还需要 live smoke test 验证真实版本差异（尤其 sing-box 的 `/proxies`、`/version` 及选择语义）。
3. **`make bundle` 未在 Linux 构建机上直接运行**（构建脚本已在 Windows 上以 `python` 分步实际运行并生成了最终包；`Makefile`/CI 里的 `make bundle` 路径与 Linux `python3` 调用尚未实测）。此外，包内核心版本是固定的；切换到更新版本需要更新 `packaging/cores.lock.json` 后重新构建，尚未做成自动跟随上游 latest。
4. **未执行 `go test -race`**（本机 Windows 环境未提供可用的 cgo/race 工具链）。建议在 Linux CI 增加 race job。
5. **未进行真实 TUI 终端交互会话/截图**：TUI 通过无终端渲染测试和手动纯文本预览验证布局；raw mode / 备用屏幕 / 键盘序列的实机测试仍需在真实 SSH 终端完成。
6. **无第三方安全审计**；见 [SECURITY.md](SECURITY.md) 的剩余风险。
7. 设计上 CLI/TUI 在 0.1 仍需 `sudo`（`root:root 0600` Socket），未实现非 root 客户端通道。
8. **未做发布签名**：`SHA256SUMS` 只保证传输完整性；尚未加 Sigstore/cosign 或离线签名。
9. **真实核心的新 RPC 行为未 live 验证**：`/connections`、`DELETE /connections/{id}` 与 profile 的 mixed/http/socks 入站解析都只在 httptest/临时配置上验证；尚未确认真实 Mihomo/sing-box 各版本的字段、关闭连接语义与端口解析差异。`termclash env` 的 shell 输出语法有测试，但未在真实 Linux shell 中执行 `eval "$(sudo termclash env)"` 后用 curl 验证。
10. **总览 v2 与 shell 自动加载未 live 验证**：实时速度/峰值/曲线来自对 `/connections` 累计值的差分采样，尚未在真实核心上确认刷新节奏与计数器行为；Mihomo `/configs` 模式切换与 sing-box 的 unsupported 路径只在 httptest/适配器测试中验证；系统代理文件与 bash hook 只在临时路径/Git Bash 中验证，未在真实 Rocky Linux 上验证 `/etc/bashrc` 在登录/非登录交互 shell 的实际加载顺序、`PROMPT_COMMAND` 与其他工具共存、退出 TUI 后当前终端自动加载/unset、新登录新终端自动加载、数组形式 `PROMPT_COMMAND`/zsh/fish 行为，以及 `/etc/profile.d` 文件审计权限；TUN/虚拟网卡与系统级透明路由未实现，页面不会声称已接管。
11. **大订阅与真实网络下的全量测延迟仍需 live smoke**：已用随包 Mihomo v1.19.35 与 sing-box v1.14.10 在临时 root 中做端到端验证：sing-box `outbounds` 顺序 `Proxy → Auto → GLOBAL` 被正确恢复，嵌套 `Auto` 与真实节点分开计数，未测节点保持 unknown；含 ANSI 控制序列和超长名称的节点在纯文本 CLI 输出前被净化并正确截断，JSON 保留原始名称。尚未在真实机场大订阅（provider/同名节点/100+ 节点）上执行 `T` 全量测延迟，观察上游限流、耗时与超时行为。

## 6. 建议的发布前 smoke test

在一个干净的 Rocky Linux 9 x86_64 VM 上：

1. 把 `dist/termclash-<version>-linux-amd64.tar.gz` 复制到服务器（**不需要**先传核心）→ `sha256sum -c SHA256SUMS`（外层，在 tar.gz 旁边）→ `tar -xzf ...` → `cd termclash-<version>-linux-amd64` → `sha256sum -c SHA256SUMS` → `bash install.sh --dry-run` 确认显示同目录二进制、embedded unit、`bundled cores = .../cores` → `sudo bash install.sh`。确认 `systemctl status termclashd` active，Socket 为 `root:root 0600`，`ss -ltnp` 无 TermClash 监听端口；**此时在未运行 `core install` 的情况下** `sudo termclash core list` 已显示 Mihomo v1.19.35 与 sing-box v1.14.10，`/var/lib/termclash/cores` 权限正确。
2. 导入一个测试 Mihomo YAML，启动；`status`/`proxy groups`/`proxy nodes`/`proxy test` 对真实 API 验证；检查 `ss -ltnp` 中 controller 只在 `127.0.0.1`，且未认证请求被拒绝。这是首次真正执行内置 Linux 内核，需重点确认 sing-box 的 `/proxies`、`/version` 与选择语义。
3. 可选在线升级路径：`sudo termclash core install mihomo --version latest`，确认下载、摘要、版本输出与 `core list`，再执行 `core install sing-box --version latest`；确认随包版本仍在、最新安装的可选。
4. 添加一个故意返回 HTML 的订阅测试 endpoint 并用 `profile update` 验证旧配置不变；再添加真实测试订阅验证原子更新。
5. 用配置错误/启动必失败的目标 Profile 触发切换，确认旧核心恢复且状态/端口一致。
6. 打开 TUI 验证七页与中文/English 切换、添加/更新/删除/恢复、停止/重启/切换；打开真实请求/流量页确认 `/connections` 数据（含目标/出口/累计），用 `x` 关闭一条活动连接并确认真实断开；工具页验证本地备份恢复。在总览验证：按 Enter/空格/点击电源直接停止和启动（**无确认框**）、`x/r` 直接执行、焦点在控件间循环；打开 `系统代理` 后验证：① 已加载 bash hook 的**当前终端**在退出 TUI 后下一个提示符自动出现 `HTTP_PROXY` 等变量（无需 eval），关闭/停止后下一提示符自动 unset；② **新开的交互 bash 终端**和**新登录终端**自动包含代理变量；③ `bashrc` 中受管块幂等、未加载 hook 的旧终端执行一次 `source /etc/bashrc` 后也能自动同步；④ 关闭或停止核心后 env 文件被移除，重新启动且开关仍开启时自动重建；⑤ Mihomo 切换规则/全局/直连确实改变核心行为，sing-box 显示不支持且不出现可点击的假模式按钮；⑥ 真实订阅带 `Subscription-Userinfo` 时显示真实配额，无头时不显示假进度；⑦ zsh/fish/数组 PROMPT_COMMAND 等边界按文档使用 eval。
7. 代理页用真实订阅验证：默认落在订阅第一个策略组而不是 `GLOBAL`，`←→` 顺序与订阅 `proxy-groups` 一致且 `GLOBAL` 最后；等待刷新后节点仍按延迟升序、选中节点保持；按 `T` 或点击 `[ 全量测延迟 ]` 观察并发测试、失败/超时节点置底并显示正确/失败/超时数量，测试后无残留 busy；记录大订阅（100+ 节点）下的耗时、核心负载与是否有超时；分别验证嵌套组、同名节点、`DIRECT` 等内置节点不被误显示为成功延迟；`t` 单节点测试仍正常。
8. 在真实 shell 运行 `eval "$(sudo termclash env)"`，用 `curl https://...` 与 `env | grep -i proxy` 验证当前 shell 生效；另开一个终端确认默认**不**自动生效，再显式 `eval` 后生效；检查 `termclash env --json` 只返回回环 URL；再核对 `/etc/profile.d/termclash-proxy.sh` 只含回环 URL 且权限为 0644。
9. 用鼠标在真实 SSH 终端验证侧栏、总览电源/模式/系统代理/连接/策略组卡、配置卡、连接/备份行、策略组条、模态字段和按钮；退出后确认鼠标上报被关闭（shell 不出现鼠标转义/选区异常），并测试按住 Shift 拖选。
10. 用方向键 + Enter/空格 + Esc/q 完整走一遍总览控件、选择器、确认框、表单和本页导航；用 `kill -9` 模拟客户端异常退出，确认核心继续运行且受管系统代理文件按设计清理；`systemctl restart termclashd`，确认恢复或安全清理。
