---
name: fuchsia-bug-report
description: >-
  Draft, structure, or audit a Fuchsia bug report for Fuchsia Issue Tracker
  (issues.fuchsia.dev / Buganizer, Fuchsia Default form) or a private security
  vulnerability report for Google Bug Hunters VRP before submitting a Gerrit
  CL — checking security sensitivity, fuzzing-harness vs. clean upstream
  boundaries, component routing (`Fuchsia` / `Zircon > Kernel` via
  METADATA.textproto and OWNERS, never `Fuchsia > Security > Fuzzing` for
  kernel bugs), and duplicate issues first, verifying the bug is still unfixed
  on upstream fuchsia.googlesource.com/fuchsia main in an isolated worktree,
  cross-compiling standalone C reproducers (`-ffuchsia-api-level=4293918720`)
  with non-destructive ZBI injection, verifying repo-qualified commit SHAs and
  git-log regression history, symbolizing clean non-`-dirty` logs via
  `kia fuchsia symbolize` (`FUCHSIA_ANALYTICS_DISABLED=1`), and optionally
  writing symptom-to-cause-to-impact root-cause analysis so the resulting
  Buganizer ID can populate `Fixed: <issue-id>` in fuchsia-patch.
---

# Fuchsia Bug Report

## Overview

Companion to `fuchsia-patch` (diagnosis, minimal Zircon C++/Rust or Starnix
fix, upstream `main` verification, `kia` / `fx` build, `fx format-code`, `fx
lint`, `fx core-tests` / QEMU / `syz-crush` validation, Gerrit commit message
crafting, and `.patch` export).  Use this skill to organize verified evidence
and draft or audit a Fuchsia Issue Tracker (Buganizer) report *before*
uploading a Gerrit CL, so that its numeric Buganizer ID
(`https://issues.fuchsia.dev/issues/<issue-id>`, shorthand
`https://fxbug.dev/<issue-id>`) can populate `Fixed: <issue-id>` (or
`Bug: <issue-id>`) in `fuchsia-patch` — or, for security vulnerabilities, so
the Fuchsia Security Team coordinates a private fix via Google Bug Hunters.

The bug report and the Gerrit commit message serve two different readers:

- The **Gerrit commit message** (handled by `fuchsia-patch`) proves the
  analysis was **measured** — exact struct fields, lock annotations, handle
  rights, offsets, and short verbatim code excerpts.
- The **initial public bug report** gives a Fuchsia triager or kernel engineer
  clean, copy-pasteable reproduction steps on upstream `main`, exact
  repo-qualified commit versions, regression history, and a clean symbolized
  stack trace without drowning them in speculative or unrequested prose.

Save local drafts directly inside the target issue's working directory (for
example, `.workdir/issues/fuchsia/analysis/<hash>/`, without overwriting
`report`) unless the user specifies another path:

- **Public Fuchsia Issue Tracker report (default)**:
  `<issue-dir>/issue-report.md` — clean Markdown with a top `Title` /
  `Component` form-field block followed by Fuchsia's live **`Fuchsia Default`**
  form body (opening version sentence, `Host environment`, `Target device`,
  self-contained `Steps to reproduce` with inline `repro.c`, `clang`
  cross-compile, non-destructive `zbi` injection, `qemu-system-x86_64`, and
  `ssh`, concise `Expected results`, `What happened instead`, `jiri status`,
  `fx` usage, `fx status`, repo-qualified regression commit check, Google Drive
  link + clean non-`-dirty` symbolized stack trace, and blank `Any additional
  useful information to consider:` by default).
- **Optional root-cause analysis or private security report**: Load
  [references/rca-and-security-guide.md](./references/rca-and-security-guide.md)
  only when the reporter explicitly asks to add root-cause analysis / a
  verified diff or when triage classifies the bug as a private security
  vulnerability (`<issue-dir>/security-report.md`).

## Triage Policy, Component Routing, and Channel Before Drafting

Check four Fuchsia community gates before preparing any upstream report:

