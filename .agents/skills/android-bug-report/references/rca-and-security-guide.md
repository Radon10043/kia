# Android Bug Report: Root-Cause Analysis, Possible Patch, and Android VRP Security Guide

Load this reference from [SKILL.md](../SKILL.md) when:

- Writing the `Root cause analysis:` and `Possible patch:` sections of
  `<issue-dir>/issue-report.md` (included by default unless the reporter asks
  for a repro-only filing) or drafting a follow-up Buganizer RCA comment, or
- Triage classifies the bug as a **security vulnerability** that must be filed
  privately via **Google Bug Hunters Android VRP**
  (`https://bughunters.google.com/report/vrp`, saved as
  `<issue-dir>/security-report.md`).

## Writing the Root Cause (`Root cause analysis:`)

Include `Root cause analysis:` in `issue-report.md` by default (omit only when
the reporter explicitly asks for a repro-only report).  Verify every cited file
path, line number, struct field, lock, and call chain directly against clean
`common/` source before writing.

Order the analysis **symptom -> cause -> impact**, describing **directly how
the current kernel runs** (without padding prose with historical `Commit
<sha12> ("...") added ...` backstory) and keeping **every prose paragraph to at
most five wrapped lines** at 72–75 columns:

- **Symptom (what the panic, KASAN splat, or WARNING literally shows, restated
  as a state)**: Open with the concrete broken state reported by the kernel —
  for example, "`incfs_read_data_file_block()` dereferences a freed data block
  descriptor after a concurrent unmount tears down the backing mount info" —
  followed by the minimum context needed to see why that path runs.
- **Cause (how the current kernel produces that state)**: Walk directly through
  the missing bounds/permission check, integer overflow, lock inversion, stale
  pointer, refcount imbalance, or unsafe Rust FFI invariant break in `common/`,
  carrying every precondition it depends on.
- **Impact (what it costs)**: State the concrete effect on a running Android
  kernel — kernel memory corruption (KASAN), local privilege escalation, kernel
  panic/reboot, or permanent lock hang — paired with the required privilege or
  SELinux domain, without speculative claims.

Avoid chronological commit-log order (attacker input -> full syscall dispatch
-> final crash) in a bug report: leading with the symptom lets a triager
unfamiliar with the file follow the story immediately.

### Naming Functions and Compressing Without Breaking Claims

- **Name only the functions that carry a step of the story**: Drop syscall
  entry and sanitiser boilerplate (`do_syscall_64`, `__x64_sys_*`,
  `__asan_report_*`, `core::panicking::panic_fmt`) unless a frame performs a
  causal check or takes a lock.
- **Use plain action verbs and explain Android-specific primitives briefly**:
  Clarify terms such as `incfs` (Incremental File System for on-demand APK
  streaming), `binder_proc` / `binder_node` (Binder IPC peer and object state),
  `dma_heap` (Android DMA-BUF heap allocator), `wrapfd` (Android Rust/C memory
  wrapping fd driver), or GKI vendor hooks (`ANDROID_VH_*`) where first used.
- **Keep preconditions, ordering, and thread subjects accurate**: Never drop a
  required precondition (such as `SMP >= 2`, `CONFIG_KASAN_GENERIC`, a loaded
  GKI `.ko` module, or `CAP_SYS_ADMIN`), never invert check-before-use ordering
  from source, and in concurrent bugs never attribute the lock holder's action
  to the crashing or waiting thread.
- **Keep exact fuzz constants for `android-patch`'s commit message**: Describe
  invalid values conceptually in the report unless a specific boundary (such as
  `PAGE_SIZE` or `u32` wrap) directly explains the crash.

### Possible Patch (`Possible patch:`)

Include a `Possible patch:` section by default whenever a concrete, narrow fix
has been verified against clean `android-mainline` (`kia android build` +
reproducer verified clean via `android-patch`), or state honestly that it is
unverified (omit when the user requests a repro-only filing).  Take any diff
hunk verbatim from `git -C "$COMMON_DIR" diff` and confirm `git -C
"$COMMON_DIR" apply --check` passes.

---

## Private Security Vulnerability Report (`<issue-dir>/security-report.md`)

