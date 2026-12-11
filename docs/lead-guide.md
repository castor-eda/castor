# Project Lead & IP Catalog Guide

## Release Lifecycle FSM

Releases in `castord` progress monotonically through seven states:

`DRAFT -> REVIEW -> DRC_CLEAN -> LVS_CLEAN -> VERIFIED -> TAPEOUT_READY -> FROZEN`

Once a release reaches `FROZEN`, any further state change is rejected (`409 Conflict`).

## Publishing & Promoting Releases

Set `CASTOR_LEAD_TOKEN` (or `CASTOR_ADMIN_TOKEN`) in your environment:

```bash
castor catalog publish \
  --ip pdk_base \
  --version v1.0.0 \
  --repo https://git.example.com/eda/pdk-base.git \
  --commit 9a8b7c6d \
  --state DRAFT \
  --notes "Initial foundry drop"

castor catalog promote --ip pdk_base --version v1.0.0 --to DRC_CLEAN
castor catalog list --ip pdk_base
```

## Enforcing Release Gates

Add `min_state` to an IP entry in `castor.yaml`:

```yaml
ips:
  - name: pdk_base
    repo: https://git.example.com/eda/pdk-base.git
    ref: v1.0.0
    mode: readonly
    min_state: DRC_CLEAN
```

`castor ws create`, `castor ws update`, and `castor release freeze` refuse to proceed if `pdk_base@v1.0.0` is missing from the catalog or below `DRC_CLEAN`.

## Where-Used & Tapeout Freeze

Find all chip projects consuming an IP:

```bash
castor where-used pll_core
```

Generate a tapeout Bill of Materials or an immutable SHA-256 freeze seal:

```bash
castor bom --format md
castor release freeze tapeout-rc1
castor release verify castor-freeze-tapeout-rc1.json
```
