----------------------------- MODULE ClosePolicy ----------------------------
EXTENDS Naturals

\* ADR 0004. One Snapshot, Monday UTC = day zero. Counts stand for
\* distinct completed Responses. Partial surveys contribute nothing.
\* A legacy empty population can only qualify on time. New openings
\* require the minimum population in Snapshot.tla.
CONSTANTS Populations, UseLiveRoster
ASSUME /\ Populations \subseteq Nat /\ UseLiveRoster \in BOOLEAN

VARIABLES frozen, live, weeks, day, completed, state, pending, publications
vars == <<frozen, live, weeks, day, completed, state, pending, publications>>

\* Fridays, first Saturday, Mondays, second Saturday. Every elapsed-day
\* policy boundary falls on or between these representative instants.
Days == {0, 4, 5, 7, 11, 12, 14}
Rosters(n) == {n, n+1} \cup (IF n > 0 THEN {n-1} ELSE {})
Init ==
    /\ frozen \in Populations /\ live = frozen
    /\ weeks \in {1, 2} /\ day = 0 /\ completed = 0
    /\ state = "Open" /\ pending = FALSE /\ publications = 0

\* Normal mode mirrors SnapshotTiming.closeReason. The negative control
\* substitutes the current directory size for the Respondents at opening.
Denominator == IF UseLiveRoster THEN live ELSE frozen
CanClose == /\ state = "Open"
            /\ (day >= 5 \/ (Denominator > 0 /\ 100*completed >= 90*Denominator))
Deadline == 7*weeks - 3
Overdue == state = "Open" /\ day > Deadline

Advance ==
    /\ day' \in Days /\ day' > day
    /\ UNCHANGED <<frozen, live, weeks, completed, state, pending, publications>>
Directory ==
    /\ live' \in Rosters(frozen)
    /\ UNCHANGED <<frozen, weeks, day, completed, state, pending, publications>>

\* A request can be pending while the last Response commits. The guard
\* serializes Apply and Finish, and the winner commits publication once.
Request ==
    /\ state = "Open" /\ ~pending /\ pending' = TRUE
    /\ UNCHANGED <<frozen, live, weeks, day, completed, state, publications>>
Apply ==
    /\ pending /\ pending' = FALSE
    /\ IF CanClose
          THEN /\ state' = "Manual" /\ publications' = publications + 1
          ELSE UNCHANGED <<state, publications>>
    /\ UNCHANGED <<frozen, live, weeks, day, completed>>
Finish ==
    /\ state = "Open" /\ completed < frozen
    /\ completed' = completed + 1
    /\ IF completed' = frozen
          THEN /\ state' = "Automatic" /\ publications' = publications + 1
          ELSE UNCHANGED <<state, publications>>
    /\ UNCHANGED <<frozen, live, weeks, day, pending>>

Next == Advance \/ Directory \/ Request \/ Apply \/ Finish
Spec == Init /\ [][Next]_vars

TypeOK ==
    /\ frozen \in Populations /\ live \in Rosters(frozen)
    /\ weeks \in {1, 2} /\ day \in Days /\ completed \in 0..frozen
    /\ state \in {"Open", "Automatic", "Manual"} /\ pending \in BOOLEAN
    /\ publications \in Nat

\* Independent oracle: at most floor(10% of the original population)
\* may be outstanding. In particular 10/11 qualifies, 26/29 does not.
Enough == frozen > 0 /\ frozen - completed <= frozen \div 10
Eligible == state = "Open" /\ (day \notin {0,4} \/ Enough)
Availability == CanClose <=> Eligible
DeadlineIntact == Overdue <=> (state = "Open" /\
    (IF weeks = 1 THEN day \in {5,7,11,12,14} ELSE day \in {12,14}))
PublishedOnce == publications = IF state = "Open" THEN 0 ELSE 1
AutomaticAtFull == (state = "Automatic") <=> (frozen > 0 /\ completed = frozen)
ManualOnlyWhenEligible == [][(state = "Open" /\ state' = "Manual") =>
    (pending /\ ~pending' /\ Eligible /\ completed' = completed)]_vars
ManualProgress == [][(pending /\ ~pending' /\ Eligible) => state' = "Manual"]_vars
Finality == [][state # "Open" => UNCHANGED <<state, completed, publications>>]_vars
=============================================================================
