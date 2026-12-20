#!/usr/bin/env bash
set -Eeuo pipefail

usage() {
  cat <<'USAGE'
Usage:
  verify_kernel_fix.sh -config <repro.cfg> [kia-crush-args...]
  verify_kernel_fix.sh [options] [--repro <repro.c|repro.syz|repro.elf>]

Run from the kernel-bug-analysis repository root after applying an Android
Common Kernel (ACK / GKI) patch under <ANDROID_SRC>/common.

Modes:
  - Single-VM QEMU + reproducer mode (default):
      Optionally runs common/scripts/checkpatch.pl --strict, builds via
      `kia android build` (default zero-modification `-profile server`), boots
      QEMU via `kia android qemu`, executes --repro via `kia android exec`
      (loading any --module *.ko), and scans the serial log for kernel crash
      signatures.
  - ADB / Cuttlefish mode (when --adb <serial> is passed):
      Rebuilds via `kia android build` (unless --skip-build), executes --repro
      over `kia android exec -adb <serial>`, and checks pulled pstore/dmesg.
  - Multi-VM syz-crush mode (when -config <cfg> is passed):
      Rebuilds via `kia android build` (unless --skip-build), then runs
      `kia android crush -config <cfg> ...`.

Options:
  --source <DIR>            Android kernel repo root (default: $ANDROID_SRC
                            or .workdir/kernel/android)
  --profile <NAME>          Kleaf profile: server (default), gki, or kernel
  --arch <ARCH>             Target arch: x86_64/amd64, arm64/aarch64, or arm
                            (default: x86_64)
  --kasan <MODE>            Enable Kleaf KASAN: generic, sw_tags, or default
  --kcsan                   Enable Kleaf --kcsan
  --module <KO>             GKI .ko module to upload and insmod (repeatable)
  --repro, -f <FILE>        Standalone reproducer (.c, .syz, .prog, or ELF)
  --duration <SEC>          Single-VM reproducer run timeout in seconds (45)
  --image <PATH>            Override rootfs disk image for QEMU
  --ssh-key <PATH>          Override SSH private key for QEMU
  --storage <BUS>           QEMU root disk bus: virtio (default), usb, or nvme
  --nic <DEV>               QEMU NIC device: virtio (default) or e1000
  --adb <SERIAL>            Execute via ADB device/Cuttlefish instead of QEMU
  --adb-root                Pass -adb-root in ADB mode
  --permissive              Pass -permissive (setenforce 0) in ADB mode
  --checkpatch <PATCH>      Run common/scripts/checkpatch.pl --strict first
  --skip-build              Skip `kia android build`
  --jobs <N>                Parallel jobs forwarded to `kia android build`
  --kia <BIN>               Path to kia binary (default: ./bin/kia)
  -h, --help                Show this help message

Logs are written under ${TMPDIR:-/tmp}/android-patch-logs by default.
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
android_src="${ANDROID_SRC:-.workdir/kernel/android}"
profile="server"
arch="x86_64"
kasan_mode=""
kcsan=0
repro_file=""
duration_sec=45
vm_image="${ANDROID_IMAGE:-}"
ssh_key="${ANDROID_SSHKEY:-}"
storage_bus="virtio"
nic_dev="virtio"
adb_serial=""
adb_root=0
permissive=0
checkpatch_file=""
skip_build=0
jobs=0
modules=()

use_crush=0
for arg in "$@"; do
  if [[ "$arg" == "-config" || "$arg" == -config=* || "$arg" == "--config" || "$arg" == --config=* ]]; then
    use_crush=1
    break
  fi
done

if [[ "$use_crush" -eq 0 ]]; then
  args_copy=("$@")
  idx=0
  while ((idx < ${#args_copy[@]})); do
    case "${args_copy[$idx]}" in
      --source)
        android_src="${args_copy[$((idx + 1))]:-}"
        idx=$((idx + 2))
        ;;
      --profile)
        profile="${args_copy[$((idx + 1))]:-server}"
        idx=$((idx + 2))
        ;;
      --arch)
        arch="${args_copy[$((idx + 1))]:-x86_64}"
        idx=$((idx + 2))
        ;;
      --kasan)
        kasan_mode="${args_copy[$((idx + 1))]:-}"
        idx=$((idx + 2))
        ;;
      --kcsan)
        kcsan=1
        idx=$((idx + 1))
        ;;
      --module)
        modules+=("${args_copy[$((idx + 1))]:-}")
        idx=$((idx + 2))
        ;;
      --repro | -f)
        repro_file="${args_copy[$((idx + 1))]:-}"
        idx=$((idx + 2))
        ;;
      --duration)
        duration_sec="${args_copy[$((idx + 1))]:-45}"
        idx=$((idx + 2))
        ;;
      --image)
        vm_image="${args_copy[$((idx + 1))]:-}"
        idx=$((idx + 2))
        ;;
      --ssh-key)
        ssh_key="${args_copy[$((idx + 1))]:-}"
        idx=$((idx + 2))
        ;;
      --storage)
        storage_bus="${args_copy[$((idx + 1))]:-virtio}"
        idx=$((idx + 2))
        ;;
      --nic)
        nic_dev="${args_copy[$((idx + 1))]:-virtio}"
        idx=$((idx + 2))
        ;;
      --adb)
        adb_serial="${args_copy[$((idx + 1))]:-}"
        idx=$((idx + 2))
        ;;
      --adb-root)
        adb_root=1
        idx=$((idx + 1))
        ;;
      --permissive)
        permissive=1
        idx=$((idx + 1))
        ;;
      --checkpatch)
        checkpatch_file="${args_copy[$((idx + 1))]:-}"
        idx=$((idx + 2))
        ;;
      --skip-build)
        skip_build=1
        idx=$((idx + 1))
        ;;
      --jobs)
        jobs="${args_copy[$((idx + 1))]:-0}"
        idx=$((idx + 2))
        ;;
      --kia)
        kia_bin="${args_copy[$((idx + 1))]:-./bin/kia}"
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

