# FAQ

**Why hardlinks instead of symlinks for editable IPs?**
OpenAccess tools validate relative paths and create `.cdslck` files beside `.oa` databases, which breaks when cellviews or `.oa` files are symlinks. Hardlinks at `0444` share disk blocks with the cache while appearing as regular files to EDA tools. On `castor co`, Copy-on-Write breaks the hardlink into a new `0644` inode so the shared cache is never modified.

**Do I need `castord` if I already use GitHub, GitLab, or Forgejo?**
No. Set `lock_backend.type: lfs` in `castor.yaml` to use standard Git LFS File Locking without running a server. Use `castord` when you want atomic directory locking, IP catalog FSM gates, where-used tracking, or the web dashboard.

**Why does `castor ci` fail when `.cdslck` is present?**
A `.cdslck` file means Virtuoso still has the cellview open for edit or crashed mid-session. Save and close the cellview first so unsaved memory state is written to disk, or pass `--force` only after confirming no Virtuoso process owns the lock.

**Can Castor work with Xschem, Magic, or KLayout?**
Yes. The cellview detector recognizes `*.sch`, `*.sym`, `*.mag`, `*.gds`, and `*.oas` files in addition to OpenAccess directories.
