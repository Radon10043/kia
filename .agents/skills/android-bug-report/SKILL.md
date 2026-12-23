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
  zero-mod `server` profile with `--kasan_generic` and `--config=stamp`),
  `kia android qemu` / `kia android exec` (SSH or ADB/Cuttlefish), and
  `kia android symbolize` (stripping `proc/self/cwd/common/` Kleaf paths and
  resolving GKI `.ko` modules), and writing concise numbered reproduction steps,
  trimmed symbolized stack traces, symptom-to-cause-to-impact root-cause
  analysis, and a verified possible patch so the resulting Buganizer ID can
  populate `Bug: <id>` in android-patch.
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
- The **public bug report** gives an Android kernel triager direct,
  copy-pasteable reproduction commands on clean `android-mainline`, the exact
  `common` commit, a clean symbolized stack trace, a concise
  symptom-to-cause-to-impact root-cause analysis, and a verified possible patch
  (omitting RCA/patch only when the user specifically wants a repro-only
  filing).

Save local drafts directly inside the target issue's working directory (for
example, `.workdir/issues/android/analysis/<hash>/`, without overwriting
`report`) unless the user specifies another path:

- **Public Android Issue Tracker report (default)**:
  `<issue-dir>/issue-report.md` — clean Markdown with a top `Title` /
  `Component` / `Template` / `Type` form-field block, a short opening paragraph
  naming `android-mainline`, the `kernel/common` commit, and Android-exclusive
  ownership, numbered copy-pasteable `Steps to reproduce:` (clean Kleaf
  `tools/bazel run`, inline standalone `repro.c`, QEMU + SSH module `insmod` +
  compile/run), Google Drive link + trimmed clean non-`-dirty` symbolized stack
  trace, `Root cause analysis:`, and `Possible patch:`.
- **Root-cause prose rules & private Android VRP security report**: Load
  [references/rca-and-security-guide.md](./references/rca-and-security-guide.md)
  when writing the `Root cause analysis:` / `Possible patch:` sections of
  `issue-report.md` or when triage classifies the bug as a private security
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
    <name>.ko`.  `kia android build` enables `-stamp` (`--config=stamp`) and
    `-kasan generic` (`--kasan_generic`) by default so Kleaf embeds the exact
    git SCM version instead of `-maybe-dirty` and archives matching unstripped
    `*.ko` modules into `<dist>/modules/` (pass `-kasan none` when verifying
    without KASAN).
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
# Clean zero-modification server-profile Kleaf build (defaults to --config=stamp
# and --kasan_generic, and archives matching *.ko into out/server_x86_64/dist/modules/):
./bin/kia android build -sourcedir "$ANDROID_SRC"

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

- **Form header block (`Title`, `Component`, `Template`, `Type`)**:
  - Place a concise `---` block at the top of `issue-report.md` with `Title:`,
    `Component: Android Public Tracker > Treble > GKI` (component ID `1124381`),
    `Template: GKI FEATURE/FIX REQUEST` (not `RESPIN REQUEST`, which is only
    for frozen-branch respins), and `Type: Bug` ready to paste into
    `https://issuetracker.google.com/issues/new?component=1124381` (the
    Description body starts below `---`).
  - Public external accounts on `Android Public Tracker` do not have editable
    `Priority` or `Severity` controls even though the `GKI FEATURE/FIX REQUEST`
    boilerplate mentions them; do **not** self-assign `Priority` or `Severity`
    in the description prose — let triagers set them from the concrete crash
    impact and privilege boundary stated in the report.
  - Use a clear `[kernel][<subsys>] <failure class> in <symbol>` title — for
    example `[kernel][incfs] KASAN: slab-out-of-bounds Read in ...` or
    `[kernel][wrapfd] WARNING in ...` — with no host paths leaked.
