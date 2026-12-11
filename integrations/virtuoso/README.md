# Cadence Virtuoso Integration

Castor integrates with Cadence Virtuoso using public SKILL APIs (`cdsLibMgr.il`, `lmgrCreateMenuItem`, and `ddRegTrigger("PreAutoCheckout")`) calling the `castor --json` CLI.

## Setup

1. Ensure `castor` is in your `$PATH` before launching Virtuoso.
2. Load the SKILL files from your `.cdsinit`:

```lisp
let((csSkillDir)
    csSkillDir = "/path/to/castor/integrations/virtuoso"
    loadi(strcat(csSkillDir "/castor.il"))
    loadi(strcat(csSkillDir "/triggers.il"))
)
```

3. Copy or include `cdsLibMgr.il` in your Virtuoso working directory or `$CDS_SITE` path so the Library Manager loads the `Castor` context menu on cellviews.
