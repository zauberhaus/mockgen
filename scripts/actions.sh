#!/usr/bin/env bash
# Functions to find the GitHub Actions used by the workflows and their newer
# releases, sourced by upgrade.sh and updates.sh. Needs gh, logged in or with
# GH_TOKEN set, and jq.
#
# Actions are pinned to a commit with the release as a comment,
#   uses: actions/checkout@<sha> # v7.0.1
# or referenced by a tag, like @v4. Set before calling outdated_actions:
#   PATCH=1           only look for patch releases
#   MIN_AGE_DAYS=N    skip releases younger than N days (default 0)
#   AGE_EXEMPT_OWNER  owner whose actions are exempt from MIN_AGE_DAYS
#                     (default zauberhaus)

PATCH="${PATCH:-0}"
MIN_AGE_DAYS="${MIN_AGE_DAYS:-0}"
AGE_EXEMPT_OWNER="${AGE_EXEMPT_OWNER:-zauberhaus}"

# age_cutoff prints the newest release time, in seconds since the epoch, that
# MIN_AGE_DAYS allows for a dependency of owner, or nothing without a limit.
age_cutoff() {
    if [[ "$MIN_AGE_DAYS" -gt 0 && "$1" != "$AGE_EXEMPT_OWNER" ]]; then
        echo $(( $(date +%s) - MIN_AGE_DAYS * 86400 ))
    fi
}

# version_newer reports whether version a is newer than version b.
version_newer() {
    [[ "$1" != "$2" && "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -1)" == "$1" ]]
}

# newer_than_current reports whether tag is newer than current, or current
# isn't a version (a commit without comment) to compare it with.
newer_than_current() {
    ! is_version "$2" || version_newer "$1" "$2"
}

# held_back notes a release skipped for its age.
held_back() {
    local name="$1" version="$2" days
    days=$(( ($(date +%s) - $3) / 86400 ))
    [[ $days -eq 1 ]] && days="1 day" || days="$days days"
    echo "note: $name $version is only $days old (minimum $MIN_AGE_DAYS days)" >&2
}