- **Security sensitivity gate (check first)**: If the bug is a security
  vulnerability — such as unprivileged Zircon kernel memory corruption (KASAN
  READ/WRITE/overlap, heap/slab use-after-free, out-of-bounds access, physical
  page double-free), capability or handle-right bypass (`ZX_RIGHT_*`), Starnix
  or component sandbox escape, arbitrary kernel memory disclosure, or a
  remotely triggerable network/driver crash — **do not** file a public
  `issues.fuchsia.dev` bug or upload exploit details to public Gerrit.  Route
  it privately through the **Google Bug Hunters reporting form**
  (`https://bughunters.google.com/report/vrp`, Fuchsia target `189296641`) or
  Buganizer **`Fuchsia > Security > Vulns`**, following
  [references/rca-and-security-guide.md](./references/rca-and-security-guide.md).
- **Fuzzing-harness versus clean upstream boundary gate**: Local fuzzing trees
  (such as `releases/f27..f30` or instrumented `mainline` checkouts) often
  layer non-upstream changes onto Fuchsia — including custom
  `//src/testing/fuzzing/syzkaller` patches, local `sancov` / `kasan-sancov`
  kernel coverage hooks (`zircon/kernel/lib/instrumentation/sancov*`, custom
  thread-lifecycle oracles), `syz-executor` ZBI overrides, or aggressive debug
  kernel command lines (`kernel.pmm.alloc-random-should-wait=true`,
  `kernel.compression.random-debug-compress=true`).  Confirm the defect exists
  in clean upstream Fuchsia code:
  - **Never report crashes inside fuzz-only code** (`syz-executor`, local
    `sancov` hooks, or local fuzzing patches).
  - Distinguish build tiers clearly: mainline Zircon builds `lk_debug_level_2`
    (`eng`, `DEBUG_ASSERT` active) versus `lk_debug_level_0` (`user` /
    `userdebug`), and optional GN flags such as `--variant=kasan`,
    `enable_lock_dep=true`, and `scheduler_extra_invariant_validation=true`.
    If a bug only fires with KASAN, lockdep, `DEBUG_ASSERT`, or a specific
    `kernel.*` cmdline flag (such as `kernel.oom.behavior=jobkill`), state that
    precondition explicitly and verify it on clean upstream source.
- **Component, petal, and `METADATA.textproto` / `OWNERS` routing**: Fuchsia is
  a multi-repo (`jiri`) workspace (`https://fuchsia.googlesource.com/fuchsia`
  plus `integration`, `third_party/*`, and petals).  Identify the exact owning
  subsystem before drafting:
  - Walk upward from the faulting file to inspect the nearest
    `METADATA.textproto` (`trackers.issue_tracker.component_id`) and `OWNERS`:
    - **`//zircon/kernel/`** (both C++ and Rust kernel code, e.g., `vm/`,
      `object/`, `kernel/`, `lib/syscalls/`, `arch/`, `dev/`, `hypervisor/`):
      Buganizer component ID `1478131` (`Zircon > Kernel`).
    - **`//zircon/vdso/`** and **`//zircon/system/`**: Zircon syscall ABI,
      vDSO, core tests, and low-level libraries.
    - **`//src/starnix/`**: Starnix Rust Linux-ABI kernel runner (note that
      plain userspace Rust panics are distinct from `STARNIX KERNEL PANIC`).
    - **`//src/devices/`**, **`//src/storage/`**, **`//src/connectivity/`**,
      **`//src/sys/`**: Userspace drivers, Fxfs/FVM/blobfs storage, Netstack,
      and Component Framework.
    - **`//third_party/`**: Check whether the defect originates in an external
      upstream project before filing against Fuchsia.
  - **Buganizer component selection on `issues.fuchsia.dev`**:
    - For public Zircon kernel bugs, use **`Component: Fuchsia`** (default
      top-level component) — or **`Zircon > Kernel`** (`1478131`) if selectable
      in the form dropdown — paired with a **`[kernel]`** (or
      `[kernel][<subsys>]`) title prefix so triagers route it directly to the
      Zircon kernel team.
    - **Never file kernel bugs under `Fuchsia > Security > Fuzzing`**: that
      component tracks Fuchsia's own fuzzing infrastructure (`//src/sys/fuzzing`,
      libFuzzer, ClusterFuzz), not kernel bugs discovered by fuzzers.
    - Reserve **`Fuchsia > Security > Vulns`** (or Google Bug Hunters VRP)
      strictly for security vulnerabilities.
  - **Search for duplicates first**: Search open and closed issues on
    `https://issues.fuchsia.dev` *and* open/recently merged CLs on
    `https://fuchsia-review.googlesource.com` by faulting function name,
    assertion string, or subsystem tag (`[kernel]`, `[kernel][vm]`,
    `[starnix]`).
