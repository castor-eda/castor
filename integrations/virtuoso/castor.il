;; Castor Cadence Virtuoso SKILL Bridge

procedure(csShellQuote(str)
    let((escaped)
        escaped = buildString(parseString(str "'") "'\\''")
        strcat("'" escaped "'")
    )
)

procedure(csRunCLI(argsList)
    let((cmd cid chunk output status)
        cmd = strcat("castor --json " buildString(mapcar('csShellQuote argsList) " "))
        cid = ipcBeginProcess(cmd)
        output = ""
        while(ipcIsAliveProcess(cid)
            when(chunk = ipcReadProcess(cid 1)
                output = strcat(output chunk)
            )
        )
        ipcWaitForProcess(cid)
        while(chunk = ipcReadProcess(cid 1)
            output = strcat(output chunk)
        )
        status = ipcGetExitStatus(cid)
        list(status output)
    )
)

procedure(csExtractJsonField(jsonStr field)
    let((pat pos rest endPos val)
        pat = strcat("\"" field "\"")
        pos = nindex(jsonStr pat)
        when(pos
            rest = substring(jsonStr pos + strlen(pat))
            pos = nindex(rest ":")
            when(pos
                rest = substring(rest pos + 1)
                while(and(strlen(rest) > 0 equal(substring(rest 1 1) " "))
                    rest = substring(rest 2)
                )
                if(equal(substring(rest 1 1) "\"") then
                    rest = substring(rest 2)
                    endPos = nindex(rest "\"")
                    when(endPos
                        val = substring(rest 1 endPos - 1)
                    )
                else
                    val = car(parseString(rest ",}\n"))
                )
            )
        )
        val
    )
)

procedure(csShowBox(title msg @optional (dialogType 'information))
    hiDisplayAppDBox(
        ?name 'csInfoDialog
        ?dboxBanner title
        ?dboxText msg
        ?dialogType dialogType
        ?dialogStyle 'modeless
        ?buttonLayout 'Close
    )
)

procedure(csRefreshLibMgr()
    when(isCallable('ddsUpdateSyncWithForm)
        ddsUpdateSyncWithForm()
    )
)

procedure(csCheckout(lib cell view)
    let((target res status output errMsg)
        target = sprintf(nil "%s/%s/%s" lib cell view)
        res = csRunCLI(list("co" target))
        status = car(res)
        output = cadr(res)
        if(status == 0 then
            csRefreshLibMgr()
            t
        else
            errMsg = csExtractJsonField(output "error")
            unless(errMsg errMsg = output)
            csShowBox("Castor Checkout Failed" errMsg 'error)
            nil
        )
    )
)

procedure(csCheckin(lib cell view)
    let((target msgField form ok msg res status output errMsg)
        target = sprintf(nil "%s/%s/%s" lib cell view)
        msgField = hiCreateStringField(
            ?name 'csCommitMsg
            ?prompt "Commit message"
            ?value sprintf(nil "Update %s" target)
        )
        form = hiCreateAppForm(
            ?name 'csCheckinForm
            ?formTitle sprintf(nil "Check In %s" target)
            ?fields list(msgField)
            ?buttonLayout 'OKCancel
        )
        ok = hiDisplayForm(form)
        when(ok
            msg = form->csCommitMsg->value
            when(or(!msg equal(msg ""))
                msg = sprintf(nil "Update %s" target)
            )
            res = csRunCLI(list("ci" target "-m" msg))
            status = car(res)
            output = cadr(res)
            if(status == 0 then
                csRefreshLibMgr()
                csShowBox("Castor" strcat("Checked in " target))
                t
            else
                errMsg = csExtractJsonField(output "error")
                unless(errMsg errMsg = output)
                csShowBox("Castor Checkin Failed" errMsg 'error)
                nil
            )
        )
    )
)

procedure(csCancelCheckout(lib cell view)
    let((target confirm res status output errMsg)
        target = sprintf(nil "%s/%s/%s" lib cell view)
        confirm = hiDisplayAppDBox(
            ?name 'csCancelConfirm
            ?dboxBanner "Cancel Checkout"
            ?dboxText strcat("Discard local edits and unlock " target "?")
            ?dialogType 'warning
            ?buttonLayout 'OKCancel
        )
        when(confirm
            res = csRunCLI(list("cancel" target))
            status = car(res)
            output = cadr(res)
            if(status == 0 then
                csRefreshLibMgr()
                csShowBox("Castor" strcat("Canceled checkout for " target))
                t
            else
                errMsg = csExtractJsonField(output "error")
                unless(errMsg errMsg = output)
                csShowBox("Castor Cancel Failed" errMsg 'error)
                nil
            )
        )
    )
)

procedure(csShowHistory(lib cell view)
    let((target res output)
        target = sprintf(nil "%s/%s/%s" lib cell view)
        res = csRunCLI(list("history" target "-n" "10"))
        output = cadr(res)
        csShowBox(strcat("Castor History: " target) output)
    )
)

procedure(csShowLocks()
    let((res output)
        res = csRunCLI(list("locks"))
        output = cadr(res)
        csShowBox("Castor Active Locks" output)
    )
)

procedure(csUpdateWorkspace()
    let((res status output errMsg)
        res = csRunCLI(list("ws" "update"))
        status = car(res)
        output = cadr(res)
        if(status == 0 then
            csRefreshLibMgr()
            csShowBox("Castor" "Workspace updated.")
        else
            errMsg = csExtractJsonField(output "error")
            unless(errMsg errMsg = output)
            csShowBox("Castor Update Failed" errMsg 'error)
        )
    )
)
