# TermClash 0.1 技术架构

## 0.1.0-dev.6 运行流程

- `profile.override` 先合并并验证再保存，`core.reload` 在生命周期锁内核对目标，复用事务切换。原运行副本继续服务于 restart 和回滚。
- `inspect.get` 限定 doctor、rules、dns、history 和 logs。模式读取使用独立的 `proxy.mode.get`。连接读取失败时总览返回 `connections_error` 并跳过该次采样。
- `tun.set` 支持 check、on、confirm、off。试运行的截止时间和恢复文件引用随活动状态写盘，重新接管后重设计时器。
- `internal/archive` 在本地离线处理备份，未扩展 RPC 文件读取范围。流量账本使用 UTC 分桶，并由独立计时器与正常停机流程更新。
- 以下初始架构记录保留设计背景。当前命令和边界以 README 为准。

本文记录仓库中实际落地的设计，而不是远期设想。产品范围与优先级来自 [PRD](../README.md#0-1-功能范围)，尚未实现的 P1/P2 在文中明确标注。

## 1. 目标与约束

- 目标：无桌面的 Linux Server；首发 Rocky Linux 9 x86_64，同时交叉编译 arm64。
- 两种受管核心：Mihomo 与 sing-box；同一时间只运行一个。
- 管理入口：root daemon 的 Unix Socket JSON RPC；CLI / TUI 不直接启动核心或改系统文件。
- 安全底线：Socket 默认 `root:root 0600`；不监听 TCP；无任意 Shell RPC；核心管理 API 仅监听回环地址；日志/错误/UI 脱敏。
- 稳定性底线：客户端退出或崩溃不影响 daemon 与受管核心；订阅更新与核心启动都必须“先校验，后生效”；核心切换失败自动回滚原运行时。
- 不重造规则语言、不实现代理协议、不实现订阅云端、不做多机管理。

## 2. 进程与组件

```mermaid
flowchart LR
    subgraph Client["termclash（用户终端）"]
        CLI["CLI 子命令<br/>--json / 退出码"]
        TUI["七页 TUI<br/>zh-CN / English"]
        RPCClient["RPC Client"]
        CLI --> RPCClient
        TUI --> RPCClient
    end

    Sock["Unix Socket<br/>root:root 0600"]
    RPCClient -- "newline-delimited JSON" --> Sock

    subgraph Daemon["termclashd（root daemon）"]
        Server["Server<br/>UID 检查 / 方法超时"]
        Service["Service<br/>方法白名单"]
        PM["Profile Manager"]
        CM["Core Manager"]
        Inst["Core Installer"]
        Sched["订阅调度器"]
        State[("state.json<br/>运行态 / 重启状态")]
        Server --> Service
        Service --> PM
        Service --> CM
        Service --> Inst
        Sched --> PM
        CM --> PM
        CM --> Inst
        CM --> State
    end
    Sock --> Server

    subgraph Cores["每次仅一个受管进程"]
        M["Mihomo"]
        S["sing-box"]
    end
    CM -- "受管子进程 + 健康检查" --> M
    CM -- "受管子进程 + 健康检查" --> S

    subgraph Local["仅回环"]
        API["127.0.0.1:随机端口<br/>Authorization: Bearer 随机密钥"]
    end
    M --> API
    S --> API
    CM -- "Clash-compatible HTTP API" --> API
```

`termclashd` 只接受 Unix Socket 连接。它用固定方法表把 JSON 参数解码到具体结构体，再调用 manager；没有反射式执行、Shell 调用或“把参数当路径/URL 直接转给系统”的通用方法。请求是单行 JSON，每个连接可连续请求；单次请求硬上限 28 MiB，方法有独立的 context 超时。

客户端的 RPC 连接断开时，服务端已开始的 handler 继续运行（handler 使用独立的超时 context），所以关闭 TUI、SSH 断开不会中断正在进行的安装/更新。反过来，daemon 的 `SIGTERM` 会先停止接受新连接，再优雅停止受管核心；systemd 单元使用 `KillMode=mixed` 与 30 秒停止超时。

### 2.1 权限边界

- 0.1 遵循 PRD 的 `root:root 0600` Socket 约束，并在 Linux 上额外用 `SO_PEERCRED` 检查对端 UID 为 0。
- 这意味着当前版本必须用 `sudo termclash` 运行 CLI/TUI。**daemon 隔离不能消除终端进程本身的 root 权限**；要真正实现“终端界面不以 root 运行”，需要受限 Socket 组、polkit 或一个只暴露受限操作集的 setuid 小助手。0.1 没做，属于已知边界。
- `--dev-allow-non-root` 仅用于本地/测试：允许非 root 启动 daemon 并跳过 UID 0 检查，单实例仍成立但不应在生产使用。

## 3. 代码地图

| 位置 | 职责 |
| --- | --- |
| `cmd/termclashd` | daemon 入口：flag、root 检查、信号、Socket Server、订阅调度器、关闭顺序 |
| `cmd/termclash` | 客户端入口：调用 `internal/cli.Run` |
| `internal/daemon` | RPC Server、Service（白名单方法）、App 组合根、systemd 运行所需对象图 |
| `internal/rpc` | 协议结构、方法名、参数/结果、超时预算、客户端 |
| `internal/core` | 安装器、受管进程状态机、健康检查、切换/回滚、重启恢复 |
| `internal/adapter` | Adapter 接口、Mihomo/sing-box 适配器、YAML/JSON 控制器注入、Clash API 客户端 |
| `internal/profile` | Profile 存储、原子更新、校验、备份、恢复、调度更新 |
| `internal/cli` | 命令解析、人类可读/JSON 输出、退出码、编辑器集成 |
| `internal/tui` | 无第三方 UI 框架的 raw-mode TUI：终端/按键、状态、七页视图（含请求/流量/工具）、对话框 |
| `internal/model` | 领域与线协议共享类型 |
| `internal/safety` | URL / 文本脱敏 |
| `internal/fsutil` | 同目录临时文件 + fsync + rename 的原子写 |
| `internal/paths` | 默认数据布局与私有目录创建 |
| `internal/textutil` | CJK 宽度、截断、换行 |

依赖方向单向：`cmd → cli/tui/daemon → core/profile/adapter → model/fsutil/safety`。Core 与 Profile 彼此通过明确入口协作：Profile 使用注入的 `binaryFor(core)` 做校验；Core 使用 `profile.Manager` 读取配置。测试在 `internal/core` 中用 fake `Adapter` 与 fake `Process` 替换真实进程，其余事务逻辑走真实代码。

## 4. Profile Manager

### 4.1 磁盘布局与元数据

```text
<root>/
  profiles/<id>/
    meta.json                  Profile 元数据
    config.yaml | config.json  当前生效配置
    backups/<time>-<rand>.<ext> 历史版本（最多 20 份）
  cores/<core>/<version>/
    mihomo | sing-box           已校验的内核二进制
    meta.json                  二进制/压缩包 SHA-256、安装时间等
  run/
    termclashd.sock
    core/                       核心 `-d` / 工作目录
    runtime-* / rollback-*     运行时配置副本（0600）
  logs/core.log                核心日志（轮转 core.log.1）
  state.json                   活动运行态 + LastExit
```

`Profile` 包含 PRD 要求的字段：`id/name/source_type/source_url/core_type/file_path/created_at/updated_at/last_updated_at/last_update_status`，并补充 `last_update_error`、`auto_update`、`update_interval_minutes`、`next_update_at`。`file_path` 存储相对路径，但读取时总是根据经校验的 `id + core_type` 重新计算，避免元数据路径穿越。

### 4.2 原子更新

```mermaid
sequenceDiagram
    participant S as Scheduler / RPC
    participant PM as Profile Manager
    participant F as HTTPFetcher
    participant C as Target core binary
    participant FS as Disk
    S->>PM: update(id)
    PM->>F: GET subscription（≤16 MiB / 60s / ≤5 redirects）
    F-->>PM: bytes 或失败
    alt 下载失败 / 空内容 / HTML / XML
        PM->>FS: 记录 last_update_status=failed, 不改 config
        PM-->>S: 错误（旧配置保持原样）
    else 候选内容
        PM->>FS: 写 .candidate-<rand>（0600）
        PM->>C: `<core> -t/-check` 校验候选文件
        alt 校验失败
            PM->>FS: 删除候选；记录失败；旧 config 未动
            PM-->>S: validation_failed
        else 校验通过
            PM->>FS: 复制旧 config 到 backups/（失败即中止）
            PM->>FS: rename(candidate, config)（原子替换）
            PM->>FS: 原子写 meta.json（updated_at/last_updated_at=ok）
            PM-->>S: 新 Profile
        end
    end
```

- 下载使用独立 `http.Client`（60 秒超时、最多 5 次重定向、仅 http/https）；`Content-Length` 与流式读取都有 16 MiB 上限。
- “像 HTML / XML”只是额外快速拒绝；真正的内容准入是目标核对的 `Validate`。
- 候选文件先写在 Profile 同目录，保证 rename 同文件系统；`fsutil.WriteFileAtomic` 用 `CreateTemp → chmod 0600 → write → fsync → close → rename`。
- 旧配置先备份再 rename；备份失败时不覆盖旧配置。验证失败不会产生备份；更新失败只写 `LastUpdateStatus/LastUpdateError/NextUpdateAt`，**不修改 `UpdatedAt` 与 `LastUpdatedAt`**。
- 本地 Profile 的 `last_update_status` 为 `local`；URL 首次成功为 `ok`；失败为 `failed`。`Update` 对本地 Profile 返回 `failed_precondition`。
- 所有 Profile 操作在同一 manager 互斥锁下串行化（包括网络下载）；这简化了“下载期间用户编辑/删除”的竞态，代价是一次更新会短暂阻塞其他 Profile RPC。TUI 在 busy 时不会并发轮询。

### 4.3 备份、恢复与编辑

- 每次成功的 URL 更新、`profile.replace`、`profile.restore` 之前都会创建一份旧配置备份；最多保留 20 份。
- 备份 ID 是 basename 且只允许字母数字 `.-_` 并以 `.yaml`/`.json` 结尾；`Restore` 用 `Lstat` 确认是普通文件，拒绝路径分隔符与 `..`。
- 恢复也会验证候选（用目标核心）→ 备份当前 → rename → 更新元数据；因此恢复旧版本不会绕过语法校验。
- CLI `profile edit` 通过 RPC 取回配置到私有临时文件（`0700` 目录、`0600` 文件）；用户退出编辑器后调用 `profile.replace`。若校验/保存失败，临时编辑副本保留并提示路径。编辑器优先级 `$VISUAL` → `$EDITOR` → `vi`。TUI 不内嵌编辑器。

### 4.4 定时更新

- `AutoUpdate` 默认关闭；`AddURL --auto-update` 或 TUI `t` 可开启。
- 间隔范围 15–10080 分钟，默认 1440。未显式传 `--interval` 时保留已保存的间隔。
- daemon 内调度器每分钟调用 `UpdateDue(now)`，只选择 `source_type=url && auto_update && next_update_at<=now` 的 Profile；每个成功/失败都会推进下次时间，不会卡在同一失败项上，也不会阻塞其他 Profile。
- 定时更新仅更新磁盘上的 Profile；不会热切换正在运行的核心。需要时由用户 `core restart` / `core switch` 使用新配置。

## 5. Core Manager

### 5.1 状态与单核心约束

`state.json` 保存 `ActiveRuntime`（core、profile、pid、API 地址、API 密钥、运行时配置路径、内核二进制/版本、启动时间）与 `LastExit`。活动运行态只存在于 daemon 内存与这个 0600 文件里；`ActiveInfo` 发给客户端时会去掉密钥与路径。

`Core Manager` 用单个互斥锁串行化 start/stop/restart/switch/代理 API 转发。每次启动在 `runDir` 生成唯一 `runtime-<core>-<profile>-<rand>.<ext>`，随机生成 32 字节 API 密钥。`apiPort` 在一个全新启动时由系统分配的空闲回环端口决定；切换与重启时复用当前 `APIAddr` 的端口，所以回滚保持原端口。

受管进程由 `Process` 接口抽象（`PID/Done/Terminate/Kill`）：

- 生产实现 `startRealProcess` 用 `exec.Command` 启动，stdin 为 nil，stdout/stderr 指向 `logs/core.log`（权限 0600；启动前 ≥10 MiB 轮转一次）。
- `cmd.Wait` 的结果通过 channel 通知 watcher；正常退出（未被 Stop 标记）同样按异常/非预期退出记录到 `LastExit`。
- Linux `Terminate` 发送 `SIGTERM`；超时后 `SIGKILL`。启动健康检查失败会强制结束本次进程。
- watcher 发现非预期退出时清空活动状态、记录 `LastExit{Abnormal:true, Reason:...}`、移除运行时副本，并保存状态。0.1 不做自动拉起来（避免配置错误导致重启风暴）。

### 5.2 启动与健康检查

1. 解析 Profile；读取 `binaryFor(core)` 得到最新已安装内核。
2. 生成空闲回环端口与随机密钥；`adapter.BuildRuntime` 从 Profile 源文件生成运行时副本。
3. `adapter.Validate` 用目标内核校验运行时副本。
4. 启动进程，轮询**认证后的**控制 API `/version`（sing-box 若没有该端点则回退到认证的 `/proxies`）。
5. 在 `healthTimeout`（默认 15s）内健康后，写 `state.json`（0600）并启动 watcher；随后客户端收到 `ActiveInfo`。
6. 期间进程退出、超时或状态落盘失败都会结束该进程并清理运行时副本，不留下 Active。

### 5.3 切换事务与回滚

```mermaid
flowchart TD
    A["switch(targetCore, targetProfile)"] --> B["解析目标 Profile，检查目标核心二进制"]
    B --> C["生成目标运行时副本（目标端口 = 当前端口）并做目标核心校验"]
    C -- 失败 --> C1["旧核心保持运行，删除目标副本"]
    C -- 通过 --> D{"当前有活动核心？"}
    D -- 无 --> E["直接启动目标；失败则清理"]
    D -- 有 --> F["复制当前 runtime 文件为 rollback 字节副本"]
    F --> G["停止旧核心（SIGTERM→等待→SIGKILL）"]
    G --> H["启动目标，轮询认证健康 API"]
    H -- 成功 --> I["保存新活动态；删除旧 runtime 与 rollback 副本"]
    H -- 失败 --> J["清理目标进程/副本"]
    J --> K["用 rollback 字节副本重启旧核心：同 profile、同端口、同密钥、同二进制/版本"]
    K -- 成功 --> L["active=旧运行时；返回 switch_failed + rolled_back=true"]
    K -- 失败 --> M["active=空；返回 switch_failed + rolled_back=false，提示手工修复"]
```

关键性质：

- 目标配置校验发生在停止旧核心**之前**；语法错误/配置错误不会造成服务中断。
- 回滚不复用 Profile 当前内容，也不重新生成端口/密钥；它从切换前保存的 runtime 字节副本启动，因此即使用户在切换窗口更新了 Profile 或换了配置，也恢复原运行时。
- 回滚使用独立的 `context.WithTimeout(context.Background(), healthTimeout+30s)`，不继承可能已取消的请求 context。
- 成功切换后旧 runtime 文件与 rollback 副本删除；回滚成功时 rollback 副本成为当前 runtime 文件。
- `Restart` 同样先复制当前 runtime、停止、再用该副本启动；失败时不会假装成功，返回 `failed_precondition` 并说明当前无核心在运行。`Restart` 失败不会尝试第二次相同启动（与 Switch 的跨核心回滚不同）。
- 若停止阶段本身失败（进程不退出等），直接返回错误，目标 runtime 副本清理，不继续启动第二个进程。

### 5.4 daemon 重启后的恢复

`NewManager` 启动时读取 `state.json`：

- 若存在 Active 且该 PID 仍存活、认证 API 健康：说明是上次 daemon 留下的受管核心。用 `externalProcess`（轮询 PID + 信号）重新接管并继续监控，不重复启动另一个核心。
- 若认证 API 不可用但 `/proc/<pid>/exe` 仍匹配我们安装的二进制：终止该遗留核心后清空状态。
- 不能确认 PID 属于我们的二进制时绝不按 PID 杀进程；只清空状态并记录异常 `LastExit`。
- 重启时不会触发自动重新启动被停止的核心；`systemctl` 的 `KillMode=mixed` 会在服务停止/重启时清理整个 cgroup，避免孤儿核心破坏单核心约束。

## 6. Adapter 与核心 API

`adapter.Adapter` 接口把差异限制在两个实现中：

```go
type Adapter interface {
    Core() model.CoreType
    ConfigExtension() string
    Validate(ctx, binary, configPath string) error
    BuildRuntime(sourcePath, destPath string, apiPort int, secret string) error
    RunArgs(runtimePath, workDir string) []string
    VersionArgs() []string
    Version(ctx, binary string) (string, error)
    Health(ctx, apiAddr, secret string) error
    ProxyGroups(ctx, apiAddr, secret string) (model.ProxySnapshot, error)
    SelectProxy(ctx, apiAddr, secret, group, node string) error
    TestProxy(ctx, apiAddr, secret, groupOrNode, testURL string) (int, error)
}
```

Mihomo 与 sing-box 的代理/延迟能力都通过各自核心提供的 **Clash-compatible 本地控制 API** 读取。`internal/adapter/clash.go` 不继承环境中的 HTTP 代理（`Transport.Proxy=nil`），只允许回环地址，并在请求上带 `Authorization: Bearer <secret>`。

能力差异：

- `/proxies` 中的对象才会成为组/节点；不会根据 UI 需要生成不存在的组。
- 仅当类型为 `Selector`（忽略大小写）时 `Selectable=true`；`URLTest`、`Fallback`、`LoadBalance` 等即使 mihomo API 在部分版本允许设置，0.1 也不宣称可手动切换。`proxy select` 对这类组返回 `failed_precondition` 或核心拒绝后的错误，由 TUI 显示只读提示。
- `/proxies/{name}/delay` 返回的真实延迟才写入 `Latency`；未测过为 `-1`，`Alive=false`；只有核心结果大于 0 才设置 `Alive=true`。测试 URL 默认 `https://www.gstatic.com/generate_204`，可通过 CLI `--url` 覆盖，且必须是 http/https。
- 健康检查先 `/version`，仅在 404/405 时回退 `/proxies`；401 不会被视为健康。

### 6.1 控制器注入

- **Mihomo**：YAML Node 往返，保留注释/其他字段；设置 `external-controller: 127.0.0.1:<port>` 与 `secret`，并删除 `external-controller-tls`、`external-controller-unix`、`external-controller-pipe`、`external-ui*`。源 Profile 文件不变。
- **sing-box**：JSON 解码（`UseNumber` 保数字精度），将 `experimental.clash_api.external_controller` 与 `secret` 写入；保留该对象的其他字段（如 `cache_file`、`store_selected`）与其他顶层配置。已存在但类型不对的 `experimental`/`clash_api` 会报错，而不是覆盖。
- 每次生成的运行时副本 `0600`；密钥保存在 `state.json` 与运行时文件中，均为 0600。

### 6.2 代理操作与锁

`core.Manager.ProxyGroups/SelectProxy/TestProxy` 在受管核心活动时转发到适配器；无活动核心返回 `failed_precondition` 并带“先启动 Profile”的提示。代理 API 调用期间持有 manager 锁，所以切换核心不会与在途的节点选择/延迟测试交错；延迟测试最长受 30 秒方法预算限制。

## 7. 内核安装与供应链校验

`internal/core/installer.go` 只接受 `mihomo` / `sing-box`，版本参数为 `latest` 或 `vX.Y.Z[-pre]`（正则白名单）。流程：

1. `GET /repos/<owner>/<repo>/releases/latest` 或 `/releases/tags/<tag>`（GitHub REST，45 秒 context 超时）。
2. 按平台选择精确资产名（当前只允许 `linux/amd64`、`linux/arm64`；非 Linux 明确 `unsupported`）。
3. **必须**存在 GitHub release metadata 中的 `digest: "sha256:<64hex>"`；缺失直接拒绝，不下载。
4. 下载流式写入临时目录、同时计算 SHA-256、限制压缩包 256 MiB、解压二进制上限 512 MiB；摘要不一致删除临时目录。
5. Mihomo `.gz` 直接解压；sing-box `.tar.gz` 只读取 basename 为 `sing-box` 的普通文件（忽略符号链接/目录条目，不按归档路径写磁盘），防止归档路径穿越。
6. 重新计算二进制 SHA-256；执行二进制版本命令并检查输出版本字符串；写入 `meta.json` 后再 rename 整个版本目录到 `cores/<core>/<version>`。
7. 已存在且二进制哈希匹配的版本直接返回 `AlreadyInstalled=true, Verified=true`，不重复下载。

安装器当前只支持官方仓库；它信任 GitHub API/TLS 与 GitHub 发布的摘要，并未另行验证独立签名（上游发布元数据被攻破仍是剩余风险）。不会执行用户提供的任意 URL 或校验脚本。

### 7.1 自包含发布包（`make bundle`）

0.1 的正式发布物是**离线自包含的 tar.gz**：服务器不需要在安装后执行 `termclash core install` 去下载核心。构建时流程如下：

1. `make dist` 交叉编译 TermClash 的两个 Go 二进制到 `dist/termclash-linux-<arch>/`。
2. `scripts/fetch-cores.py --arch <arch> --out <binary dir>` 读取 `packaging/cores.lock.json` 中固定的版本、官方 Releases 下载 URL 与官方 SHA-256 摘要（当前为 Mihomo `v1.19.35`、sing-box `v1.14.10`），下载到 `.cache/cores/`，校验摘要后解压。Mihomo 取 gzip 中的二进制；sing-box 只读取 tar 中 basename 为 `sing-box` 的普通文件，不按归档路径落盘。解压后的二进制计算 SHA-256，并与同样的 `meta.json` 布局写入 `cores/<core>/<version>/`（其中 `archive_sha256`、`asset` 也来自 lockfile，供 `Installer` 的既有读取逻辑识别）。这一步在构建机执行；不需要运行目标架构的二进制，也不向服务器拉取任何东西。
3. `scripts/make-bundles.py --version <version>` 把 TermClash 二进制、两个内核、`install.sh`、README/LICENSE/NOTICE、THIRD_PARTY_NOTICES.md、完整上游与 Go 依赖许可证、按文件生成的 `SHA256SUMS` 打成 `dist/termclash-<version>-linux-<arch>.tar.gz`。归档内权限与属主固定为 root:root；构建脚本跨平台（Python 3.10+ 标准库）。
4. 服务器上 `install.sh` 检测到 `cores/` 后，把它复制/合并到 `/var/lib/termclash/cores`，设置 `root:root`、目录 `0700`、`meta.json` `0600`、内核二进制 `0755`；随后 daemon 的 `ListVersions`/`BinaryFor` 直接识别这些版本。安装器不会删除数据目录里已有的更新版本目录。它同时保留之前已有的版本布局探测（扁平发布包、`dist/termclash-linux-<arch>/`、仓库 `dist/`、`bin/`、脚本自身目录），并在 `--dry-run` 里显示是否发现随包内核。
5. 仅当使用 `make dist` 但不经过 `make bundle`、或者手动只复制了二进制时，`cores/` 才可能缺失；此时安装器会明确提示，需要一次可选的 `termclash core install`。

`termclash core install` 代码路径保留：它仍可从官方 GitHub Releases 安装/升级指定版本，使用与构建打包相同的摘要/版本校验原则，方便用户日后更新或恢复。发布包中的内核版本由 lockfile 决定；要升级随包版本，更新 lockfile（版本、URL、摘要）后重新 `make bundle`，这是构建发布物的操作，不需要服务器在线。

发布包内附 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) 与 `licenses/`：Mihomo 与 sing-box 是独立 GPL 项目，发布包按各自许可证原样再分发未修改的官方二进制，并给出精确源码 tag 地址；FlClash 仍只是 TUI 设计参考，不包含任何其代码或素材。

