---
name: android-patch
description: >-
  Diagnose, patch, Kleaf-build, checkpatch/KMI-audit, test in QEMU,
  Cuttlefish/ADB, or syz-crush, write upstream AOSP Gerrit commit messages for,
  and export Android Common Kernel (ACK / GKI) patch files
  (`vN-0001-<subject>.patch`). Use when fixing an Android kernel bug (syzkaller
  reports, KASAN/KCSAN/UBSAN splats, lockdep warnings, hangs, UAFs, NULL
  dereferences, races, Rust `rust/kernel/` panics, or `ANDROID:` regressions),
  enforcing AOSP's Upstream-First policy (routing Linux core bugs to
  `linux-patch` first and backporting with `UPSTREAM:`/`FROMGIT:`/`BACKPORT:`),
  verifying Android-exclusive fixes on clean unmodified `android-mainline`
  (`common/`), validating with `kia android build` (default zero-mod `server`
  profile), `kia android qemu` + `kia android exec` (SSH or ADB), or `kia
  android crush`, checking `common/scripts/checkpatch.pl --strict` and GKI KMI
  stability on frozen release branches, and preparing AOSP Gerrit CLs
  (`ANDROID: <subsys>: ...`, `Bug:`, `Fixes:`, `Test:`, `Change-Id:`,
  `Signed-off-by:`) for `git push aosp HEAD:refs/for/android-mainline`.
---

# Android Kernel Patch

## Overview

