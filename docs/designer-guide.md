# Designer Guide

## Daily Workflow

1. **Create or update your workspace:**
   ```bash
   castor ws create -m castor.yaml ./chip_ws
   castor ws update
   ```
   All unlocked files in editable IPs are kept at `0444` read-only hardlinks to the shared cache. Read-only IPs point straight to the cache in `cds.lib`.

2. **Check out a cellview before editing:**
   ```bash
   castor co pll_analog/vco/layout
   ```
   Castor verifies your local tree is not stale against `origin`, acquires the lock, and runs Copy-on-Write so the cellview becomes writable (`0644`) on a fresh inode.
   To check out every view under a cell (`schematic`, `symbol`, `layout`):
   ```bash
   castor co pll_analog/vco --all-views
   ```

3. **Inspect local state and history:**
   ```bash
   castor status
   castor locks
   castor history pll_analog/vco/layout -n 10
   castor diff pll_analog/vco/layout --from HEAD~1 --to HEAD
   ```

4. **Save, close in Virtuoso, and check in:**
   ```bash
   castor ci pll_analog/vco/layout -m "Tighten guard ring spacing"
   ```
   Castor checks for active `.cdslck` or `.sLK` files before committing so unsaved edits are never pushed by mistake. After pushing, it unlocks the cellview and restores `0444`.

5. **Discard local edits:**
   ```bash
   castor cancel pll_analog/vco/layout
   ```

## OpenAccess Hygiene

Run `castor init` inside an IP repository to generate `.gitignore` and `.gitattributes` templates that exclude `.cdslck*`, `cds.log*`, `psf/`, `netlist/`, `svdb/`, and mark `*.oa`, `*.gds`, `*.oas` for Git LFS.
