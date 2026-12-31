#!/usr/bin/env bash
# Install or remove TermClash from Linux binaries.
#
# This file is self-contained: it can be copied next to the TermClash binaries
# and bundled cores and run as `sudo bash install.sh`, or used from
# scripts/install.sh inside a repo.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd -- "${SCRIPT_DIR}/.." && pwd)"
BIN_DIR="/usr/local/bin"
UNIT_DIR="/etc/systemd/system"
DATA_DIR="/var/lib/termclash"
UNIT_NAME="termclashd.service"
PROXY_ENV_FILE="/etc/profile.d/termclash-proxy.sh"
BASH_HOOK_FILES=(/etc/bashrc /etc/bash.bashrc)

FROM=""
START=1
UNINSTALL=0
PURGE=0
DRY_RUN=0

usage() {
	cat <<'EOF'
Usage:
  sudo bash install.sh [--from DIR] [--no-start] [--dry-run]
  sudo bash install.sh --uninstall [--purge] [--dry-run]

--from DIR   Search DIR for Linux binaries for this machine. Accepted layouts:
               DIR/termclash-linux-ARCH/       (release/dist layout)
               DIR/dist/termclash-linux-ARCH/  (source checkout layout)
               DIR/bin/                        (host `make build` layout)
               DIR/                            (flat release bundle: binaries beside install.sh)
             If omitted, install.sh searches its own directory, the repository
             root and dist/ below it, and the current directory.
--no-start   Install files and enable nothing; do not run systemctl
--dry-run    Show which binaries would be installed; do not change anything
--uninstall  Stop/disable the daemon and remove binaries + unit (data is kept)
--purge      With --uninstall, also delete /var/lib/termclash (profiles, cores, logs)

Architecture is detected with `uname -m` (supported: x86_64/amd64, aarch64/arm64).
If you downloaded a release .tar.gz, extract it, enter the extracted directory,
and simply run:  sudo bash install.sh

Release archives built by `make bundle` include the pinned official Mihomo and
sing-box binaries under cores/. They are installed into /var/lib/termclash/cores
automatically, so no separate `termclash core install` download is required.
A binaries-only source install (without cores/) prints a note; in that case
run `sudo termclash core install <mihomo|sing-box> --version latest` once.
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
		--from)
			[[ $# -ge 2 ]] || { echo "--from requires a directory" >&2; exit 2; }
			FROM="$2"
			shift 2
			;;
		--from=*)
			FROM="${1#--from=}"
			shift
			;;
		--no-start)
			START=0
			shift
			;;
		--uninstall)
			UNINSTALL=1
			shift
			;;
		--purge)
			PURGE=1
			shift
			;;
		--dry-run)
			DRY_RUN=1
			shift
			;;
		-h|--help)
			usage
			exit 0
			;;
		*)
			echo "Unknown option: $1" >&2
			usage >&2
			exit 2
			;;
	esac
done

if [[ "${UNINSTALL}" -eq 1 ]]; then
	if [[ "${DRY_RUN}" -eq 1 ]]; then
		echo "dry run: would stop and disable termclashd, remove ${BIN_DIR}/termclash, ${BIN_DIR}/termclashd, ${UNIT_DIR}/${UNIT_NAME}, the managed /etc/profile.d/termclash-proxy.sh and its managed bash hook block in /etc/bashrc and /etc/bash.bashrc (if present)"
		if [[ "${PURGE}" -eq 1 ]]; then
			echo "dry run: would also delete ${DATA_DIR} (profiles, cores, logs and state)"
		else
			echo "dry run: would keep ${DATA_DIR}"
		fi
		exit 0
	fi
	if [[ "${EUID}" -ne 0 ]]; then
		echo "Uninstalling must run as root (use sudo)." >&2
		exit 1
	fi
	if command -v systemctl >/dev/null 2>&1; then
		systemctl disable --now termclashd >/dev/null 2>&1 || true
	fi
	rm -f -- "${BIN_DIR}/termclash" "${BIN_DIR}/termclashd" "${UNIT_DIR}/${UNIT_NAME}"
	# Stop may have been disabled/unavailable; never leave a dangling managed
	# login-shell proxy environment file after uninstalling.
	rm -f -- "${PROXY_ENV_FILE}"
	# Remove our self-contained hook block while preserving every other line in
	# the admin's bash startup files. The markers are exact (see systemproxy.go).
	for bashrc in "${BASH_HOOK_FILES[@]}"; do
		if [[ -f "${bashrc}" ]] && grep -q '^# >>> termclash-proxy >>>$' "${bashrc}" 2>/dev/null; then
			sed -i '/^# >>> termclash-proxy >>>$/,/^# <<< termclash-proxy <<<$/d' "${bashrc}" || true
		fi
	done
	if command -v systemctl >/dev/null 2>&1; then
		systemctl daemon-reload >/dev/null 2>&1 || true
	fi
	if [[ "${PURGE}" -eq 1 ]]; then
		echo "Removing ${DATA_DIR} (profiles, cores, logs and state)..."
		rm -rf -- "${DATA_DIR}"
	else
		echo "Kept ${DATA_DIR}. Re-run with --uninstall --purge to delete profiles, cores and logs."
	fi
	echo "TermClash has been uninstalled."
	exit 0
