------------------------------ MODULE CloseCases ----------------------------
EXTENDS ClosePolicy, TLC

\* One representative per input to the Go decision, omitting directory
\* churn and pending requests that do not affect that decision.
Emit == (state = "Open" /\ live = frozen /\ ~pending) =>
    PrintT(<<"opendx", frozen, completed, weeks, day, CanClose, Overdue>>)
=============================================================================
