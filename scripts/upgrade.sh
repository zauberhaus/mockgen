#!/usr/bin/env bash
# Upgrade the Go module dependencies in go.mod and the GitHub Actions used by
# the workflows, tidy, and verify the result still builds and passes the tests.
# Usage: upgrade.sh [-c|--check] [-p|--patch] [-n|--no-test] [-g|--go-only]
#                   [-a|--actions-only] [-m|--min-age DAYS] [-h|--help]
#
#   -c, --check         list the available updates and exit without changing anything
#   -p, --patch         only upgrade to the latest patch release of each dependency
#   -n, --no-test       skip the test run after upgrading (build and vet still run)
#   -g, --go-only       only the Go modules, not the GitHub Actions
#   -a, --actions-only  only the GitHub Actions, not the Go modules
#   -m, --min-age DAYS  only upgrade to releases at least DAYS old (default 7,
#                       or $MIN_AGE_DAYS; 0 turns it off). Modules and actions
#                       of $AGE_EXEMPT_OWNER (default zauberhaus) are exempt.
#
# Actions are pinned to a commit with the release as a comment,
#   uses: actions/checkout@<sha> # v7.0.1
# and upgraded to the commit of the newest release (or patch release) of their
# repository. A ref without comment, like @v4, is replaced by the newest
# release tag, or for a major-only ref like @v4 the newest major version
# (which floats to new releases whatever their age). Checking the actions
# needs the GitHub CLI (gh), logged in.
set -euo pipefail

CHECK=0
PATCH=0
RUN_TESTS=1
GO=1
ACTIONS=1
MIN_AGE_DAYS="${MIN_AGE_DAYS:-7}"
AGE_EXEMPT_OWNER="${AGE_EXEMPT_OWNER:-zauberhaus}"

usage() {
    sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        -c|--check)   CHECK=1 ;;
        -p|--patch)   PATCH=1 ;;
        -n|--no-test) RUN_TESTS=0 ;;
        -g|--go-only) ACTIONS=0 ;;
        -a|--actions-only) GO=0 ;;
        -m|--min-age)
            [[ $# -ge 2 ]] || { echo "$1 needs a number of days" >&2; exit 2; }
            MIN_AGE_DAYS="$2"; shift ;;
        --min-age=*)  MIN_AGE_DAYS="${1#*=}" ;;
        -h|--help)    usage; exit 0 ;;
        *)            echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
    esac
    shift
done

if [[ ! "$MIN_AGE_DAYS" =~ ^[0-9]+$ ]]; then
    echo "invalid minimum age: $MIN_AGE_DAYS, use a number of days" >&2
    exit 2
fi

# For actions.sh too.
export MIN_AGE_DAYS AGE_EXEMPT_OWNER PATCH

if [[ $GO -eq 0 && $ACTIONS -eq 0 ]]; then
    echo "--go-only and --actions-only exclude each other" >&2
    exit 2
fi

cd "$(dirname "$0")/.."

# ---- GitHub Actions --------------------------------------------------------

# The functions for the actions: action_refs, outdated_actions, ...
# shellcheck source=scripts/actions.sh
source "scripts/actions.sh"

if [[ $ACTIONS -eq 1 ]]; then
    if ! actions_available; then
        echo "gh is missing or not logged in: skipping the GitHub Actions" >&2
        ACTIONS=0
    fi
fi

if [[ "$MIN_AGE_DAYS" -gt 0 ]]; then
    echo "==> only releases at least $MIN_AGE_DAYS days old, except of $AGE_EXEMPT_OWNER"
fi

# What the run changed, for the message at the end.
ACTIONS_CHANGED=0
GO_CHANGED=0