fi

if [[ "$(uname -s)" != "Linux" ]]; then
	echo "TermClash release binaries are for Linux; this host is $(uname -s)." >&2
	exit 1
fi

ARCH_RAW="$(uname -m)"
case "${ARCH_RAW}" in
	x86_64|amd64) ARCH="amd64" ;;
	aarch64|arm64) ARCH="arm64" ;;
	*)
		echo "Unsupported architecture: ${ARCH_RAW} (supported: x86_64, aarch64)" >&2
		exit 1
		;;
esac

if [[ "${DRY_RUN}" -eq 0 && "${EUID}" -ne 0 ]]; then
	echo "Installing must run as root (use sudo)." >&2
	exit 1
fi

if [[ -n "${FROM}" ]]; then
	if [[ ! -d "${FROM}" ]]; then
		echo "--from: not a directory: ${FROM}" >&2
		echo "Pass the directory that contains the TermClash files (or omit --from in an extracted release bundle)." >&2
		exit 1
	fi
	FROM="$(cd -- "${FROM}" && pwd)"
fi

# A directory is only a valid binary source when both files exist and both are
# Linux ELF executables. Checking the ELF magic avoids installing a Windows
# .exe or a text/source file by mistake.
is_linux_elf() {
	local magic
	magic="$(od -An -tx1 -N4 -- "$1" 2>/dev/null | tr -d ' \n')" || return 1
	[[ "${magic}" == "7f454c46" ]]
}

CANDIDATES=()
add_candidate() {
	local dir="$1"
	local existing
	if [[ "${#CANDIDATES[@]}" -gt 0 ]]; then
		for existing in "${CANDIDATES[@]}"; do
			[[ "${existing}" == "${dir}" ]] && return 0
		done
	fi
	CANDIDATES+=("${dir}")
}

# For a root, look in the common layouts in most-specific-first order.
add_root_candidates() {
	local root="$1"
	add_candidate "${root}/termclash-linux-${ARCH}"
	add_candidate "${root}/dist/termclash-linux-${ARCH}"
	add_candidate "${root}/bin"
	add_candidate "${root}"
}

if [[ -n "${FROM}" ]]; then
	add_root_candidates "${FROM}"
else
	add_root_candidates "${SCRIPT_DIR}"
	add_root_candidates "${REPO_DIR}"
	add_root_candidates "${PWD}"
fi

SRC=""
NON_ELF_DIR=""
WINDOWS_DIR=""
for candidate in "${CANDIDATES[@]}"; do
	if [[ -f "${candidate}/termclash" && -f "${candidate}/termclashd" ]]; then
		if is_linux_elf "${candidate}/termclash" && is_linux_elf "${candidate}/termclashd"; then
			SRC="${candidate}"
			break
		fi
		NON_ELF_DIR="${candidate}"
	elif [[ -f "${candidate}/termclash.exe" || -f "${candidate}/termclashd.exe" ]]; then
		WINDOWS_DIR="${candidate}"
	fi
done

if [[ -z "${SRC}" ]]; then
	echo "Could not find Linux ${ARCH} binaries for TermClash." >&2
	echo >&2
	echo "A source directory is accepted only when it contains BOTH Linux executables:" >&2
	echo "  termclash  and  termclashd" >&2
	echo >&2
	echo "Searched:" >&2
	for candidate in "${CANDIDATES[@]}"; do
		echo "  - ${candidate}" >&2
	done
	if [[ -n "${NON_ELF_DIR}" ]]; then
		echo >&2
		echo "Found both filenames in ${NON_ELF_DIR}, but they are not Linux ELF executables." >&2
		echo "Check that you copied the Linux binaries (not Windows .exe files or source text)." >&2
	fi
	if [[ -n "${WINDOWS_DIR}" ]]; then
		echo >&2
		echo "Found Windows executables in ${WINDOWS_DIR}; this installer needs the Linux build." >&2
	fi
	echo >&2
	echo "Hints:" >&2
	if [[ -n "${FROM}" ]]; then
		echo "  You passed --from ${FROM}" >&2
		echo "  If that is a source checkout, the built binaries are usually inside its dist/ directory." >&2
		printf '  Locate candidates: find %q -maxdepth 5 -type f \\( -name termclash -o -name termclashd \\) -print\n' "${FROM}" >&2
	else
		echo "  If you downloaded a release .tar.gz, extract it and run 'sudo bash install.sh' inside the extracted directory." >&2
		echo "  If you have a source checkout, run 'make dist' on a Go 1.25+ machine and copy the dist/ directory here." >&2
	fi
	echo "  Or simply pass the exact directory that contains both binaries: sudo bash install.sh --from /path/to/binaries" >&2
	exit 1