Companion to `android-bug-report` (whose Buganizer ID populates `Bug: <id>`, or
private Android VRP disclosure for security vulnerabilities) and `linux-patch`
(for upstream Linux defects routed under AOSP's Upstream-First policy).  Use
this skill to carry an Android Common Kernel (`kernel/common`) bug all the way
from crash signal to a build-tested, reproduction-verified,
`checkpatch.pl --strict`-checked patch file saved inside the target issue's
working directory (`<issue-dir>/vN-0001-<subject>.patch`, typically
`.workdir/issues/android/analysis/<hash>/`) and ready for AOSP Gerrit review.

Consult these bundled resources as part of the workflow:

- [commit-message-guide.md](./references/commit-message-guide.md): Detailed
  rules for AOSP ACK commit messages (`ANDROID:` / `UPSTREAM:` / `FROMGIT:` /
  `FROMLIST:` / `BACKPORT:` prefixes, current-behavior-first plain prose, ≤5
  lines per paragraph at ≤75 columns, `Fixes:` verification, `Bug:`, `Test:`,
  `Change-Id:`, `Signed-off-by:`, `checkpatch.pl` edge cases, and a worked
  example).
- [verify_kernel_fix.sh](./scripts/verify_kernel_fix.sh): Single-command helper
  that optionally runs `common/scripts/checkpatch.pl --strict`, builds the
  Android kernel via `./bin/kia android build`, and verifies the fix via QEMU +
  reproducer (`./bin/kia android qemu` + `./bin/kia android exec`, with
  optional `-module *.ko` or `-adb`) or multi-VM `./bin/kia android crush`.

## Workflow

### Preserve the Bug Signal and Confirm Root Cause

- Identify the crash title, report class, faulting subsystem, symbolized stack
  trace (cleaned of Kleaf `proc/self/cwd/common/` prefixes via
  `./bin/kia android symbolize`), reproducer (`repro.c` / `repro.syz`), and
  Kleaf build configuration (`profile`, `arch`, `--kasan_generic`, `.ko`
  modules) before editing `common/` source.
- Treat syzkaller titles and stack traces as a *signal*, not proof of root
  cause.  Read the exact crashing file(s) in `$ANDROID_SRC/common` (C or Rust
  under `rust/kernel/`) and pinpoint the line that produces or misuses the
  invalid or racy state.
- Treat everything coming from userspace, ioctls (Binder, DMA-BUF, `incfs`,
  `wrapfd`, `zram`), or crafted filesystem images (`f2fs`, `erofs`, `fuse`) as
  attacker-controlled: identify the unvalidated field, its legal and attacker
  ranges, and the consumer that misuses it.
- Match existing validation, locking (`lockdep`, RCU), reference-counting,
  memory-allocation (`GFP_KERNEL` vs. `GFP_ATOMIC`), and Rust kernel safety
  patterns in the touched subsystem before introducing new code.

### Enforce Upstream-First, Security Embargo, and Latest `android-mainline` Gates

Run four Android kernel gates before writing or exporting any patch:

- **Security embargo gate (check first)**: If the bug is an unpatched security
  vulnerability (unprivileged `untrusted_app` / `shell` memory corruption,
  LPE, SELinux bypass, or info leak), **do not** push exploit details or a
  public Gerrit CL before coordinating privately via **Google Bug Hunters
  Android VRP** (`https://bughunters.google.com/report/vrp`).
- **Upstream-First ownership gate**: Inspect `git -C "$ANDROID_SRC/common" log
  -n 20 -- <faulting-files>` and `git blame`:
  - **Upstream Linux code** (not introduced by an `ANDROID:` commit): AOSP
    requires non-security fixes in upstream Linux subsystems to land upstream
    first.  Fix and verify on `.workdir/kernel/linux` via `linux-patch` first;
    once merged or posted upstream, cherry-pick/backport to ACK with the
    matching `UPSTREAM:`, `FROMGIT:`, `FROMLIST:`, or `BACKPORT:` subject
    prefix and upstream commit/`Link:` provenance.
  - **Android-exclusive / `ANDROID:` code**: Base the fix directly on
    `android-mainline` (`$ANDROID_SRC/common`) using the `ANDROID: <subsys>:`
    subject prefix.
- **Google CLA and Gerrit auth**: Upstream AOSP Gerrit contributions
  (`https://android-review.googlesource.com/q/project:kernel/common`) require a
  signed Google Contributor License Agreement and a valid `Change-Id:` footer.
- **Verify unfixed on latest `android-mainline` first**: Fetch latest upstream
  `android-mainline` into an isolated detached worktree under
  `.workdir/worktrees/android-mainline`:

```bash
ANDROID_SRC="${ANDROID_SRC:-.workdir/kernel/android}"
COMMON_DIR="$ANDROID_SRC/common"
MAIN_REF="refs/remotes/upstream-aosp/android-mainline"
MAIN_TREE="$(pwd)/.workdir/worktrees/android-mainline"

GIT_TERMINAL_PROMPT=0 git -C "$COMMON_DIR" fetch --no-tags \
    https://android.googlesource.com/kernel/common \
    "+refs/heads/android-mainline:${MAIN_REF}"
git -C "$COMMON_DIR" worktree add --detach "$MAIN_TREE" "$MAIN_REF"
git -C "$MAIN_TREE" log --oneline -n 20 -- <faulting-files>
```

  If an upstream commit already closed the root cause on `android-mainline`,
  **stop and do not submit a redundant patch** — cite the fixing commit
  `<sha12> ("subject")` back to the user.  If offline, state plainly which
  local `common/` commit was tested.

### Patch Conservatively and Protect GKI KMI Stability

- Keep the change minimal to close the proven hole; avoid unrelated cleanups,
  renames, or leaving local fuzzing/config edits in `common/BUILD.bazel` or
  `common/bazel/modules_private.bzl` (`common/` should contain only the fix).
- Preserve UAPI/ABI contracts, lock ordering, RCU grace periods, reference
  lifetimes, Rust `SAFETY:` invariants, and error unwind paths.
- **GKI KMI / ABI gate on frozen release branches**:
  - `android-mainline` has **no frozen KMI** — struct and symbol changes are
    allowed freely there.
  - Frozen GKI release branches (`android16-6.12`, `android15-6.6`,
    `android14-6.1`) enforce strict KMI symbol stability.  When backporting a
    fix to a frozen branch, never alter exported struct sizes, member offsets,
    or symbol CRCs; use `ANDROID_KABI_RESERVE` / `ANDROID_KABI_USE` padding
    slots (or `#ifndef __GENKSYMS__` guards where appropriate) and verify with
    Kleaf's ABI check target (`tools/bazel test //common:kernel_aarch64_abi_dist`
    or branch equivalent).