## 8. 协议与 CLI

### 8.1 RPC 方法

| 方法 | 作用 |
| --- | --- |
| `status.get` | 客户端安全的状态快照（不含密钥/运行时路径） |
| `core.list` / `core.install` | 已安装版本摘要 / 下载验证安装 |
| `core.start <profile>` / `core.stop` / `core.restart` / `core.switch` | 生命周期与切换 |
| `profile.list/get/add_url/import/update/validate/delete/backups/restore/replace/set_auto_update` | Profile 管理；`import` 发送客户端读取的字节，`replace` 同理 |
| `proxy.groups/select/test` | 当前核心真实 API 的策略组、节点切换与延迟 |
| `requests.snapshot` / `requests.close` | 当前核心 `/connections` 的真实活动连接、累计上传/下载；按连接 ID 关闭（DELETE） |
| `proxy.endpoint` | 从活动 Profile 运行时配置解析本地 mixed/http/socks 入站，返回回环 HTTP/SOCKS URL |
| `dashboard.snapshot` | 一次返回实时流量采样 `traffic`、活动连接 `connections`、出站模式能力 `mode`、系统代理状态 `system_proxy` |
| `proxy.mode.set` | Mihomo 出站模式切换（`rule`/`global`/`direct`）；sing-box 等缺少 `ModeController` 的核心返回 `unsupported` |
| `system.proxy.set` | 开启/关闭登录 shell 系统代理环境文件（`/etc/profile.d/termclash-proxy.sh`），返回 `SystemProxyStatus` |