# finish prints how to review what changed and exits.
finish() {
    local files=()
    [[ $GO_CHANGED -eq 1 ]] && files+=(go.mod go.sum)
    [[ $ACTIONS_CHANGED -eq 1 ]] && files+=(.github)

    echo
    if [[ ${#files[@]} -eq 0 ]]; then
        echo "done — nothing to upgrade"
    else
        echo "done — review with 'git diff ${files[*]}', undo with 'git checkout ${files[*]}'"
    fi
    exit 0
}

if [[ $ACTIONS -eq 1 ]]; then
    echo "==> checking GitHub Actions"
    action_updates="$(outdated_actions)"

    if [[ -z "$action_updates" ]]; then
        echo "all actions are up to date"
    elif [[ $CHECK -eq 1 ]]; then
        print_action_updates "$action_updates"
    else
        echo "==> upgrading GitHub Actions"
        upgrade_actions "$action_updates"
        ACTIONS_CHANGED=1
    fi
fi

if [[ $GO -eq 0 ]]; then
    [[ $CHECK -eq 1 ]] && exit 0
    finish
fi

# ---- Go modules ------------------------------------------------------------

# packages are the packages whose dependencies are upgraded: this project's own
# (./...) and the tools of the tool block in go.mod (tool). Most indirect
# requirements in go.mod are dependencies of the tools: './...' alone misses
# them.
PACKAGES=(./... tool)

# modules lists every module that provides a package this project or its tools
# build or test. The full module graph ('go list -m all') also contains modules
# that only our dependencies' own tests need — go get never moves those, so
# reporting them would promise upgrades that never happen.
modules() {
    go list -deps -test -f '{{with .Module}}{{.Path}}{{end}}' "${PACKAGES[@]}" | sort -u | grep -v '^$'
}

# GO_EXEMPT matches the modules exempt from the minimum age.
GO_EXEMPT="^github\.com/${AGE_EXEMPT_OWNER//./\\.}/"

# module_time prints the release time of a module version in seconds since
# the epoch.
module_time() {
    go list -m -json "$1@$2" | jq -r '.Time | fromdateiso8601'
}

# pick_version prints the version a module is upgraded to: the newest release
# newer than current that is at least MIN_AGE_DAYS old, on the same
# major.minor version with --patch, or nothing. Prereleases only count when
# current is one. A module that only publishes pseudo-versions, like
# golang.org/x/exp, gets the update go list -u reports.
pick_version() {
    local mod="$1" current="$2" update="$3" cutoff="" released candidates v time prefix

    if [[ "$MIN_AGE_DAYS" -gt 0 && ! "$mod" =~ $GO_EXEMPT ]]; then
        cutoff=$(( $(date +%s) - MIN_AGE_DAYS * 86400 ))
    fi

    # The released versions, without the module path go list puts first.
    released="$(go list -m -versions "$mod" | cut -s -d' ' -f2- | tr ' ' '\n')"
    candidates="$released"
    if [[ "$current" != *-* ]]; then
        candidates="$(grep -v -- - <<< "$candidates" || true)"
    fi

    # 'go get -u=patch' would do this, but current toolchains fail to resolve
    # module paths for it ("can't query version patch of module ...").
    if [[ $PATCH -eq 1 ]]; then
        prefix="${current%.*}."
        candidates="$(grep -F -- "$prefix" <<< "$candidates" | grep "^${prefix//./\\.}[0-9]*$" || true)"
    fi

    if [[ -z "$released" ]]; then
        [[ $PATCH -eq 1 || -z "$update" ]] && return 0
        candidates="$update"
    fi

    while read -r v; do
        [[ -z "$v" ]] && continue
        version_newer "$v" "$current" || return 0

        if [[ -z "$cutoff" ]]; then
            echo "$v"
            return 0
        fi

        time="$(module_time "$mod" "$v")"
        if [[ "$time" -le "$cutoff" ]]; then
            echo "$v"
            return 0
        fi
        held_back "$mod" "$v" "$time"
    done <<< "$(sort -V -r <<< "$candidates")"
}

# outdated prints "<module> <version> -> <new version>" for each module that
# pick_version upgrades.
outdated() {
    local mods mod current update new

    mods="$(modules)"

    # shellcheck disable=SC2086 # the module list must expand into arguments
    while read -r mod current update; do
        [[ -z "$mod" ]] && continue

        new="$(pick_version "$mod" "$current" "$update")"
        if [[ -n "$new" ]]; then
            echo "$mod $current -> $new"
        fi
    done <<< "$(go list -u -m -f '{{if .Update}}{{.Path}} {{.Version}} {{.Update.Version}}{{end}}' $mods | grep -v '^$' || true)"
}

versions() {
    go list -m -f '{{.Path}} {{.Version}}' all
}

if [[ $CHECK -eq 1 ]]; then
    echo "==> checking Go modules"
    updates="$(outdated)"

    if [[ -z "$updates" ]]; then
        echo "all Go modules are up to date"
    else
        echo "$updates"
    fi

    exit 0
fi

# Only used for the summary at the end, so a stale or incomplete go.sum must
# not abort the upgrade that would repair it.
before="$(versions 2>/dev/null || true)"

if [[ $PATCH -eq 1 ]]; then
    echo "==> upgrading dependencies to their latest patch release"
else
    echo "==> upgrading dependencies"
fi

# Each module is pinned to the version picked for it, which go get -u can't
# do with a minimum age. go get may still raise others that a new version
# requires.
targets=""
while read -r mod _ _ new; do
    [[ -z "$mod" ]] && continue
    targets="$targets $mod@$new"
done <<< "$(outdated)"

# Without upgrades there is nothing to tidy, build or test.
if [[ -z "$targets" ]]; then
    echo "all Go modules are up to date"
    finish
fi

# shellcheck disable=SC2086 # the targets must expand into arguments
go get $targets
GO_CHANGED=1

echo "==> tidying go.mod"
go mod tidy

echo "==> go generate ./..."
go generate ./...

echo "==> building"
go build ./...
go build tool

echo "==> vetting"
go vet ./...

if [[ $RUN_TESTS -eq 1 ]]; then
    echo "==> testing"
    ./scripts/tests.sh --quite
fi

if [[ -n "$before" ]]; then
    echo "==> changed modules"
    # Compare the module list from before the upgrade with the current one and
    # report every version that moved, was added, or was dropped.
    diff <(echo "$before") <(versions) |
        awk '/^</ {print "  - " $2 " " $3} /^>/ {print "  + " $2 " " $3}' || true
fi

finish
