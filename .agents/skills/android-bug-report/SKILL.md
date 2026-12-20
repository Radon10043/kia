---
name: android-bug-report
description: >-
  Draft, structure, or audit an Android Common Kernel (ACK / GKI) bug report
  for Android Issue Tracker (issuetracker.google.com / Buganizer) or a private
  security vulnerability report for Google Bug Hunters Android VRP before
  submitting an AOSP Gerrit CL — checking security sensitivity, Upstream-First
  ownership (Linux mainline + MAINTAINERS branch vs. Android-exclusive
  `ANDROID:` code vs. vendor modules), fuzzing-harness and local-fragment
  boundaries, and duplicate issues first, verifying reproduction on clean
  unmodified `common/` (`android-mainline`) via `kia android build` (default
  zero-mod `server` profile), `kia android qemu` / `kia android exec` (SSH or
  ADB/Cuttlefish), and `kia android symbolize` (stripping
  `proc/self/cwd/common/` Kleaf paths), and optionally writing
  symptom-to-cause-to-impact root-cause analysis so the resulting Buganizer ID
  can populate `Bug: <id>` in android-patch.
---

# Android Bug Report

## Overview

Companion to `android-patch` (diagnosis, minimal ACK / GKI fix, Kleaf build,
QEMU / Cuttlefish / `kia android crush` validation, AOSP Gerrit commit message,
and `.patch` export) and `linux-bug-report` / `linux-patch` (for upstream Linux
bugs routed under AOSP's Upstream-First policy).  Use this skill to organize
verified evidence and draft or audit an Android Issue Tracker (Buganizer)
report *before* uploading a Gerrit CL so its numeric Buganizer ID (`b/<id>`)
populates `Bug: <id>` in `android-patch` — or, for security vulnerabilities, so
the Android Security Team coordinates a private fix via Android VRP.

The bug report and the AOSP Gerrit commit message serve two different readers:

- The **Gerrit commit message** (handled by `android-patch`) proves the bug and
  fix concisely against the current kernel — short verbatim code excerpts,
  exact offending fields/values when they carry the mechanism, and imperative
  fix summary.
- The **initial public bug report** gives an Android kernel triager clean,
  copy-pasteable reproduction steps on unmodified `android-mainline`, exact
  `common` commit revisions, regression history, and a clean symbolized stack
  trace without drowning them in speculative or unrequested prose.

Save local drafts directly inside the target issue's working directory (for
example, `.workdir/issues/android/analysis/<hash>/`, without overwriting
`report`) unless the user specifies another path:

- **Public Android Issue Tracker report (default)**:
  `<issue-dir>/issue-report.md` — clean Markdown with a top `Title` /
  `Component` form-field block followed by concise environment metadata,
  self-contained zero-modification Kleaf build and QEMU/ADB reproduction steps,
  expected vs. actual behavior, git-log regression check, Google Drive link +
  clean non-`-dirty` symbolized stack trace, and optional additional info left
  blank by default.
- **Optional root-cause analysis or private Android VRP security report**: Load
  [references/rca-and-security-guide.md](./references/rca-and-security-guide.md)
  only when the reporter explicitly asks to include root-cause analysis / a
  verified diff or when triage classifies the bug as a private security
  vulnerability (`<issue-dir>/security-report.md`).

## Triage Gates, Upstream-First Routing, and Channel Before Drafting

Check four Android kernel gates before drafting or sending any upstream report:

- **Security sensitivity gate (check first)**: If the bug is a security
  vulnerability — such as unprivileged Android app (`untrusted_app`) or `shell`
  reachable kernel memory corruption (KASAN READ/WRITE, slab/page UAF, OOB),
  local privilege escalation, Binder / DMA-BUF / `incfs` / `f2fs` / `zram` /
  `wrapfd` exploitation, SELinux bypass, or arbitrary kernel memory disclosure
  — **do not** file a public `issuetracker.google.com` bug, public LKML email,
  or public AOSP Gerrit CL.  Route it privately through the **Google Bug
  Hunters Android VRP** (`https://bughunters.google.com/report/vrp`), following
  [references/rca-and-security-guide.md](./references/rca-and-security-guide.md).
