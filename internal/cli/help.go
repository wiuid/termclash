package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/textutil"
)

type helpEntry struct {
	Name string
	Zh   string
	En   string
}

type helpDoc struct {
	TitleZh  string
	TitleEn  string
	DescZh   string
	DescEn   string
	Usage    []string
	Args     []helpEntry
	Flags    []helpEntry
	Notes    []helpEntry
	Examples []string
}

var commandHelps = map[string]helpDoc{
	"help": {
		TitleZh: "help — 查看命令行帮助",
		TitleEn: "help — show command-line help",
		DescZh:  "显示总帮助，或查看指定命令、子命令及其参数说明。",
		DescEn:  "Show general help or help for a command, subcommand and its arguments.",
		Usage: []string{
			"termclash help",
			"termclash help <command> [subcommand]",
		},
		Args: []helpEntry{
			{Name: "[command]", Zh: "顶层命令，例如 core、profile、proxy、requests", En: "top-level command, such as core, profile, proxy or requests"},
			{Name: "[subcommand]", Zh: "可选子命令，例如 core install、proxy test-all", En: "optional subcommand, such as core install or proxy test-all"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "任意命令后加 -h 或 --help 也会显示对应的中文帮助。", En: "Adding -h or --help after any command also shows that command's help."},
		},
		Examples: []string{
			"termclash help",
			"termclash help profile add-url",
			"termclash proxy test-all --help",
		},
	},
	"doctor":          {TitleZh: "本地运行诊断", TitleEn: "Check daemon, controller and loopback listeners", Usage: []string{"termclash doctor [--probe URL]"}},
	"logs":            {TitleZh: "查看脱敏日志", TitleEn: "Read the last 200 redacted lines. Follow in text mode.", Usage: []string{"termclash logs [--follow]"}},
	"rules":           {TitleZh: "列出 Mihomo 规则", TitleEn: "List Mihomo routing rules", Usage: []string{"termclash rules list"}},
	"dns":             {TitleZh: "使用 Mihomo 查询 A 记录", TitleEn: "Query an A record through Mihomo", Usage: []string{"termclash dns query <domain>"}},
	"requests watch":  {TitleZh: "连续查看连接", TitleEn: "Poll connections in text mode", Usage: []string{"termclash connections watch"}},
	"traffic history": {TitleZh: "查看 UTC 流量统计", TitleEn: "View sampled traffic totals in UTC", Usage: []string{"termclash traffic history [day|week|month]"}},
	"tun":             {TitleZh: "管理临时 TUN", TitleEn: "Manage temporary TUN", DescZh: "默认不接管路由。--route 需指定远程管理 IP，验证后 60 秒内 confirm。", DescEn: "No routes by default. --route requires a remote management IP. Confirm within 60 seconds.", Usage: []string{"termclash tun [status|check|on|off|confirm] [--route <management-ip>]"}},
	"backup":          {TitleZh: "离线数据备份与迁移", TitleEn: "Offline backup and migration", DescZh: "先停止守护进程。备份含订阅密钥，未加密。仅恢复到新目录。", DescEn: "Stop daemon before creation. Archive contains unencrypted credentials. Restore only into a new directory.", Usage: []string{"termclash backup create|verify <file>", "termclash backup restore <file> <new-directory>"}},
	"status": {
		TitleZh: "status — 查看运行状态",
		TitleEn: "status — show runtime status",
		DescZh:  "查看 daemon、活动内核、配置数量、内核版本和上次退出原因。",
		DescEn:  "Show daemon health, active core, profile count, installed core versions and the last exit.",
		Usage:   []string{"termclash status"},
		Examples: []string{
			"sudo termclash status",
			"sudo termclash --json status",
		},
	},
	"dashboard": {
		TitleZh: "dashboard — 查看总览快照",
		TitleEn: "dashboard — show the overview snapshot",
		DescZh:  "对应 TUI 总览页：运行状态、实时/峰值/累计流量、活动连接、出站模式与系统代理状态。",
		DescEn:  "Matches the TUI Overview page: runtime status, live/peak/total traffic, active connections, routing mode and system proxy state.",
		Usage:   []string{"termclash dashboard"},
		Notes: []helpEntry{
			{Name: "", Zh: "没有活动内核时仍会显示 daemon 与系统代理状态，但不返回流量快照。", En: "When no core is running, daemon and system-proxy status are still shown without a traffic snapshot."},
		},
		Examples: []string{
			"sudo termclash dashboard",
			"sudo termclash --json dashboard",
		},
	},
	"core": {
		TitleZh: "core — 管理代理内核",
		TitleEn: "core — manage proxy cores",
		DescZh:  "列出、安装、启动、停止、重启或切换 Mihomo / sing-box 内核。",
		DescEn:  "List, install, start, stop, restart or switch Mihomo / sing-box cores.",
		Usage:   []string{"termclash core <subcommand> [arguments]"},
		Args: []helpEntry{
			{Name: "list", Zh: "列出已安装版本与当前活动版本", En: "list installed versions and the active version"},
			{Name: "install", Zh: "下载、校验并安装官方内核", En: "download, verify and install an official core"},
			{Name: "start", Zh: "启动一个 Profile；省略参数时自动选择上次或唯一配置", En: "start a profile; without a reference, use the last-used or only profile"},
			{Name: "stop", Zh: "优雅停止当前内核", En: "gracefully stop the active core"},
			{Name: "reload", Zh: "重新应用配置", En: "apply saved changes"},
			{Name: "restart", Zh: "重启当前内核并等待健康检查", En: "restart the active core and wait for health"},
			{Name: "switch", Zh: "事务式切换内核/配置，失败自动回滚", En: "transactionally switch core/profile with automatic rollback"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "运行 termclash core <subcommand> --help 查看子命令和参数说明。", En: "Run termclash core <subcommand> --help for subcommand arguments."},
		},
	},
	"core list": {
		TitleZh:  "core list — 列出内核",
		TitleEn:  "core list — list cores",
		DescZh:   "显示 mihomo 与 sing-box 的安装状态、可用版本和活动版本。",
		DescEn:   "Show install state, available versions and the active version for mihomo and sing-box.",
		Usage:    []string{"termclash core list"},
		Examples: []string{"sudo termclash --json core list"},
	},
	"core install": {
		TitleZh: "core install — 安装或更新内核",
		TitleEn: "core install — install or update a core",
		DescZh:  "从官方发布页下载内核，校验 SHA-256 摘要与版本输出后安装。",
		DescEn:  "Download an official release, verify its SHA-256 digest and version output, then install it.",
		Usage:   []string{"termclash core install <mihomo|sing-box> [--version latest|vX.Y.Z]"},
		Args: []helpEntry{
			{Name: "<mihomo|sing-box>", Zh: "目标内核类型（必填）", En: "target core type (required)"},
		},
		Flags: []helpEntry{
			{Name: "--version VERSION", Zh: "要安装的版本：latest 或 vX.Y.Z（默认 latest）", En: "version to install: latest or vX.Y.Z (default latest)"},
		},
		Examples: []string{
			"sudo termclash core install mihomo --version latest",
			"sudo termclash core install sing-box --version v1.14.10",
		},
	},
	"core start": {
		TitleZh: "core start — 启动内核",
		TitleEn: "core start — start a core",
		DescZh:  "启动指定 Profile。省略参数时优先使用上次使用的 Profile；只有一个配置时直接使用它。",
		DescEn:  "Start a profile. Without a reference, prefer the last-used profile; use it directly when only one profile exists.",
		Usage:   []string{"termclash core start [<id|name>]"},
		Args: []helpEntry{
			{Name: "[id|name]", Zh: "Profile ID 或唯一名称；省略时自动选择", En: "profile ID or unique name; optional when selection is unambiguous"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "存在多个配置且没有上次使用记录时，请显式传入 <id|name>。", En: "When several profiles exist and none was used before, pass <id|name> explicitly."},
		},
		Examples: []string{
			"sudo termclash core start home",
			"sudo termclash core start",
		},
	},
	"core stop": {
		TitleZh: "core stop — 停止内核",
		TitleEn: "core stop — stop the core",
		DescZh:  "优雅停止当前活动内核；配置和备份保持不变。",
		DescEn:  "Gracefully stop the active core; profiles and backups are preserved.",
		Usage:   []string{"termclash core stop"},
	},
	"core reload":      {TitleZh: "重新应用配置", TitleEn: "Reload the active profile", DescZh: "重新读取磁盘配置和覆写，失败时尝试回滚。连接会中断。", DescEn: "Apply saved changes with rollback. Interrupts connections.", Usage: []string{"termclash core reload"}},
	"profile override": {TitleZh: "本地覆写", TitleEn: "Local overrides", DescZh: "映射合并，列表替换，null 删除键。保存后使用 core reload。", DescEn: "Merge maps, replace lists and delete keys with null. Run core reload to apply.", Usage: []string{"termclash profile override <id|name> <file|--clear>"}},
	"core restart": {
		TitleZh: "core restart — 重启内核",
		TitleEn: "core restart — restart the core",
		DescZh:  "使用当前配置重启活动内核，并等待本地管理 API 健康检查通过。",
		DescEn:  "Restart the active core with its current configuration and wait for the loopback API health check.",
		Usage:   []string{"termclash core restart"},
	},
	"core switch": {
		TitleZh: "core switch — 切换内核或配置",
		TitleEn: "core switch — switch core or profile",
		DescZh:  "校验目标配置后事务式切换；启动失败时自动回滚到原内核。",
		DescEn:  "Validate the target profile and switch transactionally; roll back to the previous core on failure.",
		Usage:   []string{"termclash core switch <mihomo|sing-box> [--profile <id|name>]"},
		Args: []helpEntry{
			{Name: "<mihomo|sing-box>", Zh: "目标内核类型（必填）", En: "target core type (required)"},
		},
		Flags: []helpEntry{
			{Name: "--profile REF", Zh: "目标 Profile 的 ID 或名称；省略时使用该内核最近更新的配置", En: "target profile ID or name; defaults to the most recently updated profile for that core"},
		},
		Examples: []string{"sudo termclash core switch mihomo --profile home"},
	},
	"profile": {
		TitleZh: "profile — 管理订阅和本地配置",
		TitleEn: "profile — manage subscriptions and local profiles",
		DescZh:  "添加、导入、更新、校验、编辑、备份、恢复、删除配置，或切换自动更新。",
		DescEn:  "Add, import, update, validate, edit, back up, restore, delete profiles or toggle automatic updates.",
		Usage:   []string{"termclash profile <subcommand> [arguments]"},
		Args: []helpEntry{
			{Name: "list", Zh: "列出所有 Profile", En: "list all profiles"},
			{Name: "add-url", Zh: "添加 URL 订阅", En: "add a URL subscription"},
			{Name: "import", Zh: "导入本地 YAML/JSON 配置", En: "import a local YAML/JSON configuration"},
			{Name: "update", Zh: "从订阅地址更新配置", En: "update from the subscription URL"},
			{Name: "validate", Zh: "使用目标内核校验配置", En: "validate with the target core"},
			{Name: "edit", Zh: "使用 $VISUAL/$EDITOR 编辑配置", En: "edit with $VISUAL/$EDITOR"},
			{Name: "backups", Zh: "列出本地历史备份", En: "list local backups"},
			{Name: "restore", Zh: "校验并恢复历史备份", En: "validate and restore a backup"},
			{Name: "auto-update", Zh: "开启或关闭定时更新", En: "enable or disable scheduled updates"},
			{Name: "delete", Zh: "删除配置及其备份", En: "delete a profile and its backups"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "运行 termclash profile <subcommand> --help 查看子命令和参数说明。", En: "Run termclash profile <subcommand> --help for subcommand arguments."},
		},
	},
	"profile list": {
		TitleZh: "profile list — 列出配置",
		TitleEn: "profile list — list profiles",
		DescZh:  "显示配置 ID、名称、内核、来源、更新时间、状态和自动更新设置。",
		DescEn:  "Show profile ID, name, core, redacted source, update time, status and auto-update settings.",
		Usage:   []string{"termclash profile list"},
	},
	"profile add-url": {
		TitleZh: "profile add-url — 添加订阅",
		TitleEn: "profile add-url — add a subscription",
		DescZh:  "下载订阅内容，用目标内核校验后保存；可同时启用定时更新。",
		DescEn:  "Download the subscription, validate it with the target core, and optionally enable scheduled updates.",
		Usage:   []string{"termclash profile add-url --name NAME --url URL --core CORE [--auto-update] [--interval MINUTES]"},
		Flags: []helpEntry{
			{Name: "--name NAME", Zh: "配置显示名称（必填）", En: "profile display name (required)"},
			{Name: "--url URL", Zh: "订阅地址，支持 http/https（必填；显示时会脱敏）", En: "subscription URL, http/https (required; redacted in output)"},
			{Name: "--core CORE", Zh: "目标内核：mihomo 或 sing-box（必填）", En: "target core: mihomo or sing-box (required)"},
			{Name: "--auto-update", Zh: "启用定时更新（默认关闭）", En: "enable scheduled updates (off by default)"},
			{Name: "--interval MINUTES", Zh: "更新间隔，15–10080 分钟（默认 1440）", En: "update interval in minutes, 15–10080 (default 1440)"},
		},
		Examples: []string{"sudo termclash profile add-url --name home --url 'https://example.test/sub' --core mihomo --auto-update"},
	},
	"profile import": {
		TitleZh: "profile import — 导入本地配置",
		TitleEn: "profile import — import a local profile",
		DescZh:  "读取本地 YAML（Mihomo）或 JSON（sing-box）文件，用目标内核校验后保存。",
		DescEn:  "Read a local YAML (Mihomo) or JSON (sing-box) file, validate it with the target core and save it.",
		Usage:   []string{"termclash profile import --name NAME --file PATH --core CORE"},
		Flags: []helpEntry{
			{Name: "--name NAME", Zh: "配置显示名称（必填）", En: "profile display name (required)"},
			{Name: "--file PATH", Zh: "本地配置文件路径（必填）", En: "local configuration file path (required)"},
			{Name: "--core CORE", Zh: "目标内核：mihomo 或 sing-box（必填）", En: "target core: mihomo or sing-box (required)"},
		},
		Examples: []string{"sudo termclash profile import --name home --file ./config.yaml --core mihomo"},
	},
	"profile update": {
		TitleZh: "profile update — 更新订阅",
		TitleEn: "profile update — update a subscription",
		DescZh:  "重新下载 URL 订阅；只有下载和校验都成功才原子替换旧配置，并自动保留备份。",
		DescEn:  "Re-download a URL subscription; replace the old config atomically only after validation and keep a backup.",
		Usage:   []string{"termclash profile update <id|name> [--apply]"},
		Args:    []helpEntry{{Name: "<id|name>", Zh: "Profile ID 或唯一名称", En: "profile ID or unique name"}},
	},
	"profile validate": {
		TitleZh: "profile validate — 校验配置",
		TitleEn: "profile validate — validate a profile",
		DescZh:  "使用目标内核的配置检查命令验证当前保存的配置。",
		DescEn:  "Validate the stored configuration with the target core.",
		Usage:   []string{"termclash profile validate <id|name>"},
		Args:    []helpEntry{{Name: "<id|name>", Zh: "Profile ID 或唯一名称", En: "profile ID or unique name"}},
	},
	"profile edit": {
		TitleZh: "profile edit — 编辑配置",
		TitleEn: "profile edit — edit a profile",
		DescZh:  "把配置复制到临时文件，使用 $VISUAL 或 $EDITOR（默认 vi）编辑；保存后校验并原子替换。",
		DescEn:  "Copy the profile to a temporary file, edit with $VISUAL or $EDITOR (default vi), then validate and replace atomically.",
		Usage:   []string{"termclash profile edit <id|name>"},
		Args:    []helpEntry{{Name: "<id|name>", Zh: "Profile ID 或唯一名称", En: "profile ID or unique name"}},
		Notes: []helpEntry{
			{Name: "", Zh: "校验失败时会保留编辑后的临时副本，避免修改丢失。", En: "If validation fails, the edited temporary copy is kept so no work is lost."},
		},
	},
	"profile backups": {
		TitleZh: "profile backups — 查看备份",
		TitleEn: "profile backups — list backups",
		DescZh:  "列出指定配置的历史备份及其创建时间、大小。",
		DescEn:  "List local backups for a profile with creation time and size.",
		Usage:   []string{"termclash profile backups <id|name>"},
		Args:    []helpEntry{{Name: "<id|name>", Zh: "Profile ID 或唯一名称", En: "profile ID or unique name"}},
	},
	"profile restore": {
		TitleZh: "profile restore — 恢复备份",
		TitleEn: "profile restore — restore a backup",
		DescZh:  "校验指定备份后恢复配置；恢复前的当前版本会先自动备份。",
		DescEn:  "Validate and restore a backup; the current version is backed up first.",
		Usage:   []string{"termclash profile restore <id|name> <backup-id>"},
		Args: []helpEntry{
			{Name: "<id|name>", Zh: "Profile ID 或唯一名称", En: "profile ID or unique name"},
			{Name: "<backup-id>", Zh: "profile backups 输出的备份 ID", En: "backup ID shown by profile backups"},
		},
	},
	"profile auto-update": {
		TitleZh: "profile auto-update — 开关自动更新",
		TitleEn: "profile auto-update — toggle automatic updates",
		DescZh:  "开启或关闭 URL 订阅的定时更新，并可修改更新间隔。",
		DescEn:  "Enable or disable scheduled updates for a URL subscription and optionally change the interval.",
		Usage:   []string{"termclash profile auto-update <id|name> <on|off> [--interval MINUTES]"},
		Args: []helpEntry{
			{Name: "<id|name>", Zh: "Profile ID 或唯一名称", En: "profile ID or unique name"},
			{Name: "<on|off>", Zh: "on 开启，off 关闭", En: "on to enable, off to disable"},
		},
		Flags: []helpEntry{
			{Name: "--interval MINUTES", Zh: "更新间隔，15–10080 分钟；省略时保留已有间隔（默认 1440）", En: "interval in minutes, 15–10080; omitted keeps the existing interval (default 1440)"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "只有 URL 订阅可以开启自动更新。", En: "Only URL subscriptions can enable automatic updates."},
		},
	},
	"profile delete": {
		TitleZh: "profile delete — 删除配置",
		TitleEn: "profile delete — delete a profile",
		DescZh:  "删除指定配置及其全部历史备份；正在使用的配置不能删除。",
		DescEn:  "Delete a profile and all its backups; an active profile cannot be deleted.",
		Usage:   []string{"termclash profile delete <id|name>"},
		Args:    []helpEntry{{Name: "<id|name>", Zh: "Profile ID 或唯一名称", En: "profile ID or unique name"}},
	},
	"proxy": {
		TitleZh: "proxy — 管理策略组、节点和代理模式",
		TitleEn: "proxy — manage groups, nodes and routing mode",
		DescZh:  "查看当前内核的策略组与节点，手动选择节点、测延迟、全量测延迟或切换出站模式。",
		DescEn:  "Inspect groups and nodes, select a node, test latency, test all nodes or switch the routing mode.",
		Usage:   []string{"termclash proxy <subcommand> [arguments]"},
		Args: []helpEntry{
			{Name: "groups", Zh: "列出策略组及当前节点", En: "list strategy groups and their current node"},
			{Name: "nodes", Zh: "列出节点详情", En: "list node details"},
			{Name: "select", Zh: "在可手动选择的策略组中切换节点", En: "select a node in a manual selector group"},
			{Name: "test", Zh: "测试单个节点延迟", En: "test one node's latency"},
			{Name: "test-all", Zh: "并发测试所有策略组中的唯一真实节点", En: "concurrently test every unique real node across all groups"},
			{Name: "mode", Zh: "查看或切换出站模式（规则/全局/直连）", En: "show or set routing mode (rule/global/direct)"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "运行 termclash proxy <subcommand> --help 查看子命令和参数说明。", En: "Run termclash proxy <subcommand> --help for subcommand arguments."},
		},
	},
	"proxy groups": {
		TitleZh: "proxy groups — 查看策略组",
		TitleEn: "proxy groups — list groups",
		DescZh:  "列出当前内核报告的策略组、当前节点、节点数、嵌套组数和是否可手动选择。",
		DescEn:  "List groups reported by the active core, current node, node/group counts and selector capability.",
		Usage:   []string{"termclash proxy groups"},
	},
	"proxy nodes": {
		TitleZh: "proxy nodes — 查看节点",
		TitleEn: "proxy nodes — list nodes",
		DescZh:  "列出节点名称、类型、延迟、状态和当前选中标记。默认只显示第一个策略组，避免重复。",
		DescEn:  "List node name, type, latency, status and current-node marker. By default only the first group is shown to avoid duplicates.",
		Usage:   []string{"termclash proxy nodes [--group NAME] [--all] [--full]"},
		Flags: []helpEntry{
			{Name: "--group NAME", Zh: "只显示指定策略组", En: "show only the specified group"},
			{Name: "--all", Zh: "显示全部策略组；不能与 --group 同时使用", En: "show all groups; mutually exclusive with --group"},
			{Name: "--full", Zh: "人类可读表格中显示完整名称并附带 CURRENT 列；JSON 始终保留完整信息", En: "show untruncated names and a CURRENT column in human output; JSON always keeps full data"},
		},
		Examples: []string{
			"sudo termclash proxy nodes --group GLOBAL --full",
			"sudo termclash --json proxy nodes --all",
		},
	},
	"proxy select": {
		TitleZh: "proxy select — 选择节点",
		TitleEn: "proxy select — select a node",
		DescZh:  "在可手动切换的策略组中选择节点；自动 URLTest 等策略组只读。",
		DescEn:  "Select a node in a manual selector group; automatic groups such as URLTest are read-only.",
		Usage:   []string{"termclash proxy select <group> <node>"},
		Args: []helpEntry{
			{Name: "<group>", Zh: "策略组名称", En: "strategy group name"},
			{Name: "<node>", Zh: "节点名称（可从 proxy nodes 获取）", En: "node name (from proxy nodes)"},
		},
	},
	"proxy test": {
		TitleZh: "proxy test — 单节点测延迟",
		TitleEn: "proxy test — test one node",
		DescZh:  "通过当前内核测试一个节点的延迟。",
		DescEn:  "Measure one node's latency through the active core.",
		Usage:   []string{"termclash proxy test <group> <node> [--url URL]"},
		Args: []helpEntry{
			{Name: "<group>", Zh: "策略组名称", En: "strategy group name"},
			{Name: "<node>", Zh: "节点名称", En: "node name"},
		},
		Flags: []helpEntry{
			{Name: "--url URL", Zh: "测速地址；默认 " + modelDefaultProxyTestURLForHelp(), En: "latency test URL; default " + modelDefaultProxyTestURLForHelp()},
		},
	},
	"proxy test-all": {
		TitleZh: "proxy test-all — 全量测延迟",
		TitleEn: "proxy test-all — test all nodes",
		DescZh:  "收集所有策略组中的唯一真实节点，最多 8 个并发测速，并按延迟升序输出；失败项排在最后。",
		DescEn:  "Test every unique real node across all groups with up to 8 workers, sorted by ascending latency with failures last.",
		Usage:   []string{"termclash proxy test-all [--url URL]"},
		Flags: []helpEntry{
			{Name: "--url URL", Zh: "测速地址；默认 " + modelDefaultProxyTestURLForHelp(), En: "latency test URL; default " + modelDefaultProxyTestURLForHelp()},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "JSON 结果包含 group、node、type、latency_ms、alive、status 和 error 字段。", En: "JSON rows include group, node, type, latency_ms, alive, status and error fields."},
		},
		Examples: []string{
			"sudo termclash proxy test-all",
			"sudo termclash --json proxy test-all --url https://www.gstatic.com/generate_204",
		},
	},
	"proxy mode": {
		TitleZh: "proxy mode — 查看或切换出站模式",
		TitleEn: "proxy mode — show or set routing mode",
		DescZh:  "省略模式时显示当前模式及可用模式；传入模式时立即切换。sing-box 不支持模式切换。",
		DescEn:  "Without a mode, show the current and available modes; with a mode, switch immediately. sing-box does not support mode switching.",
		Usage:   []string{"termclash proxy mode [rule|global|direct]"},
		Args: []helpEntry{
			{Name: "[rule|global|direct]", Zh: "目标出站模式；省略时只查看", En: "target routing mode; omitted to inspect only"},
		},
		Examples: []string{
			"sudo termclash proxy mode",
			"sudo termclash proxy mode rule",
		},
	},
	"requests": {
		TitleZh: "requests — 查看和关闭活动连接",
		TitleEn: "requests — inspect and close active connections",
		DescZh:  "对应 TUI 请求页：列出当前内核的活动连接，并可按完整连接 ID 立即关闭连接。",
		DescEn:  "Matches the TUI Requests page: list active connections from the active core and close one by its full ID.",
		Usage: []string{
			"termclash requests [list]",
			"termclash requests close <connection-id>",
		},
		Args: []helpEntry{
			{Name: "list", Zh: "列出活动连接（可省略 list）", En: "list active connections (list is optional)"},
			{Name: "close <connection-id>", Zh: "关闭指定活动连接", En: "close the specified active connection"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "列表会显示完整连接 ID，便于复制后执行 requests close。", En: "The list prints full connection IDs so they can be copied into requests close."},
		},
	},
	"requests list": {
		TitleZh: "requests list — 列出活动连接",
		TitleEn: "requests list — list active connections",
		DescZh:  "列出活动连接的完整 ID、目标、网络、链路、规则和累计流量。",
		DescEn:  "List full connection ID, target, network, chains, rule and traffic.",
		Usage:   []string{"termclash requests list"},
	},
	"requests close": {
		TitleZh: "requests close — 关闭活动连接",
		TitleEn: "requests close — close an active connection",
		DescZh:  "通过当前内核立即终止指定连接。",
		DescEn:  "Immediately terminate the specified connection through the active core.",
		Usage:   []string{"termclash requests close <connection-id>"},
		Args:    []helpEntry{{Name: "<connection-id>", Zh: "活动连接 ID，可从 requests list 获取", En: "active connection ID from requests list"}},
	},
	"traffic": {
		TitleZh: "traffic — 查看流量统计",
		TitleEn: "traffic — show traffic statistics",
		DescZh:  "对应 TUI 流量页：显示本次核心累计上传/下载，以及按目标和出口聚合的活动连接流量。",
		DescEn:  "Matches the TUI Traffic page: current-session cumulative traffic and active-connection breakdown by target and exit.",
		Usage:   []string{"termclash traffic"},
		Notes: []helpEntry{
			{Name: "", Zh: "人类可读输出显示前 10 项；--json 返回完整 ConnectionSnapshot。历史流量尚未持久化。", En: "Human output shows the top 10 entries; --json returns the full ConnectionSnapshot. Historical traffic is not persisted."},
		},
	},
	"system-proxy": {
		TitleZh: "system-proxy — 查看或开关系统代理环境",
		TitleEn: "system-proxy — inspect or toggle the system proxy environment",
		DescZh:  "对应 TUI 总览页的系统代理开关：管理登录 shell 的代理环境文件和 bash 提示符 hook。",
		DescEn:  "Matches the TUI Overview system-proxy switch: manage the login-shell proxy env file and bash prompt hook.",
		Usage:   []string{"termclash system-proxy [status|on|off]"},
		Args: []helpEntry{
			{Name: "status", Zh: "查看开关与生效状态（默认）", En: "show enabled/applied state (default)"},
			{Name: "on", Zh: "开启系统代理环境", En: "enable the system proxy environment"},
			{Name: "off", Zh: "关闭系统代理环境", En: "disable the system proxy environment"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "本命令只写受管登录 shell 环境文件；当前终端可继续使用 eval \"$(sudo termclash env)\"。", En: "This command manages the login-shell env file only; current shells can still use eval \"$(sudo termclash env)\"."},
		},
		Examples: []string{
			"sudo termclash system-proxy status",
			"sudo termclash system-proxy on",
		},
	},
	"env": {
		TitleZh: "env — 输出代理环境变量",
		TitleEn: "env — print proxy environment variables",
		DescZh:  "根据活动配置的本地 HTTP/SOCKS 监听地址输出 POSIX export 语句。",
		DescEn:  "Print POSIX exports for the active profile's local HTTP/SOCKS listeners.",
		Usage:   []string{"termclash env"},
		Notes: []helpEntry{
			{Name: "", Zh: "使用 eval \"$(sudo termclash env)\" 只影响当前 shell 及其子进程。", En: "Use eval \"$(sudo termclash env)\" to affect only the current shell and its children."},
		},
	},
	"tui": {
		TitleZh: "tui — 打开终端界面",
		TitleEn: "tui — open the terminal interface",
		DescZh:  "在交互终端中打开完整的七页 TUI；退出 TUI 不会停止后台内核。",
		DescEn:  "Open the full seven-page TUI in an interactive terminal; quitting does not stop the core.",
		Usage:   []string{"termclash tui [--lang zh|en]"},
		Flags: []helpEntry{
			{Name: "--lang zh|en", Zh: "设置并记住 TUI 语言（全局参数，可放在命令前后）", En: "set and remember the TUI language (global flag, accepted anywhere)"},
		},
		Notes: []helpEntry{
			{Name: "", Zh: "TUI 需要交互终端，不能与 --json 同时使用。", En: "The TUI requires an interactive terminal and cannot be combined with --json."},
		},
	},
	"version": {
		TitleZh:  "version — 查看客户端版本",
		TitleEn:  "version — show client version",
		DescZh:   "显示 termclash 客户端版本、提交号和构建日期。",
		DescEn:   "Show the termclash client version, commit and build date.",
		Usage:    []string{"termclash version"},
		Examples: []string{"termclash --json version"},
	},
}