if [[ ! -x "${kia_bin}" ]]; then
  if [[ "${kia_bin}" == "./bin/kia" ]]; then
    printf '==> Building %s via make kia\n' "${kia_bin}"
    make kia
  else
    printf 'error: %s is missing or not executable\n' "${kia_bin}" >&2
    exit 2
  fi
fi

log_root="${LOG_DIR:-${TMPDIR:-/tmp}/android-patch-logs}"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
log_dir="${log_root}/${stamp}"
build_log="${log_dir}/build-kernel.log"
mkdir -p "${log_dir}"

printf 'Repository: %s\n' "${repo_root}"
printf 'Log directory: %s\n' "${log_dir}"

if [[ -n "${checkpatch_file}" ]]; then
  common_dir="${android_src}/common"
  if [[ ! -x "${common_dir}/scripts/checkpatch.pl" ]]; then
    printf 'error: %s/scripts/checkpatch.pl not found\n' "${common_dir}" >&2
    exit 2
  fi
  patch_abs="$(realpath "${checkpatch_file}")"
  printf '\n==> Running checkpatch.pl --strict on %s\n' "${patch_abs}"
  (cd "${common_dir}" && ./scripts/checkpatch.pl --strict "${patch_abs}")
fi

if [[ "$skip_build" -eq 0 ]]; then
  build_args=(android build -sourcedir "${android_src}" -profile "${profile}" -arch "${arch}")
  if [[ -n "${kasan_mode}" ]]; then
    build_args+=(-kasan "${kasan_mode}")
  fi
  if [[ "$kcsan" -eq 1 ]]; then
    build_args+=(-kcsan)
  fi
  if [[ "$jobs" -gt 0 ]]; then
    build_args+=(-jobs "${jobs}")
  fi

  printf '\n==> Building Android kernel: %s' "${kia_bin}"
  for arg in "${build_args[@]}"; do
    printf ' %q' "${arg}"
  done
  printf '\n'

  if ! "${kia_bin}" "${build_args[@]}" 2>&1 | tee "${build_log}"; then
    printf '\nkia android build failed; see %s\n' "${build_log}" >&2
    exit 1
  fi
fi

if [[ "$use_crush" -eq 1 ]]; then
  crush_log="${log_dir}/syz-crush.log"
  printf '\n==> Running syz-crush: %s android crush' "${kia_bin}"
  for arg in "$@"; do
    printf ' %q' "${arg}"
  done
  printf '\n'

  if ! "${kia_bin}" android crush "$@" 2>&1 | tee "${crush_log}"; then
    printf '\nkia android crush failed or reproduced a crash; see %s\n' "${crush_log}" >&2
    exit 1
  fi

  printf '\nValidation completed successfully.\n'
  printf 'Build log: %s\n' "${build_log}"
  printf 'syz-crush log: %s\n' "${crush_log}"
  exit 0
