#!/usr/bin/env bats

load test_helper

# cli.bats pins the command-line interface itself: every command, flag and
# positional argument docket has shipped keeps parsing, and the exit codes,
# color and reserved names the CLI framework brings stay as documented. None
# of it contacts a server - each invocation that sets real flags fails fast
# on a missing file or a rejected value before anything is read.
#
# Run these on their own with: bats tests/bats/cli.bats -f '\[cli\]'

setup() {
  docket_build
  cd "$BATS_TEST_TMPDIR"
}

# assert_flags_in_help checks that `docket <command> --help` lists every flag.
assert_flags_in_help() {
  local cmd="$1"
  shift
  run "$(docket_bin)" "$cmd" --help
  assert_success
  local flag
  for flag in "$@"; do
    if [[ "$output" != *"--$flag "* ]]; then
      fail "docket $cmd --help does not list --$flag"
    fi
  done
}

# write_unformatted_recipe writes a recipe `docket fmt` would rewrite.
write_unformatted_recipe() {
  printf -- '---\n- tasks:\n    - dokku_app:   {app: web}\n' >"$BATS_TEST_TMPDIR/ugly.yml"
}

@test "[cli] version and --version print the version" {
  # docket_build stamps no version, and --version only exists on a binary
  # that has one, so build a stamped copy for this test.
  local repo_root bin
  repo_root="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  bin="$BATS_TEST_TMPDIR/docket-versioned"
  (cd "$repo_root" && go build -ldflags "-X main.Version=0.0.0-cli" -o "$bin" .)

  run "$bin" version
  assert_success
  assert_output "0.0.0-cli"

  run "$bin" --version
  assert_success
  assert_output "0.0.0-cli"
}

@test "[cli] --help lists every command" {
  run "$(docket_bin)" --help
  assert_success
  local cmd
  for cmd in apply export fmt init plan read schema validate version; do
    if [[ "$output" != *"  $cmd "* ]]; then
      fail "docket --help does not list $cmd"
    fi
  done
}

@test "[cli] no arguments prints the command list and exits 2" {
  run "$(docket_bin)"
  assert_failure 2
  assert_output --partial "COMMANDS"
  assert_output --partial "apply"
}

@test "[cli] an unknown command exits 127" {
  run "$(docket_bin)" bogus
  assert_failure 127
  assert_output --partial 'Unknown command "bogus"'
}

@test "[cli] help <command> and <command> --help succeed for every command" {
  local cmd
  for cmd in apply export fmt init plan read schema validate version; do
    run "$(docket_bin)" help "$cmd"
    if [[ "$status" -ne 0 ]]; then
      fail "docket help $cmd exited $status: $output"
    fi
    run "$(docket_bin)" "$cmd" --help
    if [[ "$status" -ne 0 ]]; then
      fail "docket $cmd --help exited $status: $output"
    fi
  done
}

@test "[cli] apply --help lists every flag and the recipe argument" {
  assert_flags_in_help apply tasks tasks-format verbose json host sudo accept-new-host-keys \
    ssh-identity-file ssh-option ignore-version tags skip-tags vars-file play fail-fast list-tasks \
    start-at-task detailed-exitcode plan no-color quiet debug no-input no-pager
  assert_output --partial "[tasks-file]"
  assert_output --partial "-q, --quiet"
  assert_output --partial "-d, --debug"
}

@test "[cli] plan --help lists every flag and the recipe argument" {
  assert_flags_in_help plan tasks tasks-format json detailed-exitcode host sudo accept-new-host-keys \
    ssh-identity-file ssh-option ignore-version tags skip-tags vars-file play list-tasks output force \
    no-color quiet debug no-input no-pager
  assert_output --partial "[tasks-file]"
}

@test "[cli] validate --help lists every flag and the recipe argument" {
  assert_flags_in_help validate tasks tasks-format json strict vars-file play start-at-task \
    no-color quiet debug no-input no-pager
  assert_output --partial "[tasks-file]"
}

@test "[cli] export --help lists every flag" {
  assert_flags_in_help export output format vars-output overwrite redact verbose quiet app \
    skip-dependencies global-only resource host sudo accept-new-host-keys ssh-identity-file \
    ssh-option ignore-version no-color debug no-input no-pager
}

@test "[cli] read --help lists every flag and the address argument" {
  assert_flags_in_help read format json show-sensitive host sudo accept-new-host-keys \
    ssh-identity-file ssh-option ignore-version no-color quiet debug no-input no-pager
  assert_output --partial "<address>"
}

@test "[cli] fmt --help lists every flag and the files argument" {
  assert_flags_in_help fmt check diff color tasks-format format output force \
    no-color quiet debug no-input no-pager
  assert_output --partial "[files...]"
}