`profile.get` 返回配置内容（0600 Socket 的 root 客户端可见，包含订阅配置里的凭据）；其他 RPC 结果不包含 API 密钥。`profile.delete` 拒绝删除活动 Profile，必须先用 `core stop` 或 `core switch`。

### 8.2 超时与错误

`rpc.MethodTimeout`：安装 20 分钟；核心启停/重启/切换与 Profile 更新/新增/恢复/替换/校验 2 分钟；代理选择/延迟测试 30 秒；其余 30 秒。服务端按此设置 handler context；CLI/TUI 客户端会额外加一些余量。

所有错误使用稳定 code：`invalid_argument`、`not_found`、`already_exists`、`failed_precondition`、`validation_failed`、`update_failed`、`permission_denied`、`unsupported`、`busy`、`switch_failed`、`daemon_unavailable`、`internal`。CLI 映射到 README 的退出码表。错误含 `message`、可选 `hint` 与 `details`；JSON 模式下写到 stderr。

### 8.3 CLI 输出

- `--json` 成功写一个 JSON 文档到 stdout；错误写一个 JSON 错误对象到 stderr。人类模式输出表格/说明，表格按显示宽度对齐 CJK。
- 全局参数可以出现在命令前后。子命令 flag 使用支持位置参数前后混排的自定义 `parseInterspersed`（仅长 flag）。
- `profile edit` 是唯一直接与本地编辑器交互的命令；它不初始化 TUI。