- **Repository revision and Upstream-First ownership**:
  - Record the exact ACK branch (`android-mainline`, or active GKI release
    branch if applicable) and `common` short commit (`git -C "$COMMON_DIR"
    rev-parse --short=12 HEAD`), confirming `git -C "$COMMON_DIR" status
    --porcelain` is empty.
  - State plainly in the opening paragraph that the affected subsystem is
    Android-exclusive (or introduced by an `ANDROID:` commit).
  - Do **not** add boilerplate `Host environment:`, `Target environment:`,
    `Expected results:`, `What happened instead:`, or `Regression check:`
    sections to `issue-report.md` unless specifically requested — keep the
    prose concise and direct (`git log` / `git blame` regression checks still
    populate `Fixes:` in `android-patch`).
- **Clean, portable reproduction commands (no host-specific paths)**:
  - Keep `1. Build GKI with Kleaf` to the minimal standard `tools/bazel run`
    command under `cd $WORKDIR/kernel/android`.  **Strip host-only build
    details**: do not include `--output_user_root=.../.bazel_cache`, and do not
    include `llvm-objcopy --decompress-debug-sections ... vmlinux.uncompressed`
    (which pins a host `clang-rXXXXXX` path and is only needed for local
    symbolization, not reproduction).
  - Write `3. Reproduce the issue` as directly copy-pasteable `qemu-system-*`
    and `ssh` shell commands using `$WORKDIR` rather than `kia` wrapper calls
    so any upstream engineer can run them verbatim.
  - Whenever a loadable GKI `.ko` module is needed, **upload and `insmod` it in
    the same step** (`cat > /tmp/<mod>.ko && chmod 0644 /tmp/<mod>.ko && insmod
    /tmp/<mod>.ko`) and point the input redirection at Kleaf's portable symlink
    path `$WORKDIR/kernel/android/bazel-bin/common-modules/virtual-device/server_<arch>/<mod>.ko`
    — **never** hardcode a host-specific `.bazel_cache/<md5>/execroot/_main/bazel-out/...`
    path, and do not reference `kia`-only `dist/modules/` paths in raw
    `tools/bazel` instructions.
  - Because the exact `tools/bazel run ...` command in Step 1 fully determines
    the Kconfig, uploading `.config` to Google Drive is optional (uploading the
    console log and reproducers is sufficient).
  - **Byte-for-byte reproducer parity**: The standalone reproducer embedded in
    Step 2 (`repro.c`, or `repro.syz` when a syzkaller program is used) **must
    be byte-for-byte identical** to `<issue-dir>/repro.c` (or
    `<issue-dir>/repro.syz`).  Keep `<issue-dir>/repro.c` / `repro.syz` clean
    and concise (no internal `.workdir/...` paths or local `kia` tool comments)
    so the exact same file can be pasted verbatim into `issue-report.md` and
    uploaded directly to Google Drive.
- **Symbolized crash excerpt and Kleaf log cleaning**:
  - Symbolize `kernel.log` against the matching unstripped `vmlinux` (or
    `vmlinux.uncompressed` generated by `kia android build` when DWARF sections
    use ZSTD compression); `kia android symbolize` automatically stages
    `<dist>/modules/*.ko` alongside `vmlinux` and handles root `syz-symbolize`
    sandboxing so both core kernel and `[<module>]` frames resolve to exact
    `file:line`:

```bash
# Symbolize via syz-symbolize (auto-stages vmlinux + *.ko) and strip Kleaf
# proc/self/cwd/common/ prefixes:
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
    `-dirty` or `-maybe-dirty` suffix** matching the reported `common` commit,
    that both core and loadable `[<module>]` frames show `file:line`
    annotations, and that all `proc/self/cwd/common/` Bazel sandbox prefixes,
    ANSI escapes, `\r` bytes, and host filesystem paths have been stripped.
  - Trim noisy early boot / unrelated-task chatter while retaining the exact
    banner (`BUG:`, `KASAN:`, `UBSAN:`, `WARNING:`, `Kernel panic`,
    `rust_panic`), causal call trace, and relevant lock/slab state, spot-checked
    against `$COMMON_DIR`.
  - **Trim trailing `syz-symbolize` artifacts**: inspect the end of the
    symbolized trace and strip any duplicate trailing `RIP:` / register dump
    after `---[ end trace ... ]---` as well as any `Code disassembly (best
    guess):` block (when a log contains an earlier `WARNING:` followed by an
    `Oops`, `syz-symbolize` can attach a disassembly decoded from the earlier
    `WARNING` under the later `Oops`).  End the code block cleanly at
    `---[ end trace ... ]---`.

## Public Android Issue Tracker Report (`<issue-dir>/issue-report.md`)

Use this skeleton for non-security Android kernel reports on
`https://issuetracker.google.com`.  Keep the opening phrasing (`our modified
syzkaller`), concise numbered steps, and directly copy-pasteable `tools/bazel`,
`qemu-system-*`, and `ssh` commands.  Include `Root cause analysis:` and
`Possible patch:` by default (omit them only when the reporter explicitly asks
for a repro-only report):

````markdown
---
Title: [kernel][<subsys>] <Failure class, e.g., WARNING / KASAN: ...> in <faulting symbol>
Component: Android Public Tracker > Treble > GKI
Template: GKI FEATURE/FIX REQUEST
Type: Bug
---

When fuzzing the Android Common Kernel with our modified syzkaller, an issue was discovered in the <subsys> subsystem. The issue is reproduced on recent version (android-mainline, kernel/common commit <sha12>), and <subsys> subsystem is Android-exclusive.

Steps to reproduce:

1. Build GKI with Kleaf

```bash
cd $WORKDIR/kernel/android
tools/bazel run \
	--config=local \
	--config=stamp \
	--lto=none \
	--notrim \
	--kasan_generic //common-modules/virtual-device:server_x86_64_dist \
	-- --destdir=$WORKDIR/kernel/android/out/server_x86_64/dist
```

2. Save the C reproducer to repro.c

```c
/* Minimal standalone C reproducer */
```

3. Reproduce the issue

Startup the qemu vm with GKI:
```bash
qemu-system-x86_64 \
	-m 2048 \
	-smp 2,sockets=2,cores=1,threads=1 \
	-display none \
	-serial stdio \
	-no-reboot \
	-device virtio-rng-pci \
	-enable-kvm \
	-cpu host,migratable=off \
	-device virtio-net-pci,netdev=net0 \
	-netdev user,id=net0,restrict=on,hostfwd=tcp:127.0.0.1:26376-:22 \
	-drive file=$WORKDIR/image/debian/trixie/trixie.img,format=raw,if=none,id=hd0 \
	-device virtio-blk-pci,drive=hd0 \
	-snapshot \
	-kernel $WORKDIR/kernel/android/out/server_x86_64/dist/bzImage \
	-append 'root=/dev/vda net.ifnames=0 8250.nr_uarts=4 console=ttyS0 ftrace_dump_on_oops'
```

Load the <subsys> module (omit this block if the subsystem is built-in):
```bash
ssh \
	-i $WORKDIR/image/debian/trixie/trixie.id_rsa \
	-p 26376 \
	-o StrictHostKeyChecking=no \
	-o UserKnownHostsFile=/dev/null \
	root@127.0.0.1 'cat > /tmp/<module>.ko && chmod 0644 /tmp/<module>.ko && insmod /tmp/<module>.ko' < $WORKDIR/kernel/android/bazel-bin/common-modules/virtual-device/server_x86_64/<module>.ko
```

Send the reproducer to the vm, compile and run it:
```bash
ssh \
	-i $WORKDIR/image/debian/trixie/trixie.id_rsa \
	-p 26376 \
	-o StrictHostKeyChecking=no \
	-o UserKnownHostsFile=/dev/null \
	root@127.0.0.1 'cat > /tmp/repro.c && chmod 0644 /tmp/repro.c' < repro.c