- **Human verification and Code of Conduct**: All reports must comply with the
  Fuchsia Code of Conduct (`CODE_OF_CONDUCT.md`) and RFC-0289 responsibility
  principles — every factual claim, source citation, and reproducer in the
  submitted report must be independently verified by the reporter against live
  source and logs.

## Verify Against Upstream `main` First

Confirm the bug still reproduces on the latest upstream
`https://fuchsia.googlesource.com/fuchsia` `main` branch before filing a report
(fuzzing campaigns often run against a pinned `mainline` commit or a release
branch like `releases/f27..f30`).  Never mutate the pinned local checkout;
fetch upstream `main` into an isolated detached worktree under
`.workdir/worktrees/fuchsia-main`:

```bash
FUCHSIA_SRC="${FUCHSIA_SRC:-.workdir/kernel/fuchsia}"
MAIN_REF="refs/remotes/upstream-fuchsia/main"
MAIN_TREE="$(pwd)/.workdir/worktrees/fuchsia-main"

GIT_TERMINAL_PROMPT=0 git -C "$FUCHSIA_SRC" fetch --no-tags \
    https://fuchsia.googlesource.com/fuchsia "+refs/heads/main:${MAIN_REF}"
git -C "$FUCHSIA_SRC" worktree add --detach "$MAIN_TREE" "$MAIN_REF"

# Inspect recent commits touching the faulting file(s):
git -C "$MAIN_TREE" log --oneline -n 20 -- <faulting-files>
```

If `$MAIN_TREE` already exists from a prior check, update it cleanly with
`git -C "$MAIN_TREE" checkout --detach "$MAIN_REF"`.  Note that a full Fuchsia
`fx build` requires matching `jiri`-synced prebuilts and `third_party/`
sub-repositories; if `$MAIN_TREE` cannot build standalone due to petal/prebuilt
skew, check `git log` on `$MAIN_TREE` to verify the vulnerable code is
unchanged on upstream `main`, and build/reproduce on a clean `jiri update`
checkout (or state plainly which exact upstream revision was source-checked
versus runtime-executed).

When building and verifying a clean upstream Fuchsia tree locally with `kia`
(without fuzzing patches or `--variant=kasan-sancov`):

```bash
# Clean upstream core.x64 build and artifact staging (SSH ZBI, fxfs.blk, zircon.elf):
./bin/kia fuchsia build -sourcedir "$MAIN_TREE" -config config/fuchsia/fuchsia.toml -jobs 16

# Boot clean Fuchsia VM under QEMU (-snapshot, serial console logged to kernel.log):
./bin/kia fuchsia qemu -sourcedir "$MAIN_TREE" -log "$ISSUE_DIR/kernel.log" -no-halt-on-panic

# Cross-compile and run a standalone Zircon C/C++ reproducer (or ELF) over SSH:
./bin/kia fuchsia exec -sourcedir "$MAIN_TREE" "$ISSUE_DIR/repro.c"
```

Act strictly on the result:

- **Still reproduces on upstream `main`**: Ground the opening version commits,
  `fx status`, regression check, and symbolized crash excerpt on one consistent
  clean upstream revision (never mix a stack trace from `releases/f30` or a
  fuzz-patched/dirty tree with commits from clean `main`).
- **Already fixed on upstream `main`**: Verify the fixing commit in
  `git -C "$MAIN_TREE" log --oneline <pinned-sha>..HEAD -- <faulting-files>`
  actually closed the root cause rather than shifting timing.  **Stop and do
  not file a duplicate bug report** — cite the fixing commit
  `fuchsia commit <sha12> ("subject")` (and its Gerrit `Change-Id` if present)
  back to the user instead.
- **Cannot fetch (offline or network restriction)**: Never claim upstream
  `main` was verified; state plainly to the user and in the draft which exact
  local `fuchsia` and `integration` commits were tested.