### 8.4 连接、实时流量、出站模式、系统代理与终端接入

- **连接/流量数据**：`internal/adapter` 新增可选接口 `Inspector`（`Connections`/`CloseConnection`），不扩大主 `Adapter` 接口，因此已有 fake 核心不需要实现不存在的功能。Mihomo 与 sing-box 都通过认证后的本地 Clash-compatible API 读取 `/connections`：字段映射到 `model.Connection`（目标/协议/出口链/规则/进程/流量/开始时间），按 `Start` 倒序，空列表正规化为 `[]`。`DELETE /connections/{url.PathEscape(id)}` 用于关闭单个连接；404 映射 `not_found`。`internal/core.Manager` 的 `Connections/CloseConnection` 与原有代理方法一样在 manager 锁下转发，没有活动核心时返回 `failed_precondition`。
- **数据范围**：`uploadTotal/downloadTotal` 是**当前核心启动以来**的累计值；分类统计（按目标、按出口）只聚合 `/connections` 当前仍活动的连接，因此 TUI 流量页明确标注这一点，不把活动连接快照当作全天/历史统计。`/connections` 不提供的数据（DNS 查询、日/周/月历史、日志、规则）不会被编造。
- **本地代理端点解析**：`LocalEndpointProvider` 是第二个可选接口。Mihomo 从运行时 YAML 读 `mixed-port`/`port`/`socks-port`；sing-box 从运行时 JSON `inbounds[]` 读 `type` 为 mixed/http/socks 的 `listen_port`（回环/通配/缺省 `listen` 接受，明确非回环监听跳过）。仅生成 `http://127.0.0.1:<port>` 与 `socks5h://127.0.0.1:<port>`；无本地入站时返回 `failed_precondition`。
- **实时流量采样**：`core.Manager.Dashboard` 在 manager 锁内调用一次 `Inspector.Connections`，再以当前活动核心身份（core/PID/startedAt/APIAddr）更新内存 `trafficTracker`。第一次样本速率为 0；后续按 `uploadTotal/downloadTotal` 的差值除以耗时（仅接受 ≥0.2s 的采样）得到 B/s，保留峰值与最多 60 个 1 秒级样本；核心切换/重启后身份变化会重置。`DashboardSnapshot.Traffic` 同时带累计总量。这只在 TUI 轮询 `dashboard.snapshot` 时推进，不额外常驻采样 goroutine，更不会伪造历史流量。
- **出站模式**：可选的 `ModeController` 只由 Mihomo 实现，通过认证后的 `GET/PATCH /configs` 读取/设置 `mode`；写操作只接受精确的 `rule|global|direct`。sing-box 不实现该接口，`ProxyMode` 返回 `Supported=false` 与原因（不是错误）；TUI 据此显示只读说明而不注册模式按钮。`Dashboard` 中模式读取失败会被隔离为 `Supported=false`，不影响流量/连接数据。
- **系统代理环境文件与 bash hook**：`internal/core/systemproxy.go` 管理 `/etc/profile.d/termclash-proxy.sh`（可由测试注入 `systemProxyPath`）。开关启用且活动核心有可用回环 HTTP/SOCKS 入站时，daemon 以 `0644` 原子写入 POSIX `export`（`http://127.0.0.1:<port>`/`socks5h://127.0.0.1:<port>`、`NO_PROXY`、`TERMCLASH_PROXY_ACTIVE=1`，单引号转义，无凭据）；停止、异常退出、切换停止或关闭开关时移除；开关保持开启时，成功启动/重启/切换/回滚以及 daemon 恢复 reattach 会重建；无活动核心时 `Enabled=true, Applied=false`（`Reason="no active core"`）。开启时若核心无可用端点或写文件失败会返回错误并保留旧状态。状态持久化 `system_proxy` 和 `last_profile_id`（成功 Start/Switch/Restart 更新，Stop 不清除；旧 state 的活动 Profile 作为回退）。`install.sh` 幂等维护 `/etc/bashrc`、`/etc/bash.bashrc` 中的受管交互 bash `PROMPT_COMMAND` hook（标记 `# >>> termclash-proxy >>>`/`# <<< termclash-proxy <<<`，`--uninstall` 清理）：hook 每提示符 source 受管 env 文件；文件缺失且 marker 存在时 unset 变量。这样退出 TUI 后，已加载 hook 的当前 bash 在下一提示符自动加载/清理，新开交互 bash 自动加载；安装前已打开的 shell 需一次性 `source /etc/bashrc` 或重开（子进程无法改父 shell 环境）。
- **为什么还需要 `eval`**：`termclash env` 调 `proxy.endpoint` 输出 POSIX `export HTTP_PROXY/HTTPS_PROXY/ALL_PROXY/NO_PROXY`（以及小写）；`eval "$(sudo termclash env)"` 只影响执行它的当前 shell 及其子进程，不会写 hook 或 marker。系统代理通过 `/etc/profile.d` + 交互 bash prompt hook 覆盖新 bash 终端与已加载 hook 的当前 bash；**未加载 hook 的旧 shell、非 bash、数组式 `PROMPT_COMMAND` 或脚本**仍需 `eval`。安装前已打开的 bash 需要一次性 `source /etc/bashrc` 或重开——子进程无法修改父 shell 的进程环境。TUN/系统级透明代理仍由 Profile 的 TUN 与管理员系统配置实现，0.1 TUI 不提供 TUN 开关。
- **订阅配额**：`internal/profile` 的 `HTTPFetcher` 支持可选的 `HeaderFetcher`（保持 `Fetcher` 接口兼容），AddURL/成功 Update 时解析响应头 `subscription-userinfo`（upload/download/total/expire），保存到 Profile 的 `subscription_*` 字段；没有该头或失败更新时保留/重置规则见 quota 测试。TUI 只展示真实存在的配额，不生成假进度。
- **TUI 页面**：总览（电源直开直停、实时流量/sparkline、模式/系统代理、配额/出口、最近连接/策略组预览）、请求页（活动连接列表 + 关闭确认）、流量页（当前运行累计 + 活动连接按目标/出口条形聚合）、工具页（本地 Profile 备份列表、恢复确认、远程备份占位说明）复用上述 RPC 与已有 `profile.backups/restore`；键盘和鼠标共享同一动作入口，模态按钮支持方向键移动焦点 + Enter 激活 / Esc 或 q 取消。`status.get` 扩展了 `last_profile_id` 与 `system_proxy`，供总览和离线状态使用。
- **代理组顺序、状态与全量测延迟**：Clash `/proxies` 是 JSON map，顺序会丢失；可选接口 `ProxyGroupOrderer` 由两个适配器实现，Mihomo 读取活动 runtime YAML 的 `proxy-groups` 顺序，sing-box 读取 runtime JSON 的 `outbounds` 顺序（仅筛选 selector/urltest/fallback/load-balance 组）。`core.Manager.ProxyGroups` 在返回前按订阅顺序重排策略组并把 `GLOBAL` 固定放最后；读不到顺序时保留 API 顺序并把 `GLOBAL` 移尾。TUI 代理页因此默认进入订阅第一个组，而不是 `GLOBAL` 的全部节点列表。`ProxyNode.Status` 区分 `unknown/alive/failed`：sing-box 的 `alive:null` 且无 history 保持未测，显式 `alive:false` 或最近延迟为 0 记失败；嵌套组通过 `model.IsProxyGroupType` 与真实节点区分。页面节点始终按延迟升序稳定排序（未测/失败在后），进入组时光标落到 `now` 当前节点，排序/刷新后按名称保持选中节点；`T`/`[ 全量测延迟 ]` 收集所有策略组中真实代理节点（去重、跳过组条目），以最多 8 并发调用既有 `proxy.test`（不新增 RPC），结果写回各组的同名节点，失败置 `-1` 并标记失败，汇总成功/失败数量并提示；`t` 仍为单节点测试，`i` 打开完整节点详情。所有 CLI/TUI 文本宽度计算和输出前统一经过 `textutil.Sanitize`，剥离终端转义、C0/C1 控制字符与双向控制字符。

