# TermClash 安全模型（0.1）

## 0.1.0-dev.6 操作边界

- 客户端配置列表的 JSON 省略订阅地址，文本仅显示主机。原始配置与归档始终按照敏感文件保护。配置覆写与订阅具有相同的信任要求，勿导入不受信任的内容。
- 非默认状态根目录将 shell 环境文件隔离在该目录下。开发模式拒绝启用受管 TUN。用户配置本身仍能指示内核操作网络。
- TUN 仅在明确提供管理地址时生成自动路由配置。管理端排除、接口检查和超时回滚可降低断联概率，不能替代带外恢复。真实路由试验应在有控制台的隔离主机上进行。
- 备份 ZIP 只包含用户数据，不包含运行时密钥、日志和内核。归档未加密，校验不提供来源认证。恢复要求全新目录并拒绝符号链接、重复文件及不在白名单内的路径。
- 核心控制器不跟随 HTTP 跳转。日志只在固定路径取末尾片段，过滤常见敏感字段。原始 core.log 与日志中未识别的字段仍可能包含隐私。

TermClash 以 root 运行代理核心并管理 root 所有的文件。本文描述 0.1 实际实施的边界；它不是安全审计报告，也没有“生产已验证”的结论。

## 1. 信任边界

| 参与方 | 信任假设 |
| --- | --- |
| `termclashd` | 受信任的 root 进程，唯一能改 Profile、安装内核、启停核心、写系统服务的组件 |
| `termclash` CLI/TUI | 0.1 中通过 `root:root 0600` Socket 访问，因此调用者必须拥有 root 等价权限；Socket 只接受 Linux UID 0 对端（另有 `SO_PEERCRED` 检查） |
| Profile 内容（订阅/本地文件/编辑） | **受信任的 root 级配置**。它会被目标内核以 root 子进程解析，核心的能力（TUN、规则、外部程序等）可能访问系统；只导入你信任的配置 |
| 官方内核发布物 | 通过 HTTPS 从 GitHub API 获取发布元数据，依赖 GitHub 提供正确的资产 SHA-256。未做独立签名验证 |
| 订阅服务器 | 不受信任的网络输入；只当作字节来源，必须通过大小限制、HTML 快速拒绝与目标核心校验 |
| 本地非特权用户 | 不应能连到管理 Socket、读写状态目录或内核目录（目录 0700 / 文件 0600）。但受管内核本身是 root 进程，并非非特权沙箱 |

**当前版本的现实边界：** `root:root 0600` 与“不让终端界面直接以 root 运行”的长期目标存在张力。0.1 选择遵守 PRD 的 Socket 约束，因此 TUI/CLI 需要 `sudo`。daemon 分离消除了“每个管理脚本自己改系统”的散乱，但尚未给终端进程降权。后续可做受限 Socket 组、polkit 或一个只暴露特定操作的 setuid 客户端助手；在这些机制经过审计之前不要放宽 Socket 权限。

## 2. 管理面

### 已实施