### Build and Validate Every Patch

Build `./bin/kia` (`make kia`) if missing, then build and verify against clean
`$ANDROID_SRC` using Kleaf (default zero-modification `server` profile
targeting `//common-modules/virtual-device:server_<arch>_dist`, escalating to
`-profile gki` or `-kasan generic` / Cuttlefish when required):

```bash
# Clean zero-modification Kleaf build (adds no edits to common/):
./bin/kia android build -sourcedir "$ANDROID_SRC" -profile server

# Single-VM QEMU verification (virtio storage/net + net.ifnames=0 + 8250.nr_uarts=4):
./bin/kia android qemu -sourcedir "$ANDROID_SRC" -log .workdir/repro/kernel.log
./bin/kia android exec -sourcedir "$ANDROID_SRC" [-module incrementalfs.ko] <repro-file>

# Multi-VM statistical verification via kia android crush:
./bin/kia android crush -config .workdir/repro/repro.cfg <repro-log-or-prog>
```

Or run the bundled single-command verification helper:

```bash
# Single-VM QEMU + standalone reproducer verification:
bash .agents/skills/android-patch/scripts/verify_kernel_fix.sh \
    --repro .workdir/issues/android/analysis/<hash>/repro.c

# With KASAN and an on-demand GKI .ko module:
bash .agents/skills/android-patch/scripts/verify_kernel_fix.sh \
    --kasan generic --module incrementalfs.ko \
    --repro .workdir/issues/android/analysis/<hash>/repro.c

# Multi-VM syz-crush verification:
bash .agents/skills/android-patch/scripts/verify_kernel_fix.sh \
    -config .workdir/repro/repro.cfg .workdir/repro/repro.syz
```

Interpret verification strictly:

- If `./bin/kia android build` fails, fix the build error before running any
  VM or device test.
- If reproduction still triggers the original crash or hang, revisit the root
  cause and revise the patch.
- If reproduction triggers a *different* crash, separate it from the original
  bug and report both signals distinctly.
- If validation could not run because the AOSP kernel tree, Debian rootfs
  (`.workdir/image/debian/trixie/`), Cuttlefish/ADB target, or reproducer is
  missing, state that explicitly — never claim a bug is fixed without both a
  clean build and a clean reproduction run.

### Write the AOSP Gerrit Commit Message

Read [commit-message-guide.md](./references/commit-message-guide.md) before
drafting or auditing the commit message.  Write in **plain, everyday English**
describing **how the current kernel runs** (~18–30 body lines, wrapped at ≤75
columns, **every prose paragraph capped at five wrapped lines**):

- **Subject**: `ANDROID: <subsys>: <imperative phrase>` (or `UPSTREAM:` /
  `FROMGIT:` / `FROMLIST:` / `BACKPORT:` for upstream Linux fixes), under 75
  characters, no trailing period, naming the fix rather than the crash title.
- **Current behavior + short verbatim excerpt**: Orient a stranger in plain
  words, quote the exact 1–4 tab-indented source lines relying on the broken
  assumption.
- **How the current code breaks + impact**: Explain directly what untrusted
  input or race violates the assumption and what breaks on a running kernel
  without padding prose with historical `Commit <sha> added ...` backstory.
