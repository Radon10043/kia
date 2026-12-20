#!/usr/bin/env bash
set -Eeuo pipefail

usage() {
  cat <<'USAGE'
Usage:
  verify_kernel_fix.sh -config <manager.cfg> [kia-crush-args...]
  verify_kernel_fix.sh [--repro <repro.c|repro.syz|repro.prog>] [--duration <SEC>]

Run from the kernel-bug-analysis repository root after applying a Linux patch.
The script runs:
  - ./bin/kia linux build (building ./bin/kia via `make kia` first if missing)
  - Either:
     - ./bin/kia linux crush [args...] when -config is passed; or
     - Single-VM QEMU boot (`kia linux qemu`) + C, ELF, or syz reproducer run
       (`kia linux exec`, default: .workdir/repro/repro.c) when -config is NOT
       passed, verifying no kernel BUG/KASAN/UBSAN/Oops/panic or hung-task
       splat occurs.

Environment variables forwarded to kia:
  KIA_BIN, LINUX_SRC, LINUX_IMAGE, LINUX_SSHKEY, CC, JOBS

Logs are written under ${TMPDIR:-/tmp}/linux-patch-logs by default.
Set LOG_DIR to override the log root.
USAGE
}

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  usage
  exit 0
fi

repo_root="$(pwd)"
if [[ ! -e "Makefile" ]]; then
  printf 'error: no Makefile found in %s; run this from the repository root\n' "${repo_root}" >&2
  exit 2
fi

kia_bin="${KIA_BIN:-./bin/kia}"
if [[ ! -x "${kia_bin}" ]]; then
  if [[ "${kia_bin}" == "./bin/kia" ]]; then
    printf '==> Building %s via make kia\n' "${kia_bin}"
    make kia
  else
    printf 'error: %s is missing or not executable\n' "${kia_bin}" >&2
    exit 2
  fi
fi

use_crush=0
for arg in "$@"; do
  if [[ "$arg" == "-config" || "$arg" == -config=* || "$arg" == "--config" || "$arg" == --config=* ]]; then
    use_crush=1
    break
  fi
done

repro_file=""
duration_sec=45
if [[ "$use_crush" -eq 0 ]]; then
  args_copy=("$@")
  idx=0
  while ((idx < ${#args_copy[@]})); do
    case "${args_copy[$idx]}" in
      --repro | -f)
        repro_file="${args_copy[$((idx + 1))]:-}"
        idx=$((idx + 2))
        ;;
      --duration)
        duration_sec="${args_copy[$((idx + 1))]:-45}"
        idx=$((idx + 2))
        ;;
      *)
        if [[ -z "$repro_file" && -f "${args_copy[$idx]}" ]]; then
          repro_file="${args_copy[$idx]}"
          idx=$((idx + 1))
        else
          printf 'error: unknown argument %s\n' "${args_copy[$idx]}" >&2
          usage >&2
          exit 2
        fi
        ;;
    esac
  done
  if [[ -z "$repro_file" ]]; then
    if [[ -f ".workdir/repro/repro.c" ]]; then
      repro_file=".workdir/repro/repro.c"
    elif [[ -f ".workdir/repro/repro.syz" ]]; then
      repro_file=".workdir/repro/repro.syz"
    elif [[ -f ".workdir/repro/repro.prog" ]]; then
      repro_file=".workdir/repro/repro.prog"
    else
      repro_file=".workdir/repro/repro.c"
    fi
  fi
  if [[ ! -f "$repro_file" ]]; then
    printf 'error: reproducer %s does not exist\n' "$repro_file" >&2
    exit 2
  fi
fi

log_root="${LOG_DIR:-${TMPDIR:-/tmp}/linux-patch-logs}"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
log_dir="${log_root}/${stamp}"
build_log="${log_dir}/build-kernel.log"

mkdir -p "${log_dir}"

kernel_src="${LINUX_SRC:-.workdir/kernel/linux}"
vm_image="${LINUX_IMAGE:-.workdir/image/debian/trixie/trixie.img}"
ssh_key="${LINUX_SSHKEY:-.workdir/image/debian/trixie/trixie.id_rsa}"

printf 'Repository: %s\n' "${repo_root}"
printf 'Log directory: %s\n' "${log_dir}"

build_args=(linux build -sourcedir "${kernel_src}")
if [[ -n "${CC:-}" ]]; then
  build_args+=(-cc "${CC}")
fi
if [[ -n "${JOBS:-}" ]]; then
  build_args+=(-jobs "${JOBS}")
fi