- 只 `net.Listen("unix", ...)`；没有 TCP 管理端口，也不支持通过公网连接。
- 数据根目录及 `run/` 由 `paths.Ensure` 以 `0700` 创建；Socket 在监听后 `chmod 0600`，在 Linux 上 `chown root:root`。对端再通过 `SO_PEERCRED` 检查 UID 0。
- 私有目录之外传入的 `--socket` 不会被 chmod 父目录（避免误把 `/tmp` 改成 0700）；Socket 自己的 0600 仍然生效。
- 启动时若发现已有 Socket：先尝试连接，连接成功说明已有 daemon（拒绝启动）；只有确认它是失效的 Unix Socket 才删除；非 Socket 文件不会被删除。
- RPC 方法是显式枚举的 `switch` 白名单；不存在 `exec`、任意 Shell、任意下载 URL、任意路径读取、插件加载等入口。
- 每个请求是单行 JSON，硬上限 28 MiB；原始请求/参数不写日志。方法有服务端超时预算（最长 20 分钟用于内核安装）。
- 解码参数只接受对应结构体；出错返回通用的 `invalid RPC parameters`，不把原始参数（可能含 URL/token/配置）回显到错误或日志。
- 客户端连接断开不会取消已开始的事务；daemon 的 `SIGTERM` 先停止接新连接，再优雅停止受管核心。
- 无活动核心、Profile 仍被活动核心使用等状态在 daemon 侧再次校验；不依赖 TUI 的确认框保证安全。
- `requests.snapshot`/`requests.close` 只转发当前核心已认证本地 API 的 `/connections` GET 与单个连接 ID 的 DELETE；连接 ID 仅做路径转义，不接受任意 URL。`proxy.endpoint` 只从活动 runtime 配置解析本地 mixed/http/socks 入站并返回回环 URL；`termclash env` 只输出对这些 URL 做单引号转义的 shell `export`，不执行输入也不改写 shell 启动文件。连接元数据（目标、进程、规则等）只返回给 0600 Socket 的 root 客户端。
- `proxy.mode.set` 仅允许 `rule|global|direct`，且只对实现了认证 `/configs` PATCH 的 Mihomo 开放；`dashboard.snapshot` 只读取核心现有 API，采样数据仅保存在 daemon 内存中。`system.proxy.set` 只写受管 `/etc/profile.d/termclash-proxy.sh`：内容和目标经过回环 URL 校验（拒绝凭据信息/非回环地址），原子写入 `0644`，仅包含回环 export 与 `TERMCLASH_PROXY_ACTIVE=1` 标记；停止/退出/关闭即移除。安装器额外幂等维护 `/etc/bashrc` 与存在的 `/etc/bash.bashrc` 中的受管 bash prompt hook 块（标记 `# >>> termclash-proxy >>>` / `# <<< termclash-proxy <<<`）：hook 只读 env 文件并在文件缺失时 unset 带 marker 的代理变量，不执行外部命令、不含凭据；`--uninstall` 删除该块。不会修改 `/etc/environment`、systemd 环境、用户 `.bashrc` 或路由。订阅 `subscription-userinfo` 配额只保存数值（upload/download/total/expire），不保存响应头原文。
- `profile.import`/`replace` 由客户端传内容；daemon 不按请求路径读取任意文件。CLI 的本地文件读取发生在调用者进程；编辑器也是调用者的 `$EDITOR`。

### 剩余风险 / 设计选择

- 能控制系统上 root 进程的攻击者已经等价 root；本模型不防御 root 被攻陷。
- 有 root 权限的本地用户或通过 `sudo` 使用 TUI 的人可以使用 Profile 配置让核心进行网络访问/运行核心支持的功能；无法把不信任的订阅当成低权限内容。
- `--dev-allow-non-root` 会跳过 UID 0 对端检查，仅供开发；不要把使用该 flag 的 daemon 暴露给不受信任的本地用户。
- 没有 rate limit 或审计日志（仅在 stderr / systemd journal 记录生命周期信息，不记录参数）。

## 3. 密钥与日志