- **Imperative fix**: State concisely what the patch changes.
- **Trailers** (one trailer per line, blank line above):
  - `Bug: <buganizer-id>` (from `android-bug-report`; use explicit
    `Bug: TODO-buganizer-id` if not filed yet — never invent an ID).
  - `Fixes: <sha12> ("exact subject")` (verified at `<sha>^` in `common/`).
  - `Test: <exact commands and observed clean verification outcome>`.
  - `Change-Id: I<40-hex>` (required by AOSP Gerrit; preserve across revisions).
  - `Assisted-by: <Tool>:<model>` (disclosing assisting tool and model).
  - `Signed-off-by: Name <email>` (matching human author's git identity and CLA).

### Run `checkpatch.pl`, Export `vN-0001-<subject>.patch`, and Push to Gerrit

Commit the verified fix on a topic branch inside `$ANDROID_SRC/common` and
export into `<issue-dir>` (such as `.workdir/issues/android/analysis/<hash>/`):

```bash
ISSUE_DIR="$(realpath <issue-dir>)"
COMMON_DIR="${ANDROID_SRC:-.workdir/kernel/android}/common"
BASE_SHA="$(git -C "$COMMON_DIR" rev-parse HEAD)"
git -C "$COMMON_DIR" checkout -B fix/<topic>
git -C "$COMMON_DIR" commit -F commit.txt -- <files>

# Export v1-0001-<subject>.patch (keep prior v1, v2, ... revisions intact):
PATCH_TMP="$(git -C "$COMMON_DIR" format-patch --base="$BASE_SHA" -o "$ISSUE_DIR" -1)"
PATCH_FILE="$ISSUE_DIR/v1-$(basename "$PATCH_TMP")"
mv "$PATCH_TMP" "$PATCH_FILE"

# Run checkpatch.pl from inside common/ so Fixes: SHA resolution works:
(cd "$COMMON_DIR" && ./scripts/checkpatch.pl --strict "$PATCH_FILE")
```

- For Rust changes under `rust/kernel/`, also verify formatting (`rustfmt
  --check`) and clean Kleaf compilation of the affected Rust target.
- When `checkpatch.pl` flags `Assisted-by:` or `Change-Id:` as unknown tags on
  a tree whose `@signature_tags` omits them, re-run with `--ignore
  BAD_SIGN_OFF,GERRIT_CHANGE_ID` to confirm zero other errors, warnings, or
  checks, and note that plainly at hand-off.
- When uploading to AOSP Gerrit after user approval, push to the target branch
  review ref (`git -C "$COMMON_DIR" push aosp HEAD:refs/for/android-mainline`)
  and keep the same `Change-Id:` on any follow-up patchsets.

## Patch Delivery Checklist

- Security embargo and Upstream-First ownership were checked first (Linux core
  bugs routed via `linux-patch`; vulnerabilities kept private under Android
  VRP).
- Latest upstream `android-mainline` was fetched into
  `.workdir/worktrees/android-mainline` and confirmed still unfixed; `common/`
  contains only the minimal fix with zero leftover fuzzing/config edits.
- KMI / ABI impact was assessed (and Kleaf ABI checks verified if targeting a
  frozen GKI release branch).
- `./bin/kia android build` succeeded after the final code edit, and
  `./bin/kia android qemu` + `./bin/kia android exec` (or `./bin/kia android
  crush` / ADB) verified the reproducer no longer triggers the crash.
- Commit message follows [commit-message-guide.md](./references/commit-message-guide.md)
  (`ANDROID:` / `UPSTREAM:` prefix, direct current-behavior prose, ≤5-line
  paragraphs at ≤75 columns, verified `Fixes:`, `Bug:`, `Test:`, `Change-Id:`,
  `Signed-off-by:`), and `<issue-dir>/vN-0001-<subject>.patch` passed
  `common/scripts/checkpatch.pl --strict`.
- Hand-off states the verdict in the first line, `common/` base branch/SHA,
  files changed, plain-language root cause, exact `kia android build` /
  `checkpatch.pl` / reproducer status (with duration), remaining placeholders,
  and anything left unverified.
