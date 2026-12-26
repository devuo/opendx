----------------------------- MODULE DriverCases ----------------------------
EXTENDS Results, TLC

\* A pending answer is absent from the scoring input. The other three
\* representatives are N/A, Sometimes and Often.
Rating(p) == CASE ratings[p] = "pending" -> 9
               [] ratings[p] = "NA" -> 0
               [] ratings[p] = "other" -> 3
               [] OTHER -> 4
Emit == (phase = "Closed" /\ prior = Minimum /\ currentTeam = Team
         /\ frozenTeam = Team /\ currentText = "original" /\ frozenText = currentText) =>
    LET result == Read("web", FALSE).aggregate
        visible == result # Hidden("web")
    IN PrintT(<<"opendx", Rating(1), Rating(2), Rating(3), Rating(4), visible,
                IF visible THEN result.count ELSE 0, IF visible THEN result.positive ELSE 0>>)
=============================================================================