fi

if [[ -f "${SRC}/SHA256SUMS" ]]; then
    (cd -- "${SRC}" && sha256sum --quiet --strict -c SHA256SUMS) || {
        echo "Bundle integrity check failed. No files installed." >&2
        exit 1
    }
fi

if [[ "${DRY_RUN}" -eq 1 ]]; then
	echo "dry run: host=$(uname -s) architecture=${ARCH_RAW} (${ARCH})"
	echo "dry run: termclash  = ${SRC}/termclash"
	echo "dry run: termclashd = ${SRC}/termclashd"
	if [[ -f "${REPO_DIR}/packaging/systemd/${UNIT_NAME}" ]]; then
		echo "dry run: systemd unit = ${REPO_DIR}/packaging/systemd/${UNIT_NAME}"
	else
		echo "dry run: systemd unit = embedded in install.sh"
	fi
	if [[ -d "${SRC}/cores" ]]; then
		echo "dry run: bundled cores = ${SRC}/cores (installed into ${DATA_DIR}/cores)"
	else
		echo "dry run: bundled cores = NONE (Mihomo/sing-box would need a separate core install)"
	fi
	echo "dry run: would install to ${BIN_DIR} and ${UNIT_DIR}/${UNIT_NAME}"
	echo "dry run: would install the interactive-bash proxy hook in /etc/bashrc (and /etc/bash.bashrc when present)"
	exit 0
fi

# Interactive bash terminals need a prompt hook to pick up proxy changes made
# while the TUI is running: a child process cannot modify its parent shell's
# environment. The block is idempotent, self-contained, and is kept in sync
# with internal/core/systemproxy.go's marker/env-file format.
write_bash_hook_block() {
	local path="$1"
	local tmp content
	tmp="$(mktemp "${path}.termclash.XXXXXX")"
	if [[ -f "${path}" ]]; then
		# Drop an older managed block (if any) and preserve every other line.
		awk '
			/^# >>> termclash-proxy >>>$/ { skip = 1; next }
			/^# <<< termclash-proxy <<<$/ { skip = 0; next }
			!skip { print }
		' "${path}" > "${tmp}"
		content="$(cat "${tmp}")"
		: > "${tmp}"
		if [[ -n "${content}" ]]; then
			printf '%s\n\n' "${content}" >> "${tmp}"
		fi
	fi
	cat >> "${tmp}" <<'HOOK_EOF'
# >>> termclash-proxy >>>
# Managed by TermClash: sync the managed proxy env at each interactive prompt.
if [ -n "${BASH_VERSION:-}" ]; then
  __termclash_sync_proxy_env() {
    if [ -r /etc/profile.d/termclash-proxy.sh ]; then
      . /etc/profile.d/termclash-proxy.sh
    elif [ "${TERMCLASH_PROXY_ACTIVE:-0}" = "1" ]; then
      unset HTTP_PROXY HTTPS_PROXY http_proxy https_proxy ALL_PROXY all_proxy NO_PROXY no_proxy TERMCLASH_PROXY_ACTIVE
    fi
  }
  case ";${PROMPT_COMMAND:-};" in
    *";__termclash_sync_proxy_env;"*) ;;
    *) PROMPT_COMMAND="__termclash_sync_proxy_env${PROMPT_COMMAND:+;$PROMPT_COMMAND}" ;;
  esac
  __termclash_sync_proxy_env
fi
# <<< termclash-proxy <<<
HOOK_EOF
	chmod 0644 "${tmp}"
	mv -f -- "${tmp}" "${path}"
}

install_bash_hook() {
	local path installed=0
	for path in "${BASH_HOOK_FILES[@]}"; do
		if [[ -f "${path}" ]]; then
			write_bash_hook_block "${path}"
			echo "Installed TermClash interactive-bash proxy hook in ${path}."
			installed=1
		fi
	done
	if [[ "${installed}" -eq 0 ]]; then
		write_bash_hook_block "/etc/bashrc"
		echo "Installed TermClash interactive-bash proxy hook in /etc/bashrc."
	fi
}

