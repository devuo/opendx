------------------------------ MODULE Delivery ------------------------------
EXTENDS Naturals

\* One persisted kickoff row and one scheduler, as in lifecycle_delivery.go.
\* GuardClose = FALSE replays the old race without expiry or exclusion.
CONSTANT GuardClose
ASSUME GuardClose \in BOOLEAN

\* attempted, status and closed live in SQLite. phase is volatile.
\* accepted counts Slack acceptances even if the response is lost.
\* late records starting a post after close, excluding posts already in flight.
VARIABLES attempted, status, closed, phase, accepted, late
vars == <<attempted, status, closed, phase, accepted, late>>

Init ==
    /\ attempted = FALSE /\ status = "" /\ closed = FALSE
    /\ phase = "idle"
    /\ accepted = 0 /\ late = FALSE

Move(src, dst) ==
    /\ phase = src /\ phase' = dst
    /\ UNCHANGED <<attempted, status, closed, accepted, late>>

Pending == ~attempted /\ status = ""
Tick == Pending /\ Move("idle", "opening")
OpenDM == Move("opening", "ready") \/ Move("opening", "idle")

\* The pending list can be stale by the time Slack opens the DM.
SkipExpired == status = "expired" /\ Move("ready", "idle")

MarkAttempt ==
    /\ phase = "ready" /\ Pending /\ phase' = "marked"
    /\ attempted' = TRUE /\ status' = "uncertain"
    /\ UNCHANGED <<closed, accepted, late>>

StartPost ==
    /\ phase = "marked" /\ phase' = "posting"
    /\ late' = (late \/ closed)
    /\ UNCHANGED <<attempted, status, closed, accepted>>

Accept ==
    /\ phase = "posting" /\ phase' = "accepted"
    /\ accepted' = accepted + 1
    /\ UNCHANGED <<attempted, status, closed, late>>

\* Losing the reply leaves the attempt uncertain in either branch.
Finish ==
    /\ phase \in {"posting", "accepted"} /\ phase' = "idle"
    /\ status' \in (IF phase = "accepted" THEN {"sent", "uncertain"}
                    ELSE {"failed", "uncertain"})
    /\ UNCHANGED <<attempted, closed, accepted, late>>

\* Only a definite HTTP 429 allows a retry. A crash can precede the reset.
RateLimit == Move("posting", "limited")
ResetAttempt ==
    /\ phase = "limited" /\ phase' = "idle"
    /\ attempted' = FALSE /\ status' = ""
    /\ UNCHANGED <<closed, accepted, late>>

\* All close paths acquire the guard before the closing transaction.
\* The scheduler holds it from the conditional claim through the post result.
Close ==
    /\ phase # "stopped" /\ ~closed
    /\ ~GuardClose \/ phase \in {"idle", "opening", "ready"}
    /\ closed' = TRUE
    /\ status' = (IF GuardClose /\ Pending THEN "expired" ELSE status)
    /\ UNCHANGED <<phase, attempted, accepted, late>>

Crash ==
    /\ phase # "stopped" /\ phase' = "stopped"
    /\ UNCHANGED <<attempted, status, closed, accepted, late>>

Restart == Move("stopped", "idle")

Next == Tick \/ OpenDM \/ SkipExpired \/ MarkAttempt \/ StartPost \/ Accept
        \/ Finish \/ RateLimit \/ ResetAttempt \/ Close \/ Crash \/ Restart
Spec == Init /\ [][Next]_vars

TypeOK ==
    /\ attempted \in BOOLEAN /\ closed \in BOOLEAN /\ late \in BOOLEAN
    /\ accepted \in Nat
    /\ status \in {"", "uncertain", "sent", "failed", "expired"}
    /\ phase \in {"idle", "opening", "ready", "marked", "posting",
                  "accepted", "limited", "stopped"}

AtMostOneAcceptance == accepted <= 1
NoKickoffAfterClose == ~late
NoPendingAfterClose == closed => ~Pending
ConfirmedOnlyIfAccepted == (status = "sent") => accepted = 1
=============================================================================