- **Upstream-First ownership gate (Linux vs. Android ACK vs. vendor)**: Android
  Common Kernel (`https://android.googlesource.com/kernel/common`) tracks
  upstream Linux and layers `ANDROID:` patches on top.  Inspect `git -C
  "$ANDROID_SRC/common" log -n 20 -- <faulting-files>` and `git blame` on the
  faulting lines before choosing a reporting channel:
  - **Upstream Linux code** (not introduced by an `ANDROID:` commit — for
    example `fs/f2fs/`, `fs/erofs/`, `fs/fuse/`, `fs/verity/`, `fs/crypto/`,
    upstream `drivers/android/binder*`, `drivers/dma-buf/`,
    `drivers/block/zram/`, `mm/`, `net/`): AOSP enforces **Upstream First** and
    rejects non-security fixes that have not gone upstream first.  Verify the
    bug on `.workdir/kernel/linux` and its `MAINTAINERS` `T:` subsystem branch;
    if unfixed upstream and non-security, hand off to `linux-bug-report` (LKML)
    rather than filing an ACK-only report.
  - **Android-exclusive code or `ANDROID:` regression** (for example
    `fs/incfs/`, `drivers/misc/uid_sys_stats.c`, `net/netfilter/xt_quota2.c`,
    Android-only `rust/kernel/` modules such as `rust_wrapfd`, GKI vendor hooks
    `ANDROID_VH_*`, or defects introduced by an `ANDROID:` commit): proceed
    with `android-bug-report` against `android-mainline` (and note affected
    active GKI release branches such as `android16-6.12`, `android15-6.6`,
    `android14-6.1` when relevant).
  - **Vendor / out-of-tree modules** (`common-modules/*` vendor drivers or SoC
    kernels): route to the owning vendor/device repository or Android VRP, not
    `kernel/common` or LKML.
- **Fuzzing-harness and local-fragment boundary gate**: Fuzzing campaigns often
  layer local Kconfig fragments (`android_fuzz_checkers.config`,
  `debian_image_x86_64.config`), modified `common/BUILD.bazel`, or edits to
  `common/bazel/modules_private.bzl` onto `common/`.  Confirm the defect exists
  in **unmodified upstream `common/`** (`git -C "$ANDROID_SRC/common" status
  --porcelain` empty, no `-dirty` kernel version suffix):
  - **Never report crashes inside fuzz-only code or local config hacks**.
  - Prefer the zero-modification **`server` profile**
    (`//common-modules/virtual-device:server_<arch>_dist`, which layers AOSP's
    official `linux_distro.fragment` onto `gki_defconfig`) with QEMU `virtio`
    and `net.ifnames=0 8250.nr_uarts=4 console=ttyS0`, loading modular GKI
    drivers (such as `incrementalfs.ko`) via `kia android exec -module
    <name>.ko`.  Pass `-stamp` (`--config=stamp`) when capturing final report
    logs so Kleaf embeds the exact git SCM version instead of `-maybe-dirty`.
  - Escalate to strict **`gki` profile**
    (`//common-modules/virtual-device:virtual_device_<arch>_dist` + lightweight
    BusyBox initramfs via `kia android create-image -mode initramfs`) or
    Cuttlefish (`kia android qemu -backend cuttlefish` + `kia android exec
    -adb`) only when strict `gki_defconfig`, `/dev/dma_heap/system`, SELinux
    `enforcing`, or full Android userland is required.
  - If a bug only manifests under Kleaf sanitizer/debug flags
    (`--kasan_generic`, `--kasan_sw_tags`, `--kcsan`, `--debug`) or differs
    from GKI's default `CONFIG_UBSAN_TRAP=y`, state those flags explicitly.