## 9. TUI（FlClash 启发）

TUI 在 `internal/tui` 自实现，不依赖 Bubble Tea / tcell 等 UI 框架（只依赖 `x/term` 进入 raw mode）。细节见 [TUI.md](TUI.md)。要点：

- 单个 goroutine 维护状态与渲染；RPC 轮询、操作和按键通过 channel 汇入主循环，避免数据竞争。
- 终端恢复在 `defer` 中：正常退出、Ctrl+C、上下文取消都恢复 raw state、显示光标、退出备用屏幕。
- 2 秒轮询只在非 busy 且无 modal 时运行；busy 时显示旋转指示并禁止发起重复操作，但允许 `q`/Ctrl+C 退出；操作在服务端继续。
- 颜色使用 256 色 SGR，整行反向高亮用于选中项，以兼容浅色/深色终端主题；不依赖 Nerd Font 或图形环境。鼠标通过 SGR 上报（1000+1006）作为可选增强，键盘保留完整操作路径；偏好文件保存语言，渲染产生的 hitbox 与画面使用同一布局计算。
- 固定布局在内容宽度不足时截断/换行；最小 `60×18`；更小窗口显示明确提示而不是破坏全屏输出。

## 10. 主要故障与行为

| 场景 | 行为 |
| --- | --- |
| 订阅返回 HTML / 截断 / 超大 | 拒绝替换旧 config；记录失败；下次重试时间推进 |
| 配置被目标核拒绝 | 旧 config 与备份保持不变；返回 `validation_failed` |
| 备份失败 | 中止更新/替换/恢复，不覆盖当前文件 |
| 目标核心二进制未安装 | 在任何停止操作前返回 `failed_precondition` 并给出安装命令 |
| 目标启动失败/健康超时 | 终止目标；用备份 runtime 恢复旧核心，保持端口和密钥；返回 `switch_failed` + rolled_back |
| 回滚也失败 | 目标被清理，活动状态为空；错误给出双重失败信息，提示检查 log 后手工 start |
| 核心异常退出 | watcher 清空活动状态，`LastExit.Abnormal=true`，不自动重启 |
| 状态保存失败（启动后） | 立即停止刚启动的核心，避免不可追踪的活动核心 |
| daemon 重启且旧核心健康 | 通过认证 API 重新接管并继续监控 |
| 客户端退出/断连 | daemon handler 与核心继续运行；不取消服务端事务 |
| 终端太窄/太小 | 显示 too-small 提示，按键/退出仍可用 |
| 语言切换 | `l` 即时切换 zh/en；`TERMCLASH_LANG` 与 locale 作为初始值 |

