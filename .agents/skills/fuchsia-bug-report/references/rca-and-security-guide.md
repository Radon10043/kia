# Fuchsia Bug Report: Optional Root-Cause Analysis and Security Report Guide

Load this reference from [SKILL.md](../SKILL.md) only when:

- The reporter asks to include a root-cause analysis (in `Any additional useful
  information to consider:` or as a follow-up Buganizer comment), or
- Triage classifies the bug as a **security vulnerability** that must be filed
  privately via Google Bug Hunters VRP (`189296641`) or Buganizer `Fuchsia >
  Security > Vulns` (`<issue-dir>/security-report.md`).

## Writing the Root Cause (Optional for Initial Filing / Follow-Up RCA)

By default, initial public `issue-report.md` filings leave `Any additional
useful information to consider:` blank so the report stays focused on clean
reproduction.  When root-cause analysis is requested or posted as a follow-up
RCA comment, verify every cited file path, line number, struct field, lock
annotation, and call chain directly against `$TARGET_TREE` source before
writing.  Order the analysis **symptom -> cause -> impact**, keeping **every
prose paragraph to at most five wrapped lines** (wrapped cleanly around 72–75
columns, splitting multi-step causes at natural logical boundaries):

- **Symptom (what the panic, KASAN splat, or lockdep OOPS literally shows,
  restated as a state)**: Open with the concrete broken state reported by the
  kernel — for example, "`VmCowPages::TakePagesLocked()` trips
  `DEBUG_ASSERT(page->state() == vm_page_state::OBJECT)` because a page found
  in the cloned page list was already loaned back to the PMM" — followed by the
  minimum context needed to see why that path runs.
- **Cause (why that state arises)**: Name the regressing commit with its
  repository qualifier (`fuchsia commit <sha12> ("subject")`, plus Gerrit
  `Change-Id` if known) when proven, then trace the concrete missing
  bounds/rights check, integer overflow, lock inversion, stale reference, or
  unsafe Rust/FFI invariant break carrying every precondition it depends on.
- **Impact (what it costs)**: State the concrete effect on a running Fuchsia
  system — whole-device `ZIRCON KERNEL PANIC` reboot/halt, kernel memory
  corruption (KASAN), deadlock/hung task, or Starnix container crash — paired
  with the capability/handle-right reach required, without speculative claims.

Avoid chronological commit-log order (attacker input -> full syscall dispatch
-> final panic) in the bug report: leading with the symptom lets a Fuchsia
triager or kernel engineer unfamiliar with the specific file follow the story
immediately.

### Naming Functions and Numbers Selectively

- **Name only the functions that carry a step of the story.**  Drop generic
  trap/syscall entry and panic boilerplate (`x86_syscall`, `wrapper_...`,
  `platform_halt`, `panic_start`, `core::panicking::panic_fmt`, `__asan_load*`)
  in prose unless a frame performs a causal check or acquires a lock.
- **Prefer plain action verbs over subsystem noun-stacks.**  Explain any
  Fuchsia-specific primitive where it first appears in half a plain clause —
  for example, `VmObjectPaged` / `VmCowPages` (paged virtual memory objects and
  copy-on-write page trees), `VmAddressRegion` / VMAR (a process's virtual
  address space region), `HandleTable` / `Dispatcher` (kernel capability table
  and underlying object), `Guard<Mutex>` / `TA_REQ` (compile-time checked
  Zircon locks), `user_in_ptr` / `user_out_ptr` (checked userspace pointer
  wrappers), or Starnix `Locked<L>` (typed lock-level tokens).
- **Reserve reproducer arithmetic trivia for `fuchsia-patch`'s commit
  message.**  Describe the broken condition conceptually in the bug report;
  keep exact byte offsets or fuzz constants for the commit log unless a
  specific constant (such as `PAGE_SIZE`, `ZX_RIGHT_WRITE`, or `UINT64_MAX`
  wrap) directly explains the crash.

### Compressing Without Breaking the Claim

Re-read the faulting function in `$TARGET_TREE` after every tightening pass and
watch for four recurring errors:

- **Dropping a precondition turns a true claim into a falsehood.**  Always keep
  required conditions intact (such as `SMP >= 2`, `lk_debug_level_2`
  `DEBUG_ASSERT`, `enable_lock_dep=true`, `--variant=kasan`, specific
  `kernel.*` cmdline flags, or a required `ZX_RIGHT_*` capability).