- **Component, `OWNERS`, and duplicate search gate**: Inspect `common/OWNERS`
  (plus any subdirectory `OWNERS` and `common/scripts/get_maintainer.pl`) to
  identify reviewers, and search `https://issuetracker.google.com` and
  `https://android-review.googlesource.com/q/project:kernel/common` by faulting
  function or crash title to avoid filing duplicates.

## Verify Against Upstream `android-mainline` First

Confirm the bug is still unfixed on the latest upstream
`https://android.googlesource.com/kernel/common` `android-mainline` branch
before drafting a report.  Never mutate a pinned local checkout; fetch into an
isolated detached worktree under `.workdir/worktrees/android-mainline`:

```bash
ANDROID_SRC="${ANDROID_SRC:-.workdir/kernel/android}"
COMMON_DIR="$ANDROID_SRC/common"
MAIN_REF="refs/remotes/upstream-aosp/android-mainline"
MAIN_TREE="$(pwd)/.workdir/worktrees/android-mainline"

GIT_TERMINAL_PROMPT=0 git -C "$COMMON_DIR" fetch --no-tags \
    https://android.googlesource.com/kernel/common \
    "+refs/heads/android-mainline:${MAIN_REF}"
git -C "$COMMON_DIR" worktree add --detach "$MAIN_TREE" "$MAIN_REF"

# Inspect recent commits touching the faulting file(s):
git -C "$MAIN_TREE" log --oneline -n 20 -- <faulting-files>
```

If `$MAIN_TREE` already exists from a prior check, update it cleanly with
`git -C "$MAIN_TREE" checkout --detach "$MAIN_REF"`.  Because Kleaf Bazel
builds expect the full `repo` manifest (`build/`, `common-modules/`,
`prebuilts/`), check `git log` on `$MAIN_TREE` to confirm the vulnerable code
is unchanged on latest `android-mainline` and verify runtime reproduction on a
clean `repo sync` checkout (or state plainly which exact commit was
source-checked versus runtime-executed).

Verify locally on a clean unmodified checkout via `kia`:

```bash
# Clean zero-modification server-profile Kleaf build (pass -stamp for clean
# non-`-maybe-dirty` kernel version strings in upstream report logs):
./bin/kia android build -sourcedir "$ANDROID_SRC" -profile server -stamp

# Boot under QEMU with virtio storage/net and 8250.nr_uarts=4 serial console:
./bin/kia android qemu -sourcedir "$ANDROID_SRC" -log "$ISSUE_DIR/kernel.log"

# Run standalone C/ELF/.syz reproducer over SSH (loading optional GKI .ko modules):
./bin/kia android exec -sourcedir "$ANDROID_SRC" [-module incrementalfs.ko] "$ISSUE_DIR/repro.c"
```

Act strictly on the result:

- **Still reproduces on clean `android-mainline`**: Ground all commit SHAs,
  Kleaf commands, regression checks, and symbolized crash excerpts on one
  consistent clean revision (never mix a fuzz-patched `-dirty` trace with clean
  `android-mainline` commits).
- **Already fixed on `android-mainline`**: Confirm the fixing commit in
  `git -C "$MAIN_TREE" log --oneline <pinned-sha>..HEAD -- <faulting-files>`
  closed the root cause.  **Stop and do not file a duplicate bug** — report the
  fixing commit `<sha12> ("subject")` (and Gerrit `Change-Id` if present) back
  to the user instead.
- **Cannot fetch (offline or network restriction)**: Never claim latest
  `android-mainline` was verified; state plainly which exact local `common`
  commit was tested.

## Buganizer Metadata, Reproduction Steps, and Kleaf Log Cleaning

Populate every factual field directly from live workspace inspection:

- **Form header block (`Title` and `Component`)**:
  - Place a concise `---` block at the top of `issue-report.md` with `Title:`
    and `Component:` ready to paste into `https://issuetracker.google.com`
    (the Description body starts below `---`).
  - Use a clear `[kernel][<subsys>] <failure class> in <symbol>` title — for
    example `[kernel][incfs] KASAN: slab-out-of-bounds Read in ...` or
    `[kernel][wrapfd] WARNING in ...` — with no host paths leaked.
