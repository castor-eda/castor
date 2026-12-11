;; Castor Library Manager Context Menu Registration

procedure(csMenuCheckoutCB(menuName lib cell view file cat)
    when(and(lib cell view)
        csCheckout(lib cell view)
    )
)

procedure(csMenuCheckinCB(menuName lib cell view file cat)
    when(and(lib cell view)
        csCheckin(lib cell view)
    )
)

procedure(csMenuCancelCB(menuName lib cell view file cat)
    when(and(lib cell view)
        csCancelCheckout(lib cell view)
    )
)

procedure(csMenuHistoryCB(menuName lib cell view file cat)
    when(and(lib cell view)
        csShowHistory(lib cell view)
    )
)

procedure(csMenuLocksCB(menuName lib cell view file cat)
    csShowLocks()
)

procedure(csMenuUpdateCB(menuName lib cell view file cat)
    csUpdateWorkspace()
)

when(isCallable('lmgrCreateMenuItem)
    lmgrCreateMenuItem("csMenuCheckout" "simple" '(("label" "Castor: Check Out") ("callback" ("csMenuCheckoutCB"))))
    lmgrCreateMenuItem("csMenuCheckin"  "simple" '(("label" "Castor: Check In")  ("callback" ("csMenuCheckinCB"))))
    lmgrCreateMenuItem("csMenuCancel"   "simple" '(("label" "Castor: Cancel Checkout") ("callback" ("csMenuCancelCB"))))
    lmgrCreateMenuItem("csMenuHistory"  "simple" '(("label" "Castor: CellView History") ("callback" ("csMenuHistoryCB"))))
    lmgrCreateMenuItem("csMenuLocks"    "simple" '(("label" "Castor: Show Active Locks") ("callback" ("csMenuLocksCB"))))
    lmgrCreateMenuItem("csMenuUpdate"   "simple" '(("label" "Castor: Update Workspace") ("callback" ("csMenuUpdateCB"))))

    lmgrCreateMenuItem("csSubMenu" "cascade" '(
        ("label" "Castor")
        ("items" ("csMenuCheckout" "csMenuCheckin" "csMenuCancel" "csMenuHistory" "csMenuLocks" "csMenuUpdate"))
    ))

    lmgrInsertMenuItems("copySimpleButton" "CV" '(("csSubMenu")))
)
