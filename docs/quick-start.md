# Quick Start

## 1. Build Binaries

```bash
make build
```

This creates static `CGO_ENABLED=0` binaries at `bin/castor` and `bin/castord`.

## 2. Start the Control Plane Server

For teams using centralized locks, IP catalog gates, and where-used tracking:

```bash
./bin/castord \
  --addr :8420 \
  --db ./castor.db \
  --lead-token "$CASTOR_LEAD_TOKEN" \
  --admin-token "$CASTOR_ADMIN_TOKEN"
```

Open `http://localhost:8420` to inspect active locks, IP releases, where-used mappings, and the audit log.

If you prefer zero-server mode on GitHub, GitLab, or Forgejo, set `lock_backend.type: lfs` in `castor.yaml`.

## 3. Create a Manifest (`castor.yaml`)

```yaml
version: 1
project: chip_top
lock_backend:
  type: server
  url: http://localhost:8420
cache:
  dir: ~/.castor/cache
ips:
  - name: pdk_base
    repo: https://git.example.com/eda/pdk-base.git
    ref: v1.0.0
    mode: readonly
    min_state: DRC_CLEAN
    libraries:
      - name: pdk_devices
        path: libs/pdk_devices
  - name: pll_core
    repo: https://git.example.com/analog/pll-core.git
    ref: main
    mode: editable
    libraries:
      - name: pll_analog
        path: oa/pll_analog
```

## 4. Create a Workspace

```bash
castor ws create -m castor.yaml ./chip_ws
cd ./chip_ws
castor doctor
```