- **Repository revisions and regression check (`git log` / `git blame`)**:
  - Record the exact ACK branch (e.g., `android-mainline`, `android16-6.12`)
    and `common` commit (`git -C "$COMMON_DIR" rev-parse --short=12 HEAD`),
    confirming `git -C "$COMMON_DIR" status --porcelain` is empty.
  - Inspect `git log` / `git blame` on the faulting lines so genuine
    regressions cite the exact introducing commit `<sha12> ("subject")` (and
    its Gerrit `Change-Id` if present) instead of guessing `"No"`.
- **Symbolized crash excerpt and Kleaf path normalization**:
  - Symbolize `kernel.log` against the matching unstripped `vmlinux` (or
    `vmlinux.uncompressed` generated by `kia android build` when DWARF sections
    use ZSTD compression):

```bash
# Symbolize via syz-symbolize and strip Kleaf proc/self/cwd/common/ prefixes:
./bin/kia android symbolize \
    -sourcedir "$ANDROID_SRC" \
    -log "$ISSUE_DIR/kernel.log" \
    -output "$ISSUE_DIR/report"

# Or decode with common/scripts/decode_stacktrace.sh:
./bin/kia android symbolize \
    -decode-stacktrace \
    -sourcedir "$ANDROID_SRC" \
    -log "$ISSUE_DIR/kernel.log" \
    -output "$ISSUE_DIR/report"
```

  - Verify the crash header shows a clean kernel version string with **no
    `-dirty` suffix** matching the reported `common` commit, and that all
    `proc/self/cwd/common/` Bazel sandbox prefixes, ANSI escapes, `\r` bytes,
    and host filesystem paths have been stripped.
  - Trim noisy early boot / register / unrelated-task chatter while retaining
    the exact banner (`BUG:`, `KASAN:`, `UBSAN:`, `WARNING:`, `Kernel panic`,
    `rust_panic`), causal call trace, and relevant lock/slab state, spot-checked
    against `$COMMON_DIR`.
- **Trigger, privilege, and reproducibility**:
  - State plainly which syscall/ioctl/device node triggers the defect, required
    privilege or SELinux domain (`untrusted_app` vs. `shell` vs. `root` /
    `CAP_SYS_ADMIN`), any required GKI `.ko` module (e.g., `incrementalfs.ko`),
    and observed reproducibility rate (`5/5` deterministic vs. racy `~2/10`).

## Public Android Issue Tracker Report (`<issue-dir>/issue-report.md`)

Use this skeleton for non-security Android kernel reports on
`https://issuetracker.google.com` (the steps below use bullets to follow
workspace doc rules; either bulleted or ordered steps work when pasting into
Buganizer):

````markdown
---
Title: [kernel][<subsys>] <Failure class, e.g., KASAN: slab-out-of-bounds / WARNING> in <faulting symbol>
Component: Android Public Tracker > Platform > Kernel
---

When fuzzing the Android Common Kernel with syzkaller, an issue was discovered
and reproduced on clean `android-mainline` (`kernel/common` commit `<sha12>`).

Host environment: Linux (`x86_64`)

Target environment: QEMU (`server_x86_64_dist`, clean unmodified `common/`)

Steps to reproduce:

- Build clean `android-mainline` with Kleaf (no modifications to `common/`):

```bash
cd "$ANDROID_KERNEL_ROOT"
tools/bazel run --config=stamp --lto=none --notrim \
  //common-modules/virtual-device:server_x86_64_dist
```

- Save the minimal standalone C reproducer to `repro.c` and compile statically:

```c
/* Minimal standalone C reproducer */
```

```bash
gcc -O2 -pthread -static repro.c -o repro.out
```

- Boot the freshly built `out/server_x86_64/dist/bzImage` under QEMU with
  `net.ifnames=0 8250.nr_uarts=4 console=ttyS0` (or via `./bin/kia android
  qemu`), load any required GKI module (for example `insmod incrementalfs.ko`),
  and run `./repro.out`.

