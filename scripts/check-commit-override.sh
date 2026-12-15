#!/usr/bin/env bash
# release-please replaces a commit message with the text between BEGIN_COMMIT_OVERRIDE and END_COMMIT_OVERRIDE in the
# description of the PR of that commit. It reads the live description: the author of a merged PR can change it after
# review, also inside an HTML comment. This check lets a block change the wording of a changelog line, never the commit
# type, so a block cannot hide a change from the next version or raise that version.
#
#   MESSAGE=<PR title> BODY=<PR description> check-commit-override.sh   # an open PR; also requires an entry
#   check-commit-override.sh --since-last-release   # every commit on HEAD since the last v* tag; needs gh and jq
#   check-commit-override.sh --self-test
set -euo pipefail

# override_text <PR description>: prints the text that release-please reads, or nothing.
override_text() {
  # The parser of release-please reads a CR alone as a line break, so each CR becomes one here.
  local body=${1//$'\r'/$'\n'} text
  [[ $body == *BEGIN_COMMIT_OVERRIDE* ]] || return 0
  # As release-please reads it: from the first BEGIN marker to the next END marker. It ignores an empty block.
  text=${body#*BEGIN_COMMIT_OVERRIDE}
  text=${text%%END_COMMIT_OVERRIDE*}
  if [[ $text =~ [^[:space:]] ]]; then printf '%s\n' "$text"; fi
}

# require_entry <PR title> <PR description>: a PR that appears in the changelog must write its own entry.
# Not for dependency updates, which a bot opens.
require_entry() {
  local re='^(feat|fix|perf)(\(([^)]+)\))?!?: ' type
  [[ $1 =~ $re && ${BASH_REMATCH[3]} != deps ]] || return 0
  type=${BASH_REMATCH[1]}
  [[ -z $(override_text "$2") ]] || return 0
  echo "a ${type} PR must have its changelog entry between the override markers in the description"
  return 1
}

# check_override <commit message> <PR description>: prints the reason and returns 1 for a block that is not allowed.
check_override() {
  local message=$1 override subject type bang line
  local subject_re='^([a-z]+)(\([^)]+\))?(!?): '
  # Each of these makes release-please read more than the lines say: a second commit, a major version, a forced version.
  local forbidden_re='NESTED_COMMIT|BREAKING[ -]CHANGE|[Rr][Ee][Ll][Ee][Aa][Ss][Ee]-[Aa][Ss]'
  override=$(override_text "$2")
  [[ -n $override ]] || return 0
  if [[ $override =~ $forbidden_re ]]; then
    echo "an override block cannot contain NESTED_COMMIT, BREAKING CHANGE or Release-As. Mark a breaking change with '!' after the type"
    return 1
  fi

  subject=${message%%$'\n'*}
  if [[ ! $subject =~ $subject_re ]]; then
    echo "the title is not a conventional commit, so it cannot have an override block"
    return 1
  fi
  type=${BASH_REMATCH[1]} bang=${BASH_REMATCH[3]}
  # The block replaces the whole commit message, so a breaking commit stays breaking only if each line has the '!'.
  if [[ $message =~ BREAKING[\ -]CHANGE ]]; then bang='!'; fi
  local line_re="^${type}(\\([^)]+\\))?${bang}: "
  while IFS= read -r line; do
    [[ $line =~ [^[:space:]] ]] || continue
    if [[ ! $line =~ $line_re ]]; then
      echo "each line of the override block must start with '${type}${bang}: ' or '${type}(scope)${bang}: ', as the commit does. Found: ${line:0:80}"
      return 1
    fi
  done <<<"$override"
}

self_test() {
  local failed=0
  expect() { # expect <ok|bad> <name> <message> <body>
    local got=ok
    check_override "$3" "$4" >/dev/null || got=bad
    [[ $got == "$1" ]] || { echo "FAIL: $2 (expected $1, got $got)"; failed=1; }
  }
  local b=BEGIN_COMMIT_OVERRIDE e=END_COMMIT_OVERRIDE nl=$'\n'
  expect ok  "no block"                 "fix(loki): a"  "plain description"
  expect ok  "same type, new wording"   "fix(loki): a"  "text${nl}${b}${nl}fix(loki): better words${nl}${e}"
  expect ok  "two lines, same type"     "feat: a"       "${b}${nl}feat(x): one${nl}${nl}feat(y): two${nl}${e}"
  expect ok  "CRLF line ends"           "fix: a"        "${b}"$'\r\n'"fix: b"$'\r\n'"${e}"
  expect ok  "empty block"              "fix: a"        "${b}${nl}${nl}${e}"
  expect bad "type changed"             "fix(loki): a"  "${b}${nl}chore: hide it${nl}${e}"
  expect bad "type changed in comment"  "fix: a"        "<!-- ${b}${nl}docs: hide it${nl}${e} -->"
  expect bad "second line other type"   "fix: a"        "${b}${nl}fix: a${nl}feat: b${nl}${e}"
  expect bad "bang added"               "fix: a"        "${b}${nl}fix!: a${nl}${e}"
  expect bad "breaking footer added"    "fix: a"        "${b}${nl}fix: a${nl}BREAKING CHANGE: b${nl}${e}"
  expect bad "Release-As added"         "fix: a"        "${b}${nl}fix: a${nl}Release-As: 9.0.0${nl}${e}"
  expect bad "marker in a sentence"     "fix: a"        "A ${b} block replaces the title."
  expect bad "breaking title"           "feat!: a"      "${b}${nl}feat: a${nl}${e}"
  expect bad "breaking footer in commit" "feat: a${nl}${nl}BREAKING CHANGE: b" "${b}${nl}feat: a${nl}${e}"
  expect bad "title not conventional"   "Update things" "${b}${nl}feat: a${nl}${e}"
  expect ok  "breaking title, lines keep the bang" "feat!: a" "${b}${nl}feat(x)!: b${nl}${e}"
  expect ok  "breaking footer in commit, lines have the bang" "feat: a${nl}${nl}BREAKING CHANGE: b" "${b}${nl}feat!: b${nl}${e}"
  expect bad "nested commit marker"     "fix: a"        "${b}${nl}fix: a BEGIN_NESTED_COMMITfeat!: boomEND_NESTED_COMMIT${nl}${e}"
  expect bad "lone CR, then another type" "fix: a"      "${b}${nl}fix: a"$'\r'"feat: b${nl}${e}"
  expect bad "lone CR, then breaking footer" "fix: a"   "${b}${nl}fix: a"$'\r'"BREAKING CHANGE: boom${nl}${e}"
  expect bad "lone CR, then Release-As" "fix: a"        "${b}${nl}fix: a"$'\r'"release-as: 9.0.0${nl}${e}"

  expect_entry() { # expect_entry <ok|bad> <name> <title> <body>
    local got=ok
    require_entry "$3" "$4" >/dev/null || got=bad
    [[ $got == "$1" ]] || { echo "FAIL: $2 (expected $1, got $got)"; failed=1; }
  }
  expect_entry ok  "feat with an entry"    "feat(x): a"       "${b}${nl}feat(x): b${nl}${e}"
  expect_entry bad "feat, no block"        "feat(x): a"       "plain description"
  expect_entry bad "fix, empty block"      "fix: a"           "${b}${nl}${nl}${e}"
  expect_entry bad "perf, no block"        "perf: a"          ""
  expect_entry ok  "chore, empty block"    "chore: a"         "${b}${nl}${nl}${e}"
  expect_entry ok  "docs, no block"        "docs: a"          ""
  expect_entry ok  "dependency update"     "fix(deps): bump"  ""
  expect_entry bad "breaking, no block"    "feat!: a"         ""
  expect_entry ok  "breaking with an entry" "feat(x)!: a"     "${b}${nl}feat(x)!: b${nl}${e}"
  [[ $failed == 0 ]] && echo "self-test passed"
  return $failed
}

since_last_release() {
  local last sha prs count i failed=0
  last=$(git describe --tags --abbrev=0 --match 'v[0-9]*' HEAD)
  while read -r sha; do
    # release-please uses the PR that this commit merged, or else the first PR that contains it. Check each one.
    prs=$(gh api "repos/$GITHUB_REPOSITORY/commits/$sha/pulls")
    count=$(jq length <<<"$prs")
    for ((i = 0; i < count; i++)); do
      if ! reason=$(check_override "$(git log -1 --format=%B "$sha")" "$(jq -r ".[$i].body // \"\"" <<<"$prs")"); then
        echo "::error::PR #$(jq -r ".[$i].number" <<<"$prs") (commit ${sha:0:7}): $reason. Edit the PR description, then re-run this workflow."
        failed=1
      fi
    done
  done < <(git log --first-parent --format=%H "$last..HEAD")
  return $failed
}

case ${1:-} in
  --self-test) self_test ;;
  --since-last-release) since_last_release ;;
  *)
    require_entry "${MESSAGE:?}" "${BODY-}"
    check_override "$MESSAGE" "${BODY-}"
    ;;
esac
