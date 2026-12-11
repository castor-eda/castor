<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/castor-banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/castor-banner-light.svg">
    <img alt="Castor: Design data management for OpenAccess, built on Git" src="assets/castor-banner-light.svg" width="100%">
  </picture>

  <p>
    <img src="assets/castor-mascot.png" alt="Castor Mascot" width="104"><br>
    <strong>Design data management for OpenAccess, built on Git.</strong><br>
    Atomic cellview locking, a 2-tier hardlink cache, and IP release tracking in two static Go binaries (<code>castor</code> and <code>castord</code>).
  </p>

  <p>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-B84A1B.svg?style=flat-square" alt="Apache-2.0 License"></a>
    <img src="https://img.shields.io/badge/Go-1.25%20(CGO%3D0)-157347.svg?style=flat-square" alt="Go 1.25">
    <img src="https://img.shields.io/badge/Release-1.0.0-111317.svg?style=flat-square" alt="1.0.0">
    <img src="https://img.shields.io/badge/Platform-Linux%20%7C%20macOS-525866.svg?style=flat-square" alt="Linux and macOS">
  </p>

  <p>
    <a href="https://castor-eda.github.io/castor/">Live Site</a> ·
    <a href="https://github.com/castor-eda/castor/releases/tag/1.0.0">Downloads (1.0.0)</a> ·
    <a href="docs/quick-start.md">Quick Start</a> ·
    <a href="docs/designer-guide.md">Designer Guide</a> ·
    <a href="docs/lead-guide.md">Lead Guide</a> ·
    <a href="integrations/virtuoso/README.md">Virtuoso SKILL</a>
  </p>
</div>

---

## Why Castor Exists

Analog and mixed-signal design breaks standard Git in three places:

1. **Binary cellviews cannot be merged.** Two engineers saving the same `layout.oa` or `sch.oa` overwrite each other's work.
2. **Symlinks inside cellviews break OpenAccess.** Cadence tools check relative paths and write `.cdslck` files next to `.oa` databases, so naive symlink caches fail.
3. **PDKs and multi-IP chips bloat disks.** Cloning tens of gigabytes into every designer home directory wastes storage and slows down workspace setup.

Castor handles these constraints on top of plain Git repositories using two static, zero-CGO Go binaries (`castor` and `castord`).

---

## Install & Run

Install the latest static binaries (`castor` and `castord`) with SHA-256 verification:

```bash
curl -fsSL https://raw.githubusercontent.com/castor-eda/castor/main/install.sh | sh
```

Or download directly from [Releases (1.0.0)](https://github.com/castor-eda/castor/releases/tag/1.0.0) or build from source:

```bash
make build
./bin/castord --addr :8420 --db /var/lib/castor/castor.db \
  --lead-token "$CASTOR_LEAD_TOKEN" --admin-token "$CASTOR_ADMIN_TOKEN"
```

Create a workspace and lock a cellview before editing:

```bash
castor ws create -m castor.yaml ./chip_ws && cd ./chip_ws
castor co pll_analog/vco/layout
castor ci pll_analog/vco/layout -m "Tighten guard ring spacing"
castor release freeze tapeout-rc1
```

If you prefer zero-server mode on GitHub, GitLab, or Forgejo, set `lock_backend.type: lfs` in `castor.yaml` to use standard Git LFS File Locking.

---

## How It Works

```mermaid
flowchart LR
    Designer["Designer CLI / Virtuoso SKILL"] --> CLI["castor CLI"]
    CLI --> Cache["2-Tier Cache (RO cds.lib / 0444 Hardlink + CoW)"]
    CLI --> Git["Git + Git LFS"]
    CLI --> Server["castord (SQLite + RBAC + Web UI)"]
    Server --> Catalog["IP Catalog FSM & Where-Used"]
    CLI --> Seal["SHA-256 Freeze Seal & BOM"]
```

- **One lock per cellview:** Checking out a cellview locks the whole directory (`master.tag`, `data.dm`, `*.oa`) and checks that your local branch is not behind `origin`.
- **2-tier OpenAccess-safe cache:** Read-only PDKs map straight to the shared cache in `cds.lib`. Editable IPs materialize `0444` hardlinks that split into a fresh `0644` writable inode only on `castor co`, leaving the shared cache untouched.
- **OpenAccess hygiene:** `castor ci` refuses to commit if `.cdslck` or `.sLK` files are still on disk (unless `--force` is passed) and stages deleted files cleanly.
- **IP catalog and release gates:** Track releases from `DRAFT` through `DRC_CLEAN`, `LVS_CLEAN`, `VERIFIED`, `TAPEOUT_READY`, and immutable `FROZEN`, enforce `min_state` in `castor.yaml`, and query `where-used` across projects.
- **Tapeout freeze and verify:** Hash every tracked file into an immutable SHA-256 seal (`castor release freeze` / `verify`) and export Markdown or JSON Bills of Materials from `castor.lock`.
- **Virtuoso SKILL integration:** Uses Cadence's public SKILL APIs (`cdsLibMgr.il` and `PreAutoCheckOut` in `integrations/virtuoso/`) instead of closed partner C-GDM `libgdm` APIs. Note: host `castord`'s SQLite database on local block storage or SSD, never on NFS or EFS.

---

## CLI Reference

| Command | What it does |
| :--- | :--- |
| `castor init` | Write starter `castor.yaml`, `.gitignore`, and `.gitattributes` |
| `castor ws create` / `update` | Resolve IP DAG, refresh cache hardlinks, and generate `cds.lib` |
| `castor co <lib>/<cell>/<view>` | Lock cellview and Copy-on-Write to `0644` (`--all-views` rolls back atomically on conflict) |
| `castor ci <lib>/<cell>/<view> -m msg` | Check `.cdslck` hygiene, commit, push with `--autostash` rebase, unlock, restore `0444` |
| `castor cancel <lib>/<cell>/<view>` | Discard local edits, restore `0444`, and release lock |
| `castor history` / `diff` | Show cellview commit log and stat diffs |
| `castor catalog list` / `publish` / `promote` | Query or advance IP release gates |
| `castor where-used <ip>` | List projects consuming an IP block |
| `castor release freeze` / `verify` | Seal clean workspace and verify SHA-256 checksums |
| `castor bom` / `doctor` | Export tapeout BOM or verify tools, cache, and server health |

Pass `--json` to any command for machine-readable output.

---

## Documentation

- [Quick Start](docs/quick-start.md)
- [Designer Guide](docs/designer-guide.md)
- [Lead & IP Catalog Guide](docs/lead-guide.md)
- [Admin & Security Guide](docs/admin-security.md)
- [Virtuoso SKILL Setup](integrations/virtuoso/README.md)
- [FAQ](docs/faq.md)

## License

Apache-2.0. See [LICENSE](LICENSE).