@test "[cli] init --help lists every flag" {
  assert_flags_in_help init output format force minimal name repo no-color quiet debug no-input no-pager
}

@test "[cli] schema --help lists every flag" {
  assert_flags_in_help schema output task no-color quiet debug no-input no-pager
}

@test "[cli] apply accepts its existing flags" {
  run "$(docket_bin)" apply --tasks missing.yml --tasks-format yaml --verbose --json \
    --host deploy@example.invalid --sudo --accept-new-host-keys --ssh-identity-file key \
    --ssh-option ConnectTimeout=5 --ignore-version --tags a --skip-tags b --vars-file vars.yml \
    --play p --fail-fast --list-tasks --start-at-task x --detailed-exitcode \
    --no-color -q --no-input --no-pager
  assert_failure 1
  assert_output --partial "vars.yml"
  refute_output --partial "unknown flag"

  run "$(docket_bin)" apply --plan missing-plan.json --json --verbose --fail-fast --detailed-exitcode --ignore-version
  assert_failure 1
  assert_output --partial "missing-plan.json"
  refute_output --partial "unknown flag"
}

@test "[cli] plan accepts its existing flags" {
  run "$(docket_bin)" plan --tasks missing.yml --tasks-format yaml --json --detailed-exitcode \
    --host deploy@example.invalid --sudo --accept-new-host-keys --ssh-identity-file key \
    --ssh-option ConnectTimeout=5 --ignore-version --tags a --skip-tags b --vars-file vars.yml \
    --play p --output plan.json --force --no-color --quiet --no-input --no-pager
  assert_failure 1
  assert_output --partial "vars.yml"
  refute_output --partial "unknown flag"

  run "$(docket_bin)" plan --tasks missing.yml --list-tasks
  assert_failure 1
  assert_output --partial "missing.yml"
  refute_output --partial "unknown flag"
}

@test "[cli] validate accepts its existing flags" {
  run "$(docket_bin)" validate --tasks missing.yml --tasks-format yaml --json --strict \
    --vars-file vars.yml --play p --start-at-task x --no-color -q --no-input --no-pager
  assert_failure 1
  assert_output --partial "vars.yml"
  refute_output --partial "unknown flag"
}

@test "[cli] export accepts its existing flags" {
  run "$(docket_bin)" export --output out.yml --format yaml --vars-output vars.yml --overwrite \
    --redact --verbose --app a --skip-dependencies --resource dokku_config \
    --host deploy@example.invalid --sudo --accept-new-host-keys --ssh-identity-file key \
    --ssh-option ConnectTimeout=5 --ignore-version --no-color --no-input --no-pager
  assert_failure 1
  assert_output --partial "--resource and --app cannot be combined"
  refute_output --partial "unknown flag"

  run "$(docket_bin)" export --quiet --global-only --app a
  assert_failure 1
  assert_output --partial "--global-only"
  refute_output --partial "unknown flag"
}

@test "[cli] read accepts its existing flags" {
  run "$(docket_bin)" read --json --show-sensitive --host deploy@example.invalid --sudo \
    --accept-new-host-keys --ssh-identity-file key --ssh-option ConnectTimeout=5 --ignore-version \
    --no-color -q --no-input --no-pager 'dokku_nope[app=a]'
  assert_failure 1
  assert_output --partial 'unknown task type "dokku_nope"'
  refute_output --partial "unknown flag"

  run "$(docket_bin)" read --format yaml 'dokku_nope[app=a]'
  assert_failure 1
  assert_output --partial 'unknown task type "dokku_nope"'
}

@test "[cli] fmt accepts its existing flags" {
  run "$(docket_bin)" fmt --check --diff --color never --tasks-format yaml \
    --no-color -q --no-input --no-pager missing.yml
  assert_failure 1
  assert_output --partial "missing.yml"
  refute_output --partial "unknown flag"

  run "$(docket_bin)" fmt --format yaml --output out.yml --force missing.yml
  assert_failure 1
  assert_output --partial "missing.yml"
  refute_output --partial "unknown flag"
}

@test "[cli] init accepts its existing flags" {
  run "$(docket_bin)" init --output missing-dir/tasks.yml --format yaml --force --minimal \
    --name web --repo https://example.com/r.git --no-color -q --no-input --no-pager
  assert_failure 1
  assert_output --partial "missing-dir/tasks.yml"
  refute_output --partial "unknown flag"
}

@test "[cli] schema accepts its existing flags" {
  run "$(docket_bin)" schema --output catalog.json --task dokku_bogus --no-color -q --no-input --no-pager
  assert_failure 1
  assert_output --partial 'unknown task type "dokku_bogus"'
  refute_output --partial "unknown flag"
}