## Buganizer Metadata, Toolchain Rules, and Log Preparation

Populate every factual field directly from live workspace inspection — never
guess commit hashes, `fx status` output, component IDs, or line numbers:

- **Form header block (`Title` and `Component`)**:
  - Place a short `---` metadata block at the top of `issue-report.md` with
    `Title:` and `Component:` so the reporter has exact values ready for the
    Buganizer web form fields (the pasted Description starts below `---`).
  - Use Fuchsia's `[tag]` title convention naming the failure class and
    faulting symbol — for example:
    - `[kernel] KERNEL PANIC in kernel::object::memory_watchdog::MemoryWatchdog::wait_for_mem_change`
    - `[kernel][vm] ASSERT FAILED in VmCowPages::TakePagesLocked on cloned pager VMO`
    - `[starnix] Kernel panic on unchecked offset in mmap handler`
  - Never leak host-specific filesystem paths into the title or crash excerpt.
- **Repository revisions, immutability, and mandatory repo qualifiers**:
  - Record both `fuchsia` (`git -C "$TARGET_TREE" rev-parse --short=12 HEAD`)
    and `integration`
    (`git -C "$TARGET_TREE/integration" rev-parse --short=12 HEAD`) commits in
    the opening sentence.
  - When `jiri status` outputs nothing (`No output.`), every `jiri`-managed
    repository is clean and unmodified; those git SHAs are globally immutable
    content hashes from upstream `fuchsia.googlesource.com` (identical on every
    machine, not machine-local).
  - **Always qualify every commit SHA with its repository name** (for example,
    `fuchsia commit \`a6fc39d0d30\``, `integration commit \`60234d5d214c\``) in
    both the opening sentence and the regression section, because Fuchsia is a
    multi-repo `jiri` workspace where an unqualified hash is ambiguous.
- **Regression check (`git log` / `git blame`)**:
  - Before filling *"If this is a regression, what referenceable point did it
    last work correctly?"*, inspect `git log` / `git blame` on the faulting
    lines (tracing across C++-to-Rust ports when applicable) so genuine
    regressions cite the exact introducing commit with its repo qualifier
    (for example, `Yes. The \`prev != OutOfMemory\` assertion was introduced
    by fuchsia commit \`a6fc39d0d30\`.`) rather than defaulting to `"No"`.
- **Standalone C cross-compile & non-destructive ZBI injection**:
  - For **Zircon syscall bugs**, inline a complete, self-contained C reproducer
    calling `zx_*` syscalls directly, cross-compiled with Fuchsia's prebuilt
    `clang` using **`-ffuchsia-api-level=4293918720`** (`4293918720` ==
    `0xFFF00000`, Fuchsia's special `PLATFORM` API level defined in RFC-0246,
    required when linking standalone binaries directly against in-tree
    `out/x64/gen/zircon/public/sysroot` and `out/x64/x64-shared`).
  - Inject `bin/repro.out` (and `lib/libfdio.so` when using `fdio`) into a
    **new** output ZBI (`zbi -o "$FUCHSIA/out/x64/syzkaller/repro.zbi"
    "$FUCHSIA/out/x64/syzkaller/fuchsia-ssh.zbi" --replace --entry ...`) rather
    than mutating `fuchsia-ssh.zbi` in place or uploading `/tmp/repro.out`
    (stock `core.x64` mounts `/tmp` without `OPEN_RIGHT_EXECUTABLE`, so
    executing `/tmp/repro.out` fails with `ACCESS_DENIED`, whereas `/boot/bin/`
    in bootfs is executable).
  - For **Starnix Linux-ABI bugs**, provide a minimal static Linux C reproducer
    (`gcc -static -pthread -O2 repro.c -o repro`) and exact steps to run it
    inside a Starnix container.
  - **Preserve reporter staging paths and full setup commands**:
    - Keep `$FUCHSIA/out/x64/syzkaller/` as the staging directory when the bug
      was discovered with a modified syzkaller (consistent with the opening
      provenance line).
    - Keep all environment setup and QEMU commands intact — including
      `chmod 0400 "$FUCHSIA/out/x64/syzkaller/fuchsia.priv"` (strictly required
      by OpenSSH; otherwise `ssh -i` rejects the key as unprotected),
      `simg2img` + `truncate -s 2G`, `ln -sfn ... kernel`, `llvm-objcopy
      --decompress-debug-sections`, and standard QEMU lockup-detector flags
      (`kernel.lockup-detector.*=300000`) — unless the reporter asks to trim
      them.
