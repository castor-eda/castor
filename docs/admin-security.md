# Admin & Security Guide

## Role-Based Access Control (RBAC)

`castord` supports three independent credential tiers:

- **Designer (`--token` / `CASTOR_TOKEN`):** Required as `Authorization: Bearer <token>` on all API calls when configured. Grants lock acquire/release (own locks only) and read access to catalog, where-used, and audit endpoints.
- **Lead (`--lead-token` / `CASTOR_LEAD_TOKEN`):** Sent via `X-Lead-Token`. Grants `catalog publish`, `catalog promote`, and `where-used` dependency registration.
- **Admin (`--admin-token` / `CASTOR_ADMIN_TOKEN`):** Sent via `X-Admin-Token`. Grants lead permissions plus `force` unlock on locks held by other users.

## Storage & Backup

`castord` stores all state in a single SQLite database (`--db`, WAL mode enabled). Always place `castor.db` on local block storage or SSD (never on NFS or EFS, where POSIX file locking and WAL shared-memory files can corrupt under concurrent load). Back up safely using SQLite online backup:

```bash
sqlite3 /var/lib/castor/castor.db ".backup castor-backup.db"
```

## Shared Cache Permissions

When setting `CASTOR_CACHE_DIR` on shared NFS/EFS storage:

- Keep directories at `0755` and files at `0444`.
- Ensure all designers have read access to `mirrors/` and `snapshots/`.
- If `wsDir` and `CASTOR_CACHE_DIR` sit on different filesystems, Castor automatically falls back from hardlinks to read-only copies (`0444`).

## Health & Diagnostics

Run `castor doctor --json` on user workstations to verify `git`, `git-lfs`, cache writability, `castord` connectivity, and lingering `.cdslck` files.