ssh \
	-i $WORKDIR/image/debian/trixie/trixie.id_rsa \
	-p 26376 \
	-o StrictHostKeyChecking=no \
	-o UserKnownHostsFile=/dev/null \
	root@127.0.0.1 'cd /tmp && gcc repro.c -O2 -pthread -static -o repro.out && chmod +x ./repro.out && ./repro.out'
```

After executing the reproducer, the kernel should report "<concrete crash banner(s)>".

The kernel console log and reproducers are available on [Google Drive](TODO-google-drive-folder-url). The symbolized stack trace is also shown below to help with analysis:

```
<trimmed, clean non-`-dirty`, ANSI-free symbolized crash dump with
 proc/self/cwd/common/ prefixes removed and trailing duplicate RIP /
 mismatched `Code disassembly (best guess):` blocks removed>
```

Root cause analysis:

<Symptom -> cause -> impact prose following references/rca-and-security-guide.md:
 describe how the current kernel runs directly, <=5 wrapped lines per paragraph.>

Possible patch:

```diff
<tab-preserved minimal git diff verified via `git apply --check` and
 `android-patch` build + repro validation; omit if no verified fix yet>
```
````

## Root-Cause Analysis, Possible Patch, and Private Android VRP Reports

By default, include `Root cause analysis:` and (when a narrow fix has been
verified) `Possible patch:` at the end of `issue-report.md` (omit them only
when the reporter explicitly asks for a repro-only report).  Load
[references/rca-and-security-guide.md](./references/rca-and-security-guide.md)
for:

- Symptom -> cause -> impact root-cause prose rules (describing how the current
  kernel runs directly, ≤5 wrapped lines per paragraph at 72–75 columns) and
  verified-diff conventions.
- Private **Google Bug Hunters Android VRP** filing rules, SELinux reachability
  framing, direct non-archive PoC attachment discipline, and the
  `<issue-dir>/security-report.md` skeleton template.

## Filing and Hand-Off to `android-patch`

- **Public Android Issue Tracker (`https://issuetracker.google.com/issues/new?component=1124381`)**:
  - Confirm `Component:` is `Android Public Tracker > Treble > GKI` (component
    ID `1124381`), select template `GKI FEATURE/FIX REQUEST` (not `RESPIN
    REQUEST`), set `Type:` to `Bug`, paste `Title:`, replace the boilerplate
    template prompt in Description with the body below `---`, and fill any
    inapplicable required custom fields (e.g., device/OEM/partner fields) with
    `NA`.  Do not write manual `Priority` / `Severity` lines into the body when
    those dropdowns are hidden for public accounts.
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
  unstripped `vmlinux` and `.ko` modules, stripped of `proc/self/cwd/common/`
  Kleaf sandbox prefixes, ANSI escapes, `\r`, host paths, and any trailing
  duplicate `RIP:` / mismatched `Code disassembly (best guess):` tail, and
  spot-checked against `common/` source.
- Reproduction commands are clean and portable: standard `tools/bazel run`
  without `--output_user_root=.../.bazel_cache` or unused `llvm-objcopy`
  steps, copy-pasteable `qemu-system-*` and `ssh` commands, and portable
  `bazel-bin/common-modules/virtual-device/server_<arch>/<mod>.ko` module paths
  paired with `insmod` (never host-specific `.bazel_cache/<hash>/...` paths).
- Byte-for-byte reproducer parity: the code block in Step 2 matches
  `<issue-dir>/repro.c` (or `<issue-dir>/repro.syz`) with an empty `diff`,
  and neither contains local `.workdir/...` paths or `kia` tool references.
- `Root cause analysis:` and verified `Possible patch:` sections are included
  by default (or omitted only if the user requested a repro-only report),
  Google Drive link sharing (if used) is Viewer-accessible, and no Buganizer
  IDs, Gerrit `Change-Id`s, SHAs, or URLs were invented.