printf '\n==> Building Linux kernel: %s' "${kia_bin}"
for arg in "${build_args[@]}"; do
  printf ' %q' "${arg}"
done
printf '\n'

if ! "${kia_bin}" "${build_args[@]}" 2>&1 | tee "${build_log}"; then
  printf '\nkia linux build failed; see %s\n' "${build_log}" >&2
  exit 1
fi

if [[ "$use_crush" -eq 1 ]]; then
  crush_log="${log_dir}/syz-crush.log"
  printf '\n==> Running syz-crush: %s linux crush' "${kia_bin}"
  for arg in "$@"; do
    printf ' %q' "${arg}"
  done
  printf '\n'

  if ! "${kia_bin}" linux crush "$@" 2>&1 | tee "${crush_log}"; then
    printf '\nkia linux crush failed or reproduced a crash; see %s\n' "${crush_log}" >&2
    exit 1
  fi

  printf '\nValidation completed successfully.\n'
  printf 'Build log: %s\n' "${build_log}"
  printf 'syz-crush log: %s\n' "${crush_log}"
  exit 0
fi

kernel_log="${log_dir}/kernel.log"
repro_log="${log_dir}/repro-exec.log"

ssh_port=$(python3 - <<'PY'
import socket
with socket.socket() as s:
    s.bind(("127.0.0.1", 0))
    print(s.getsockname()[1])
PY
)

qemu_pid=""
cleanup_vm() {
  if [[ -n "$qemu_pid" ]] && kill -0 "$qemu_pid" 2>/dev/null; then
    kill "$qemu_pid" 2>/dev/null || true
    wait "$qemu_pid" 2>/dev/null || true
  fi
}
trap cleanup_vm EXIT

printf '\n==> Booting Linux VM (%s) on SSH port %s\n' "${vm_image}" "${ssh_port}"
"${kia_bin}" linux qemu \
  -kernel "${kernel_src}" \
  -image "${vm_image}" \
  -ssh-port "${ssh_port}" \
  -qmp-port 0 \
  -monitor-port 0 \
  -log "${kernel_log}" >/dev/null 2>&1 &
qemu_pid=$!

ssh_ready=0
for _ in $(seq 1 90); do
  if ! kill -0 "$qemu_pid" 2>/dev/null; then
    printf 'error: QEMU exited before SSH became ready; see %s\n' "${kernel_log}" >&2
    exit 1
  fi
  if ssh -n -p "${ssh_port}" -F /dev/null -o UserKnownHostsFile=/dev/null \
    -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=no \
    -o ConnectTimeout=2 -i "${ssh_key}" root@127.0.0.1 true >/dev/null 2>&1; then
    ssh_ready=1
    break
  fi
  sleep 2
done

if [[ "$ssh_ready" -ne 1 ]]; then
  printf 'error: timed out waiting for VM SSH; see %s\n' "${kernel_log}" >&2
  exit 1
fi

printf '==> Running reproducer (%s) for up to %ss\n' "${repro_file}" "${duration_sec}"
set +e
timeout "$((duration_sec + 15))" "${kia_bin}" linux exec \
  -file "${repro_file}" \
  -ssh-port "${ssh_port}" \
  -key "${ssh_key}" \
  -timeout "${duration_sec}" >"${repro_log}" 2>&1
exec_rc=$?
set -e

sleep 2
vm_alive=1
if ! kill -0 "$qemu_pid" 2>/dev/null; then
  vm_alive=0
fi
cleanup_vm
qemu_pid=""

if grep -Eq '(BUG: |KASAN: |UBSAN: |KMSAN: |WARNING: (CPU:|.* at [a-zA-Z0-9_./-]+:[0-9]+)|INFO: task .* blocked for more than|INFO: possible circular locking dependency|INFO: possible irq lock inversion|general protection fault|divide error:|invalid opcode:|Oops:|Kernel panic -|Internal error:|Unable to handle kernel|refcount_t: |list_add corruption|list_del corruption)' "${kernel_log}"; then
  printf '\nCrash reproduced in kernel log; see %s\n' "${kernel_log}" >&2
  exit 1
fi
if [[ "$vm_alive" -eq 0 && "$exec_rc" -ne 0 && "$exec_rc" -ne 124 ]]; then
  printf '\nVM exited unexpectedly during reproduction (rc=%d); see %s\n' "${exec_rc}" "${kernel_log}" >&2
  exit 1
fi

printf '\nValidation completed successfully (no Linux kernel splat, fault, or panic).\n'
printf 'Build log: %s\n' "${build_log}"
printf 'Kernel log: %s\n' "${kernel_log}"
