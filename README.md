# TermClash

> Linux Server 专用的现代化终端代理客户端。
> A modern terminal proxy client built for Linux servers.

简体中文 | [English](#english)

TermClash 把 Mihomo / sing-box 的安装、订阅配置、节点策略组和后台进程管理收进一个不依赖桌面环境的终端客户端：`termclashd` 是 root 权限的守护进程，`termclash` 是只通过 Unix Socket 与它通信的 CLI + TUI 客户端。

> **状态：`0.1.0-dev`，P0 MVP。** 自包含发布包已内置 **Mihomo v1.19.35 + sing-box v1.14.10**（Linux amd64 / arm64，官方 SHA-256 校验）以及 TermClash 自身二进制、安装器、systemd unit 和许可证；**服务器上无需再单独下载核心**。P1 / P2 功能（流量、连接、日志、DNS、规则、TUN、内核自动升级等）没有在 0.1 中实现，也不会用占位假数据冒充。验证范围见 [docs/VERIFICATION.md](docs/VERIFICATION.md)。

## 界面预览（FlClash 启发的 TUI）

TUI 的信息架构与卡片语言参考了 [FlClash](https://github.com/concord-net/FlClash)：左侧导航栏、总览页 Bento 卡片、状态胶囊、配置卡片、策略组切换条和带延迟标签的节点列表。实现与素材完全独立，没有复用 FlClash 的 GPL 代码或资源；详见 [docs/TUI.md](docs/TUI.md)。

```text
                             总览   掌控代理运行状态                         ● daemon 在线
     ◆ TermClash      │ ╭─ 控制中心 ────────────────────────────────────────────────────────╮
     SERVER · LINUX   │ │ ● 运行中   mihomo v1.19.35                                        │
                      │ │ 配置  home  ·  p_abc123                                            │
     工作台           │ │ PID 4242  ·  API 127.0.0.1:19090  ·  已运行 3m00s                 │
     ◉ 总览           │ │ s 切换配置  ·  x 停止  ·  r 重启                                  │
     ▤ 配置           │ ╰───────────────────────────────────────────────────────────────────╯
     ⇄ 代理           │
     ⚙ 内核           │ ╭─ 配置 ────────────────────────╮  ╭─ 内核 ────────────────────────────╮
                      │ │ 3 个配置 · URL 2 · 文件 1     │  │ ● mihomo  v1.19.35                │
     运行状态         │ │ 最近  home  ·  12-20 13:40    │  │ ● sing-box  v1.14.10              │
     ● daemon 在线    │ ╰───────────────────────────────╯  ╰───────────────────────────────────╯
     ● mihomo         │
                      │ ╭─ 订阅与更新 ──────────────────╮  ╭─ 运行记录 ────────────────────────╮
                      │ │ 自动更新 2 个  ·  1 个失败    │  │ 退出  mihomo  ·  12-20 12:00      │
                      │ │ 下次  home  ·  12-21 13:40    │  │ 模拟崩溃（示例）                  │
                      │ ╰───────────────────────────────╯  ╰───────────────────────────────────╯
                      │
                      │ ╭─ 下一步 ──────────────────────────────────────────────────────────╮
                      │ │ → 在“代理”页切换策略组；在“配置”页更新订阅。                       │
                      │ ╰───────────────────────────────────────────────────────────────────╯
                      │
     ─────────────────│
     l  中文 / EN     │        ↑↓ 选择  a 添加  i 导入  u 更新  b 备份  d 删除  ? 帮助
     0.1.0-dev        │
     ? 帮助  q 退出   │
```

完整设计说明、七页布局与按键见 [docs/TUI.md](docs/TUI.md)。

## 0.1 功能范围

| 模块 | 已实现（P0） | 说明 |
| --- | --- | --- |
| Core Manager | Mihomo / sing-box 的官方版本安装、校验、启动、停止、重启、双核心切换 | 同一时刻只运行一个核心；切换先校验目标，失败自动回滚到原配置、端口和密钥 |
| Core 安装 | 指定版本或 `latest`，从官方 GitHub Release 下载 | 必须有 SHA-256 摘要；校验压缩包摘要、解压后二进制摘要与 `version` 输出 |
| 自包含发布包 | `make bundle` 在构建时下载并校验两个官方内核，打进 tar.gz；服务器运行 `install.sh` 自动安装到 `/var/lib/termclash/cores` | **首次使用不需要 `termclash core install`，也不需要服务器为下载核心而访问 GitHub**；`core install` 仅作为可选的在线安装/升级方式保留 |
| Profile | URL 订阅、本地 YAML/JSON 导入、校验、原子更新、定时更新、编辑、删除 | 新内容先用目标核心校验，通过后才替换；每次更新/编辑/恢复前自动保留旧版本（最多 20 份） |
| Proxy | 策略组、节点列表、可手动切换的策略组切换、单节点延迟测试、**全量测延迟**；按订阅顺序显示策略组（Mihomo 读 `proxy-groups`，sing-box 读 `outbounds`，GLOBAL 最后）、节点按延迟升序排列并保持选中节点；区分未测/可用/失败和嵌套策略组，净化节点名中的终端控制序列 | 直接读取当前核心的本地 API；只有核心真实声明为 Selector 的组可切换，不伪造能力；全量测试只测试真实核心返回的节点，失败/未测节点排在最后；TUI 按 `i` 查看选中节点完整名称、状态与延迟 |
| 请求与流量 | 从当前核心真实 `/connections` API 读取活动连接、累计上下行；请求页可关闭单个连接；流量页按活动连接聚合目标/出口 | 0.1 只展示真实快照与本次核心运行累计；日/周/月历史、DNS 查询、日志、规则尚未实现，不伪造数字 |
| 终端代理接入 | `termclash env` 生成 shell `export`（`eval "$(sudo termclash env)"`）；总览“系统代理”开关写 `/etc/profile.d/termclash-proxy.sh` + `/etc/bashrc` 受管 hook：当前已加载 hook 的 bash 在退出 TUI 后的下一个提示符自动加载，新开 bash 终端自动加载 | 子进程无法直接改写父 shell 环境；hook 安装前已打开的终端需一次性 `source /etc/bashrc` 或重开；非 bash/未加载 hook 的程序用 `eval`；不是图形系统代理/TUN |
| CLI | 状态、启停、切换、安装、配置、节点管理，全部支持 `--json` 与稳定的退出码 | 不初始化 TUI，可直接用于脚本 |
| TUI | 总览、配置、代理、内核、请求、流量、工具（备份与恢复）七页；简体中文 + English；表单与确认对话框 | 总览为 FlClash 风格控制台：电源按钮/空格**直接启停不确认**、真实实时速度/峰值/累计/sparkline、出站模式（Mihomo）、系统代理环境开关、套餐配额、出口、最近连接与策略组摘要；键盘（方向键/Enter/空格/Esc/q/Tab）+ 鼠标；请求/流量/备份页近似 FlClash |
| System | 可选的 systemd 服务单元与本地安装脚本 | 当前默认面向 root 安装 |
| 安全 | 仅 Unix Socket 的 RPC、方法白名单、随机 API 密钥、日志脱敏、0600 状态 | 详见 [docs/SECURITY.md](docs/SECURITY.md) |

**0.1 未包含：** 日/周/月历史流量图表、实时日志、DNS 状态/查询、规则查看、TUN/虚拟网卡管理、系统级透明代理/路由、内核自动升级、多个订阅合并、WebDAV/远程备份、全局配置导出/恢复。连接列表、实时采样与累计流量已接入真实核心 API，但历史流量仍只是当前核心运行期间的内存采样；不会用占位数字冒充历史数据。Profile 级本地备份/恢复已在 0.1 提供（它不等同于 P2 的整机导出）。

## 快速开始：Rocky Linux 9（x86_64）

构建需要 Go 1.25 或更高版本与 Python 3.10+（仅构建打包脚本使用标准库；运行时不需要 Python）。运行时不依赖桌面库。安装与写 systemd 单元需要 root；**发布包已自带两个代理内核，服务器不需要再下载**。

```bash
# 在联网的构建机上生成 Linux amd64 / arm64 的自包含发布包（自动下载并校验内核）
make bundle

# 把 dist/termclash-0.1.0-dev-linux-amd64.tar.gz 复制到 Rocky Linux 9 服务器后：
tar -xzf termclash-0.1.0-dev-linux-amd64.tar.gz
cd termclash-0.1.0-dev-linux-amd64
bash install.sh --dry-run      # 可选：只显示识别到的二进制与目标路径，不改动系统
sudo bash install.sh

sudo termclash profile add-url \
  --name home --url 'https://example.test/sub' --core mihomo --auto-update

sudo termclash core start home
sudo termclash                       # 打开 TUI

# 可选：查看随包安装的核心；首次使用无需再执行 core install
sudo termclash core list
```

`make bundle` 是构建时唯一需要联网下载内核的步骤：`scripts/fetch-cores.py` 按 [packaging/cores.lock.json](packaging/cores.lock.json) 固定版本与官方 SHA-256 下载、校验并解压内核，`scripts/make-bundles.py` 把它们以及许可证一起打进每个架构的 tar.gz。服务器上安装时 `install.sh` 会把 `cores/` 复制到 `/var/lib/termclash/cores`（权限 `0700`，内核 `0755`，元数据 `0600`），daemon 直接就能识别。之后添加订阅的下载是业务配置所需，不再涉及安装代理内核。

如果从源码仓库安装：请在构建机先运行 `make bundle`（或 `make dist` 后手动运行 `python3 scripts/fetch-cores.py --arch amd64 --out dist/termclash-linux-amd64`），再运行 `sudo bash scripts/install.sh --from dist`。`install.sh` 是自包含的：单独复制到 `/root` 后仍可运行；`--from` 也可指向包含 `dist/` 的仓库根目录（例如 `--from ~/termclash`）。如果源码目录里还没有生成 Linux ELF 二进制，安装器会拒绝并列出搜索过的路径。

`termclash core install <core> --version latest` 仍保留，用于以后手动安装/升级到其他官方版本，会访问 GitHub API 与 Release 资产并按摘要校验；它不是首次使用的必需步骤。当前随包内置的版本和摘要见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) 与 [packaging/cores.lock.json](packaging/cores.lock.json)。

### 开启核心后，终端会自动走代理吗？

**默认不会；在总览打开“系统代理”后，会同时自动接管当前已加载 hook 的交互 bash 终端和之后新开的 bash 终端。** `termclash core start` 本身只启动核心进程并让它按 Profile 监听本地代理端口，不会自动修改 shell 环境或路由/防火墙。具体行为：

- **当前终端（交互式 bash）**：安装/升级后，daemon 会在 `/etc/bashrc`（以及存在时的 `/etc/bash.bashrc`）维护一个受管 TermClash bash hook，在每个提示符前同步代理环境。因此：在 TUI 打开**系统代理** → 按 `q` 退出 TUI → 回到当前 shell 的下一个提示符时，`HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY` 等变量已经自动加载，**不需要手动 `eval`**。关闭开关/停止核心后，下一个提示符会自动 unset（前提是变量由 TermClash 文件设置，文件带 `TERMCLASH_PROXY_ACTIVE=1` 标记）。
  - **一次性前提**：安装/升级前就已经打开的 bash 终端不会凭空拥有 hook；请在该终端执行一次 `source /etc/bashrc`，或重新登录/打开终端。之后每次开关系统代理都会在退出 TUI 后自动同步到当前终端。TUI/daemon 是子进程，无法直接改写父 shell 的进程环境，这是 Unix 进程模型的限制。
  - 非 bash、未加载 hook 的终端或脚本，以及需要立即在命令中使用的场景，仍可执行：

  ```bash
  eval "$(sudo termclash env)"
  curl https://example.com
  ```

  `termclash env` 从活动 Profile 的 `mixed-port` / `port` / `socks-port`（Mihomo）或 `inbounds` 中的 mixed/http/socks（sing-box）读取本地回环地址，输出 `HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY` 及其小写形式。`--json` 可返回 `{ "http": "...", "socks": "..." }`。它只影响执行它的当前 shell 及子进程，不写入 `.bashrc` 或其他启动文件。
- **之后新开的登录终端**：在 TUI 总览页点击（或聚焦后按 `Enter`/空格）**系统代理**开关后，daemon 会原子写入 `/etc/profile.d/termclash-proxy.sh`（`0644`，仅包含活动核心回环 HTTP/SOCKS URL 的 `export` 与 `TERMCLASH_PROXY_ACTIVE=1`）。Rocky Linux 的登录 shell 会自动读取 `/etc/profile.d/*.sh`，因此**之后新开的登录终端**会自动带上代理环境变量。
- **之后新开的交互式 bash 终端（包括非登录 tab）**：`/etc/bashrc`（或 `/etc/bash.bashrc`）里的 TermClash hook 会在首个提示符前 source 上述受管文件，因此新开的交互 bash 也会自动加载。
- **其他已打开的终端**：已加载 TermClash bash hook 的终端会在下一个提示符自动同步；未加载 hook 的终端不会自动受影响（需 `source /etc/bashrc` 或 `eval`）。
- **关闭/停止时**：核心停止、异常退出、切换停止或关闭该开关时 daemon 会删除受管 env 文件；加载了 hook 的当前 bash 终端会在下一个提示符自动 unset 代理变量。开关保持开启而核心停止期间显示“开(待生效)”，下次启动核心会自动重建文件。hook 本身保持安装（关闭时惰性），`install.sh --uninstall` 会同时删除受管 env 文件与 `/etc/bashrc`、`/etc/bash.bashrc` 中的受管 hook 块。
- **其他程序/全部进程**：系统代理开关不是 GNOME/KDE 图形代理，也不接管 systemd 服务或路由；少数不遵守 `HTTP_PROXY` 等环境变量的程序仍需单独配置。
- 少数程序不遵守代理环境变量，或需要单独配置；`sudo` 通常会清空环境变量（`sudo -E` 或 `sudo` 配置可保留，取决于 `env_reset`）。
- 若希望所有新终端、所有进程无需设置环境变量就透明走代理，需要 Profile 自己启用 TUN（内核能力）并在系统层面配置路由；**0.1 的 TUI 仍没有“虚拟网卡/TUN”开关**，也没有实现系统路由/防火墙管理（PRD P2）。总览页的“系统代理”开关只管理 bash shell 环境（登录 shell 文件 + 交互 bash hook）；zsh/fish 等非 bash 登录 shell 仍由 `/etc/profile.d` 覆盖（若其登录脚本会 source `/etc/profile`），未加载 hook 的非 bash 终端用 `eval`。

没有 systemd 的本地开发/容器环境可以这样启动：

```bash
make build
./bin/termclashd --root ./dev-state --dev-allow-non-root &
./bin/termclash --socket ./dev-state/run/termclashd.sock --json status
./bin/termclash --socket ./dev-state/run/termclashd.sock   # TUI
```

`--dev-allow-non-root` 仅供开发，会跳过 Linux UID 0 对端检查，不能在生产环境使用。

## 路径与运行模型

默认数据根目录为 `/var/lib/termclash`，子目录都以 `0700` 创建：

| 路径 | 内容 |
| --- | --- |
| `/var/lib/termclash/profiles/<id>/meta.json` + `config.{yaml,json}` + `backups/` | 配置元数据、当前配置与历史版本 |
| `/var/lib/termclash/cores/<core>/<version>/` | 已校验的内核二进制与安装元数据 |
| `/var/lib/termclash/run/termclashd.sock` | 管理 Socket（`root:root`、`0600`） |
| `/var/lib/termclash/run/runtime-*`、`rollback-*` | 每次启动生成的运行时配置副本（含随机密钥，`0600`） |
| `/var/lib/termclash/state.json` | 活动运行时、重启恢复所需的私有状态（`0600`） |
| `/var/lib/termclash/logs/core.log`（轮转 `.1`） | 当前受管核心的 stdout/stderr（`0600`） |

启动核心时，TermClash **不会修改 Profile 源文件**。它会生成一份运行时副本，向其中注入：

- Mihomo：`external-controller: 127.0.0.1:<随机空闲端口>`、`secret: <每轮随机>`，并移除其他 controller/UI 入口；
- sing-box：`experimental.clash_api.external_controller` 与 `secret`。

切换流程是：为目标配置生成运行时副本 → 用目标内核二进制校验 → 备份当前运行状态 → 停止旧核心 → 启动新核心 → 轮询认证后的健康 API。失败时用**字节级备份的旧运行时**重启旧核心，端口与密钥都不变。`termclashd` 重启后如果发现仍存活且 API 健康的旧核心会尝试重新接管；不能确认属于自己时不会仅凭 PID 杀进程。

## CLI

全局参数可放在命令前后：`--socket PATH`、`--json`、`--lang zh|en`、`-h` / `--help`。帮助信息默认中文，`--lang en` 可切换英文；命令结果与 JSON/错误字段保持英文以兼容脚本。TUI 为简体中文 / English。任意命令或子命令后都可加 `--help` 查看中文参数说明，例如 `termclash profile add-url --help`；`termclash help proxy test-all` 等价。

```text
status
dashboard
core list | install <core> [--version latest|vX.Y.Z] | start [<profile>] | stop | restart | switch <core> [--profile <profile>]
profile list | add-url ... | import ... | update <ref> | validate <ref> | edit <ref> | backups <ref> | restore <ref> <backup-id> | auto-update <ref> on|off [--interval N] | delete <ref>
proxy groups | nodes [--group NAME] [--all] [--full] | select <group> <node> | test <group> <node> [--url URL] | test-all [--url URL] | mode [rule|global|direct]
requests [list] | close <connection-id>
traffic
system-proxy [status|on|off]
env                 # print POSIX exports for this shell; use eval "$(sudo termclash env)"
tui [--lang zh|en]
version | help [command] [subcommand]
```

`<ref>` 可以是 Profile ID 或唯一的名称。`core start` 省略配置时按 TUI 电源按钮的逻辑自动选择上次使用的配置；只有一个配置时直接使用它，存在多个且无上次记录时要求显式传入。`proxy nodes` 默认只列出订阅中的第一个策略组，避免同一节点在多个组中重复出现；`--group NAME` 查看指定组，`--all` 查看全部策略组，`--full` 显示完整名称和当前节点标记。`proxy test-all` 与 TUI 的 `T` / `[ 全量测延迟 ]` 一致：测试所有策略组中的唯一真实节点，最多 8 并发，按延迟升序输出，失败项排在最后。`requests` 列表保留完整连接 ID 供 `requests close` 使用。

CLI 覆盖 TUI 的七页操作：总览用 `status` / `dashboard`，配置用 `profile`，代理用 `proxy`（含 `mode` / `test-all`），内核用 `core`，请求用 `requests`（含 `close`），流量用 `traffic`，备份与恢复用 `profile backups` / `profile restore`；系统代理开关用 `system-proxy`，终端环境变量用 `env`。完整列表见 `termclash help`。

`--json` 时成功结果写到 stdout，错误写到 stderr（均为一个 JSON 文档）。错误形状：

```json
{"code":"failed_precondition","message":"no core is running","hint":"Start a profile first: termclash core start <profile>."}
```

退出码：

| 退出码 | 含义 |
| --- | --- |
| `0` | 成功 |
| `1` | 内部错误 |
| `2` | 用法 / 参数错误 |
| `3` | 无法连接 `termclashd` |
| `4` | 未找到 |
| `5` | 冲突 / 前置条件不满足 / 不支持 / 开关失败 |
| `6` | 权限不足 |
| `7` | 配置校验失败 |
| `8` | 网络 / 订阅更新 / 下载失败 |

示例：

```bash
sudo termclash --json status
sudo termclash --json proxy groups
sudo termclash --json proxy nodes --group GLOBAL
sudo termclash proxy test-all
sudo termclash proxy mode rule
sudo termclash system-proxy on
sudo termclash --json requests
sudo termclash requests close <connection-id>
sudo termclash --json profile update home
sudo termclash profile edit home        # 使用 $VISUAL / $EDITOR，保存后校验；失败时保留编辑副本
eval "$(sudo termclash env)"            # 当前 shell 及子进程显式使用活动核心的本地代理
```

## TUI

- 页面：`1` 总览、`2` 配置、`3` 代理、`4` 内核、`5` 请求（活动连接）、`6` 流量、`7` 工具（本地备份与恢复）；`Tab` 切页，`↑↓` 选择，`←→` 切换策略组/配置/对话框按钮，`Enter` 确认，`Esc` 或模态菜单里的 `q` 取消/关闭。
- 全局：`l` 切换简体中文 / English，**选择会写入客户端配置，下次启动自动沿用**；`--lang zh|en` 也会保存为偏好。初始优先级为 `--lang` → 上次保存的选择 → `TERMCLASH_LANG` → 系统 locale → English。偏好文件通常位于 `/root/.config/termclash/client.json`（遵循 `XDG_CONFIG_HOME`；`sudo` 下是 root 的配置目录）。`?` 打开帮助，`q` 或 `Ctrl+C` 退出；退出客户端不会停止后台代理。
- 总览（FlClash 风格控制台）：`←→/↑↓` 在电源、出站模式、系统代理、最近连接、策略组控件间移动焦点，`Enter`/空格激活当前控件；默认焦点是电源按钮——**按 `Enter`/空格或点击电源按钮立即启停，不弹确认**。运行中直接停止；已停止优先启动上次使用/唯一的 Profile，没有可知 Profile 时只打开配置选择器（这是选择，不是确认）。`x` 直接停止、`r` 直接重启、`s` 选配置。删除 Profile、恢复备份、关闭连接等数据操作仍保留确认。上传/下载卡显示真实当前速度、峰值、本次核心累计和 sparkline；出站模式对 Mihomo 显示规则/全局/直连，sing-box 明确显示“不支持模式切换”；系统代理开关写入/删除 `/etc/profile.d/termclash-proxy.sh`，并通过 `/etc/bashrc` 受管 hook 在当前已加载 hook 的 bash 退出 TUI 后下一个提示符自动生效，新开 bash 终端也自动加载（安装前已打开的 bash 需一次性 `source /etc/bashrc`；其他 shell 用 `eval "$(sudo termclash env)"`；停止核心时文件移除，开关保持开启则下次启动自动重建）；订阅返回 `subscription-userinfo` 时显示真实套餐已用/总量/剩余天数；底部摘要显示真实最近连接与策略组当前节点。
- 配置：`a` 添加订阅，`i` 导入本地文件，`u` 更新，`v` 校验，`t` 开/关自动更新，`b` 备份与恢复，`d` 删除，`r` 刷新；编辑用退出后的 `termclash profile edit`。
- 代理：`←→`（或 `h` 向左）切换策略组，`↑↓` 选择节点，`Enter` 应用（仅可手动切换的策略组），`t` 测试当前节点延迟，`T` 或点击 `[ 全量测延迟 ]` 并发的全量测试所有策略组中的真实节点（8 并发，失败/超时显示 `—` 并排到最后），测试后按延迟升序排列并保持原来选中的节点。策略组按订阅 YAML 的 `proxy-groups` 顺序显示，GLOBAL 固定放在最后；页面默认进入订阅的第一个策略组（不再是 GLOBAL 的全部节点），节点始终按延迟升序（未测/失败在后）显示。节点表头 `▸/✓/●` 分别表示光标/当前节点/状态，选中行标记彼此留有空隙且列对齐。自动选择的 URLTest 组只读，TUI 会明确提示不是所有组都能手动切换。
- 内核：`↑↓` 选择核心，`s` / `Enter` 选择配置并启动/切换，`i` 安装官方版本，`x` 直接停止，`r` 直接重启（无确认弹窗）。
- 请求：展示当前核心 `/connections` 的真实活动连接、累计上传/下载；`↑↓/PgUp/PgDn` 选择连接，`x`（或 `Delete`）经确认后关闭所选连接，`r` 刷新。当前标签仅实现“连接”；DNS 明确标为未接入。累计流量只代表当前核心启动以来的值。
- 流量：显示本次核心运行累计上传/下载，以及按**当前活动连接**聚合的目标域名与出口节点条形图；`r` 刷新。没有日/周/月历史持久化，界面已明确标注，不伪造历史曲线。
- 工具：模拟 FlClash 的备份与恢复页。`←→` 切换配置，`↑↓` 选择该配置的本地历史备份，`Enter` 确认后校验并恢复（恢复前自动备份当前版本），`r` 刷新。远程/WebDAV 备份明确显示未接入；只在 Profiles 页按 `b` 也能打开备份选择器。
- 鼠标（默认开启 SGR 鼠标上报）：点击侧栏切页、点击 `l` 语言行切换并保存、点击 `?` 打开帮助；总览页点击电源按钮直接启停、点击出站模式按钮切换、点击系统代理开关、点击最近连接/策略组卡分别跳到请求/代理页；点击配置卡或内核卡选中，再点一次已选内核卡打开配置选择器；点击节点选中，再点一次已选节点应用（自动 URLTest 组仍只读）；代理页点击 `[ 全量测延迟 ]` 开始全量测试、点击策略组条左右半区切组；请求页点击连接行、工具页点击备份行；模态框支持点击字段/切换核心、列表项、`[ 确认 ]` `[ 取消 ]` `[ 关闭 ]` 等按钮。滚轮、右键与拖动在 0.1 中不处理；需要复制终端文本时按终端惯例按住 Shift 再选择。

TUI 不需要任何终端 UI 第三方库（只使用 `golang.org/x/term` 进入 raw mode）；最小窗口 `60×18`。较小的窗口会显示“终端窗口太小”而不是错位渲染。详细交互、鼠标目标与 FlClash 对照见 [docs/TUI.md](docs/TUI.md)。

## 安全摘要

- 管理 Socket 默认 `root:root`、`0600`，只使用 Unix Domain Socket，不监听 TCP。Linux 上还会用 `SO_PEERCRED` 再检查对端 UID 为 0。
- RPC 是显式白名单，不存在 `exec`、任意 Shell、任意文件读取或任意内核下载 URL 方法；单次请求上限 28 MiB，每种方法有超时预算。
- API 密钥为每轮启动随机生成，仅保存在 `0600` 运行时配置与状态文件；核心 API 只在 `127.0.0.1` 监听。
- 订阅下载：仅 http/https、最多 5 次重定向、60 秒超时、16 MiB 上限；内容像 HTML / XML 时直接拒绝；即使通过格式检查，也必须通过目标核心的语法校验才会替换。
- 日志/错误/UI 中的 URL 会移除用户信息并用 `REDACTED` 替换查询参数值；常见密钥赋值会被脱敏；原始 RPC 参数不写日志。
- 本版本遵循 `root:root 0600` 约束，因此 CLI/TUI 需要 `sudo` 运行。**这尚未达到“终端界面完全不以 root 运行”的最终目标**；后续可通过受限 Socket 组、polkit 或拆分只读/特权客户端来收紧。详见 [docs/SECURITY.md](docs/SECURITY.md)。

## 开发与验证

```bash
make test          # go test ./cmd/... ./internal/...
make vet           # go vet ./cmd/... ./internal/...
make build         # 当前平台（开发用，读取 VERSION 基础版本）
make dist          # linux/amd64 + linux/arm64 静态二进制到 dist/
make bundle        # 下载校验两个官方内核，并在 dist/ 生成含内核/安装器/校验和的自包含 .tar.gz
```

基础版本号保存在 `dev/VERSION`。`deploy-dev.sh` 每次构建时会读取当前已安装版本并自动递增开发构建号（例如 `0.1.0-dev.1` → `0.1.0-dev.2`），避免部署后版本号不变；需要固定版本时可显式传入 `make build VERSION=0.1.0-dev.9`。

已通过 `install.sh` 部署并运行 systemd 服务的开发机，可用固定脚本一键构建、替换并重启：

```bash
sudo bash scripts/deploy-dev.sh              # 递增版本号并构建 → 备份替换 /usr/local/bin → 重启并恢复 Profile
sudo bash scripts/deploy-dev.sh --no-build   # 跳过构建，直接部署现有 bin/
sudo bash scripts/deploy-dev.sh --dry-run    # 只显示将执行的步骤
```

旧二进制备份保存在 `/var/lib/termclash/backups/deploy.*`。若新服务启动失败或原活动 Profile 无法恢复，脚本会自动回滚到备份版本。

当前工作区的验证情况、测试覆盖与尚未在真实 Rocky Linux + 真实内核二进制上做的验证都记录在 [docs/VERIFICATION.md](docs/VERIFICATION.md)。测试使用真实 Unix Socket、真实临时文件与确定性 fake core 进程/适配器覆盖了启动、健康检查、原子更新、切换回滚、重启、异常退出检测等路径。

更深入的设计：

- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — 组件、RPC、状态机、切换事务、时序与故障处理
- [docs/TUI.md](docs/TUI.md) — FlClash 参考映射、布局、交互、颜色与受限终端行为
- [docs/SECURITY.md](docs/SECURITY.md) — 威胁模型、已实施控制与剩余风险
- [docs/VERIFICATION.md](docs/VERIFICATION.md) — 已验证内容、环境与未验证事项

## 致谢与许可

TermClash 以 **Apache License 2.0** 发布（见 [LICENSE](LICENSE)）。TUI 的信息架构与卡片语言参考了 [concord-net/FlClash](https://github.com/concord-net/FlClash)（GPL-3.0）；本项目没有复制其源代码、图标或字体等素材，TermClash 自身代码保持 Apache-2.0。Mihomo（GPL-3.0）与 sing-box（GPL-3.0 及附加条款）是各自项目维护的独立内核：自包含发布包按各自许可证原样再分发从官方 Release 获取的未修改二进制，并附带许可证与对应源码获取地址；详见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

第三方 Go 依赖：`golang.org/x/term`、`golang.org/x/sys`（BSD-3-Clause）与 `gopkg.in/yaml.v3`（MIT 与 Apache-2.0）。完整依赖版本见 [go.mod](go.mod) 与 [go.sum](go.sum)。

---

## English

**TermClash** is a modern, keyboard-first proxy client for headless Linux servers. It gives Mihomo and sing-box one consistent terminal experience without a desktop GUI, a custom proxy protocol, or a new rule language.

**Architecture.** `termclashd` is a root daemon that owns profiles, installed core binaries and exactly one active proxy process. `termclash` is an unprivileged-by-design CLI/TUI client in structure, but this 0.1 release follows the `root:root 0600` socket requirement, so invoke it with `sudo`. It talks newline-delimited JSON RPC over a Unix domain socket; there is no TCP listener and no generic shell/exec method.

**What is included in 0.1 (P0):**

- Official Mihomo and sing-box installation (`latest` or a pinned semver tag), SHA-256 archive digest verification, binary extraction, binary hash + version-output verification, start/stop/restart and single-core switching.
- **Self-contained release bundles:** `make bundle` downloads and verifies the official Mihomo and sing-box builds at build time and includes both (Linux amd64 + arm64) in each arch's tarball. `install.sh` seeds them into `/var/lib/termclash/cores`; no first-run `termclash core install` or server-side GitHub download is required. `core install` remains available for optional online installs/upgrades.
- Transactional switch: validate the target runtime, back up the active runtime, stop, start, wait for an authenticated health check. On failure, restart the old core from a byte copy with its original profile, port and secret. A failed switch reports whether rollback succeeded.
- URL subscriptions and local YAML/JSON profiles: validation with the installed target core, atomic replacement, manual update, per-profile scheduled updates, backups/restore, edit via `$EDITOR`/`$VISUAL` (CLI), delete and auto-update toggle. When a subscription response carries `subscription-userinfo`, its real upload/download/total/expiry values are saved as profile quota metadata for the dashboard. An HTML error page or any config rejected by the core never replaces the working file.
- Real proxy groups/nodes from the active core's local API; switching only for groups the core reports as Selector; single-node and **full latency tests** (`T` or the `[ Test all ]` button tests every unique real proxy across all groups with 8 workers), latency-ascending node sorting preserving the selection, subscription group order on both cores (Mihomo `proxy-groups`, sing-box `outbounds`) with `GLOBAL` moved last, distinct unknown/alive/failed states, nested-group labels and counts, terminal-control sanitization for untrusted subscription names, and an `i` detail sheet for the selected node's full name/status. URLTest/other automatic groups remain read-only and are labelled as such.
- **Requests, traffic and tools pages:** real `/connections` snapshots (active connections, cumulative upload/download, `x`/`Delete` to close a connection after confirmation), a traffic page that aggregates real current-session totals and active connections by target/exit, and a FlClash-style local backup/restore page for profile history. DNS, logs, rules, persisted day/week/month traffic history and WebDAV/remote backup are explicitly unavailable and never replaced with fake data.
- **Terminal proxy helper and system-proxy toggle:** `termclash env` prints POSIX exports (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`) for the active profile's local mixed/http/socks inbound. `eval "$(sudo termclash env)"` makes the current shell and its children use the proxy. The dashboard's **System proxy** switch writes `/etc/profile.d/termclash-proxy.sh` (0644, loopback URLs only, plus `TERMCLASH_PROXY_ACTIVE=1`) and installs/updates a managed interactive-bash prompt hook in `/etc/bashrc` (and `/etc/bash.bashrc` when present). Hooked bash terminals automatically sync the env file at every prompt: after you exit the TUI, the **current terminal** loads the proxy variables at its next prompt, and **new interactive bash terminals** load them automatically (new login shells also source `/etc/profile.d`). Stopping the core or disabling the switch removes the managed file, and hooked shells clear the variables at the next prompt if the file set the marker; re-enabling/applying happens automatically at the next start if the switch stays on. A bash terminal opened before the hook was installed needs a one-time `source /etc/bashrc` or reopen (a child process cannot modify its parent shell's environment). Non-bash/unhooked shells still need `eval`.
- `--json`, readable errors, stable exit codes, full CLI management without TUI initialization (including dashboard/traffic, requests and connection close, routing mode, full latency tests, system-proxy toggle and automatic core-start selection). CLI help defaults to Chinese and can be switched with `--lang en`; command results and JSON error fields remain English for scripts.
- Seven-page TUI (Overview, Profiles, Proxies, Cores, Requests, Traffic, Tools) in Simplified Chinese and English, visually inspired by FlClash. The **Overview** is now a control center: direct power button (`Enter`/Space/click toggles start/stop with **no confirmation**; stopped start prefers the last-used/only profile, otherwise opens only a profile picker), live upload/download speed/peak/total/sparklines from a daemon-side sampler, routing mode buttons for Mihomo (sing-box shows an honest unsupported state), the system-proxy shell-env switch, profile quota (when provided by `subscription-userinfo`), exit/connection summary, and recent-connection/group previews. Other pages include profile cards, group switcher, latency chips, two-line connection entries, traffic bars, backup history and remote-backup placeholder. Chosen language is remembered in the user's config (`client.json`; normally `/root/.config/termclash/client.json` under sudo) for the next launch. Mouse clicks work for sidebar navigation, dashboard power/mode/system-proxy controls and preview cards, cards/nodes/connections/backups, modal fields/items and explicit Confirm/Cancel/Close buttons (SGR mouse; hold Shift in most terminals for native text selection). Keyboard parity: `1`–`7`/Tab switch pages, arrows select or move focus, Enter/Space activates, Esc or `q` closes menus (forms still type `q` literally).
- systemd unit, local install/uninstall script, static Linux amd64/arm64 cross-builds, unit/integration tests and documentation.

**Not included in 0.1:** persisted day/week/month traffic history, live logs, DNS, rules, TUN/virtual-NIC management, system-wide transparent proxy/routing, core binary auto-upgrade, multi-subscription merge, WebDAV/remote backup, whole-installation export/restore. Active connections, live sampled rates and current-session cumulative traffic are implemented from real core APIs; nothing is fabricated to fill the remaining views. Per-profile local backups/restore are implemented.

**Quick start on Rocky Linux 9 (x86_64):**

```bash
make bundle
# copy dist/termclash-0.1.0-dev-linux-amd64.tar.gz to the server, then:
tar -xzf termclash-0.1.0-dev-linux-amd64.tar.gz
cd termclash-0.1.0-dev-linux-amd64
sudo bash install.sh
sudo termclash profile add-url --name home --url 'https://example.test/sub' --core mihomo --auto-update
sudo termclash core start home
sudo termclash
```

Building the bundle needs Go 1.25+ and Python 3.10+ (stdlib only; Python is not needed at runtime). `make bundle` is the only step that downloads the proxy cores: it fetches the versions pinned in `packaging/cores.lock.json` from GitHub, verifies each official SHA-256 digest and packages the extracted binaries plus `install.sh`, TermClash binaries, systemd unit, notices and per-file SHA-256 manifest into `dist/termclash-0.1.0-dev-linux-<arch>.tar.gz`. On the server, `tar -xzf ...`, enter the extracted directory and run `sudo bash install.sh` — both cores are installed automatically. The installer is self-contained (embedded systemd-unit fallback) and searches `--from DIR`, `DIR/dist/`, a flat directory with both binaries, the repository's `dist/`, and its own directory; `bash install.sh --dry-run` previews what it found without changing the system.

The optional `termclash core install mihomo|sing-box --version latest` command needs outbound HTTPS access to GitHub and downloads only official Release assets whose digest is provided by GitHub's release metadata. It is not required for first use of a release bundle. `make build` + `termclashd --root ./dev-state --dev-allow-non-root` is the local development path; never use that flag in production. On a systemd host where TermClash is already installed, `sudo bash scripts/deploy-dev.sh` builds `bin/`, backs up and atomically replaces `/usr/local/bin/termclash` and `/usr/local/bin/termclashd`, restarts `termclashd.service`, restores the previously active profile, and rolls back automatically if the new daemon or profile fails to start (`--no-build` and `--dry-run` are supported).

**Does starting a core make my terminals use the proxy?** Not by default. A running core only offers its local listener (for example `127.0.0.1:7890`); it does not modify shell environment variables or routes. Enabling the dashboard's **System proxy** switch writes `/etc/profile.d/termclash-proxy.sh` (loopback URLs only, plus `TERMCLASH_PROXY_ACTIVE=1`) and installs/maintains an interactive-bash prompt hook in `/etc/bashrc` (and `/etc/bash.bashrc` when present): after leaving the TUI, a **hooked current bash terminal** loads the proxy variables at its next prompt, and **new interactive bash terminals** plus new login shells load them automatically. A bash terminal opened before the hook was installed needs a one-time `source /etc/bashrc` or a reopen; non-bash/unhooked shells need `eval "$(sudo termclash env)"` (which applies to the current shell and children). Stopping the core or disabling the switch removes the managed file; hooked terminals then unset the variables at the next prompt (using the marker), and if the switch remains enabled while stopped it shows `ON (pending)` and is reapplied at the next start. This is not a GUI/OS system proxy or a TUN toggle; TUN remains profile-configured and outside the 0.1 TUI.

**TUI design credit.** The information architecture and card language are inspired by [FlClash](https://github.com/concord-net/FlClash) (GPL-3.0). No FlClash source code, icons, fonts or other assets are included or reused; TermClash's implementation is independent and licensed under Apache-2.0. See [docs/TUI.md](docs/TUI.md) for the mapping and intentional differences.

**Security summary.** Unix socket `root:root 0600`, Linux peer-UID check, explicit RPC allowlist, per-launch random core API secret on a loopback-only controller, injected runtime copies (source profiles untouched), bounded subscription downloads with HTML rejection and core validation before atomic replacement, redaction of URLs/secrets in logs/errors/UI, and 0600 state/runtime files. The 0600/root-client requirement means terminal clients currently run as root via `sudo`; reducing client privilege is a documented next step. Full threat model and residual risks: [docs/SECURITY.md](docs/SECURITY.md).

**Verification.** See [docs/VERIFICATION.md](docs/VERIFICATION.md) for the exact tested paths and what still needs a real Rocky Linux VM with live Mihomo/sing-box releases. Design details: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), [docs/TUI.md](docs/TUI.md), [docs/SECURITY.md](docs/SECURITY.md).

**License & acknowledgements.** Apache-2.0 (see [LICENSE](LICENSE)). TUI information architecture inspired by FlClash (GPL-3.0, no code/assets reused). Mihomo (GPL-3.0) and sing-box (GPL-3.0 with additional terms) are independent upstream projects; self-contained release bundles redistribute their unmodified official binaries under their own licenses and include license texts and exact source locations — see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Third-party Go dependencies are listed in [go.mod](go.mod) / [go.sum](go.sum) and their license texts ship in `licenses/`.
