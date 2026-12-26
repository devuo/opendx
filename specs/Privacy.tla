------------------------------ MODULE Privacy -------------------------------
EXTENDS Naturals, FiniteSets

CONSTANT Minimum
ASSUME Minimum >= 3

\* Two named Comments on the same item. Both are recorded at close.
\* A Limited author moves between Platform and Design. Their recorded
\* Team's immediate parent and the viewer's Team can change independently.
Authors == {"Platform", "Design"}
Parents == {"Engineering", "Business", "none"}
Viewers == Authors \cup Parents \cup {"Root", "Sibling"}
VARIABLES closed, recorded, author, viewer, parent, cohort, admin
vars == <<closed, recorded, author, viewer, parent, cohort, admin>>

Init ==
    /\ closed = FALSE
    /\ recorded \in Authors /\ author = recorded
    /\ viewer \in Viewers /\ parent \in Parents
    /\ cohort \in (Minimum - 1)..Minimum
    /\ admin \in BOOLEAN

Close ==
    /\ ~closed /\ closed' = TRUE
    /\ UNCHANGED <<recorded, author, viewer, parent, cohort, admin>>
MoveAuthor ==
    /\ author' \in Authors
    /\ UNCHANGED <<closed, recorded, viewer, parent, cohort, admin>>
MoveViewer ==
    /\ viewer' \in Viewers
    /\ UNCHANGED <<closed, recorded, author, parent, cohort, admin>>
Reparent ==
    /\ parent' \in Parents
    /\ UNCHANGED <<closed, recorded, author, viewer, cohort, admin>>
ChangeRole ==
    /\ admin' = ~admin
    /\ UNCHANGED <<closed, recorded, author, viewer, parent, cohort>>

Next == Close \/ MoveAuthor \/ MoveViewer \/ Reparent \/ ChangeRole
Spec == Init /\ [][Next]_vars

\* Each read is a fresh logical projection. The subset contains only
\* Team IDs relevant to this pair of Comments. "none" is never a Team.
AllowedTeams ==
    IF viewer = "none" THEN {}
    ELSE {viewer} \cup (IF parent = viewer THEN {recorded} ELSE {})
Visible ==
    IF ~closed THEN {}
    ELSE {"Global"} \cup (IF recorded \in AllowedTeams THEN {"Limited"} ELSE {})

\* The web detail and get_comments expose named Comments. Table counts
\* are Snapshot-wide despite the score filter. CSV never includes bodies.
\* Driver Vote counts require a rankable cohort (including NA ratings).
TableCount(kind, filtered) ==
    IF ~closed \/ (kind = "Driver" /\ cohort < Minimum) THEN [hidden |-> TRUE]
    ELSE [count |-> Cardinality(Visible)]
Bodies(channel) == IF channel = "CSV" THEN {} ELSE Visible

TypeOK ==
    /\ closed \in BOOLEAN /\ recorded \in Authors /\ author \in Authors
    /\ viewer \in Viewers /\ parent \in Parents /\ admin \in BOOLEAN
    /\ cohort \in (Minimum - 1)..Minimum

\* Oracle expressed from the author's perspective, independently of
\* limitedCommentTeams, which enumerates the viewer's direct children.
Authorized == viewer = recorded \/ (parent # "none" /\ viewer = parent)
NamedVisibility ==
    /\ Bodies("CSV") = {}
    /\ \A channel \in {"web","MCP"} :
        /\ ("Global" \in Bodies(channel)) <=> closed
        /\ ("Limited" \in Bodies(channel)) <=> (closed /\ Authorized)

CountsMatchAudience ==
    \A k \in {"Driver", "CSAT"}, f \in BOOLEAN :
        IF closed /\ (k = "CSAT" \/ cohort >= Minimum)
        THEN TableCount(k,f) = [count |-> IF Authorized THEN 2 ELSE 1]
        ELSE TableCount(k,f) = [hidden |-> TRUE]

RecordedTeamStable == [][recorded' = recorded]_vars
NoRoleOrAuthorOverride == [][(ChangeRole \/ MoveAuthor) => Visible' = Visible]_vars
=============================================================================
