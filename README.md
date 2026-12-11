<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/castor-banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/castor-banner-light.svg">
    <img alt="Castor: Open-Source IC Design Data & IP Lifecycle Management" src="assets/castor-banner-light.svg" width="100%">
  </picture>

  <p>
    <img src="assets/castor-mascot.png" alt="Castor Mascot" width="112"><br>
    <strong>Git-native cellview locking, OpenAccess Copy-on-Write cache, IP release gates, and SHA-256 tapeout seals.</strong><br>
    Two static zero-CGO Go binaries (<code>castor</code> and <code>castord</code>) for analog, mixed-signal, and open-EDA teams.
  </p>

  <p>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-D9531E.svg?style=flat-square" alt="Apache-2.0 License"></a>
    <img src="https://img.shields.io/badge/Go-1.25%20(CGO%3D0)-1B8A5A.svg?style=flat-square" alt="Go 1.25">
    <img src="https://img.shields.io/badge/Release-v0.2.0-0C0D0E.svg?style=flat-square" alt="v0.2.0">
    <img src="https://img.shields.io/badge/Platform-Linux%20%7C%20macOS-4A4E57.svg?style=flat-square" alt="Linux and macOS">
  </p>

  <p>
    <a href="docs/quick-start.md">Quick Start</a> ·
    <a href="docs/designer-guide.md">Designer Guide</a> ·
    <a href="docs/lead-guide.md">Lead &amp; Catalog Guide</a> ·
    <a href="integrations/virtuoso/README.md">Virtuoso SKILL</a> ·
    <a href="https://castor-eda.github.io/castor/">Showcase Page</a>
  </p>
</div>

---

## Quickstart

```bash
make build
./bin/castord --addr :8420 --db ./castor.db --lead-token lead-secret --admin-token admin-secret
```

In a designer terminal:

```bash
castor ws create -m castor.yaml ./chip_ws && cd ./chip_ws
castor co pll_analog/vco/layout
castor ci pll_analog/vco/layout -m "Update VCO varactor array"
castor release freeze tapeout-rc1
```

---

## Architecture

```mermaid
flowchart LR
    Designer["Designer CLI / Virtuoso SKILL"] --> CLI["castor (Go CLI)"]
    CLI --> Cache["2-Tier Cache (RO cds.lib / 0444 Hardlink + CoW)"]
    CLI --> Git["Git + Git LFS"]
    CLI --> Server["castord (SQLite + RBAC + Web UI)"]
    Server --> Catalog["IP Catalog FSM & Where-Used"]
    CLI --> Seal["SHA-256 Freeze Seal & Tapeout BOM"]
```

---

## Capabilities

| Area | What Castor Provides |
| :--- | :--- |
| **Atomic CellView Locking** | Locks an entire OpenAccess directory (`master.tag`, `data.dm`, `*.oa`) or open-EDA view (`Xschem`, `Magic`, `KLayout`) via `castord`, Git LFS Locking, or local `flock`. |
| **2-Tier OA-Safe Cache** | `readonly` IPs map directly from shared cache in `cds.lib`; `editable` IPs materialize `0444` hardlinks and Copy-on-Write to a fresh `0644` inode on `castor co`. |
| **OpenAccess Hygiene** | Blocks `castor ci` when active `.cdslck` or `.sLK` files are present (unless `--force`), and ships `.gitignore` / `.gitattributes` templates. |
| **IP Catalog & Release Gates** | Monotonic 7-state FSM (`DRAFT` to immutable `FROZEN`) enforced via `min_state` gates in `castor.yaml`. |
| **Where-Used & Tapeout Seal** | Tracks project IP dependencies, exports Markdown/JSON BOMs from `castor.lock`, and verifies SHA-256 freeze seals before foundry handoff. |
| **Control Plane & Virtuoso** | Self-contained 4-tab Web UI inside `castord` plus public SKILL integration (`cdsLibMgr.il` and `PreAutoCheckout`). |

---

## CLI Reference

| Command | Purpose |
| :--- | :--- |
| `castor init` | Scaffold `castor.yaml`, `.gitignore`, and `.gitattributes` |
| `castor ws create` / `update` | Resolve IP DAG, sync cache hardlinks, and generate `cds.lib` |
| `castor co <lib>/<cell>/<view>` | Lock cellview and Copy-on-Write to `0644` (`--all-views` supported) |
| `castor ci <lib>/<cell>/<view> -m msg` | Verify `.cdslck` hygiene, commit, push, unlock, and restore `0444` |
| `castor cancel <lib>/<cell>/<view>` | Discard local edits, restore `0444`, and release lock |
| `castor history` / `diff` | View cellview commit history and stat diffs |
| `castor catalog list` / `publish` / `promote` | Query or advance IP release FSM states |
| `castor where-used <ip>` | List projects consuming an IP block |
| `castor release freeze` / `verify` | Create and validate SHA-256 tapeout seals |
| `castor bom` / `doctor` | Export tapeout BOM or verify tools, cache, and server health |

Pass `--json` to any command for structured JSON output.

---

## Documentation

- [Quick Start](docs/quick-start.md)
- [Designer Guide](docs/designer-guide.md)
- [Project Lead & IP Catalog Guide](docs/lead-guide.md)
- [Admin & Security Guide](docs/admin-security.md)
- [Virtuoso SKILL Setup](integrations/virtuoso/README.md)
- [FAQ](docs/faq.md)

## License

Apache-2.0. See [LICENSE](LICENSE).
