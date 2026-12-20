# Linux Kernel Commit Message Guide

## Purpose

The diff proves the fix; the commit message has to prove the *bug*.  A reviewer
who has never seen the reproducer must be able to read the commit message alone
and answer: what does the current code do, how does it fail, and what does the
fix change.

State how the **current kernel** runs directly and what breaks.  Leave
historical provenance to `Fixes:`, discovery provenance to `Closes:`, and
backport routing to `Cc: stable@vger.kernel.org` rather than padding prose with
commit-history storytelling or fuzzer/stable-tree meta-commentary.

## Write It Plain and Short

The failure mode of a first draft is not vagueness — it is length, git-history
chatter, and jargon.  Aim for a **distilled ~18–30 lines of body**, written in
**plain, everyday English** so a kernel developer who has never opened this
filesystem or driver understands it on first read:

- **Describe current behavior directly**: Write in present tense about how the
  current kernel executes (`gfs2_create_inode() allocates a disk block and
  retries unconditionally on -EBUSY`, `nilfs_clear_folio_dirty() skips clearing
  a folio when any buffer head on it is still busy`).  Do **not** open or pad
  paragraphs with `Commit <sha12> ("...") added ...` or `Since commit <sha12>
  ("...")` narration — the `Fixes:` trailer already identifies the introducing
  commit.  Cite a commit in prose only in rare cases where a regression's
  mechanism genuinely cannot be stated without naming it.
- **Use plain words and concrete action verbs**: Prefer simple actions (`moves
  buffers to a local dispose list`, `reserves log space for every block`) over
  subsystem noun-stacks and parenthetical struct-hierarchy dumps.  Explain any
  required subsystem term in half a plain clause where it first appears.
- **Cap every prose paragraph at five wrapped lines**: Keep **every prose
  paragraph to at most five lines** at 72–75 columns.  When a multi-step
  mechanism or fix needs more room, split it into two short ≤5-line paragraphs
  at a natural logical boundary instead of writing an 8–12 line wall of text.
- **Keep one idea per sentence and cut filler**: Apply two tests to every
  sentence before keeping it:
  - **Does deleting it weaken the proof that the bug or fix is real?**  If not,
    delete it.
  - **Would a reader outside this subsystem have to look something up to parse
    it?**  If yes, rewrite it in plain words or cut the sentence.

Trim these recurring items out of drafts:

- **Historical commit backstory**: Paragraphs explaining when or why an older
  commit added the buggy code (`Commit <sha12> ("...") added that retry loop
  for ...`).  State what the current code does and put the SHA in `Fixes:`.
- **The reproducer's itinerary**: Which ioctl argument, mount path, loop
  device, or intermediate errno appeared along the way.  Keep the *mechanism*,
  drop the trip.
- **Fuzzer provenance and stable-tree pitches**: Drop "Found by our syzkaller
  run...", "reproducer in the report, not seen in production", and "Stable
  trees want this fix because...".  `Closes:` already links to the report and
  reproducer, and `Cc: stable@vger.kernel.org` plus the stated impact speak for
  themselves.
- **Waypoint function names**: `nilfs_ioctl_free_vblocknrs()` calling
  `nilfs_palloc_freev()` is navigation, not evidence.  Name only the functions
  that make or break the assumption.