func modelDefaultProxyTestURLForHelp() string {
	return model.DefaultProxyTestURL
}

func canonicalCommand(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "cores":
		return "core"
	case "profiles":
		return "profile"
	case "proxies":
		return "proxy"
	case "connections":
		return "requests"
	default:
		return strings.ToLower(strings.TrimSpace(name))
	}
}

func cleanHelpWords(args []string) []string {
	words := make([]string, 0, 2)
	for _, arg := range args {
		arg = strings.TrimSpace(arg)
		if arg == "" || strings.HasPrefix(arg, "-") {
			continue
		}
		words = append(words, arg)
		if len(words) == 2 {
			break
		}
	}
	if len(words) > 0 {
		words[0] = canonicalCommand(words[0])
	}
	return words
}

func hasHelpFlag(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func (a *cliApp) helpLang() string {
	if a.opts.lang == "en" {
		return "en"
	}
	return "zh"
}

func (a *cliApp) printGlobalHelp() {
	if a.helpLang() == "en" {
		_, _ = io.WriteString(a.out, globalHelpEn)
		return
	}
	_, _ = io.WriteString(a.out, globalHelpZh)
}

func (a *cliApp) showHelpPath(words []string) error {
	cleaned := cleanHelpWords(words)
	if len(cleaned) == 0 {
		a.printGlobalHelp()
		return nil
	}
	if len(cleaned) == 2 {
		if doc, ok := commandHelps[cleaned[0]+" "+cleaned[1]]; ok {
			writeHelpDoc(a.out, a.helpLang(), doc)
			return nil
		}
	}
	if doc, ok := commandHelps[cleaned[0]]; ok {
		writeHelpDoc(a.out, a.helpLang(), doc)
		return nil
	}
	return apperr.Hint(apperr.New(apperr.CodeInvalidArgument, "unknown help topic %q", strings.Join(cleaned, " ")),
		"Run 'termclash help' for the command list.")
}

func (a *cliApp) cmdHelp(args []string) error {
	return a.showHelpPath(args)
}

func writeHelpDoc(w io.Writer, lang string, doc helpDoc) {
	title, desc := doc.TitleZh, doc.DescZh
	usageLabel, argsLabel, flagsLabel, notesLabel, examplesLabel := "用法", "参数", "选项", "说明", "示例"
	if lang == "en" {
		title, desc = doc.TitleEn, doc.DescEn
		usageLabel, argsLabel, flagsLabel, notesLabel, examplesLabel = "Usage", "Arguments", "Options", "Notes", "Examples"
	}
	fmt.Fprintln(w, title)
	if desc != "" {
		fmt.Fprintln(w, desc)
	}
	if len(doc.Usage) > 0 {
		fmt.Fprintf(w, "\n%s:\n", usageLabel)
		for _, line := range doc.Usage {
			fmt.Fprintf(w, "  %s\n", line)
		}
	}
	writeHelpEntries(w, argsLabel, doc.Args, lang)
	writeHelpEntries(w, flagsLabel, doc.Flags, lang)
	writeHelpEntries(w, notesLabel, doc.Notes, lang)
	if len(doc.Examples) > 0 {
		fmt.Fprintf(w, "\n%s:\n", examplesLabel)
		for _, example := range doc.Examples {
			fmt.Fprintf(w, "  %s\n", example)
		}
	}
}

func writeHelpEntries(w io.Writer, label string, entries []helpEntry, lang string) {
	if len(entries) == 0 {
		return
	}
	width := 0
	for _, entry := range entries {
		if entry.Name == "" {
			continue
		}
		if got := textutil.Width(entry.Name); got > width {
			width = got
		}
	}
	fmt.Fprintf(w, "\n%s:\n", label)
	for _, entry := range entries {
		text := entry.Zh
		if lang == "en" {
			text = entry.En
		}
		if entry.Name == "" {
			fmt.Fprintf(w, "  %s\n", text)
			continue
		}
		fmt.Fprintf(w, "  %s  %s\n", textutil.PadRight(entry.Name, width), text)
	}
}

const globalHelpZh = `TermClash — Linux 终端代理客户端

用法:
  termclash [全局参数] <命令> [参数]
  termclash                         交互终端下直接打开 TUI
  termclash help [命令] [子命令]    显示命令或子命令帮助

全局参数（可放在命令前后）:
  --socket PATH   指定 termclashd 的 Unix Socket（默认 $TERMCLASH_SOCKET 或
                  /var/lib/termclash/run/termclashd.sock；$TERMCLASH_ROOT 可覆盖根目录）
  --json          输出单个 JSON 文档；错误写到标准错误，便于脚本处理
  --lang zh|en    设置帮助/TUI 语言（帮助默认中文；tui 会记住语言选择）
  -h, --help      显示中文帮助

状态与总览:
  status                         查看 daemon、活动内核、配置和内核状态
  dashboard                      查看 TUI 总览对应的完整运行快照

内核:
  core list                      列出已安装内核和版本
  core install <mihomo|sing-box> [--version latest|vX.Y.Z]
  core start [<id|name>]         启动内核；省略时自动选择上次或唯一配置
  core stop                      停止当前内核
  core reload                    重新应用配置
  core restart                   重启当前内核并等待健康检查
  core switch <mihomo|sing-box> [--profile <id|name>]

配置:
  profile list                   列出所有配置
  profile add-url --name NAME --url URL --core CORE [--auto-update] [--interval MINUTES]
  profile import --name NAME --file PATH --core CORE
  profile override <id|name> <file|--clear>
  profile update <id|name> [--apply]       从订阅地址更新
  profile validate <id|name>     使用目标内核校验
  profile edit <id|name>         使用 $VISUAL/$EDITOR 编辑
  profile backups <id|name>      列出历史备份
  profile restore <id|name> <backup-id>
  profile auto-update <id|name> <on|off> [--interval MINUTES]
  profile delete <id|name>       删除配置及备份

代理与流量:
  proxy groups                   列出策略组
  proxy nodes [--group NAME] [--all] [--full]
  proxy select <group> <node>    在可手动选择的策略组中切换节点
  proxy test <group> <node> [--url URL]
  proxy test-all [--url URL]     并发全量测试所有策略组中的唯一真实节点
  proxy mode [rule|global|direct] 查看或切换出站模式
  tun [status|check|on|off|confirm] [--route <management-ip>]
  backup create|verify <file>
  backup restore <file> <new-directory>
  doctor [--probe URL]
  logs [--follow]
  rules list
  dns query <domain>
  connections watch
  traffic history [day|week|month]
  requests [list]                列出活动连接（完整连接 ID）
  requests close <connection-id> 关闭活动连接
  traffic                        查看累计流量与活动连接分布
  system-proxy [status|on|off]   查看或开关系统代理环境

其他:
  env                            输出当前 shell 的代理环境变量
                                 使用 eval "$(sudo termclash env)" 加载
  tui [--lang zh|en]             打开七页 TUI
  version                        显示客户端版本
  help [命令] [子命令]            查看帮助

常用示例:
  sudo termclash core install mihomo --version latest
  sudo termclash profile import --name home --file ./config.yaml --core mihomo
  sudo termclash core start home
  sudo termclash proxy test-all
  sudo termclash proxy mode rule
  sudo termclash system-proxy on
  sudo termclash --json proxy nodes --group GLOBAL
  sudo termclash requests close <connection-id>
  termclash profile add-url --help

退出码: 0 成功；1 内部错误；2 参数错误；3 daemon 不可用；4 未找到；
        5 冲突/前置条件不满足/不支持；6 权限不足；7 校验失败；8 网络/更新失败。
说明: 帮助默认中文，可用 --lang en 查看英文帮助；命令结果与 JSON/错误字段
      保持英文以兼容脚本。TUI 信息架构参考 FlClash (concord-net/FlClash)，
      实现与资源独立。`

const globalHelpEn = `TermClash — terminal proxy client for Linux servers

Usage:
  termclash [global flags] <command> [arguments]
  termclash                         open the TUI when attached to a terminal
  termclash help [command] [subcommand]

Global flags (accepted before or after a subcommand):
  --socket PATH   daemon Unix socket (default $TERMCLASH_SOCKET or
                  /var/lib/termclash/run/termclashd.sock; $TERMCLASH_ROOT overrides root)
  --json          print one machine-readable JSON document; errors go to stderr
  --lang zh|en    set help/TUI language (help defaults to Chinese; TUI remembers choice)
  -h, --help      show command help

Status and overview:
  status
  dashboard       combined status and live traffic/connection/mode snapshot

Cores:
  core list
  core install <mihomo|sing-box> [--version latest|vX.Y.Z]
  core start [<profile-id|name>]   omit the profile to use the last-used or only profile
  core stop
  core reload
  core restart
  core switch <mihomo|sing-box> [--profile <id|name>]

Profiles:
  profile list
  profile add-url --name NAME --url URL --core CORE [--auto-update] [--interval MINUTES]
  profile import --name NAME --file PATH --core CORE
  profile override <id|name> <file|--clear>
  profile update <id|name> [--apply]
  profile validate <id|name>
  profile edit <id|name>
  profile backups <id|name>
  profile restore <id|name> <backup-id>
  profile auto-update <id|name> <on|off> [--interval MINUTES]
  profile delete <id|name>

Proxies and traffic:
  proxy groups
  proxy nodes [--group NAME] [--all] [--full]
  proxy select <group> <node>
  proxy test <group> <node> [--url URL]
  proxy test-all [--url URL]
  proxy mode [rule|global|direct]
  tun [status|check|on|off|confirm] [--route <management-ip>]
  backup create|verify <file>
  backup restore <file> <new-directory>
  doctor [--probe URL]
  logs [--follow]
  rules list
  dns query <domain>
  connections watch
  traffic history [day|week|month]
  requests [list]
  requests close <connection-id>
  traffic
  system-proxy [status|on|off]

Other:
  env             print POSIX exports for this shell's proxy env; load it with
                  eval "$(sudo termclash env)" (applies to this shell + children)
  tui [--lang zh|en]
  version
  help [command] [subcommand]

Examples:
  sudo termclash core install mihomo --version latest
  sudo termclash profile import --name home --file ./config.yaml --core mihomo
  sudo termclash core start home
  sudo termclash proxy test-all
  sudo termclash --json proxy groups
  termclash profile add-url --help

Exit codes: 0 ok; 1 internal; 2 usage; 3 daemon unavailable; 4 not found;
            5 conflict/precondition/unsupported; 6 permission; 7 validation;
            8 network/update.
Design: the TUI's information architecture is inspired by FlClash
(concord-net/FlClash); the implementation and assets are independent.`
