------------------------------ MODULE Results -------------------------------
EXTENDS Naturals, FiniteSets

CONSTANTS People, Team, Mobile, Minimum
ASSUME /\ Team \subseteq People /\ Mobile \in People \ Team
       /\ Cardinality(Team) = Minimum /\ Minimum > 1

\* One Driver in two Snapshots. The comparison has the same question key.
\* Moving Mobile to a different Team does not remove them from the survey.
VARIABLES phase, currentTeam, currentText, frozenTeam, frozenText, ratings, prior
vars == <<phase, currentTeam, currentText, frozenTeam, frozenText, ratings, prior>>
Teams == {Team, Team \cup {Mobile}}
Texts == {"original", "edited"}
Answers == {"NA", "favorable", "other"}
Channels == {"web", "MCP", "CSV"}

Init ==
    /\ phase = "Draft"
    /\ currentTeam \in Teams /\ currentText \in Texts
    /\ frozenTeam = {} /\ frozenText = ""
    /\ ratings = [p \in People |-> "pending"]
    /\ prior \in (Minimum - 1)..Minimum

Edit ==
    /\ currentTeam' \in Teams /\ currentText' \in Texts
    /\ UNCHANGED <<phase, frozenTeam, frozenText, ratings, prior>>

Open ==
    /\ phase = "Draft" /\ phase' = "Open"
    /\ frozenTeam' = currentTeam /\ frozenText' = currentText
    /\ UNCHANGED <<currentTeam, currentText, ratings, prior>>

Submit(p) ==
    /\ phase = "Open" /\ ratings[p] = "pending"
    /\ \E a \in Answers : ratings' = [ratings EXCEPT ![p] = a]
    /\ UNCHANGED <<phase, currentTeam, currentText, frozenTeam, frozenText, prior>>

Close ==
    /\ phase = "Open" /\ phase' = "Closed"
    /\ UNCHANGED <<currentTeam, currentText, frozenTeam, frozenText, ratings, prior>>

Next == Edit \/ Open \/ Close \/ (\E p \in People : Submit(p))
Spec == Init /\ [][Next]_vars

\* A filtered read selects historical Team IDs, then excludes non-applicable
\* ratings. The comparison count already reflects that period's own filter.
Cohort(filtered) == IF filtered THEN frozenTeam ELSE People
Completed(f) == {p \in Cohort(f) : ratings[p] # "pending"}
Applicable(f) == {p \in Completed(f) : ratings[p] # "NA"}
Score(f) == [positive |-> Cardinality({p \in Applicable(f) : ratings[p] = "favorable"}),
             count |-> Cardinality(Applicable(f))]
Hidden(c) == [marker |-> IF c = "MCP" THEN "null" ELSE "Hidden"]
Read(c, f) ==
    IF phase # "Closed" THEN [available |-> FALSE]
    ELSE LET score == Score(f)
             show == score.count >= Minimum
         IN [available |-> TRUE, wording |-> frozenText,
             aggregate |-> IF show THEN score ELSE Hidden(c),
             deltaVisible |-> show /\ prior >= Minimum]

TypeOK ==
    /\ phase \in {"Draft", "Open", "Closed"}
    /\ currentTeam \in Teams /\ currentText \in Texts
    /\ frozenTeam \in Teams \cup {{}} /\ frozenText \in Texts \cup {""}
    /\ ratings \in [People -> Answers \cup {"pending"}]
    /\ prior \in (Minimum - 1)..Minimum

ClosedOnly == \A c \in Channels, f \in BOOLEAN :
    Read(c,f).available <=> (phase = "Closed")

\* Independent expected sample, computed directly from the recorded answers.
ReleasePolicy == phase = "Closed" =>
    \A c \in Channels, f \in BOOLEAN :
        LET sample == {p \in People : /\ (~f \/ p \in frozenTeam)
                                      /\ ratings[p] \in {"favorable", "other"}}
            n == Cardinality(sample)
            result == Read(c,f)
            yes == Cardinality({p \in sample : ratings[p] = "favorable"})
        IN /\ result.wording = frozenText
           /\ result.aggregate = IF n < Minimum THEN Hidden(c)
                                  ELSE [positive |-> yes, count |-> n]
           /\ result.deltaVisible = (n >= Minimum /\ prior >= Minimum)

FreezeAtOpen == [][(phase = "Draft" /\ phase' = "Open") =>
    (frozenTeam' = currentTeam /\ frozenText' = currentText)]_vars
KeepOpening == [][phase # "Draft" => UNCHANGED <<frozenTeam, frozenText>>]_vars
FinalAnswers == [][\A p \in People :
    (phase # "Open" \/ ratings[p] # "pending") => ratings'[p] = ratings[p]]_vars
PublishedStable == [][phase = "Closed" =>
    (\A c \in Channels, f \in BOOLEAN : Read(c,f)' = Read(c,f))]_vars
=============================================================================