## 11. 扩展新的核心

新增核心时不需要改整个应用：实现 `adapter.Adapter` 与 `model.CoreType` 常量、在 `daemon.NewApp` 的适配器表与 `SupportedCores` 注册、在 `core.Installer` 的 repo/asset 选择中加入对应规则（以及校验流程），并补充 `rpc` 参数如需要（现有代理/Profile 接口多数可复用）。若新核心没有 Clash-compatible API，应新增能力接口或返回 `unsupported` 明确差异，而不是为了统一 UI 伪造组/节点。

## 12. 已知限制与后续

- 0.1 的 CLI/TUI 仍需以 root 调用；后续优先做受限客户端通道。
- 没有真实 Rocky Linux 9 上的内核端到端自动化验证；CI/发布流程需要在真实 VM 上补上官方资产下载、健康 API、代理组切换的 live smoke test。
- 订阅定时器为 daemon 内 ticker，不是 systemd timer；daemon 停止期间不会补跑（下次 tick 后到期项会更新）。
- 每个 Profile 独立存储，尚未合并多订阅；无全局导出/恢复。
- 核心安装只支持官方仓库与两个架构；官方 Release 资产布局若变化需要更新安装器并重新验证。
- 上游代理核心以 root 受管进程运行；导入了不受信任的 Profile 等于让核心解析不可信配置。0.1 的信任边界是“能调用 root Socket 的用户/管理员选择的 Profile”。
- 连接列表/实时采样/流量累计来自核心实时 API；**历史流量持久化、DNS 查询、日志、规则、TUN/系统级透明接管**尚未实现。系统代理通过 `/etc/profile.d/termclash-proxy.sh` + 交互 bash prompt hook 生效：已加载 hook 的当前 bash 在退出 TUI 后下一个提示符自动同步，新开 bash 自动加载；安装前已打开/未加载 hook 的 shell 需一次性 source 或 `eval`，非 bash 仍需 `termclash env`；TUN 仍由 Profile 与管理员系统配置负责，0.1 TUI 不提供假的 TUN/历史图表。
- TUI 不内嵌编辑器；不提供鼠标支持；没有流量/连接/日志/规则页（P1）。