- **Symbolized crash excerpt, `FUCHSIA_ANALYTICS_DISABLED=1`, and clean Build ID**:
  - Symbolize `kernel.log` against the **matching** unstripped Zircon ELF
    (`zircon.elf`, `vmzircon.with-tests`, `vmzircon`, or `physzircon`) or
    `.build-id` directory — never against a mismatched revision.
  - **Important ZSTD DWARF note**: Modern Zircon builds compress DWARF debug
    sections with ZSTD; run `kia fuchsia create-image` (which invokes
    `llvm-objcopy --decompress-debug-sections`) before passing `zircon.elf` to
    Go-based `syz-symbolize`, or use Fuchsia's native `symbolizer` directly:

```bash
# Option A: syz-symbolize (extracts canonical crash title and bt#NN frames):
./bin/kia fuchsia symbolize \
    -sourcedir "$TARGET_TREE" \
    -arch x64 \
    -log "$ISSUE_DIR/kernel.log" \
    -output "$ISSUE_DIR/report"

# Option B: native Fuchsia symbolizer (best for raw {{{reset}}} / {{{bt:...}}}
# markup across Zircon kernel, Rust frames, and Starnix / userspace crashes):
./bin/kia fuchsia symbolize \
    -fuchsia-symbolizer \
    -sourcedir "$TARGET_TREE" \
    -arch x64 \
    -log "$ISSUE_DIR/kernel.log" \
    -output "$ISSUE_DIR/report"
```

  - **`FUCHSIA_ANALYTICS_DISABLED=1` scope**: Optional for `fx` commands, but
    **mandatory** when invoking native `out/x64/host_x64/symbolizer` directly
    in offline or non-analytics environments (without it, `symbolizer` aborts
    with `FATAL: [src/developer/debug/zxdb/common/curl.cc(210)] Check failed:
    instance_.`).  `./bin/kia fuchsia symbolize -fuchsia-symbolizer` sets it
    automatically.
  - **Clean non-`-dirty` Build ID verification**: Before pasting the symbolized
    stack trace, check that `zx_system_get_version_string` matches the clean
    upstream `fuchsia` commit in the opening sentence, carries **no `-dirty`
    suffix**, and matches the clean unpatched `BuildID` (watch out for leftover
    patched builds in `out/x64/syzkaller/`).
  - Trim noisy early boot / PCI / ACPI output while preserving the exact
    `ZIRCON KERNEL PANIC` / `ZIRCON KERNEL OOPS` / `STARNIX KERNEL PANIC`
    header, `ASSERT FAILED at (...)` or `KASAN detected a ...` or `Lock
    validation failed` banner, faulting `RIP`/`FAR`/`CR2` register lines,
    symbolized backtrace frames (`#0` / `bt#00` ..), and `Halted` /
    `{{{reset:end}}}` footer.
  - **Strip ANSI escape sequences** (`\x1b[...m`), stray `\r` bytes, and
    build-host path prefixes (keep clean tree-relative paths such as
    `zircon/kernel/vm/vm_cow_pages.cc:1234` or `src/starnix/kernel/...`).
  - Spot-check every causal frame against `$TARGET_TREE` so file paths and line
    numbers match the exact commit cited in the opening sentence.
- **Trigger, privilege, and reproducibility**:
  - State plainly which Zircon syscall(s), handle rights (`ZX_RIGHT_*`), FIDL
    protocol, or Linux syscall (for Starnix) trigger the bug, whether an
    unprivileged process/component can reach it without special root resources
    (`zx_root_resource` / privileged capabilities), and how reliably it
    reproduces (for example, deterministic `5/5` runs vs. racy `~2/10` runs).
- **Expected results and formatting discipline**:
  - State concisely the expected clean return (`zx_status_t` or normal process
    exit without panicking Zircon), and never invent Buganizer IDs, Gerrit
    `Change-Id`s, commit SHAs, or Google Drive URLs (use explicit `TODO`
    placeholders and flag them at hand-off).

