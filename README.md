# TermClash

> Linux Server 专用的现代化终端代理客户端。
> A modern terminal proxy client built for Linux servers.

简体中文 | [English](#english)

TermClash 把 Mihomo / sing-box 的安装、订阅配置、节点策略组和后台进程管理收进一个不依赖桌面环境的终端客户端：`termclashd` 是 root 权限的守护进程，`termclash` 是只通过 Unix Socket 与它通信的 CLI + TUI 客户端。

> **0.1.0-dev.6 开发版**，随包提供 Mihomo v1.19.35 和 sing-box v1.14.10。支持 Linux amd64、arm64，同一时间运行一个内核。

## 界面预览

以下总览来自 90×28 终端渲染测试，使用的是示例配置和流量。

```text
                    总览   掌控代理运行状态                                  + daemon 在线
 * TermClash      | +- 控制中心 ---------------------------------------------------------+
 SERVER - LINUX   | | + 运行中  mihomo v1.19.35  -  已运行 3m00s              [ P 停止 ] |
                    | 配置  home  -  mihomo  -  已用 6.7% - 10.1G/150.0G - 剩 363天      |
 @ 总览           | | 出口  JP 东京 01  -  3 个活动连接                                  |
 # 配置           | | 终端代理  eval "$(sudo termclash env)"  -  n TUN · a 应用         |
 ~ 代理           | +--------------------------------------------------------------------+
 + 内核           |
 = 请求           | +- ^ 上传 -----------------------+  +- v 下载 -----------------------+
 % 流量           | | 0 B/s                  .:-=+*# |  | 0 B/s                  .:-=+*# |
 = 工具           | | 峰 9.0K/s - 累 15.6M           |  | 峰 5.0K/s - 累 156.4M          |
 ? 诊断           | +--------------------------------+  +--------------------------------+
 > 日志           |
 + daemon 在线    | +- 出站与终端接入 ---------------------------------------------------+
 + mihomo         | | 出站  规则 全局 直连  -  系统代理  关                              |
                    +--------------------------------------------------------------------+

                    +- 最近连接 ---------------------+  +- 策略组 -----------------------+
                    | + graph.micr...  v2.0M ^512.0K |  | Proxies  -  HK 01              |
                    | + api.exampl...  v8.0K ^1000 B |  | Auto  -  HK 01                 |
                    | + dns.exampl...  v400 B ^200 B |  | GLOBAL  -  Proxies             |
                    | 按 5 查看全部 3 条连接         |  | 按 3 查看策略组 - 共 3 组      |
                    |                                |  |                                |
 -----------------| |                                |  |                                |
 l  中文 / EN     | |                                |  |                                |
 0.1.0-dev        | +--------------------------------+  +--------------------------------+
 ? 帮助  q 退出   |
                    n TUN  a 应用  Enter/空格 激活  s 选配置  x 停止  r 重启  ? 帮助
```

## 0.1 功能范围

在终端执行 `sudo termclash` 打开九页 TUI，执行 `termclash help` 查看完整命令。CLI 与 TUI 共用后台服务，断开 SSH 或退出界面不影响已启动的代理。

| 任务 | 操作 |
| --- | --- |
| 导入、更新或恢复订阅 | `profile` 支持链接和本地文件，配置替换前验证，最多保留 20 份历史版本 |
| 选择策略和节点 | `proxy groups`、`proxy select`、`proxy test-all`。出站模式切换仅支持 Mihomo |
| 查看连接和流量 | `connections watch`、`traffic history week`、`dashboard` |
| 排查网络问题 | `doctor`、`logs --follow`、Mihomo 的 `rules list` 与 `dns query` |
| 切换核心 | `core switch` 在停机前验证目标，启动失败时尝试恢复旧运行副本 |
| 更新内核 | `core install <core> --version latest` 验证官方摘要。在下次启动或重载时选用最新已安装版本 |
| 备份或迁移 | TUI 工具页管理单个配置。离线数据迁移见下文 |

## 快速开始：Rocky Linux 9（x86_64）

构建需要 Go 1.25 或更高版本与 Python 3.10+（仅构建打包脚本使用标准库；运行时不需要 Python）。运行时不依赖桌面库。安装与写 systemd 单元需要 root；**发布包已自带两个代理内核，服务器不需要再下载**。

```bash
# 在联网的构建机上生成 Linux amd64 / arm64 的自包含发布包（自动下载并校验内核）
make bundle

# 把 dist/termclash-0.1.0-dev.6-linux-amd64.tar.gz 复制到 Rocky Linux 9 服务器后：
tar -xzf termclash-0.1.0-dev.6-linux-amd64.tar.gz
cd termclash-0.1.0-dev.6-linux-amd64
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
- 自定义开发根目录的代理环境文件位于该目录下的 `profile.d/`，不会改动宿主机的登录环境。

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
core list | install <core> [--version latest|vX.Y.Z] | start [<profile>] | stop | restart | reload | switch <core> [--profile <profile>]
profile list | add-url ... | import ... | update <ref> [--apply] | override <ref> <file|--clear> | validate <ref> | edit <ref> | backups <ref> | restore <ref> <backup-id> | auto-update <ref> on|off [--interval N] | delete <ref>
proxy groups | nodes [--group NAME] [--all] [--full] | select <group> <node> | test <group> <node> [--url URL] | test-all [--url URL] | mode [rule|global|direct]
doctor [--probe URL]
logs [--follow] | rules list | dns query <domain>
tun [status|check|on|off|confirm] [--route <management-ip>]
requests [list] | watch | close <connection-id>
traffic [history [day|week|month]]
system-proxy [status|on|off]
env                 # print POSIX exports for this shell; use eval "$(sudo termclash env)"
tui [--lang zh|en]
version | help [command] [subcommand]
```

`<ref>` 可以是 Profile ID 或唯一的名称。`core start` 省略配置时按 TUI 电源按钮的逻辑自动选择上次使用的配置；只有一个配置时直接使用它，存在多个且无上次记录时要求显式传入。`proxy nodes` 默认只列出订阅中的第一个策略组，避免同一节点在多个组中重复出现；`--group NAME` 查看指定组，`--all` 查看全部策略组，`--full` 显示完整名称和当前节点标记。`proxy test-all` 与 TUI 的 `T` / `[ 全量测延迟 ]` 一致：测试所有策略组中的唯一真实节点，最多 8 并发，按延迟升序输出，失败项排在最后。`requests` 列表保留完整连接 ID 供 `requests close` 使用。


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


## 保存、应用和覆写

`profile update`、编辑、恢复和定时更新改变磁盘配置。活动配置有待生效变更时，`status` 显示 Pending。总览按 `a` 或执行 `core reload` 读取最新配置，验证后重启并在失败时尝试恢复原运行副本。`core restart` 复用原运行副本。两种操作都会中断活动连接。

```bash
sudo termclash profile update home --apply
sudo termclash profile override home ./local.yaml
sudo termclash core reload
sudo termclash profile override home --clear
sudo termclash core reload
```

`--apply` 适用于当前活动配置。若目标已切换，更新的内容仍保存在磁盘，程序拒绝切换到其他配置。覆写保存在独立文件中，订阅更新后继续生效。Mihomo 用 YAML，sing-box 用 JSON。映射递归合并，列表整体替换，`null` 删除键。Mihomo 的 `prepend-rules` 将自定义规则插到原列表前面，不能与 `rules` 同时设置。

```yaml
mixed-port: 7890
allow-lan: false
prepend-rules:
  - DOMAIN-SUFFIX,example.org,DIRECT
```

## 诊断和流量

- `doctor` 默认仅做本机检查。`doctor --probe https://example.org` 会通过活动内核的代理访问指定站点。客户端只能检查它继承的环境，sudo 可能会清除环境变量。
- `logs` 从当前核心日志末尾读取最多 64 KiB、200 行，并过滤常见敏感字段。`--follow` 每秒轮询。日志和网络元数据仍可能敏感，请勿直接公开。
- `dns query example.org` 通过 Mihomo 查询 A 记录，需要可用的内核 DNS。它不记录用户的 DNS 查询历史。
- `traffic history day|week|month` 按 UTC 汇总最近约一年的流量。每分钟采样，查询历史和正常停止时也会采样。采样间隔内跨日流量归入采样日，异常退出可能丢失最后一段流量。数据存放在状态目录的 `traffic.json`。
- 单个应用可在子 Shell 中加载代理，例如 `(eval "$(sudo termclash env)" && curl https://example.org)`。

## TUN 试用与恢复

`tun check` 只校验临时配置。`tun on` 创建 `tc-tun0`，默认不添加自动路由。需要生产状态目录、可用的 Linux TUN 设备和网络管理权限。已有 TUN 的配置不能叠加受管 TUN。

仅在具备独立控制台或带外恢复手段时尝试自动路由。为 `tun check` 和 `tun on` 追加 `--route <管理端IP>`，内核将该地址加入路由排除列表。若客户端可见 `SSH_CONNECTION`，地址必须与其对端匹配。排除一个地址无法保证多跳 SSH、其他管理会话或现有策略路由不受影响。

开启会重启当前内核。重新验证远程连接后，按 `tun status` 显示的截止时间执行 `tun confirm`。60 秒内未确认时守护进程尝试恢复原运行副本。`tun off` 手动恢复。确认仅在本次运行生效，切换或重载前先关闭受管 TUN。自带 TUN 设置的用户配置由内核直接处理，不受试用计时器保护。

## 离线备份和迁移

先停止服务，确认代理中断不会影响管理连接。备份文件权限为 0600，**未加密且包含订阅凭据**。只恢复来自可信来源的归档。

```bash
sudo systemctl stop termclashd
sudo termclash backup create /root/termclash-private.zip
sudo systemctl start termclashd
sudo termclash backup verify /root/termclash-private.zip
sudo termclash backup restore /root/termclash-private.zip /root/termclash-restored
```

目标目录必须不存在。恢复内容包括配置、历史备份、覆写、流量账本、上次配置和系统代理偏好，以及备份操作者的客户端偏好（如有）。恢复到新目录后检查数据。新主机先安装内核，停服后迁移所需的数据目录和文件，客户端偏好位于恢复目录的 `client/client.json`。不包含日志、运行密钥、服务单元和可执行文件。校验检查归档结构与完整性，无法验证来源。开发目录用 `TERMCLASH_ROOT` 指定数据路径。

## TUI

| 页面 | 操作 |
| --- | --- |
| 1 总览 | Enter 或空格激活焦点，默认直接启停。s 选配置，a 应用，n 试开或关闭 TUN，N 确认 |
| 2 配置 | a 添加，i 导入，u 更新，v 校验，t 定时，b 历史版本，d 删除 |
| 3 代理 | 左右选组，上下选节点，Enter 切换，/ 搜索，f 收藏，F 只看收藏，o 切换排序，Esc 清除过滤，i 详情。t 单测，T 全测，Esc 取消 |
| 4 内核 | i 安装，s 选配置，x 停止，r 重启 |
| 5 请求 | Enter 查看目标、规则与代理链，x 关闭连接，d 查询 DNS |
| 6 流量 | h、w、m 查看日、周、月汇总 |
| 7 工具 | 左右切换配置，Enter 恢复备份 |
| 8 诊断 | c 自检，g 规则，d DNS，h/w/m 流量历史 |
| 9 日志 | 默认跟随最新内容，上下键或 PgUp/PgDn 滚动，End 回到底部 |

全局按 Tab 或 1–9 切页，l 切换语言，? 查看帮助，q 退出。建议窗口至少 80×24，最低为 60×18。支持 SGR 鼠标。语言及收藏写入用户的 `termclash/client.json`，遵循 XDG 配置目录。

## 安全摘要

- 管理 Socket 默认 `root:root`、`0600`，只使用 Unix Domain Socket，不监听 TCP。Linux 上还会用 `SO_PEERCRED` 再检查对端 UID 为 0。
- RPC 是显式白名单，不存在 `exec`、任意 Shell、任意文件读取或任意内核下载 URL 方法；单次请求上限 28 MiB，每种方法有超时预算。
- API 密钥为每轮启动随机生成，仅保存在 `0600` 运行时配置与状态文件；核心 API 只在 `127.0.0.1` 监听。
- 订阅下载：仅 http/https、最多 5 次重定向、60 秒超时、16 MiB 上限；内容像 HTML / XML 时直接拒绝；即使通过格式检查，也必须通过目标核心的语法校验才会替换。
- 日志/错误/UI 中的 URL 会移除用户信息并用 `REDACTED` 替换查询参数值；常见密钥赋值会被脱敏；原始 RPC 参数不写日志。
- 本版本遵循 `root:root 0600` 约束，因此 CLI/TUI 需要 `sudo` 运行。**这尚未达到“终端界面完全不以 root 运行”的最终目标**；后续可通过受限 Socket 组、polkit 或拆分只读/特权客户端来收紧。详见 [docs/SECURITY.md](docs/SECURITY.md)。

## 开发和发布

源码仓库在 `dev/`。在源码目录执行以下命令。

```bash
make build
make test
make vet
make verify
make bundle
```

`make verify` 包含竞态测试、脚本检查和使用相邻部署包内核的回环集成测试。它需要支持 cgo 的 Go 编译器和回环套接字。可单独执行 `python3 scripts/smoke.py --cores /path/to/cores`。

`VERSION` 是构建、打包和开发部署的版本来源。当前目录为已有部署包且源码位于其 `dev/` 时，运行 `python3 scripts/stage-release.py` 可从当前架构的归档刷新相邻部署目录。旧文件备份位于 `dist/previous-*`。此操作不会重启服务。

已安装并运行的 systemd 服务可用 `sudo bash scripts/deploy-dev.sh --no-build` 升级到已验证的 `bin/`。脚本检查版本、备份旧二进制、重启服务并恢复活动配置。升级会短暂断开连接。部署前确认磁盘上的配置就是期望应用的配置。

## 致谢与许可

TermClash 以 **Apache License 2.0** 发布（见 [LICENSE](LICENSE)）。TUI 的信息架构与卡片语言参考了 [concord-net/FlClash](https://github.com/concord-net/FlClash)（GPL-3.0）；本项目没有复制其源代码、图标或字体等素材，TermClash 自身代码保持 Apache-2.0。Mihomo（GPL-3.0）与 sing-box（GPL-3.0 及附加条款）是各自项目维护的独立内核：自包含发布包按各自许可证原样再分发从官方 Release 获取的未修改二进制，并附带许可证与对应源码获取地址；详见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

第三方 Go 依赖：`golang.org/x/term`、`golang.org/x/sys`（BSD-3-Clause）与 `gopkg.in/yaml.v3`（MIT 与 Apache-2.0）。完整依赖版本见 [go.mod](go.mod) 与 [go.sum](go.sum)。

---

## English

TermClash provides a bilingual Linux terminal UI and a scriptable CLI. The release includes Mihomo and sing-box for the selected architecture. Verify the archive, extract it and run `sudo bash install.sh`. Import a trusted profile, run `sudo termclash core start`, then open `sudo termclash`. Use `termclash --lang en --help` to see all commands.

- Press 1–9 for Overview, Profiles, Proxies, Cores, Requests, Traffic, Tools, Inspect and Logs. Press / to filter nodes, f to bookmark and T to test all nodes. Esc cancels pending tests.
- `core reload` applies the stored profile and local overrides. `core restart` reuses the previous runtime. Both interrupt active connections.
- `doctor` checks local endpoints. `--probe URL` makes an explicit request through the proxy. DNS queries and rule inspection require Mihomo.
- `tun on` starts a temporary interface without automatic routes. Confirm within 60 seconds or the daemon attempts recovery. Use independent console access before trying automatic routing.
- Offline backups contain credentials in plaintext. Restore only a trusted archive into a new directory. Reinstall core binaries separately.
- Run `make verify` before packaging. The release archives are created by `make bundle`. See the source tree for the verification record.
