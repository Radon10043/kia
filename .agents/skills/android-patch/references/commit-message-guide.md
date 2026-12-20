# Android Common Kernel (ACK / GKI) Commit Message Guide

## Purpose

The diff proves the fix; the commit message has to prove the *bug* and make
AOSP Gerrit review fast.  A reviewer who has never opened the failing file
should understand what the current kernel does, how untrusted input or a race
breaks it, what the fix changes, and how it was tested.

State how the **current kernel** runs directly.  Leave introducing-commit
provenance to `Fixes:`, issue tracking to `Bug:`, and verification commands to
`Test:` rather than padding prose with commit-history storytelling or fuzzer
meta-commentary.

## Subject Prefix Conventions (AOSP Gerrit)

AOSP `kernel/common` strictly classifies every commit by its subject prefix:

- **`ANDROID: <subsys>: <imperative phrase>`**: Fixes or changes to
  Android-exclusive code (`fs/incfs/`, `drivers/misc/uid_sys_stats.c`,
  `net/netfilter/xt_quota2.c`, Android-only `rust/kernel/` modules such as
  `rust_wrapfd`, GKI vendor hooks, or `ANDROID:` patches).
- **`UPSTREAM: <subsys>: <imperative phrase>`**: Clean cherry-pick of a commit
  already merged in Linus's mainline tree; include `(cherry picked from commit
  <40-char-sha>)` above trailers.
- **`FROMGIT: <subsys>: <imperative phrase>`**: Clean cherry-pick from a
  subsystem maintainer's `for-next` tree accepted for the next merge window;
  include `(cherry picked from commit <40-char-sha> <tree-url> <branch>)`.
- **`FROMLIST: <subsys>: <imperative phrase>`**: Patch posted to LKML and under
  review when urgent ACK landing is approved; include `Link:
  https://lore.kernel.org/...`.
- **`BACKPORT: <subsys>: <imperative phrase>`** (or `BACKPORT: FROMGIT:`):
  Upstream commit adapted for context conflicts or KMI preservation; add a
  short `[name: explain adaptation]` note above trailers.
- **`Revert "ANDROID: ..."`**: Clean revert of a regressing `ANDROID:` commit.

Keep the full subject line under 75 characters, imperative, with no trailing
period, naming the code change rather than the crash symptom.

## Body Structure and Style

Aim for a **distilled ~18–30 lines of body**, wrapped at **≤75 columns**
(counting tabs as 8 columns), with **every prose paragraph capped at five
wrapped lines** and two spaces after sentence-ending periods:

- **Current behavior and verbatim excerpt**: Explain what the subsystem
  currently does in everyday English, state its implicit assumption, and quote
  the exact 1–4 tab-indented lines that rely on that assumption.
- **How the current code breaks**: Name the unvalidated userspace/ioctl/on-disk
  field or colliding concurrent state, the helper that misuses it, and the
  concrete consequence.  Do **not** open with `Commit <sha12> ("...") added
  ...` backstory — leave attribution to `Fixes:`.
- **Impact**: State the concrete effect on a running Android kernel (slab
  out-of-bounds read/write, use-after-free, kernel panic, lock hang) in one or
  two direct sentences, clarifying misleading sanitiser labels (e.g., linear
  OOB landing on freed memory labeled as UAF) when needed.
- **The fix in imperative mood**: State concisely what the patch changes
  ("Validate ...", "Hold ...", "Reject ...").  Drop "this patch" or "we can".
  If targeting a frozen GKI release branch with a KMI-safe workaround
  (`ANDROID_KABI_USE` / `#ifndef __GENKSYMS__`), briefly state why.

## Trailers and `Fixes:` Verification

Put **strictly one trailer per line**, separated from the body by a blank line:

```text
Bug: 123456789
Fixes: 029c0f579abc ("ANDROID: rust_wrapfd: Fix mm_struct tracking for ownership")
Test: kia android build -profile server && kia android qemu + kia android exec repro.c (0 crashes in 60s)
Change-Id: I0123456789abcdef0123456789abcdef01234567
Assisted-by: Antigravity:Gemini
Signed-off-by: Your Name <you@example.com>
```

- **`Bug:`**: Numeric Buganizer ID from `android-bug-report` (no `b/` prefix in
  the trailer value; use `Bug: TODO-buganizer-id` until filed and call it out
  at hand-off).
- **`Fixes:`**: 12-character SHA and exact subject in `("...")`, verified in
  `common/` history:
  ```bash
  git -C "$COMMON_DIR" show <sha>^:<path> | sed -n '/<func>/,/^}/p'
  git -C "$COMMON_DIR" log --oneline <sha>..HEAD -- <path>
  ```
  Confirm the defect is present at `<sha>`, absent at `<sha>^` (for
  regressions), and was not fixed and re-broken in between.
- **`Test:`**: Concise factual command and result (Kleaf build profile, QEMU /
  Cuttlefish / KUnit / `syz-crush` outcome).  Never claim tests that did not
  run.
- **`Change-Id:`**: Required by AOSP Gerrit (`commit-msg` hook).  Keep the same
  `Change-Id:` across review revisions (`v1`, `v2`, ...) so Gerrit updates the
  existing CL instead of opening a duplicate.
- **`Signed-off-by:`**: Required by both Linux DCO and Google CLA.

## `checkpatch.pl` Mechanics

- Run `(cd "$COMMON_DIR" && ./scripts/checkpatch.pl --strict "$PATCH_FILE")`
  from inside `common/` so `Fixes:` commit lookup works.
- Wrap body lines at ≤75 columns (trailers are exempt and must never be
  folded).
- If `checkpatch.pl` flags `Change-Id:` or `Assisted-by:` (`GERRIT_CHANGE_ID`
  or `BAD_SIGN_OFF`), re-run with `--ignore BAD_SIGN_OFF,GERRIT_CHANGE_ID` to
  confirm zero other errors, warnings, or checks.

## Worked Example

```text
ANDROID: incfs: reject negative block offset in incfs_read_data_file_block

When serving a data block read, incfs_read_data_file_block() indexes the
backing file block map using the block index supplied by the caller:

	if (index >= df->df_data_block_count)
		return -ERANGE;

Because index is a signed int, a negative value from a crafted ioctl
argument satisfies the upper-bound comparison and passes straight into
the block-map lookup helper.

Reading before the start of the block-map array causes an out-of-bounds
kernel read and crashes the system under KASAN or corrupts returned
block metadata on clean builds.

Validate that index is non-negative alongside the upper-bound check and
return -EINVAL on out-of-range indices.

Bug: TODO-buganizer-id
Fixes: <sha12> ("ANDROID: Incremental fs: ...")
Test: kia android build -profile server -kasan generic && kia android qemu + kia android exec -module incrementalfs.ko repro.c (no KASAN splat in 60s)
Change-Id: I<40-hex-generated-by-gerrit-hook>
Assisted-by: Antigravity:Gemini
Signed-off-by: Your Name <you@example.com>
```
