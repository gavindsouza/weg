# shellcheck shell=bash disable=SC2154
# project and compose are the sourcing script's.
# Sourced by the three scripts/real-frappe*.sh: dc runs docker compose for the
# script's $project and $compose file.
#
# When REAL_FRAPPE_GITHUB_TOKEN is set and not empty (CI sets it from
# github.token), the container's Nix gets it as an access token for github.com,
# so devbox's flake lookups do not hit GitHub's unauthenticated rate limit.
# The value goes through the environment of the docker compose process only,
# never its arguments, into NIX_CONFIG, which every compose file lists with no
# value so the container has it when it is created and every exec, devbox and
# child nix inherits it. Unset, NIX_CONFIG is removed so a developer's own
# value is not passed and the container is as it always was.
dc() {
	if [[ -n "${REAL_FRAPPE_GITHUB_TOKEN:-}" ]]; then
		NIX_CONFIG="access-tokens = github.com=$REAL_FRAPPE_GITHUB_TOKEN" \
			docker compose -p "$project" -f "$compose" "$@"
	else
		env -u NIX_CONFIG docker compose -p "$project" -f "$compose" "$@"
	fi
}