- **Quoted stack dumps**: `Closes:` already links to the full crash report.
- **Second-order downstream damage** ("and then this state is never cleaned up
  later") unless the fix's placement depends on it.
- **Unanchored numbers**: Include a number when it carries the mechanism
  (`u32 underflow reaching nearly 4 GB`, or `1,228,800-byte reservation
  exceeding the 1,204,224-byte journal`), otherwise leave it out.

## Logical Order

Cover these parts in order, using two spaces after full stops, wrapping every
body line at **≤75 columns** (after 8-column tab expansion), and keeping
**every prose paragraph to at most five wrapped lines**:

- **Subject**: `subsys: <imperative phrase>`, under 75 characters, no trailing
  period.  Name the change rather than the symptom (`gfs2: reject rgrp bitmaps
  that do not fit in their block`, not `gfs2: fix KASAN use-after-free`).  Keep
  the subject **byte-identical across revisions** so email threads and CI runs
  stay linked.
- **Current behavior and verbatim excerpt**: Open with what the subsystem
  currently does in plain terms, state what it takes for granted, and quote the
  short **verbatim code excerpt** (indented with tabs, ≤75 columns expanded)
  that relies on that assumption.
- **How the current code breaks**: Name the unvalidated on-disk or userspace
  field (or colliding runtime state) and the helper that consumes or misuses
  it.  State the two or three code facts that produce the bad state and the
  concrete consequence, without narrating git history.
- **Impact**: State the concrete effect on a running kernel (crash, memory
  corruption, data loss, permanent directory/lock hang) in one or two direct
  sentences.  Clarify misleading sanitiser or hung-task titles here when
  relevant (for example, a linear overrun on a freed page labeled as UAF).
  Mention trigger privilege (`CAP_SYS_ADMIN` mount vs. unprivileged syscall)
  only when it is not already obvious from the trigger condition.
- **The fix in imperative mood**: One or two short imperative paragraphs
  ("Inspect ...", "Subtract ...", "Reject ...").  Drop "we can", "this patch",
  and "in order to fix this issue".  Justify placement (or why it is not a
  revert of `Fixes:`) only if a reviewer would ask.

Follow with a blank line and the trailers.

## Accuracy Traps

- **"Bypasses the check" vs. "the check is inadequate"**: If the input
  *satisfies* an existing check that is too weak or uses the wrong unit, say so
  plainly; "bypasses" sends reviewers hunting for a code path that skips the
  check when none exists.
- **Name the exact variable, field, or flag that goes wrong**: Never describe a
  bounds overrun or bad reservation without naming the counter, length, or flag
  involved.
- **Do not inherit sanitiser vocabulary uncritically**: KASAN calls any stray
  access landing on a freed page `use-after-free`; if nothing was freed and
  reused on that pointer and a length bound ran past a live buffer, describe
  the linear out-of-bounds overrun.
- **State the consequence, not just the detector**: Give the concrete overrun
  size, negative length, or impossible grant wait — except when an existing
  kernel assertion (`WARN_ON` / `BUG_ON`) *is* the invariant check firing, in
  which case naming the broken invariant is sufficient.
- **Justify placement with the reason that actually holds**: Before claiming a
  broader caller check "also covers path X", verify that a narrower check would
  not already cover X.
- **Every number needs its mechanism**: State *why* a counter underflows or a
  reservation exceeds `l_logsize` whenever quoting the resulting byte count.

## Trailers and Verifying `Fixes:`

Put **strictly one trailer per line** (two trailers on one line silently breaks
`stable@vger.kernel.org` pickup, Patchwork parsing, and `checkpatch.pl`):

```text
Fixes: b3b94faa5fe5 ("[GFS2] The core of GFS2")
Reported-by: syzbot+<hash>@syzkaller.appspotmail.com
Closes: https://lore.kernel.org/all/<message-id>/
Cc: stable@vger.kernel.org
Assisted-by: Antigravity:Gemini
Signed-off-by: Your Name <you@example.com>
```

- **Never invent a `Closes:` link.**  If the lore Message-ID from
  `linux-bug-report-email` is not available yet, write a visible placeholder
  such as `Closes: https://lore.kernel.org/<list>/TODO-lore-link/` and highlight
  it at hand-off.
- **`Reported-by:` credits someone else only.**  When the patch author found
  the bug in local fuzzing and sent the report mail themselves, include
  `Closes:` pointing to that report and omit `Reported-by:`.  Include both for
  upstream `syzbot` reports.
- **`Fixes:` uses a 12-character SHA and exact subject in `("...")`.**

### How to Verify `Fixes:` in Git History

Find where the missing check **never existed** (or where a guarantee was
removed), not merely who touched the line last in `git blame`:

```bash
git -C .workdir/kernel/linux show <sha>^:<path> | sed -n '/<func>/,/^}/p'
git -C .workdir/kernel/linux log --oneline <sha>..HEAD -- <path>
git -C .workdir/kernel/linux log --diff-filter=A --follow --oneline -- <path>
git -C .workdir/kernel/linux describe --contains <sha>
```

Confirm all three conditions before writing `Fixes:`:

- The defect is present at `<sha>` (for a regression, the guarantee existed at
  `<sha>^` and `<sha>` removed it; for a day-one bug predating git history,
  verify it at `1da177e4c3f4 ("Linux-2.6.12-rc2")`).
- No commit between `<sha>` and `HEAD` added and re-broke the check in between.
- The failing path and lock/assertion preconditions were already reachable at
  `<sha>`.

Watch for two `Fixes:` traps:

- **A nearby fix on the same file is not automatically your `Fixes:`**: Read
  its commit message to ensure it did not fix the *opposite* direction of the
  invariant.
- **For a hang or lock-contention bug**, check both where the bad reservation /
  slow work originated and where it ran under the contended lock.

## Mechanics Enforced by `checkpatch.pl`

- **If a commit must be cited in prose, write `commit <sha12> ("subject")`**:
  A bare SHA in prose triggers `ERROR: GIT_COMMIT_ID`.  Only the `Fixes:`
  trailer takes a bare SHA.
- **Run `checkpatch.pl --strict` with `.workdir/kernel/linux` as the working
  directory**: Running it from outside the kernel tree prevents git SHA lookup
  and triggers false `WARNING: Unknown commit id` messages.
- **Wrap commit log body lines at ≤75 columns** (`COMMIT_LOG_LONG_LINE`),
  counting tabs as 8-column stops.  Trailers are exempt and must never be
  folded across lines.
- **Stack-dump exemption boundary**: `checkpatch.pl` disables line-length checks
  from a line starting with `BUG:` or `WARNING:` until the **next blank line**;
  if you delete a `BUG:`/`WARNING:` header, re-wrap that entire paragraph.
- **Dry-run a commit message before committing**:
  ```bash
  { printf 'From: X <x@y>\nSubject: [PATCH] '; cat commit.txt;
    echo '---'; git -C .workdir/kernel/linux diff; } > /tmp/m.patch
  (cd .workdir/kernel/linux && ./scripts/checkpatch.pl --strict /tmp/m.patch)
  ```
- **`Assisted-by:` vs. `@signature_tags`**: Use `Assisted-by: <Tool>:<model>`.
  On kernel trees whose `scripts/checkpatch.pl` has not yet added `Assisted-by:`
  to `@signature_tags`, confirm that `--ignore BAD_SIGN_OFF` produces `0 errors,
  0 warnings, 0 checks` so no real formatting issue hides behind it.

## Versioning and Submission Rules

- **First version (`v1`) uses `[PATCH]`, not `[PATCH v1]`**: Omit `-v` on the
  initial `git format-patch --base=<base-sha>` export and rename
  `0001-<subject>.patch` to `<issue-dir>/v1-0001-<subject>.patch` so the
  `Subject:` header reads `[PATCH] <subject>`.  Pass `-v N` (`Subject: [PATCH
  vN] <subject>`) only for `v2` and later revisions, keeping all prior `v1`,
  `v2`, ... files intact.
- **Keep `Changes in vN:` short and include a prior-version link**: Place
  `Changes in vN:` **below the `---` line** on `v2+` (newest revision first,
  preserving earlier revision blocks) so it stays out of git history.  Keep
  each bullet to one short line (at most two lines) stating only what changed,
  and add `- v<N-1>: https://lore.kernel.org/<list>/<message-id>/` pointing to
  the verified `Message-ID` of the previous submission (never invent a URL):

  ```text
  ---
  Changes in v2:
  - Keep insert_inode_locked4() and inspect collisions via ilookup5().
  - Unwind transient SIGKILL (-EINTR) and 5-second timeout (-EBUSY) via
    fail_gunlock2 without withdrawing the filesystem.
  - Defer ip->i_gl assignment until after gfs2_trans_begin().
  - Report corruption on GFS2_I(old) instead of dip.
  - v1: https://lore.kernel.org/lkml/<message-id>/
  ```

- Reserve `[PATCH RESEND]` / `[PATCH vN RESEND]` strictly for patches
  **unmodified byte-for-byte**; even reflowing a paragraph makes it `v(N+1)`.
- Send every revision as a **new top-level email thread** to the `M:`
  maintainer and `L:` list from `MAINTAINERS`.

## Worked Example

Below is a complete message following the current-behavior-first style with
plain prose and ≤5 lines per paragraph (in the actual commit log, only the
four-line code excerpt is tab-indented):

```text
gfs2: avoid infinite retry on inode hash collision in gfs2_create_inode

When creating a new file or directory, gfs2_create_inode() allocates a
disk block and inserts the new inode into the inode hash table keyed by
its block address, retrying unconditionally on -EBUSY:

	if (error == -EBUSY)
		goto retry;
	if (error)
		goto fail_gunlock2;

If a corrupt resource group bitmap marks a live dinode block (such as
statfs, rindex, quota, or root) as GFS2_BLKST_FREE, alloc_dinode()
returns that live block address.  insert_inode_locked4() finds the live
inode still hashed, drops its temporary reference, and returns -EBUSY.

Given a corrupted image, gfs2_create_inode() then spins forever while
holding inode_lock(dir) and the exclusive directory glock.  Concurrent
lookups block forever in gfs2_permission().

On -EBUSY, inspect the colliding inode with ilookup5().  If it is live
(i_nlink != 0), report corruption on that inode via
gfs2_consist_inode(), skip deallocating its block, and fail with -EIO.

Otherwise retry for up to 5 seconds, and unwind via fail_gunlock2
without withdrawing on SIGKILL (-EINTR) or timeout.  Defer writing
io_gl->gl_no_formal_ino and ip->i_gl until insertion and
gfs2_trans_begin() succeed so early aborts safely free the new blocks.

Fixes: 4ec3c19d058f ("gfs2: Handle -EBUSY result of insert_inode_locked4")
Closes: https://lore.kernel.org/lkml/<message-id>/
Cc: stable@vger.kernel.org
Assisted-by: Antigravity:Gemini
Signed-off-by: Your Name <you@example.com>
```
