#!/bin/sh
# Exercise deliberate faults in isolated copies. A parse failure, timeout or
# unrelated counterexample must never be treated as a successful control.
set -eu
jar=$1
dir=bin/tlc-controls
mkdir -p "$dir"
check_violation() {
    module=$1
    config=$2
    invariant=$3
    log="$dir/$invariant.log"
    status=0
    java -XX:+UseParallelGC -Xmx512m -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$dir/states-$invariant" -config "specs/$config.cfg" \
        "$dir/$module.tla" >"$log" 2>&1 || status=$?
    if [ "$status" -ne 12 ] || ! grep -Fq "Error: Invariant $invariant is violated." "$log"; then
        cat "$log"
        echo "Expected a counterexample for $invariant" >&2
        exit 1
    fi
    echo "Detected $invariant violation. Trace in $log"
}

sed "s/draft' = draft$/draft' = IF draft = \"paused\" THEN \"due\" ELSE draft/" \
    specs/Snapshot.tla >"$dir/Snapshot.tla"
check_violation Snapshot Snapshot RequiresApproval

cp specs/Delivery.tla "$dir/Delivery.tla"
check_violation Delivery LateKickoff NoKickoffAfterClose

# Incorrectly count N/A ratings toward the publication threshold.
sed 's/show == score.count >= Minimum/show == Cardinality(Completed(f)) >= Minimum/' \
    specs/Results.tla >"$dir/Results.tla"
check_violation Results Results ReleasePolicy

# Incorrectly let Admins read every Limited Comment.
sed 's/IF recorded /IF admin \\\/ recorded /' specs/Privacy.tla >"$dir/Privacy.tla"
check_violation Privacy Privacy NamedVisibility

cp specs/ClosePolicy.tla "$dir/ClosePolicy.tla"
check_violation ClosePolicy ClosePolicyLiveRoster Availability