- 每次启动生成 32 字节随机 API 密钥（base64url），通过运行时配置注入 `Authorization: Bearer <secret>`。
- Mihomo 运行时副本强制 `external-controller: 127.0.0.1:<port>`、`secret`；移除 `external-controller-tls`、`external-controller-unix`、`external-controller-pipe` 与 `external-ui*`。
- sing-box 强制 `experimental.clash_api.external_controller` 与 `secret`；保留其 `cache_file`、`store_selected` 等已有字段。`experimental`/`clash_api` 字段类型异常时拒绝而不是覆盖。
- 运行时副本、`state.json`、Profile 配置文件、备份、内核日志、导入候选文件权限为 `0600`；状态根目录/子目录 `0700`。
- TUI 的语言偏好保存在调用者配置目录的 `termclash/client.json`（通常 `/root/.config/termclash/client.json`，目录 `0700`、文件 `0600`，只含 schema 与 `lang`），不包含敏感数据，也不写入 daemon 状态。
- 控制 API 的 HTTP 客户端 `Transport.Proxy=nil`，只允许 `localhost`/回环 IP 地址；不会通过环境 `HTTP_PROXY` 把管理流量（及 Bearer）带出主机。
- `safety.RedactURL` 去掉 userinfo、fragment，并把所有查询参数值替换为 `REDACTED`；显示层（TUI/CLI `profile list`）使用该函数。
- `safety.RedactText` 对 `secret`、`password`、`token`、`authorization`、`uuid`、`private-key`、`pre-shared-key` 等赋值做脱敏，并对文本中的 URL 移除凭据/查询值；最终输出再由 `textutil.Sanitize` 剥离终端转义、C0/C1 控制字符与双向控制字符。TUI/CLI 在宽度计算、截断和渲染订阅提供的组名/节点名前也执行同一净化，避免不可信订阅向终端注入控制序列。
- `HTTPFetcher` 的错误只包含 scheme 主机与状态码/底层网络原因，不把带 token 的完整 URL 拼进错误；RPC 服务端在返回前统一对 message/hint 再做一次文本脱敏。
- 核心日志是受管核心的 stdout/stderr 原样追加（可能包含上游自己打印的敏感信息），仅 root 可读。0.1 不承诺对核心日志逐行脱敏。

## 4. 订阅与配置更新

1. 只接受 http/https 订阅 URL；拒绝空值、控制字符、缺少主机、超过 8192 字符。
2. 下载最多 5 次重定向（只允许 http/https），60 秒总超时，响应体上限 16 MiB；空响应、非 2xx 拒绝。
3. 内容以 `<` 开头（HTML/XML）直接以 `validation_failed` 拒绝，并记录到 `last_update_error`；旧配置文件保持原样。
4. 通过快速检查后写同目录候选（0600），再调用已安装目标内核的离线校验：
   - Mihomo：`mihomo -t -d <临时目录> -f <候选>`；
   - sing-box：`sing-box check -c <候选>`。
5. 只有校验通过才备份旧文件并 `rename` 候选到正式路径。校验失败、下载失败、备份失败都不会改变当前配置；失败不会创建备份。
6. 恢复备份与编辑器替换走同一校验→备份→替换路径；备份文件读取前用 `Lstat` 确认普通文件，备份 ID 不允许路径分隔符。
7. 校验会用候选中的配置启动一个短寿命内核进程。恶意配置可能利用上游核心漏洞；这仍是上游风险，不是 TermClash 的沙箱。

### SSRF 说明

订阅 URL 由已授权（root）调用者提供。daemon 不会限制目标是公网、私网还是回环——自建内网订阅是合法用例。由于调用者已经拥有 root 等价权限，0.1 不把任意 URL 抓取当作跨权限 SSRF 来防；但如果未来开放非 root 客户端通道，必须增加明确的出站目的地策略与审批。不要把 0600 Socket 直接改成 0666/0660 而未设计这一层。

## 5. 内核供应链