## Public Fuchsia Issue Tracker Report (`<issue-dir>/issue-report.md`)

Use this skeleton matching Fuchsia's live **`Fuchsia Default`** Buganizer form
(note: the steps below use bullets to follow workspace doc rules; in the
generated `<issue-dir>/issue-report.md`, either bulleted or ordered steps are
fine when pasting into `https://issues.fuchsia.dev`):

````markdown
---
Title: [kernel] <Failure class, e.g., KERNEL PANIC / ZIRCON KERNEL OOPS> in <faulting symbol>
Component: Fuchsia
---

When fuzzing fuchsia with our modified syzkaller, an issue was discovered and
reproduced on a recent version (fuchsia commit <sha12>, integration commit
<sha12>).

Host environment: Linux

Target device: Emulator

Steps to reproduce:

- Prepare the environment

```bash
cd $FUCHSIA
export PATH="$FUCHSIA/.jiri_root/bin:$PATH"
scripts/fx --dir out/x64 set core.x64 \
  --compilation-mode=balanced \
  --rbe-mode=off \
  --include-clippy=false \
  --with //bundles/tools
scripts/fx --dir out/x64 build

# Prepare ssh key pair
mkdir -p "$FUCHSIA/out/x64/syzkaller/obj"
ssh-keygen -t ed25519 -N "" -f "$FUCHSIA/out/x64/syzkaller/fuchsia.priv"
mv "$FUCHSIA/out/x64/syzkaller/fuchsia.priv.pub" "$FUCHSIA/out/x64/syzkaller/fuchsia.pub"
chmod 0400 "$FUCHSIA/out/x64/syzkaller/fuchsia.priv"

# Inject ssh public key into zbi
"$FUCHSIA/out/x64/host_x64/zbi" \
  -o "$FUCHSIA/out/x64/syzkaller/fuchsia-ssh.zbi" \
  "$FUCHSIA/out/x64/obj/products/core/product_bundle.x64/product_bundle/system_a/fuchsia.zbi" \
  --replace \
  --entry "data/ssh/authorized_keys=$FUCHSIA/out/x64/syzkaller/fuchsia.pub"

# Convert fxfs.sparse.blk into raw format
"$FUCHSIA/prebuilt/third_party/libsparse/bin/simg2img" \
  "$FUCHSIA/out/x64/obj/products/core/product_bundle.x64/product_bundle/system_a/fxfs.sparse.blk" \
  "$FUCHSIA/out/x64/syzkaller/fxfs.blk"
truncate -s 2G "$FUCHSIA/out/x64/syzkaller/fxfs.blk"

# Decompress DWARF debug sections and generate unstripped zircon.elf
ln -sfn \
  "$FUCHSIA/out/x64/kernel.phys_x64/linux-x86-boot-shim.bin" \
  "$FUCHSIA/out/x64/syzkaller/kernel"
"$FUCHSIA/prebuilt/third_party/clang/linux-x64/bin/llvm-objcopy" \
  --decompress-debug-sections \
  "$FUCHSIA/out/x64/kernel_x64.lk_debug_level_2/vmzircon.with-tests" \
  "$FUCHSIA/out/x64/syzkaller/obj/zircon.elf"
```

- Save the C reproducer to `$FUCHSIA/out/x64/syzkaller/repro.c`:

```c
/* Minimal standalone Zircon C reproducer */
```

- Cross-compile `repro.c`:

```bash
"$FUCHSIA/prebuilt/third_party/clang/linux-x64/bin/clang" \
  --target=x86_64-unknown-fuchsia \
  -ffuchsia-api-level=4293918720 \
  -O2 -pthread \
  --sysroot="$FUCHSIA/out/x64/gen/zircon/public/sysroot" \
  -I"$FUCHSIA/sdk/lib/fdio/include" \
  -I"$FUCHSIA/zircon/system/public" \
  -L"$FUCHSIA/out/x64/x64-shared" \
  "$FUCHSIA/out/x64/syzkaller/repro.c" \
  -lzircon -lfdio \
  -o "$FUCHSIA/out/x64/syzkaller/repro.out"
```

- Inject the reproducer into a new ZBI (non-destructive):