fi

crash_re='(BUG: |KASAN: |UBSAN: |KMSAN: |KCSAN: |WARNING: (CPU:|.* at [a-zA-Z0-9_./-]+:[0-9]+)|INFO: task .* blocked for more than|INFO: possible circular locking dependency|INFO: possible irq lock inversion|general protection fault|divide error:|invalid opcode:|Oops:|Kernel panic -|rust_panic|Internal error:|Unable to handle kernel|refcount_t: |list_add corruption|list_del corruption)'

if [[ -n "${adb_serial}" ]]; then
  repro_log="${log_dir}/repro-adb.log"
  pstore_log="${log_dir}/pstore.log"
  exec_args=(android exec -sourcedir "${android_src}" -profile "${profile}" -arch "${arch}" -adb "${adb_serial}" -timeout "${duration_sec}" -pull-pstore "${pstore_log}")
  if [[ "$adb_root" -eq 1 ]]; then
    exec_args+=(-adb-root)
  fi
  if [[ "$permissive" -eq 1 ]]; then
    exec_args+=(-permissive)
  fi
  for m in "${modules[@]}"; do
    exec_args+=(-module "$m")
  done
  exec_args+=("${repro_file}")

  printf '\n==> Running reproducer over ADB (%s)\n' "${adb_serial}"
  set +e
  "${kia_bin}" "${exec_args[@]}" >"${repro_log}" 2>&1
  exec_rc=$?
  set -e

  if [[ -f "${pstore_log}" ]] && grep -Eq "${crash_re}" "${pstore_log}"; then
    printf '\nCrash reproduced in pstore log; see %s\n' "${pstore_log}" >&2
    exit 1
  fi
  if [[ "$exec_rc" -ne 0 && "$exec_rc" -ne 124 ]]; then
    printf '\nADB execution exited with rc=%d; inspect %s\n' "${exec_rc}" "${repro_log}" >&2
    exit 1
  fi

  printf '\nADB validation completed (no crash in pstore).\n'
  printf 'Repro log: %s\n' "${repro_log}"
  exit 0
fi

if [[ -z "${vm_image}" ]]; then
  vm_image=".workdir/image/debian/trixie/trixie.img"
fi
if [[ -z "${ssh_key}" ]]; then
  ssh_key=".workdir/image/debian/trixie/trixie.id_rsa"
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

printf '\n==> Booting Android VM (%s, profile=%s) on SSH port %s\n' "${vm_image}" "${profile}" "${ssh_port}"
"${kia_bin}" android qemu \
  -sourcedir "${android_src}" \
  -profile "${profile}" \
  -arch "${arch}" \
  -storage "${storage_bus}" \
  -nic "${nic_dev}" \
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

exec_args=(android exec -sourcedir "${android_src}" -profile "${profile}" -arch "${arch}" -file "${repro_file}" -ssh-port "${ssh_port}" -key "${ssh_key}" -timeout "${duration_sec}")
for m in "${modules[@]}"; do
  exec_args+=(-module "$m")
done

printf '==> Running reproducer (%s) for up to %ss\n' "${repro_file}" "${duration_sec}"
set +e
timeout "$((duration_sec + 15))" "${kia_bin}" "${exec_args[@]}" >"${repro_log}" 2>&1
exec_rc=$?
set -e

sleep 2
vm_alive=1
if ! kill -0 "$qemu_pid" 2>/dev/null; then
  vm_alive=0
fi
cleanup_vm
qemu_pid=""

if grep -Eq "${crash_re}" "${kernel_log}"; then
  printf '\nCrash reproduced in kernel log; see %s\n' "${kernel_log}" >&2
  exit 1
fi
if [[ "$vm_alive" -eq 0 && "$exec_rc" -ne 0 && "$exec_rc" -ne 124 ]]; then
  printf '\nVM exited unexpectedly during reproduction (rc=%d); see %s\n' "${exec_rc}" "${kernel_log}" >&2
  exit 1
fi

printf '\nValidation completed successfully (no Android kernel splat, fault, or panic).\n'
printf 'Build log: %s\n' "${build_log}"
printf 'Kernel log: %s\n' "${kernel_log}"