- 仓库 owner/repo 硬编码为 `MetaCubeX/mihomo` 与 `SagerNet/sing-box`；版本号/标签经正则校验，不拼进 Shell。
- 需要 GitHub release metadata 中该资产的 `digest: "sha256:<64hex>"`。缺失、格式不符、下载摘要不一致都拒绝安装。
- 限制压缩包 256 MiB、解压后二进制 512 MiB；只取 Mihomo gzip 内容或 sing-box tar 中 basename 为 `sing-box` 的普通文件（不按 tar 路径落盘）。
- 校验二进制自身 SHA-256 并执行 `<core> version/-v` 检查版本输出，然后写入 `meta.json`，整个临时目录 rename 到 `cores/<core>/<version>`。
- 已安装版本再次安装时重新计算二进制哈希与元数据比对；无效残留目录会在新安装成功时替换。
- 不验证 GPG/cosign 独立签名，也不固定上游 TLS 证书（依赖系统信任库）；GitHub 或上游发布账号被攻破、系统 CA 被攻破仍是剩余风险。
- 不自动升级内核（P2）；升级需要用户显式 `core install`。新版本安装不会自动替换正在运行的内核，直到下次启动。
- **自包含发布包的内核**在构建机由 `scripts/fetch-cores.py` 按 `packaging/cores.lock.json` 固定版本/URL/官方 SHA-256 下载并校验后解压；解压后的二进制再次计算 SHA-256 写入 `meta.json`。服务器只从发布包的 `cores/` 安装，不访问 GitHub。发布脚本拒绝摘要不匹配、空二进制、异常大的归档或 tar 中非普通文件条目。
- 发布包内 `SHA256SUMS` 覆盖所有普通文件；`dist/SHA256SUMS` 覆盖 tar.gz，便于传输后做完整性校验。**这些是完整性校验，不是发布签名**：如果构建机、发布渠道或下载源被同时篡改，校验和本身也可能被替换。发布基础设施应再加 Sigstore/cosign 或离线签名；0.1 没有实现。
- 安装器把随包内核复制到 `root:root` 的 `/var/lib/termclash/cores`，并将目录设为 0700、元数据 0600、二进制 0755；不会删除数据目录中已有的其他版本。随包核心与在线安装核心运行在同一 root 受管边界内，受上游许可证与信任模型约束（见 `THIRD_PARTY_NOTICES.md` 与 `licenses/`）。

## 6. 核心进程与切换

- 同一时间一个受管核心：`Core Manager` 用锁、活动指针与 `state.json` 三重约束；启动前若已有 Active 返回 `failed_precondition`。
- 新核心/重启在落盘状态前必须通过认证健康检查；健康检查失败会终止进程并移除运行时副本，不留下“活动但不可用”的状态。
- 启动后状态落盘失败：立即终止该核心，避免无法追踪的活动进程。
- 切换前先完整校验目标；停止前复制当前 runtime 为 rollback 文件。目标失败时用 rollback 字节副本重启旧核心，原 profile、端口、密钥、二进制路径/版本保持不变。
- daemon 重启恢复时，只有在 PID 存活且认证 API 健康时才接管；只有 `/proc/<pid>/exe` 指向我们安装的二进制时才向遗留 PID 发信号；否则只清状态，不杀未知进程。
- 系统 systemd 单元使用 `NoNewPrivileges=yes`、`UMask=0077`、`StateDirectoryMode=0700`、`KillMode=mixed`；没有加过度限制文件系统的保守项，因为代理核心需要由管理员配置的规则/Geo 数据/脚本能力。核心仍以 root 运行，这是产品选择。

## 7. 报告问题

这是 0.1-dev 开源项目。发现安全问题时请不要在公开 issue 里贴订阅 URL、token、真实配置或日志敏感内容。仓库发布后应通过 GitHub Security Advisories 私下报告，并在修复发布后再公开细节。维护者需要在首次公开发布前确认仓库 Security 策略与联系渠道；本文件不虚构一个尚不存在的邮箱或 bounty 计划。

## 8. 发布前建议清单

- 在真实 Rocky Linux 9 VM 上用官方 Mihomo / sing-box 版本做端到端测试（安装→订阅→启动→节点切换/延迟→切换核心→失败回滚→重启恢复）。
- 审计 systemd 单元在目标 SELinux 策略下的表现；需要时增加最小化的 `ReadWritePaths=`，而不是直接关闭 SELinux。
- 做一次独立代码审计，重点：`SO_PEERCRED`、Socket 文件竞争、tar/gzip 上限与 `rename` 原子性、状态恢复时的 PID 识别。
- 设计并实现非 root 客户端通道（受限组 + 目的地策略/polkit/操作子集）后，再放宽 0600 运行说明。
- 为 CI 增加 `-race`（在支持 cgo 的 Linux runner）与依赖漏洞扫描；当前工作区未运行 `-race`。
