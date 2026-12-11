;; Castor PreAutoCheckOut Trigger for Cadence Virtuoso

procedure(csPreAutoCheckoutTrigger(args)
    let((first lib cell view)
        first = car(args)
        cond(
            (and(first ddIsId(first))
                lib = first~>lib~>name
                cell = first~>cell~>name
                view = first~>view~>name
            )
            (and(stringp(nth(0 args)) stringp(nth(1 args)) stringp(nth(2 args)))
                lib = nth(0 args)
                cell = nth(1 args)
                view = nth(2 args)
            )
        )
        if(and(lib cell view) then
            csCheckout(lib cell view)
        else
            t
        )
    )
)

when(isCallable('ddRegTrigger)
    ddRegTrigger("PreAutoCheckOut" 'csPreAutoCheckoutTrigger 1)
)