Follow Android's security disclosure rules for the Android Vulnerability Reward
Program (VRP):

- Submit privately through **Google Bug Hunters**
  (`https://bughunters.google.com/report/vrp`, selecting Android / Google
  Devices VRP).
- **Never** file exploit details on public `issuetracker.google.com`, public
  LKML (`vger.kernel.org`), or public AOSP Gerrit before Android Security Team
  triage and Android Security Bulletin (ASB) embargo guidance.  If the defect
  also affects upstream Linux, coordinate private disclosure per Android VRP
  and Linux `security@kernel.org` rules rather than sending a public LKML mail.
- **Assess Android attack surface honestly**: Explicitly state whether the
  vulnerable device node or syscall is reachable from:
  - `untrusted_app` (default third-party Android app SELinux sandbox — highest
    severity),
  - `shell` (`adb shell` / privileged app / specific Android permission), or
  - `root` / `CAP_SYS_ADMIN` (for example crafting a mounted filesystem image).
  When SELinux reachability is central to severity, verify on Cuttlefish or a
  device with SELinux `enforcing` (`kia android qemu -backend cuttlefish` +
  `kia android exec -adb <serial>` without `-permissive`).
- **Direct PoC attachment rule**: Minimize proof-of-concept files (`repro.c`,
  minimal crafted `.img` if any) and attach them **directly** to the Bug
  Hunters report — **never wrap them inside `.zip` or `.tar` archives** — and
  scrub all personal or confidential host filesystem paths.

### Skeleton Template (`<issue-dir>/security-report.md`)

````markdown
<!-- Channel: Google Bug Hunters Android VRP (https://bughunters.google.com/report/vrp).
     Do NOT post exploit details publicly in issuetracker.google.com, AOSP Gerrit,
     or LKML before triage and embargo guidance.
     Attach minimized PoC files directly (NOT inside zip/tar archives) and
     remove all personal/confidential host paths before uploading. -->

# [Security] [kernel][<subsys>] <concise vulnerability summary>

## Vulnerability details

- **Location in code**: `https://android.googlesource.com/kernel/common/+/refs/heads/android-mainline/<path>#<line>`
- **Vulnerability category**: <e.g., kernel slab use-after-free / out-of-bounds write / race condition leading to UAF / kernel info leak>
- **Attack surface & privilege reach**: <e.g., reachable from `untrusted_app` via `/dev/binder` under SELinux `enforcing`, OR requires `shell` / `CAP_SYS_ADMIN`>
- **Upstream Linux status**: <Android-exclusive (`ANDROID:` code) OR also present in upstream Linux mainline `<sha12>` (not publicly disclosed)>

<Symptom paragraph, <=5 wrapped lines at 72-75 columns.>

<Cause paragraph(s), <=5 wrapped lines each, describing how current `common/`
code produces the vulnerability with exact preconditions.>

<Impact paragraph, <=5 wrapped lines, stating concrete security impact without
speculation.>

## Version information

- ACK branch / `kernel/common` commit: `android-mainline`, `<full-sha>` (`<sha12>`)
- Affected GKI release branches checked (if applicable): `<e.g., android16-6.12, android15-6.6>`
- Build configuration: `<e.g., server_x86_64_dist / virtual_device_aarch64_dist with --kasan_generic>`
- Target environment: `<QEMU / Cuttlefish / device model + Android build fingerprint>`

## Steps to reproduce / proof-of-concept

- Clean build and execution steps (minimized PoC attached directly as
  `repro.c`, not archived):

```bash
# <minimal Kleaf build, compile (gcc or Android NDK bionic clang), and run commands>
```

- Trimmed, clean non-`-dirty`, ANSI-free symbolized crash / KASAN excerpt from
  `kernel/common` commit `<sha12>` (with `proc/self/cwd/common/` stripped):

```text
<symbolized KASAN / BUG / panic dump>
```

## Proposed fix (optional)

<Include only if verified via `android-patch`; omit otherwise.>

## Credit information for Android Security Bulletin / CVE

<One-line public credit line, pseudonym, or "Remain anonymous" — TODO confirm with reporter.>
````
