#!/usr/bin/env bash
# Shared helpers for docket bats tests.
#
# Bats and the bats-support / bats-assert helper libraries are expected to be
# installed system-wide via apt; the tests load them from /usr/lib/bats/*.
# See .github/workflows/test.yml for CI install steps and
# tests/bats/README.md for local developer setup.

set -euo pipefail

# Load bats-support / bats-assert from the standard package paths.
# BATS_LIB_PATH is a colon-separated list following the bats-core
# convention (https://bats-core.readthedocs.io/) so developers without
# the apt packages can install the libraries anywhere and point at
# them locally; CI keeps using the apt-installed /usr/lib paths.
load_bats_libraries() {
  local -a search_paths=()
  if [ -n "${BATS_LIB_PATH:-}" ]; then
    local IFS=:
    for entry in $BATS_LIB_PATH; do
      search_paths+=("$entry")
    done
  fi
  search_paths+=(/usr/lib/bats /usr/lib)

  local found_support=0
  local found_assert=0
  for base in "${search_paths[@]}"; do
    if [ "$found_support" -eq 0 ] && [ -f "$base/bats-support/load.bash" ]; then
      # shellcheck disable=SC1090,SC1091
      source "$base/bats-support/load.bash"
      found_support=1
    fi
    if [ "$found_assert" -eq 0 ] && [ -f "$base/bats-assert/load.bash" ]; then
      # shellcheck disable=SC1090,SC1091
      source "$base/bats-assert/load.bash"
      found_assert=1
    fi
    if [ "$found_support" -eq 1 ] && [ "$found_assert" -eq 1 ]; then
      break
    fi
  done
}

load_bats_libraries

# Resolve the docket binary. Prefer the in-tree build at ./docket so a local
# `go build` tests the working tree; fall back to PATH otherwise.
docket_bin() {
  if [ -n "${DOCKET_BIN:-}" ]; then
    echo "$DOCKET_BIN"
    return
  fi
  local repo_root
  repo_root="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  if [ -x "$repo_root/docket" ]; then
    echo "$repo_root/docket"
    return
  fi
  command -v docket
}

# docket_build builds the binary at the repo root. Subsequent calls in the
# same bats run skip the rebuild because Go caches incremental builds.
docket_build() {
  local repo_root
  repo_root="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  (cd "$repo_root" && go build -o docket .)
  export DOCKET_BIN="$repo_root/docket"
}

# write_tasks_file writes its stdin to "$BATS_TEST_TMPDIR/<name>" (default:
# tasks.yml) and exports TASKS_FILE so tests can pass --tasks "$TASKS_FILE".
write_tasks_file() {
  local name="${1:-tasks.yml}"
  TASKS_FILE="$BATS_TEST_TMPDIR/$name"
  cat >"$TASKS_FILE"
  export TASKS_FILE
}

# dokku_clean_app destroys an app if it exists. Used in setup/teardown so
# tests are idempotent on shared CI hosts.
dokku_clean_app() {
  local app="$1"
  if ! command -v dokku >/dev/null 2>&1; then
    return 0
  fi
  if dokku apps:exists "$app" >/dev/null 2>&1; then
    dokku --force apps:destroy "$app" >/dev/null 2>&1 || true
  fi
}

# dokku_clean_global_cert removes the global certificate if one is installed.
# Same setup/teardown role as dokku_clean_app, but the state is server-wide:
# global-cert:set applies the certificate to every existing app, so a leak would
# change what later tests see. The command fails when no global certificate is
# defined, and needs no --force.
dokku_clean_global_cert() {
  if ! command -v dokku >/dev/null 2>&1; then
    return 0
  fi
  dokku --quiet global-cert:remove >/dev/null 2>&1 || true
}

# dokku_clean_storage_entry destroys a named storage registry entry if it
# exists. Same setup/teardown role as dokku_clean_app; storage:destroy
# refuses an entry any app still mounts, so unmount first if a test ever
# attaches one.
dokku_clean_storage_entry() {
  local entry="$1"
  if ! command -v dokku >/dev/null 2>&1; then
    return 0
  fi
  dokku --quiet storage:destroy --force "$entry" >/dev/null 2>&1 || true
}

# dokku_clean_network destroys a named docker network if it exists. Same
# setup/teardown role as dokku_clean_app; network:destroy refuses a network an
# app still attaches to, so destroy the app first.
dokku_clean_network() {
  local network="$1"
  if ! command -v dokku >/dev/null 2>&1; then
    return 0
  fi
  dokku --quiet network:destroy --force "$network" >/dev/null 2>&1 || true
}

# dokku_clean_scheduler_k3s_profile removes a named scheduler-k3s node profile
# if it exists. Same setup/teardown role as dokku_clean_app. Profiles are stored
# on disk, so this works without a k3s cluster; removal of a profile whose name
# helm cannot release fails on a clustered host, hence the tolerated failure.
dokku_clean_scheduler_k3s_profile() {
  local profile="$1"
  if ! command -v dokku >/dev/null 2>&1; then
    return 0
  fi
  dokku --quiet scheduler-k3s:profiles:remove "$profile" >/dev/null 2>&1 || true
}

# file_mode prints a file's permission bits as octal digits (e.g. 600).
# GNU stat and BSD stat spell the same question differently, so try both the
# way the mtime checks in fmt.bats do.
file_mode() {
  stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1"
}

# require_dokku skips the current test when no dokku binary is installed.
require_dokku() {
  if ! command -v dokku >/dev/null 2>&1; then
    skip "dokku not available"
  fi
}

# require_plugin skips the current test when a dokku plugin is not
# installed. Mirrors skipIfPluginMissingT in the Go integration tests, so a
# plugin-gated bats test skips cleanly on a dev box or a CI job that does not
# install it rather than failing.
require_plugin() {
  local plugin="$1"
  require_dokku
  if ! grep -qx "$plugin" < <(dokku plugin:list | awk '{print $1}'); then
    skip "dokku plugin $plugin not installed"
  fi
}

# require_remote_dokku skips the current test when SSH transport tests
# cannot run. The localhost-ssh-to-dokku fixture is only wired up on
# Linux CI; macOS dev boxes typically lack a local dokku and the
# install/plumbing differs.
require_remote_dokku() {
  if [ "$(uname -s)" != "Linux" ]; then
    skip "ssh transport tests run on Linux only"
  fi
  if [ -z "${DOCKET_TEST_REMOTE_HOST:-}" ]; then
    skip "DOCKET_TEST_REMOTE_HOST not set"
  fi
  if ! command -v ssh >/dev/null 2>&1; then
    skip "ssh client not available"
  fi
}