@test "[cli] the recipe is still accepted as a positional argument" {
  write_unformatted_recipe

  run "$(docket_bin)" validate ugly.yml
  assert_success

  run "$(docket_bin)" apply --list-tasks ugly.yml
  assert_success
  assert_output --partial "dokku_app"

  run "$(docket_bin)" plan --list-tasks ugly.yml
  assert_success
  assert_output --partial "dokku_app"

  run "$(docket_bin)" fmt --check ugly.yml
  assert_failure 1
  assert_output --partial "ugly.yml is not canonically formatted"
}

@test "[cli] an unknown flag exits 2" {
  local cmd
  for cmd in apply export fmt init plan read schema validate; do
    run "$(docket_bin)" "$cmd" --nonexistent-flag
    if [[ "$status" -ne 2 ]]; then
      fail "docket $cmd --nonexistent-flag exited $status, want 2: $output"
    fi
    if [[ "$output" != *"unknown flag: --nonexistent-flag"* ]]; then
      fail "docket $cmd --nonexistent-flag did not report the unknown flag: $output"
    fi
  done
}

@test "[cli] a usage error under --detailed-exitcode exits 1" {
  run "$(docket_bin)" apply --detailed-exitcode --nonexistent-flag
  assert_failure 1
  assert_output --partial "unknown flag"

  run "$(docket_bin)" plan --nonexistent-flag --detailed-exitcode
  assert_failure 1
  assert_output --partial "unknown flag"
}

@test "[cli] extra positional arguments are usage errors" {
  run "$(docket_bin)" validate a.yml b.yml
  assert_failure 2

  run "$(docket_bin)" read
  assert_failure 2

  run "$(docket_bin)" schema dokku_app
  assert_failure 2
  assert_output --partial "did you mean --task dokku_app?"
}

@test "[cli] FORCE_COLOR colors the fmt diff" {
  write_unformatted_recipe
  FORCE_COLOR=1 run "$(docket_bin)" fmt --diff ugly.yml
  assert_success
  [[ "$output" == *$'\e['* ]]
}

@test "[cli] --no-color and NO_COLOR disable colors" {
  write_unformatted_recipe

  FORCE_COLOR=1 run "$(docket_bin)" fmt --diff --no-color ugly.yml
  assert_success
  [[ "$output" != *$'\e['* ]]

  FORCE_COLOR=1 run "$(docket_bin)" --no-color fmt --diff ugly.yml
  assert_success
  [[ "$output" != *$'\e['* ]]

  FORCE_COLOR=1 NO_COLOR=1 run "$(docket_bin)" fmt --diff ugly.yml
  assert_success
  [[ "$output" != *$'\e['* ]]

  FORCE_COLOR=1 DOCKET_NO_COLOR=1 run "$(docket_bin)" fmt --diff ugly.yml
  assert_success
  [[ "$output" != *$'\e['* ]]
}

@test "[cli] the framework flag names are reserved input names" {
  local name
  for name in quiet debug no-input no-pager no-color; do
    write_tasks_file <<EOF
---
- inputs:
    - { name: $name, type: bool }
  tasks:
    - dokku_app: { app: web }
EOF
    run "$(docket_bin)" validate --tasks "$TASKS_FILE"
    if [[ "$status" -ne 1 ]]; then
      fail "an input named $name: validate exited $status, want 1: $output"
    fi
    if [[ "$output" != *"input name \"$name\" is reserved"* ]] || [[ "$output" == *"panic"* ]]; then
      fail "an input named $name was not reported as reserved: $output"
    fi
  done
}

@test "[cli] --debug prints a sensitive input's value masked" {
  write_tasks_file <<EOF
---
- inputs:
    - { name: token, sensitive: true }
  tasks:
    - dokku_app: { app: web }
EOF
  run "$(docket_bin)" validate --tasks "$TASKS_FILE" --token=cli-debug-secret --debug
  assert_success
  assert_output --partial "--token=*** (from flag)"
  refute_output --partial "cli-debug-secret"

  DEBUG=1 run "$(docket_bin)" validate --tasks "$TASKS_FILE" --token=cli-debug-secret
  assert_success
  refute_output --partial "cli-debug-secret"
}

@test "[cli] validate reports on stdout and --quiet keeps the problems" {
  bats_require_minimum_version 1.5.0
  write_tasks_file <<EOF
---
- tasks:
    - dokku_nope: { app: web }
EOF
  run --separate-stderr "$(docket_bin)" validate --tasks "$TASKS_FILE"
  assert_failure 1
  assert_output --partial "==> Validating"
  assert_output --partial 'unknown task type "dokku_nope"'

  run --separate-stderr "$(docket_bin)" validate --quiet --tasks "$TASKS_FILE"
  assert_failure 1
  refute_output --partial "==> Validating"
  assert_output --partial "1 problem(s)"
  assert_output --partial 'unknown task type "dokku_nope"'
}