```bash
"$FUCHSIA/out/x64/host_x64/zbi" \
  -o "$FUCHSIA/out/x64/syzkaller/repro.zbi" \
  "$FUCHSIA/out/x64/syzkaller/fuchsia-ssh.zbi" \
  --replace \
  --entry "bin/repro.out=$FUCHSIA/out/x64/syzkaller/repro.out" \
  --entry "lib/libfdio.so=$FUCHSIA/out/x64/x64-shared/libfdio.so"
```

- Reproduce the issue:

Start a QEMU VM:

```bash
"$FUCHSIA/prebuilt/third_party/qemu/linux-x64/bin/qemu-system-x86_64" \
  -m 2048 \
  -smp 2 \
  -display none \
  -serial stdio \
  -no-reboot \
  -machine q35 \
  -device virtio-rng-pci \
  -enable-kvm \
  -cpu host,migratable=off \
  -device virtio-net-pci,netdev=net0 \
  -netdev "user,id=net0,restrict=off,hostfwd=tcp:127.0.0.1:38247-:22" \
  -device virtio-blk-pci,drive=hd0 \
  -drive "if=none,format=raw,id=hd0,file=${FUCHSIA}/out/x64/syzkaller/fxfs.blk" \
  -snapshot \
  -initrd "$FUCHSIA/out/x64/syzkaller/repro.zbi" \
  -kernel "$FUCHSIA/out/x64/syzkaller/kernel" \
  -append "kernel.serial=legacy kernel.halt-on-panic=false kernel.lockup-detector.critical-section-threshold-ms=300000 kernel.lockup-detector.critical-section-fatal-threshold-ms=300000 kernel.lockup-detector.heartbeat-age-threshold-ms=300000 kernel.lockup-detector.heartbeat-age-fatal-threshold-ms=300000" \
  2>&1 | tee "$FUCHSIA/out/x64/syzkaller/kernel.log"
```

Run the reproducer over SSH:

```bash
ssh -i "$FUCHSIA/out/x64/syzkaller/fuchsia.priv" -p 38247 \
  -F /dev/null \
  -o StrictHostKeyChecking=no \
  -o UserKnownHostsFile=/dev/null \
  -o IdentitiesOnly=yes \
  root@127.0.0.1 "/boot/bin/repro.out"
```

Expected results: The program exits normally (or returns `<ZX_ERR_*>`) without
causing a kernel panic.

What happened instead: <concise concrete failure, e.g., kernel panics with
`...` at `<tree-relative-path>:<line>`>.

What is the output of jiri status?

No output.

Did you use `fx` when you experienced this issue? If so, how did you invoke `fx`?

Yes, I used `fx` to configure and build fuchsia.

What is the output of `fx status`?

```text
<exact live output of `fx --dir out/x64 status`>
```

If this is a regression, what referenceable point did it last work correctly?

<Verified via `git log` / `git blame`: either `Yes. <behavior> was introduced
by fuchsia commit \`<sha12>\`.` or `No. <concise factual note>.`>

Please attach any screenshots, logs or outputs that may be helpful to this issue.

The full kernel console log, reproducer, and symbolized log are available on
[Google Drive](TODO-google-drive-folder-url). To keep the report concise, only
the symbolized stack trace is shown below:

```text
<trimmed, clean non-`-dirty`, ANSI-free symbolized ZIRCON KERNEL PANIC / KASAN dump>
```

Any additional useful information to consider:
````

## Optional Root-Cause Analysis and Private Security Reports

Leave `Any additional useful information to consider:` blank on initial public
filings unless the reporter explicitly requests root-cause analysis or a
verified diff.  Load
[references/rca-and-security-guide.md](./references/rca-and-security-guide.md)
for:

- Symptom -> cause -> impact root-cause prose rules (≤5 wrapped lines per
  paragraph at 72–75 columns) and verified-diff conventions.
- Private Google Bug Hunters VRP / `Fuchsia > Security > Vulns` filing rules
  and the `<issue-dir>/security-report.md` skeleton template.

## Filing and Hand-Off to `fuchsia-patch`

