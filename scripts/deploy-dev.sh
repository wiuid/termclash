#!/usr/bin/env bash
# Build the development binaries, replace the systemd installation, restart the
# daemon, and restore the previously active profile.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd -- "${SCRIPT_DIR}/.." && pwd)"
BIN_DIR="/usr/local/bin"
DATA_DIR="/var/lib/termclash"
SOCKET="${DATA_DIR}/run/termclashd.sock"
STATE_FILE="${DATA_DIR}/state.json"
SERVICE="termclashd.service"
SOURCE_DIR="${REPO_DIR}/bin"
VERSION_FILE="${REPO_DIR}/VERSION"

BUILD=1
DRY_RUN=0

usage() {
	cat <<'EOF'
Usage:
  sudo bash scripts/deploy-dev.sh [--no-build] [--dry-run]

Builds the current development source into bin/ with the version in VERSION,
backs up the installed termclash/termclashd binaries, atomically replaces them
under /usr/local/bin, restarts termclashd.service, and restarts the previously
active profile.

--no-build   Skip `make build` and deploy the existing bin/ binaries
--dry-run    Print the deployment plan without building or changing anything
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
		--no-build)
			BUILD=0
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

if [[ "${EUID}" -ne 0 ]]; then
	echo "Deploying must run as root (use sudo)." >&2
	exit 1
fi

if ! command -v systemctl >/dev/null 2>&1 || [[ ! -d /run/systemd/system ]]; then
	echo "systemd is required to deploy ${SERVICE}." >&2
	exit 1
fi

if ! systemctl cat "${SERVICE}" >/dev/null 2>&1; then
	echo "${SERVICE} is not installed; run install.sh first." >&2
	exit 1
fi

active_profile_id_from_state() {
	local file="$1"
	local line marker value in_active=0
	marker='"profile_id": "'
	while IFS= read -r line; do
		if [[ "${in_active}" -eq 0 ]]; then
			if [[ "${line}" == *'"active": {'* ]]; then
				in_active=1
			fi
			continue
		fi
		if [[ "${line}" == "  }" || "${line}" == "  }," ]]; then
			break
		fi
		if [[ "${line}" == *"${marker}"* ]]; then
			value="${line#*"${marker}"}"
			printf '%s\n' "${value%%\"*}"
			return 0
		fi
	done < "${file}"
}

read_active_profile() {
	if [[ -f "${STATE_FILE}" ]]; then
		active_profile_id_from_state "${STATE_FILE}"
	fi
}

read_base_version() {
	local version=""
	if [[ -f "${VERSION_FILE}" ]]; then
		version="$(tr -d '\r\n' < "${VERSION_FILE}")"
	fi
	if [[ -z "${version}" ]]; then
		version="0.1.0-dev"
	fi
	printf '%s\n' "${version}"
}

if [[ "${DRY_RUN}" -eq 1 ]]; then
	active_profile_id="$(read_active_profile)"
	echo "dry run: service=${SERVICE}"
	echo "dry run: data root=${DATA_DIR}"
	if [[ "${BUILD}" -eq 1 ]]; then
		echo "dry run: would build development binaries at version $(read_base_version) with 'make -C ${REPO_DIR} build'"
	else
		echo "dry run: would reuse existing binaries in ${SOURCE_DIR}"
	fi
	echo "dry run: would back up and replace ${BIN_DIR}/termclash and ${BIN_DIR}/termclashd"
	if [[ -n "${active_profile_id}" ]]; then
		echo "dry run: would restart ${SERVICE} and restore active profile ${active_profile_id}"
	else
		echo "dry run: would restart ${SERVICE} without restoring a profile"
	fi
	exit 0
fi

if [[ "${BUILD}" -eq 1 ]]; then
	if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
		PATH="${PATH}:/usr/local/go/bin"
		export PATH
	fi
	if ! command -v make >/dev/null 2>&1; then
		echo "make is required to build development binaries; pass --no-build to reuse bin/." >&2
		exit 1
	fi
	if ! command -v go >/dev/null 2>&1; then
		echo "go is required to build development binaries; install Go or pass --no-build." >&2
		exit 1
	fi
	if [[ ",${GOFLAGS:-}," != *buildvcs* ]]; then
		if [[ -n "${GOFLAGS:-}" ]]; then
			export GOFLAGS="${GOFLAGS} -buildvcs=false"
		else
			export GOFLAGS="-buildvcs=false"
		fi
	fi
	build_version="$(read_base_version)"
	echo "Building development binaries at version ${build_version}..."
	make -C "${REPO_DIR}" build VERSION="${build_version}"
fi

is_linux_elf() {
	local magic
	magic="$(od -An -tx1 -N4 -- "$1" 2>/dev/null | tr -d ' \n')" || return 1
	[[ "${magic}" == "7f454c46" ]]
}

for name in termclash termclashd; do
	src="${SOURCE_DIR}/${name}"
	if [[ ! -f "${src}" ]]; then
		echo "Missing ${src}; build development binaries first or omit --no-build." >&2
		exit 1
	fi
	if ! is_linux_elf "${src}"; then
		echo "${src} is not a Linux ELF binary." >&2
		exit 1
	fi