Expected results: The syscall returns an error (`-EINVAL` / `-EPERM` / ...) or
exits cleanly without triggering a kernel warning, KASAN splat, or panic.

What happened instead: <concise concrete failure, e.g., kernel triggers
`WARNING` / `KASAN` at `<tree-relative-path>:<line>`>.

Regression check:

<Verified via `git log` / `git blame`: either `Yes. Introduced by commit
<sha12> ("<subject>").` or `No. Reproduces since <earliest verified point>.`>

Logs and artifacts:

The full kernel console log, Kleaf build config, and standalone reproducer are
available on [Google Drive](TODO-google-drive-folder-url). To keep the report
concise, only the trimmed symbolized stack trace is shown below:

```text
<trimmed, clean non-`-dirty`, ANSI-free symbolized crash dump with
 proc/self/cwd/common/ prefixes removed>
```

Additional information:
````

## Optional Root-Cause Analysis and Private Android VRP Reports

Leave `Additional information:` blank on initial public filings unless the
reporter explicitly asks to include root-cause analysis or a verified diff.
Load [references/rca-and-security-guide.md](./references/rca-and-security-guide.md)
for:

- Symptom -> cause -> impact root-cause prose rules (describing how the current
  kernel runs directly, ≤5 wrapped lines per paragraph at 72–75 columns) and
  verified-diff conventions.
- Private **Google Bug Hunters Android VRP** filing rules, SELinux reachability
  framing, direct non-archive PoC attachment discipline, and the
  `<issue-dir>/security-report.md` skeleton template.

## Filing and Hand-Off to `android-patch`

- **Public Android Issue Tracker (`https://issuetracker.google.com`)**:
  - Paste `Title:` and `Component:` from the top block, and paste the
    Description below `---`.
  - If sharing logs/reproducers via Google Drive, verify the folder is shared
    with **"Anyone with the link" (Viewer)**.
  - Record the assigned numeric Buganizer ID `<bug-id>` (`b/<bug-id>`) so
    `android-patch` can populate `Bug: <bug-id>` in the AOSP Gerrit commit
    message.
- **Security Vulnerabilities (`https://bughunters.google.com/report/vrp`)**:
  - Follow [references/rca-and-security-guide.md](./references/rca-and-security-guide.md),
    submit privately under Android VRP, attach minimized PoC files directly
    (never inside `.zip`/`.tar`), and wait for Android Security Team triage and
    embargo guidance before pushing any public Gerrit CL or LKML post.

## Audit Checklist

- Security sensitivity was triaged first: unprivileged memory corruption, LPE,
  or kernel info leaks were routed privately to Google Bug Hunters Android VRP
  (`security-report.md`), never to a public Buganizer issue, LKML, or Gerrit.
- Upstream-First ownership was checked via `git log` / `git blame` in
  `common/`: non-security upstream Linux bugs were routed to
  `linux-bug-report`, vendor driver bugs to their vendor repo, and only
  Android-exclusive / `ANDROID:` defects to Android Issue Tracker.
- Fuzzing-harness and local-fragment boundaries were verified: reproduction ran
  on unmodified `common/` (`git status --porcelain` empty, no `-dirty` version
  suffix) using clean Kleaf build flags (`-profile server` or `-profile gki`),
  with any required `--kasan_generic`, `--kcsan`, or `.ko` modules stated.
- Latest upstream `android-mainline` was fetched into
  `.workdir/worktrees/android-mainline` and checked to confirm the bug is still
  unfixed (or the fixing commit was cited and reporting stopped).
- Crash logs were symbolized via `kia android symbolize` against matching
  unstripped `vmlinux`, stripped of `proc/self/cwd/common/` Kleaf sandbox
  prefixes, ANSI escapes, `\r`, and host paths, and spot-checked against
  `common/` source.
- Regression status was verified with `git log` / `git blame`, Google Drive
  link sharing (if used) is Viewer-accessible, and no Buganizer IDs, Gerrit
  `Change-Id`s, SHAs, or URLs were invented.
