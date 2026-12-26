------------------------------ MODULE Snapshot ------------------------------
EXTENDS FiniteSets, Naturals

CONSTANTS People, Minimum
ASSUME Minimum \in 1..Cardinality(People)

\* One Draft may coexist with an older Open Snapshot. The empty set means
\* no Snapshot is open. An opening commits Respondents and kickoff together.
VARIABLES eligible, draft, frozen, running, approved
vars == <<eligible, draft, frozen, running, approved>>

\* approved is a history variable, independent of the persisted Draft flag.
\* Only an Admin's successful save grants approval. A failed tick revokes it.
Init ==
    /\ eligible \in SUBSET People
    /\ draft = "none"
    /\ frozen = {}
    /\ running = TRUE
    /\ approved = FALSE

DirectoryChange ==
    /\ running
    /\ eligible' \in SUBSET People
    /\ UNCHANGED <<draft, frozen, running, approved>>

Save ==
    /\ running
    /\ Cardinality(eligible) >= Minimum
    /\ draft' = "scheduled"
    /\ approved' = TRUE
    /\ UNCHANGED <<eligible, frozen, running>>

SendDate ==
    /\ draft = "scheduled"
    /\ draft' = "due"
    /\ UNCHANGED <<eligible, frozen, running, approved>>

Ready == running /\ draft = "due" /\ frozen = {}

Tick ==
    /\ Ready
    /\ IF Cardinality(eligible) >= Minimum
          THEN /\ draft' = "none"
               /\ frozen' = eligible
          ELSE /\ draft' = "paused"
               /\ frozen' = {}
    /\ approved' = FALSE
    /\ UNCHANGED <<eligible, running>>

Close ==
    /\ running /\ frozen # {}
    /\ frozen' = {}
    /\ UNCHANGED <<eligible, draft, running, approved>>

\* A stop before or after a SQLite transaction cannot partly commit it.
Stop ==
    /\ running /\ running' = FALSE
    /\ UNCHANGED <<eligible, draft, frozen, approved>>

Restart ==
    /\ ~running /\ running' = TRUE
    /\ draft' = draft
    /\ UNCHANGED <<eligible, frozen, approved>>

Next == DirectoryChange \/ Save \/ SendDate \/ Tick \/ Close \/ Stop \/ Restart
Spec == Init /\ [][Next]_vars /\ WF_vars(Tick)

TypeOK ==
    /\ eligible \subseteq People /\ frozen \subseteq People
    /\ draft \in {"none", "scheduled", "due", "paused"}
    /\ running \in BOOLEAN /\ approved \in BOOLEAN

MinimumAtOpen == frozen = {} \/ Cardinality(frozen) >= Minimum
RequiresApproval == approved <=> draft \in {"scheduled", "due"}
FrozenUntilClose == [][frozen # {} => frozen' \in {frozen, {}}]_vars
ValidSave == [][(draft # "scheduled" /\ draft' = "scheduled") =>
    (running /\ Cardinality(eligible) >= Minimum)]_vars
PauseOnShortfall == [][(Ready /\ Cardinality(eligible) < Minimum /\ draft' # draft) =>
    draft' = "paused"]_vars
ValidOpening == [][(frozen = {} /\ frozen' # {}) =>
    (Ready /\ approved /\ frozen' = eligible)]_vars
\* No promise that a previous Snapshot will close or a crashed server restart.
DueProgress == Ready ~> ~Ready
=============================================================================