done

if [[ ! -f "${BIN_DIR}/termclash" || ! -f "${BIN_DIR}/termclashd" ]]; then
	echo "Existing installation not found in ${BIN_DIR}; run install.sh first." >&2
	exit 1
fi

expected="$(read_base_version)"
client_version="$("${SOURCE_DIR}/termclash" version)"
daemon_version="$("${SOURCE_DIR}/termclashd" --version)"
if [[ "${client_version#termclash }" != "${daemon_version#termclashd }" || "${client_version}" != "termclash ${expected} "* ]]; then
    echo "Client, daemon and VERSION must match." >&2
    exit 1
fi
active_profile_id="$(read_active_profile)"
if [[ -n "${active_profile_id}" ]]; then
    "${BIN_DIR}/termclash" --socket "${SOCKET}" profile validate "${active_profile_id}" >/dev/null 2>&1 || {
        echo "Active profile did not pass preflight. Deployment cancelled." >&2
        exit 1
    }
fi
install -d -o root -g root -m 0700 "${DATA_DIR}/backups"
backup_dir="$(mktemp -d "${DATA_DIR}/backups/deploy.XXXXXXXX")"
cp -a -- "${BIN_DIR}/termclash" "${BIN_DIR}/termclashd" "${backup_dir}/"

tmp_cli="${BIN_DIR}/.termclash.deploy.$$"
tmp_daemon="${BIN_DIR}/.termclashd.deploy.$$"
cleanup() {
	rm -f -- "${tmp_cli}" "${tmp_daemon}"
}
trap cleanup EXIT

wait_for_daemon() {
	local attempts=40
	while (( attempts > 0 )); do
		if systemctl is-active --quiet "${SERVICE}" &&
			"${BIN_DIR}/termclash" --socket "${SOCKET}" --json status >/dev/null 2>&1; then
			return 0
		fi
		sleep 0.25
		attempts=$((attempts - 1))
	done
	return 1
}

rollback() {
	echo "Deployment failed; restoring previous binaries from ${backup_dir}..." >&2
	install -o root -g root -m 0755 "${backup_dir}/termclash" "${tmp_cli}" || true
	install -o root -g root -m 0755 "${backup_dir}/termclashd" "${tmp_daemon}" || true
	mv -f -- "${tmp_cli}" "${BIN_DIR}/termclash" || true
	mv -f -- "${tmp_daemon}" "${BIN_DIR}/termclashd" || true
	systemctl daemon-reload >/dev/null 2>&1 || true
	if ! systemctl restart "${SERVICE}" >/dev/null 2>&1; then
		echo "Warning: previous binaries restored, but ${SERVICE} could not be restarted." >&2
		return 0
	fi
	if ! wait_for_daemon; then
		echo "Warning: previous binaries restored, but ${SERVICE} did not become ready." >&2
		return 0
	fi
	if [[ -n "${active_profile_id}" ]]; then
		if ! "${BIN_DIR}/termclash" --socket "${SOCKET}" core start "${active_profile_id}" >/dev/null 2>&1; then
			echo "Warning: previous binaries restored, but profile ${active_profile_id} could not be restarted." >&2
		fi
	fi
	return 0
}

echo "Installing development binaries into ${BIN_DIR}..."
install -o root -g root -m 0755 "${SOURCE_DIR}/termclash" "${tmp_cli}"
install -o root -g root -m 0755 "${SOURCE_DIR}/termclashd" "${tmp_daemon}"
if ! mv -f -- "${tmp_cli}" "${BIN_DIR}/termclash"; then
	rollback
	exit 1
fi
if ! mv -f -- "${tmp_daemon}" "${BIN_DIR}/termclashd"; then
	rollback
	exit 1
fi

echo "Restarting ${SERVICE}..."
if ! systemctl daemon-reload || ! systemctl restart "${SERVICE}"; then
	rollback
	exit 1
fi
if ! wait_for_daemon; then
	echo "${SERVICE} did not become ready after restart." >&2
	journalctl -u "${SERVICE}" -n 20 --no-pager >&2 || true
	rollback
	exit 1
fi

if [[ -n "${active_profile_id}" ]]; then
	echo "Restoring the active profile..."
	if ! "${BIN_DIR}/termclash" --socket "${SOCKET}" core start "${active_profile_id}" >/dev/null 2>&1; then
		echo "Could not restore active profile ${active_profile_id}." >&2
		rollback
		exit 1
	fi
fi

if ! systemctl is-active --quiet "${SERVICE}"; then
	echo "${SERVICE} is not active after deployment." >&2
	rollback
	exit 1
fi

echo
if [[ -n "${active_profile_id}" ]]; then
    for command in dashboard requests traffic; do
        if ! "${BIN_DIR}/termclash" --socket "${SOCKET}" --json "${command}" >/dev/null 2>&1; then
            echo "Live ${command} verification failed." >&2
            rollback
            exit 1
        fi
    done
fi
echo "Deployment complete."
echo "  binary: $( "${BIN_DIR}/termclashd" --version )"
echo "  backup: ${backup_dir}"
if [[ -n "${active_profile_id}" ]]; then
	echo "  active profile restored"
fi