- **Reordering sentences reverses the source mechanism.**  Check the exact
  ordering of lock acquisitions/releases, `VmCowPages` hierarchy updates,
  `fbl::RefPtr` decrements, `user_copy` faults, and handle-table removals
  against the source.
- **Swapping thread/CPU subjects in concurrent bugs.**  In races between two
  user threads, a pager source and a faulting thread, or a VMO child and
  parent, verify every sentence's subject against the captured backtrace so a
  contending thread's action is never attributed to the panicking thread.
- **Elliptical fragments stop parsing.**  Keep complete sentences and intact
  connectives ("so", "because", "meanwhile") after tightening prose.

### Proposed Fix (Optional)

Include a short proposed fix section **only** when a concrete, narrow fix has
been verified against clean upstream `main` (built, tested, and shown to stop
the crash via `fuchsia-patch`), or state honestly that it is unverified.  If
including a diff hunk, take it directly from `git -C "$TARGET_TREE" diff` and
confirm `git -C "$TARGET_TREE" apply --check` passes — never retype hunks by
hand.

---

## Private Security Vulnerability Report (`<issue-dir>/security-report.md`)

Follow Fuchsia's official *Report a security issue* guide
(`docs/contribute/report-security-issue.md`):

- Submit through the **Google Bug Hunters reporting form**
  (`https://bughunters.google.com/report/vrp`, Fuchsia target `189296641`,
  eligible under the Android and Google Devices Security Reward Program) or
  Buganizer **`Fuchsia > Security > Vulns`** (`Fuchsia Security external bug
  report` template).
- **Never** file exploit details on public `issues.fuchsia.dev` or upload them
  to public Gerrit before Fuchsia Security Team triage and embargo guidance.
- **Direct PoC attachment rule**: Minimize proof-of-concept files and attach
  them **directly** to the Bug Hunters report — **never wrap them inside `.zip`
  or `.tar` archives** — and scrub all personal or confidential host paths.

### Skeleton Template (`<issue-dir>/security-report.md`)

````markdown
<!-- Channel: Google Bug Hunters VRP (https://bughunters.google.com/report/vrp,
     Fuchsia target 189296641) OR Buganizer Fuchsia > Security > Vulns
     ("Fuchsia Security external bug report" template).
     Do NOT post exploit details publicly in issues.fuchsia.dev or Gerrit.
     Attach minimized PoC files directly (NOT inside zip/tar archives) and
     remove all personal/confidential host paths before uploading. -->

# [Security] [kernel][<subsys>] <concise vulnerability summary>

## Bug or vulnerability details

- **Location in code**: `https://cs.opensource.google/fuchsia/fuchsia/+/main:<path>;l=<line>`
- **Vulnerability category**: <e.g., kernel heap use-after-free / out-of-bounds write / authorization bypass / kernel info leak>
- **Assets affected**: <e.g., Zircon kernel memory integrity, device control / privilege escalation across process/component isolation>

<Symptom paragraph, <=5 wrapped lines at 72-75 columns.>

<Cause paragraph(s), <=5 wrapped lines each, anchoring exact tree-relative paths
and preconditions.>

<Impact paragraph, <=5 wrapped lines, stating concrete security impact and
minimal unprivileged/capability reach.>

## Version information

- `fuchsia` commit: `<full-sha>` (`<sha12>`, `main`)
- `integration` commit: `<full-sha>` (`<sha12>`)
- Product / board / build config: `core.x64` (`args.gn` summary, clean vs. KASAN)
- Target environment: `qemu-system-x86_64 <version>` (`<N>` vCPUs, `<MB>` MiB RAM)

## Steps to reproduce / proof-of-concept

- Build configuration and execution steps (minimized PoC attached directly as
  `repro.c`, not archived):

```bash
# <minimal build, cross-compile (-ffuchsia-api-level=4293918720), ZBI injection, and execution commands>
```

- Trimmed, clean non-`-dirty`, ANSI-free symbolized crash / KASAN excerpt from
  `fuchsia` commit `<sha12>`:

```text
<symbolized ZIRCON KERNEL PANIC / KASAN dump>
```

## Proposed fix (optional)

<Include only if verified via `fuchsia-patch`; omit otherwise.>

## Credit information for CVE and/or Release Notes

<One-line public credit line, pseudonym, or "Remain anonymous" — TODO confirm with reporter.>
````