- **Public Issue Tracker (`https://issues.fuchsia.dev`)**:
  - Sign in with a Google account, click **Create Issue**, choose Component
    **`Fuchsia`** (or **`Zircon > Kernel`** if selectable; never
    `Fuchsia > Security > Fuzzing` for kernel bugs) and Template
    **`Fuchsia Default`**.
  - Paste the top `---` block's `Title:` and `Component:` values into the
    corresponding form fields, and paste the Description starting from the
    opening sentence below `---`.
  - If sharing logs/reproducers via Google Drive, confirm the folder's sharing
    permission is set to **"Anyone with the link" (Viewer)** so Fuchsia
    maintainers can open it without requesting access.
  - Record the assigned numeric Buganizer ID `<issue-id>`
    (`https://issues.fuchsia.dev/issues/<issue-id>`, shorthand
    `https://fxbug.dev/<issue-id>`) so `fuchsia-patch` can populate
    `Fixed: <issue-id>` (or `Bug: <issue-id>`) in the Gerrit commit message
    footer.
- **Security Vulnerabilities (`https://bughunters.google.com/report/vrp`)**:
  - Follow [references/rca-and-security-guide.md](./references/rca-and-security-guide.md),
    submit via Fuchsia target `189296641`, attach minimized PoC files directly
    (never inside `.zip`/`.tar`), and wait for Fuchsia Security Team triage and
    embargo guidance before uploading any public Gerrit CL.

## Audit Checklist

- Security sensitivity was triaged first: vulnerabilities were routed privately
  to Google Bug Hunters VRP (`security-report.md`) or `Fuchsia > Security >
  Vulns`, never to a public Issue Tracker bug or public Gerrit CL.
- Fuzzing-harness boundary was checked: the defect is proven in clean upstream
  Fuchsia code rather than fuzz-only `//src/testing/fuzzing/syzkaller`,
  `syz-executor`, or local `sancov` patches, and any required `lk_debug_level_2`,
  `kasan`, `enable_lock_dep`, or `kernel.*` cmdline precondition is stated
  explicitly.
- Component routing and duplicates were checked: nearest `METADATA.textproto`
  and `OWNERS` were inspected; public kernel bugs use `Component: Fuchsia` (or
  `Zircon > Kernel` / `1478131`) with a `[kernel]` title prefix and **never**
  `Fuchsia > Security > Fuzzing`; `issues.fuchsia.dev` and Gerrit were searched
  for duplicates.
- Upstream `fuchsia.googlesource.com/fuchsia` `main` was fetched into an
  isolated worktree and checked to confirm the bug is still unfixed (or an
  upstream fixing commit `<sha12>` / `Change-Id` was cited and reporting was
  stopped), with zero mixed revisions across logs, environment metadata,
  excerpts, and diffs.
- Repository revisions and form metadata were measured directly from the live
  workspace: both `fuchsia` and `integration` commit SHAs are repo-qualified,
  `jiri status` and `fx status` outputs are verbatim, and the regression field
  was checked via `git log` / `git blame`.
- Reproduction steps are self-contained and non-destructive: standalone C
  cross-compilation passes `-ffuchsia-api-level=4293918720`, SSH keys have
  `chmod 0400`, `repro.out` is injected into a separate `repro.zbi` (never
  mutating `fuchsia-ssh.zbi` or executing from `/tmp`), and QEMU/SSH commands
  are complete and runnable.
- Crash logs were symbolized against the matching clean unstripped Zircon ELF
  (with ZSTD DWARF decompressed for `syz-symbolize`) or `.build-id` directory
  via `kia fuchsia symbolize` (`-fuchsia-symbolizer` with
  `FUCHSIA_ANALYTICS_DISABLED=1` when symbolizing `{{{bt:...}}}` markup),
  verified to carry no `-dirty` suffix and the matching clean `BuildID`,
  stripped of ANSI escapes, `\r`, and host-specific paths, and spot-checked
  against source.
- Any Google Drive folder link is verified to have "Anyone with the link"
  (Viewer) permission, and `Any additional useful information to consider:`
  stays blank by default unless root-cause analysis was requested (in which
  case prose follows [references/rca-and-security-guide.md](./references/rca-and-security-guide.md)).
- No invented Buganizer IDs, Gerrit `Change-Id`s, commit SHAs, or URLs; any
  unverified check or `TODO` placeholder is stated plainly at hand-off.
