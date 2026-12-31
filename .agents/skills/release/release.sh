#!/usr/bin/env bash
# The steps of a release that must not be done from memory. See SKILL.md.
#
#   release.sh next [--rc | --major]  print the next tag, and why
#   release.sh wait <tag>             wait until the build needs approval, has failed, or is done
#   release.sh approve <tag>          approve the release job, after checking that it is the right one
set -euo pipefail

stable='^v[0-9]+\.[0-9]+\.[0-9]+$'

die() { echo "$*" >&2; exit 1; }

# The highest version on stdin, or nothing.
highest() { sort -V | tail -n 1; }

# Whether version $1 is higher than version $2.
higher() { [[ "$1" != "$2" && "$(printf '%s\n' "$1" "$2" | highest)" == "$1" ]]; }

published() {
	gh release list --limit 100 --exclude-drafts --exclude-pre-releases --json tagName --jq '.[].tagName' |
		{ grep -E "$stable" || true; } | highest
}

next() {
	local rc= major= last newest tag part=patch x y z n
	for flag in "$@"; do
		case "$flag" in
			--rc) rc=1 ;;
			--major) major=1 ;;
			*) die "Unknown option: $flag" ;;
		esac
	done

	git fetch --quiet --tags origin
	last=$(published)
	[[ -n "$last" ]] || die "There is no published release to count from."
	[[ -n "$(git log --format=%h "$last..HEAD")" ]] || die "There are no commits since $last."

	# Count from what users have, not from tags that were never published.
	IFS=. read -r x y z <<<"${last#v}"
	if git log --format=%s "$last..HEAD" | grep -E '^[a-z]+(\([^)]*\))?!:' >/dev/null ||
		git log --format=%b "$last..HEAD" | grep -E '^BREAKING[ -]CHANGE:' >/dev/null; then
		part=breaking
	elif git log --format=%s "$last..HEAD" | grep -E '^feat(\([^)]*\))?:' >/dev/null; then
		part=feature
	fi
	if [[ -n "$major" ]] || [[ "$part" == breaking && "$x" -gt 0 ]]; then
		tag="v$((x + 1)).0.0"
	elif [[ "$part" != patch ]]; then
		tag="v$x.$((y + 1)).0"
	else
		tag="v$x.$y.$((z + 1))"
	fi

	# A number is used once, also if its build failed. Skip past the highest one.
	newest=$(git tag --list 'v*' | { grep -E "$stable" || true; } | highest)
	if [[ -n "$newest" ]] && ! higher "$tag" "$newest"; then
		IFS=. read -r x y z <<<"${newest#v}"
		tag="v$x.$y.$((z + 1))"
	fi
	if [[ -n "$rc" ]]; then
		n=1
		while git rev-parse --quiet --verify "refs/tags/$tag-rc.$n" >/dev/null; do n=$((n + 1)); done
		tag="$tag-rc.$n"
	fi

	echo "next:      $tag"
	echo "published: $last"
	echo "highest:   $newest"
	echo "change:    $part"
	echo "commits:"
	git log --reverse --format='  %h %s' "$last..HEAD"
}

# Prints the ID of the run that builds the tag at its present commit.
run_of() {
	local sha
	sha=$(git rev-parse --verify "refs/tags/$1^{commit}")
	gh run list --workflow build.yml --event push --branch "$1" --limit 20 --json databaseId,headSha \
		--jq "[.[] | select(.headSha == \"$sha\")][0].databaseId // empty"
}

wait_for() {
	local tag=$1 run= status conclusion
	for _ in {1..12}; do
		run=$(run_of "$tag")
		[[ -z "$run" ]] || break
		sleep 5
	done
	[[ -n "$run" ]] || die "No build has started for $tag. Was the tag pushed?"
	echo "run: $run"
	while true; do
		# A network that is down for a moment is not a failed build.
		if IFS=$'\t' read -r status conclusion < <(gh run view "$run" --json status,conclusion --jq '[.status, .conclusion] | @tsv'); then
			case "$status" in
				waiting) echo "The build passed, and waits for approval."; return ;;
				completed)
					echo "The run has ended: $conclusion"
					[[ "$conclusion" == success ]] || die "See: gh run view $run --log-failed"
					return
					;;
			esac
		fi
		sleep 20
	done
}

approve() {
	local tag=$1 run last remote environment
	run=$(run_of "$tag")
	[[ -n "$run" ]] || die "There is no build for $tag at its present commit."
	remote=$(git ls-remote origin "refs/tags/$tag" "refs/tags/$tag^{}" | tail -n 1 | cut -f 1)
	[[ "$remote" == "$(git rev-parse "refs/tags/$tag^{commit}")" ]] || die "$tag is another commit on GitHub than here."
	# An old release that is approved late becomes the latest one, for the app and for the image.
	last=$(published)
	[[ -z "$last" ]] || higher "${tag%%-*}" "$last" || die "$tag is not newer than $last, which is published. Do not approve it."
	environment=$(gh api "repos/{owner}/{repo}/actions/runs/$run/pending_deployments" \
		--jq '.[] | select(.environment.name == "release") | .environment.id')
	[[ -n "$environment" ]] || die "Run $run does not wait for approval."
	gh api --method POST "repos/{owner}/{repo}/actions/runs/$run/pending_deployments" \
		-F "environment_ids[]=$environment" -f state=approved -f comment="Release $tag" --silent
	echo "Approved $tag, run $run."
}

command=${1:-}
[[ $# -eq 0 ]] || shift
case "$command" in
	next) next "$@" ;;
	wait) wait_for "${1:?usage: release.sh wait <tag>}" ;;
	approve) approve "${1:?usage: release.sh approve <tag>}" ;;
	*) die "usage: release.sh next [--rc | --major] | wait <tag> | approve <tag>" ;;
esac
