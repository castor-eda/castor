;; Castor PreAutoCheckout Trigger for Cadence Virtuoso

procedure(csPreAutoCheckoutTrigger(args)
    let((lib cell view)
        lib = nth(0 args)
        cell = nth(1 args)
        view = nth(2 args)
        if(and(lib cell view) then
            csCheckout(lib cell view)
        else
            t
        )
    )
)

when(isCallable('ddRegTrigger)
    ddRegTrigger("PreAutoCheckout" 'csPreAutoCheckoutTrigger 1)
)
