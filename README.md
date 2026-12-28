# Castor

**OpenAccess design data management, built on Git.**

[Live site](https://castor.vibeapp.click) | [Live demo](https://castor.vibeapp.click/demo) | [Releases (3.0.0)](https://github.com/castor-eda/castor/releases/tag/3.0.0) | [Quick start](docs/quick-start.md) | [Virtuoso SKILL](integrations/virtuoso/README.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/castor-banner-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="assets/castor-banner-light.svg">
  <img alt="Castor: OpenAccess design data management on Git" src="assets/castor-banner-light.svg" width="100%">
</picture>

Analog and mixed-signal design breaks plain Git in three places: binary `.oa` cellviews cannot be merged, symlinks inside cellviews break Cadence OpenAccess tools, and cloning multi-gigabyte PDKs into every designer workspace wastes disk and setup time.

Castor solves these constraints on top of standard Git repositories using two static, zero-CGO Go binaries (`castor` and `castord`).

## Install

Install the latest static binaries (`castor` and `castord`) with SHA-256 verification:

```sh
curl -fsSL https://raw.githubusercontent.com/castor-eda/castor/main/install.sh | sh
```

Or download directly from [Releases (3.0.0)](https://github.com/castor-eda/castor/releases/tag/3.0.0) or build from source:

```sh
make build
./bin/castord --addr :8420 --db /var/lib/castor/castor.db --lock-ttl 24h --acl acl.yaml \
  --lead-token "$CASTOR_LEAD_TOKEN" --admin-token "$CASTOR_ADMIN_TOKEN"
```

At a remote site, run `castord` in edge proxy mode:

```sh
./bin/castord --addr :8420 --upstream https://primary.internal:8420 --edge-ttl 15s
```

Create a workspace and lock a cellview before editing:

```sh
castor ws create -m castor.yaml ./chip_ws && cd ./chip_ws
castor co pll_analog/vco/layout
castor ci pll_analog/vco/layout -m "Tighten guard ring spacing"
castor release freeze tapeout-rc1
```

For zero-server mode on GitHub, GitLab, or Forgejo, set `lock_backend.type: lfs` in `castor.yaml` to use standard Git LFS File Locking.

## How it works

- **One lock per cellview:** Checking out a cellview locks the whole directory (`master.tag`, `data.dm`, `*.oa`) and checks that your local branch is not behind `origin`.
- **2-tier OpenAccess-safe cache:** Read-only PDKs map straight to the shared cache in `cds.lib`. Editable IPs materialize `0444` hardlinks that split into a fresh `0644` writable inode only on `castor co`, leaving the shared cache untouched.
- **OpenAccess hygiene:** `castor ci` refuses to commit if `.cdslck` or `.sLK` files are still on disk (unless `--force` is passed) and stages deleted files cleanly.
- **IP catalog and release gates:** Track releases from `DRAFT` through `DRC_CLEAN`, `LVS_CLEAN`, `VERIFIED`, `TAPEOUT_READY`, and immutable `FROZEN`, enforce `min_state` in `castor.yaml`, and query `where-used` across projects.
- **Tapeout freeze and verify:** Hash every tracked file into an immutable SHA-256 seal (`castor release freeze` / `verify`) and export Markdown or JSON Bills of Materials from `castor.lock`.
- **Local designer GUI (`castor ui`):** Launch a zero-dependency local web workspace UI on `127.0.0.1:8421` to check out, check in, cancel, and inspect `.cdslck` files without touching the CLI.
- **Named chip configurations (`castor config switch`):** Define `configs:` profiles in `castor.yaml` to switch per-IP refs, modes, and release gates in one command.
- **Cellview-level ACLs (`castord --acl acl.yaml`):** Enforce per-actor glob rules (`contractor_*` -> `pll_analog/vco/*` allow, `bandgap/*` deny) on lock, unlock, and renew operations.
- **Multi-site edge proxy (`castord --upstream`):** Serve local read-through TTL caches at remote design sites while forwarding writes to the primary `castord` and invalidating cache automatically.
- **Lock TTL and live control plane:** Set optional per-checkout (`castor co --ttl 8h`) or server-wide (`castord --lock-ttl 24h`) lock TTLs with automatic expiry and `/api/v1/locks/renew`. `castord` streams live updates over SSE (`/api/v1/events`) and exports Prometheus metrics at `/metrics`.
- **Virtuoso SKILL integration:** Uses Cadence's public SKILL APIs (`cdsLibMgr.il` and `PreAutoCheckOut` in `integrations/virtuoso/`) instead of closed partner C-GDM `libgdm` APIs. Host `castord`'s SQLite database on local block storage or SSD, never on NFS or EFS.

## CLI reference

| Command | What it does |
| :--- | :--- |
| `castor init` | Write starter `castor.yaml`, `.gitignore`, and `.gitattributes` |
| `castor ws create` / `update` | Resolve IP DAG, refresh cache hardlinks, and generate `cds.lib` |
| `castor co <lib>/<cell>/<view>` | Lock cellview and Copy-on-Write to `0644` (`--all-views`, `--ttl`) |
| `castor ci <lib>/<cell>/<view> -m msg` | Check `.cdslck` hygiene, commit, push with `--autostash` rebase, unlock, restore `0444` |
| `castor cancel <lib>/<cell>/<view>` | Discard local edits, restore `0444`, and release lock |
| `castor status` / `locks --stale` | Inspect local checkouts, `.cdslck` warnings, and stale locks |
| `castor ui` | Launch the local designer workspace GUI (`127.0.0.1:8421`) |
| `castor config list` / `switch` | List or switch named chip configurations in `castor.yaml` |
| `castor cache gc` | Prune expired snapshot directories from the shared cache (`--dry-run`, `--max-age`) |
| `castor history` / `diff` | Show cellview commit log and stat diffs |
| `castor catalog list` / `publish` / `promote` | Query or advance IP release gates |
| `castor where-used <ip>` | List projects consuming an IP block |
| `castor release freeze` / `verify` | Seal clean workspace and verify SHA-256 checksums |
| `castor bom` / `doctor` | Export tapeout BOM or verify tools, cache, and server health |

Pass `--json` to any command for machine-readable output.

## Documentation

- [Quick start](docs/quick-start.md)
- [Designer guide](docs/designer-guide.md)
- [Lead & IP catalog guide](docs/lead-guide.md)
- [Admin & security guide](docs/admin-security.md)
- [Virtuoso SKILL setup](integrations/virtuoso/README.md)
- [FAQ](docs/faq.md)

## License

Apache-2.0. See [LICENSE](LICENSE).