# Keep the embedded copy in sync with packaging/systemd/termclashd.service. It
# lets a standalone install.sh work when copied to /root without the repo.
write_unit() {
	cat <<'EOF'
[Unit]
Description=TermClash privileged proxy management daemon
Documentation=https://github.com/termclash/termclash
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
Group=root
StateDirectory=termclash
StateDirectoryMode=0700
ExecStart=/usr/local/bin/termclashd --root /var/lib/termclash
Restart=on-failure
RestartSec=3
TimeoutStopSec=30
KillMode=mixed
LimitNOFILE=1048576
UMask=0077
NoNewPrivileges=yes

[Install]
WantedBy=multi-user.target
EOF
}

UNIT_TMP="$(mktemp "${TMPDIR:-/tmp}/termclashd.unit.XXXXXX")"
trap 'rm -f -- "${UNIT_TMP}"' EXIT
if [[ -f "${REPO_DIR}/packaging/systemd/${UNIT_NAME}" ]]; then
	cp -- "${REPO_DIR}/packaging/systemd/${UNIT_NAME}" "${UNIT_TMP}"
else
	echo "Using the embedded systemd unit (standalone install.sh)."
	write_unit > "${UNIT_TMP}"
fi

echo "Installing TermClash (${ARCH}) from ${SRC}..."
install -d -m 0755 -o root -g root "${BIN_DIR}" "${UNIT_DIR}"
install -d -m 0700 -o root -g root "${DATA_DIR}"
install -m 0755 -o root -g root "${SRC}/termclash" "${BIN_DIR}/termclash"
install -m 0755 -o root -g root "${SRC}/termclashd" "${BIN_DIR}/termclashd"
install -m 0644 -o root -g root "${UNIT_TMP}" "${UNIT_DIR}/${UNIT_NAME}"

# Release bundles carry verified official binaries for both proxy cores. Copy
# them into the daemon's private core store; the metadata layout under cores/
# is exactly the one `termclash core install` creates.
if [[ -d "${SRC}/cores" ]]; then
	echo "Installing bundled Mihomo / sing-box cores..."
	install -d -m 0700 -o root -g root "${DATA_DIR}/cores"
	cp -a -- "${SRC}/cores/." "${DATA_DIR}/cores/"
	chown -R root:root "${DATA_DIR}/cores"
	find "${DATA_DIR}/cores" -type d -exec chmod 0700 {} +
	find "${DATA_DIR}/cores" -type f -name meta.json -exec chmod 0600 {} +
	find "${DATA_DIR}/cores" -type f ! -name meta.json -exec chmod 0755 {} +
	echo "Bundled cores installed under ${DATA_DIR}/cores (no separate core download needed)."
else
	echo
	echo "NOTE: ${SRC} contains no cores/ directory; this is a binaries-only install."
	echo "      Install Mihomo/sing-box once with:"
	echo "        sudo termclash core install mihomo --version latest"
	echo "        sudo termclash core install sing-box --version latest"
fi

install_bash_hook

if [[ "${START}" -eq 1 ]] && command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
	systemctl daemon-reload
	systemctl enable termclashd
	# restart also starts a newly-enabled unit and picks up upgraded binaries
	systemctl restart termclashd
	echo
	systemctl --no-pager --full status termclashd || true
elif [[ "${START}" -eq 1 ]]; then
	echo
	echo "systemd does not appear to be running. Files were installed but the daemon was not started."
	echo "When systemd is available: systemctl enable --now termclashd"
else
	echo
	echo "Files installed. Start later with: systemctl enable --now termclashd"
fi

cat <<'EOF'

Next steps:
  sudo termclash profile add-url --name home --url 'https://example.test/sub' --core mihomo --auto-update
  sudo termclash core start home
  sudo termclash                  # open the TUI

Release bundles install Mihomo and sing-box automatically; see
`termclash core list` and the note above for binaries-only installs.
Optional online core updates/installs remain available:
  sudo termclash core install mihomo --version latest
  sudo termclash core install sing-box --version latest

System-proxy toggle (dashboard) syncs interactive bash env at the prompt via a
managed hook in /etc/bashrc, and writes /etc/profile.d/termclash-proxy.sh for
new login shells. New bash terminals load it automatically. For bash terminals
that were already open before this install/upgrade, load the hook once with:
  source /etc/bashrc
Then toggling the proxy in the TUI updates the current terminal automatically
after you leave the TUI (at the next shell prompt). Uninstall removes the hook.

The management socket is /var/lib/termclash/run/termclashd.sock (root:root, 0600).
Run contract: this 0.1 release expects the CLI/TUI to be invoked as root via sudo.
EOF