# ACTION_FILES are the workflows and the local composite actions.
ACTION_FILES=()
for f in .github/workflows/*.yml .github/workflows/*.yaml .github/actions/*/action.yml .github/actions/*/action.yaml; do
    [[ -f "$f" ]] && ACTION_FILES+=("$f")
done

# actions_available reports whether gh can be used: installed, and logged in
# or given a token in GH_TOKEN.
actions_available() {
    command -v gh >/dev/null && gh auth status >/dev/null 2>&1
}

# action_refs prints "<owner/repo> <ref> <version>" for each distinct action
# reference, with "-" as version when the ref has no version comment. Local
# actions (./...) and docker:// images are skipped; owner/repo/path@ref is
# reported as owner/repo, whose releases it shares. A comment that isn't a
# version, like "# pinned", counts as none.
action_refs() {
    [[ ${#ACTION_FILES[@]} -gt 0 ]] || return 0

    grep -hE '^[^#]*uses:[[:space:]]*["'"'"']?[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+' "${ACTION_FILES[@]}" |
        sed -nE 's/^[^#]*uses:[[:space:]]*["'"'"']?([A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+)(\/[^@[:space:]]*)?@([^[:space:]#"'"'"']+)["'"'"']?([[:space:]]*#[[:space:]]*([^[:space:]]+))?.*$/\1 \3 \5/p' |
        awk '{print $1, $2, ($3 ~ /^v?[0-9]/ ? $3 : "-")}' | sort -u
}

# VERSION_RE matches a release version like v7, v7.1 or 7.1.0.
VERSION_RE='^v?[0-9]+(\.[0-9]+)*$'

is_version() {
    [[ "$1" =~ $VERSION_RE ]]
}

# is_sha reports whether a ref is a full commit SHA.
is_sha() {
    [[ "$1" =~ ^[0-9a-f]{40}$ ]]
}

# latest_tag prints the newest release tag of a repository: the newest
# version of its releases, or of its tags if it publishes no releases. With
# PATCH=1 only tags on the major.minor version of current count, and with
# MIN_AGE_DAYS only releases at least that old.
latest_tag() {
    local repo="$1" current="$2" filter cutoff tag time n=0

    filter="$VERSION_RE"
    if [[ $PATCH -eq 1 ]]; then
        [[ "$current" =~ ^v?[0-9]+\.[0-9]+ ]] || return 0
        filter="^${BASH_REMATCH[0]//./\\.}\\.[0-9]+$"
    fi

    cutoff="$(age_cutoff "${repo%%/*}")"

    # "<tag> <published>" of the releases, newest version first. Drafts,
    # prereleases and tags that aren't versions, like the codeql-bundle-*
    # releases of github/codeql-action, don't count.
    local releases
    releases="$(gh api --paginate "repos/$repo/releases?per_page=100" \
        --jq '.[] | select(.draft == false and .prerelease == false) | "\(.tag_name) \(.published_at | fromdateiso8601)"' |
        RE="$filter" awk '$1 ~ ENVIRON["RE"]' | sort -V -r -k1,1 || true)"

    if [[ -n "$releases" ]]; then
        while read -r tag time; do
            # The version in use or an older one ends the search: no notes
            # about releases that wouldn't be an upgrade anyway.
            if [[ -z "$cutoff" || "$time" -le "$cutoff" ]] || ! newer_than_current "$tag" "$current"; then
                echo "$tag"
                return 0
            fi
            held_back "$repo" "$tag" "$time"
        done <<< "$releases"
        return 0
    fi

    # Without releases the date of a tag is the one of its commit, looked up
    # one by one, newest version first, up to 20 tags.
    while read -r tag; do
        [[ -z "$tag" ]] && continue

        if [[ -z "$cutoff" ]] || ! newer_than_current "$tag" "$current"; then
            echo "$tag"
            return 0
        fi

        time="$(gh api "repos/$repo/commits/$tag" --jq '.commit.committer.date | fromdateiso8601')"
        if [[ "$time" -le "$cutoff" ]]; then
            echo "$tag"
            return 0
        fi
        held_back "$repo" "$tag" "$time"

        n=$((n + 1))
        [[ $n -ge 20 ]] && return 0
    done <<< "$(gh api --paginate "repos/$repo/tags?per_page=100" --jq '.[].name' |
        RE="$filter" awk '$1 ~ ENVIRON["RE"]' | sort -V -r || true)"
}

# tag_sha prints the commit a tag points to, also for annotated tags.
tag_sha() {
    gh api "repos/$1/commits/$2" --jq .sha
}

# outdated_actions prints "<owner/repo> <ref> <version> <new tag> <new sha>"
# for each action with a newer release; new sha is "-" for a tag ref.
outdated_actions() {
    local repo ref version current tag sha cache key

    # latest_tag once per repository and version, also for several pins of
    # the same action: fewer API calls, and each note is printed once.
    cache="$(mktemp -d)"

    while read -r repo ref version; do
        [[ -z "$repo" ]] && continue

        # The version in use: the comment of a pinned commit, or the tag.
        current="$version"
        if [[ "$current" == - ]] && ! is_sha "$ref"; then
            current="$ref"
        fi

        # A patch release needs a major.minor version to stay on; a
        # major-only ref like v4 already gets its patch releases.
        if [[ $PATCH -eq 1 && ! "$current" =~ ^v?[0-9]+\.[0-9]+ ]]; then
            continue
        fi

        key="$cache/${repo//\//_}"
        [[ $PATCH -eq 1 ]] && key="$key@$current"
        if [[ ! -f "$key" ]]; then
            latest_tag "$repo" "$current" > "$key"
        fi
        tag="$(cat "$key")"

        if [[ -z "$tag" ]]; then
            [[ "$MIN_AGE_DAYS" -gt 0 ]] || echo "warning: no release found for $repo $current" >&2
            continue
        fi

        # The minimum age can leave only releases older than the one in use.
        if is_version "$current" && version_newer "$current" "$tag"; then
            continue
        fi

        if is_sha "$ref"; then
            sha="$(tag_sha "$repo" "$tag")"
            # Up to date if the pin is the release's commit, whatever the comment says.
            [[ "$sha" == "$ref" ]] && continue
        else
            # A major-only ref like v4 stays major-only: v4 -> v5.
            [[ "$ref" =~ ^v?[0-9]+$ ]] && tag="${tag%%.*}"
            [[ "$ref" == "$tag" ]] && continue
            sha=-
        fi

        echo "$repo $ref $version $tag $sha"
    done <<< "$(action_refs)"

    rm -rf "$cache"
}

# print_action_updates prints the output of outdated_actions readably.
print_action_updates() {
    local repo ref version tag sha from

    while read -r repo ref version tag sha; do
        [[ -z "$repo" ]] && continue

        from="$version"
        [[ "$from" == - ]] && from="$ref"
        is_sha "$from" && from="${from:0:12}"

        echo "$repo $from -> $tag"
    done <<< "$1"
}

# upgrade_actions rewrites the references in the workflow files.
upgrade_actions() {
    local repo ref version tag sha f

    while read -r repo ref version tag sha; do
        [[ -z "$repo" ]] && continue

        for f in "${ACTION_FILES[@]}"; do
            if [[ "$sha" == - ]]; then
                REPO="$repo" REF="$ref" NEW="$tag" perl -pi -e \
                    's{(uses:\s*["\x27]?\Q$ENV{REPO}\E(?:/[^@\s]*)?)\@\Q$ENV{REF}\E(?=["\x27\s]|$)}{$1\@$ENV{NEW}}g' "$f"
            else
                REPO="$repo" REF="$ref" SHA="$sha" NEW="$tag" perl -pi -e \
                    's{(uses:\s*["\x27]?\Q$ENV{REPO}\E(?:/[^@\s]*)?)\@\Q$ENV{REF}\E(["\x27]?)(?:[ \t]*#[ \t]*\S+)?}{$1\@$ENV{SHA}$2 # $ENV{NEW}}g' "$f"
            fi
        done

        echo "  ~ $repo -> $tag"
    done <<< "$1"
}
