#!/usr/bin/env bats

load test_helper

# Flag conflicts are resolved before export contacts the server, so those
# tests stay ungated; everything that reads a real server calls
# require_dokku as the first line of its body.
setup() {
  docket_build
  dokku_clean_app docket-test-export
  dokku_clean_network docket-test-export-attached
  dokku_clean_network docket-test-export-unrelated
  dokku_clean_scheduler_k3s_profile docket-test-good
  dokku_clean_scheduler_k3s_profile DocketTestBad
}

teardown() {
  dokku_clean_app docket-test-export
  dokku_clean_network docket-test-export-attached
  dokku_clean_network docket-test-export-unrelated
  dokku_clean_scheduler_k3s_profile docket-test-good
  dokku_clean_scheduler_k3s_profile DocketTestBad
}

@test "docket export fails on a nonexistent --app and writes nothing" {
  require_dokku
  run "$(docket_bin)" export --app docket-nonexistent-xyz --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_failure
  assert_output --partial "not found on server"
  run test -f "$BATS_TEST_TMPDIR/tasks.yml"
  assert_failure
}

@test "docket export writes existing apps but fails when an --app is missing" {
  require_dokku
  dokku apps:create docket-test-export
  run "$(docket_bin)" export --app docket-test-export --app docket-nonexistent-xyz --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_failure
  assert_output --partial "not found on server"
  run cat "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  assert_output --partial "docket-test-export"
}

@test "docket export --resource rejects a combination with --app" {
  # No server needed: an address already names its app, so the two filters are
  # rejected before anything is read.
  run "$(docket_bin)" export --resource 'dokku_config[app=docket-test-export]' --app docket-test-export --output -
  assert_failure
  assert_output --partial "cannot be combined"
}

@test "docket export --resource rejects an unknown task type" {
  run "$(docket_bin)" export --resource 'dokku_confg[app=docket-test-export]' --output -
  assert_failure
  assert_output --partial 'did you mean "dokku_config"'
}

@test "docket export --resource rejects a key the task does not declare" {
  run "$(docket_bin)" export --resource 'dokku_config[application=docket-test-export]' --output -
  assert_failure
  assert_output --partial "is not an identity key of dokku_config"
}

@test "docket export --resource emits only the addressed resource" {
  require_dokku
  dokku apps:create docket-test-export
  dokku config:set --no-restart docket-test-export EXPORT_ONE=1
  dokku domains:add docket-test-export docket-test-export.example.com
  run "$(docket_bin)" export --resource 'dokku_config[app=docket-test-export]' --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  run cat "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  assert_output --partial "dokku_config"
  refute_output --partial "dokku_domains"
  refute_output --partial "dokku_app:"
}

@test "docket export --resource fails on an address the server has nothing for" {
  require_dokku
  run "$(docket_bin)" export --resource 'dokku_config[app=docket-nonexistent-xyz]' --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_failure
  assert_output --partial "dokku_config[app=docket-nonexistent-xyz]"
  assert_output --partial "not found on server"
  # The app is never listed, so its failed read must not leak out as a warning.
  refute_output --partial "warning:"
  run test -f "$BATS_TEST_TMPDIR/tasks.yml"
  assert_failure
}

@test "docket export --resource dokku_app fails on an app that does not exist" {
  require_dokku
  run "$(docket_bin)" export --resource 'dokku_app[app=docket-nonexistent-xyz]' --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_failure
  assert_output --partial "dokku_app[app=docket-nonexistent-xyz]"
  assert_output --partial "not found on server"
  run test -f "$BATS_TEST_TMPDIR/tasks.yml"
  assert_failure
}

@test "docket export --resource dokku_app exports an app that exists" {
  require_dokku
  dokku apps:create docket-test-export
  run "$(docket_bin)" export --resource 'dokku_app[app=docket-test-export]' --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  run cat "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  assert_output --partial "dokku_app:"
  assert_output --partial "docket-test-export"
}

@test "docket export --app reports the app count without the global play" {
  require_dokku
  dokku apps:create docket-test-export
  run "$(docket_bin)" export --app docket-test-export --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  assert_output --partial "(1 app)"
}

@test "docket export --app carries the networks the app attaches to" {
  require_dokku
  bats_require_minimum_version 1.5.0
  dokku apps:create docket-test-export
  dokku network:create docket-test-export-attached
  dokku network:create docket-test-export-unrelated
  dokku network:set docket-test-export attach-post-deploy docket-test-export-attached
  run --separate-stderr "$(docket_bin)" export --app docket-test-export --output -
  assert_success
  assert_output --partial "name: global"
  assert_output --partial "docket-test-export-attached"
  refute_output --partial "docket-test-export-unrelated"
}

@test "docket export --app --skip-dependencies leaves the global play out" {
  require_dokku
  bats_require_minimum_version 1.5.0
  dokku apps:create docket-test-export
  dokku network:create docket-test-export-attached
  dokku network:set docket-test-export attach-post-deploy docket-test-export-attached
  run --separate-stderr "$(docket_bin)" export --app docket-test-export --skip-dependencies --output -
  assert_success
  refute_output --partial "name: global"
  refute_output --partial "dokku_network:"
}

@test "docket export --skip-dependencies requires --app" {
  # Rejected before the server is read, which is why this needs no dokku.
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --skip-dependencies
  assert_failure
  assert_output --partial "--skip-dependencies requires --app"
  assert [ ! -f tasks.yml ]
}

@test "docket export --global-only exports the server-wide resources and no app" {
  require_dokku
  bats_require_minimum_version 1.5.0
  dokku apps:create docket-test-export
  dokku network:create docket-test-export-unrelated
  run --separate-stderr "$(docket_bin)" export --global-only --output -
  assert_success
  assert_output --partial "name: global"
  assert_output --partial "docket-test-export-unrelated"
  refute_line --regexp '^- name: docket-test-export$'
  run --separate-stderr "$(docket_bin)" export --global-only --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  assert_output --partial "(server-wide resources only)"
}

@test "docket export --global-only rejects --app and --resource" {
  # Rejected before the server is read, which is why this needs no dokku.
  run "$(docket_bin)" export --global-only --app docket-test-export --output -
  assert_failure
  assert_output --partial "--global-only cannot be combined"
  run "$(docket_bin)" export --global-only --resource 'dokku_plugin[name=redis]' --output -
  assert_failure
  assert_output --partial "--global-only cannot be combined"
}

@test "docket export --verbose rejects --quiet" {
  # Rejected before the server is read, which is why this needs no dokku.
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --verbose --quiet
  assert_failure
  assert_output --partial "--verbose and --quiet cannot be combined"
  assert [ ! -f tasks.yml ]
}

@test "docket export --output - reports progress on stderr only" {
  require_dokku
  bats_require_minimum_version 1.5.0
  dokku apps:create docket-test-export
  run --separate-stderr "$(docket_bin)" export --app docket-test-export --output -
  assert_success
  assert_output --partial "docket-test-export"
  refute_output --partial "==> Reading"
  [[ "$stderr" == *"==> Reading app docket-test-export (1/1)"* ]]
}

@test "docket export --quiet reports no progress" {
  require_dokku
  bats_require_minimum_version 1.5.0
  dokku apps:create docket-test-export
  run --separate-stderr "$(docket_bin)" export --app docket-test-export --output - --quiet
  assert_success
  [[ "$stderr" != *"==> Reading"* ]]
}

@test "docket export --format json5 writes a tasks.json / tasks.vars.json pair" {
  require_dokku
  dokku apps:create docket-test-export
  # A config value is what gets lifted into the vars-file; without one
  # the export has no vars and writes no companion file at all.
  dokku config:set --no-restart docket-test-export API_KEY=abc123
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --app docket-test-export --format json5
  assert_success
  assert [ -f tasks.json ]
  assert [ -f tasks.vars.json ]
  assert [ ! -f tasks.yml ]

  run head -1 tasks.json
  assert_output "["

  run "$(docket_bin)" validate --tasks tasks.json --vars-file tasks.vars.json
  assert_success
  assert_output --partial "is valid"
}

@test "docket export --output - --format json5 round-trips into apply" {
  require_dokku
  dokku apps:create docket-test-export
  # The motivating command from #410, with --list-tasks so the pipe is
  # exercised without applying anything back to the server.
  run bash -c "\"$(docket_bin)\" export --app docket-test-export --output - --format json5 | \"$(docket_bin)\" apply --tasks-format json5 --list-tasks -"
  assert_success
  assert_output --partial "docket-test-export"
}

@test "docket export writes the vars-file readable only by its owner" {
  require_dokku
  dokku apps:create docket-test-export
  # The config value is what gets lifted into the vars-file, and it is the
  # reason the file's mode is not the recipe's (#489).
  dokku config:set --no-restart docket-test-export API_KEY=abc123
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --app docket-test-export
  assert_success
  assert [ -f tasks.vars.yml ]

  # The recipe keeps whatever the umask gives it, because it carries
  # interpolations rather than values; the vars-file is the half whose mode
  # docket picks.
  run file_mode tasks.vars.yml
  assert_output "600"
}

@test "docket export tightens the mode of an existing vars-file" {
  require_dokku
  dokku apps:create docket-test-export
  dokku config:set --no-restart docket-test-export API_KEY=abc123
  cd "$BATS_TEST_TMPDIR"
  # A vars-file an older docket left world-readable: os.WriteFile would have
  # kept that mode, so the secrets would stay exposed forever (#489).
  echo "old: value" >tasks.vars.yml
  chmod 644 tasks.vars.yml

  run "$(docket_bin)" export --app docket-test-export --overwrite
  assert_success

  run file_mode tasks.vars.yml
  assert_output "600"
  run grep -c "abc123" tasks.vars.yml
  assert_output "1"
}

@test "docket export --redact still writes the vars-file private" {
  require_dokku
  dokku apps:create docket-test-export
  dokku config:set --no-restart docket-test-export API_KEY=abc123
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --app docket-test-export --redact
  assert_success
  assert [ -f tasks.vars.yml ]
  run grep -q "abc123" tasks.vars.yml
  assert_failure

  # A redacted vars-file holds placeholders, but it is the file the operator
  # then types the real secrets into.
  run file_mode tasks.vars.yml
  assert_output "600"
}

@test "docket export --output - rejects --vars-output" {
  # #419: a streamed recipe inlines its values, so the vars-file the flag
  # asks for can never be written. Rejected before the server is read,
  # which is why this needs no dokku.
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --output - --vars-output secrets.yml
  assert_failure
  assert_output --partial "--vars-output cannot be used with --output -"
  assert [ ! -f secrets.yml ]
}

@test "docket export --output - rejects --overwrite" {
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --output - --overwrite
  assert_failure
  assert_output --partial "--overwrite cannot be used with --output -"
  assert [ ! -f tasks.yml ]
}

@test "docket export captures http-auth state after the users" {
  require_plugin http-auth
  dokku apps:create docket-test-export
  dokku http-auth:enable docket-test-export testuser testpass
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --app docket-test-export --output tasks.yml --vars-output tasks.vars.yml
  assert_success

  run grep -c 'dokku_http_auth:' tasks.yml
  assert_output "1"
  run grep -c 'dokku_http_auth_user:' tasks.yml
  assert_output "1"

  # add-user writes enabled=true as a side effect, so the task owning the
  # enabled flag has to come last for the recipe's stated state to stick.
  enable_line="$(grep -n 'dokku_http_auth:' tasks.yml | cut -d: -f1)"
  users_line="$(grep -n 'dokku_http_auth_user:' tasks.yml | cut -d: -f1)"
  assert [ "$enable_line" -gt "$users_line" ]

  # The enable task carries no credentials, which only validates because the
  # plugin takes them as optional trailing arguments.
  run "$(docket_bin)" validate --tasks tasks.yml --vars-file tasks.vars.yml
  assert_success
  assert_output --partial "is valid"
}

@test "docket export carries http-auth users as hashes, not password inputs" {
  # #443: http-auth:export-users reads the stored htpasswd entries back, so the
  # recipe reproduces the users with nothing for the operator to fill in.
  require_plugin http-auth
  dokku apps:create docket-test-export
  dokku http-auth:enable docket-test-export testuser testpass
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --app docket-test-export --output tasks.yml --vars-output tasks.vars.yml
  assert_success

  # The credential is expressed as a hash, and the cleartext form is absent.
  run grep -c 'hash:' tasks.yml
  assert_output "1"
  run grep -q 'password:' tasks.yml
  assert_failure

  # The hash itself lives in the vars-file, with a real value rather than the
  # empty placeholder a required password input used to get.
  run grep -c '^docket_test_export_http_auth_hash_testuser: .\+$' tasks.vars.yml
  assert_output "1"

  # ...and the recipe references it rather than carrying it.
  run grep -q '{{ .docket_test_export_http_auth_hash_testuser | dq }}' tasks.yml
  assert_success
}

@test "docket export round-trips http-auth users back onto the server" {
  # The migration story end to end: export, drop the users, re-apply, and every
  # credential comes back with no password supplied anywhere.
  require_plugin http-auth
  dokku apps:create docket-test-export
  dokku http-auth:enable docket-test-export testuser testpass
  dokku http-auth:add-user docket-test-export seconduser secondpass
  cd "$BATS_TEST_TMPDIR"
  # Compared as a set of entries, not as a file: the exporter sorts users by
  # username so its output is deterministic, which need not match the order the
  # users happened to be added in. Position in an htpasswd carries no meaning.
  dokku http-auth:export-users docket-test-export | sort >original.htpasswd

  run "$(docket_bin)" export --app docket-test-export --output tasks.yml --vars-output tasks.vars.yml
  assert_success

  dokku http-auth:remove-user docket-test-export testuser
  dokku http-auth:remove-user docket-test-export seconduser

  run "$(docket_bin)" apply --tasks tasks.yml --vars-file tasks.vars.yml
  assert_success

  dokku http-auth:export-users docket-test-export | sort >restored.htpasswd
  run diff -u original.htpasswd restored.htpasswd
  assert_success
}

@test "docket export --output - inlines http-auth hashes" {
  # A streamed recipe has no companion vars-file, so the hash rides along and
  # the pipe stays self-contained.
  require_plugin http-auth
  dokku apps:create docket-test-export
  dokku http-auth:enable docket-test-export testuser testpass
  cd "$BATS_TEST_TMPDIR"
  stored="$(dokku http-auth:export-users docket-test-export | cut -d: -f2-)"
  run bash -c "\"$(docket_bin)\" export --app docket-test-export --output - > streamed.yml"
  assert_success

  run grep -qF "$stored" streamed.yml
  assert_success
  run grep -q 'http_auth_hash' streamed.yml
  assert_failure

  run "$(docket_bin)" apply --tasks streamed.yml --list-tasks
  assert_success
  assert_output --partial "dokku_http_auth_user"
}

@test "docket export reports a --vars-output left unwritten for want of secrets" {
  require_dokku
  # No config:set, so nothing is sensitive and no vars-file is produced.
  dokku apps:create docket-test-export
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --app docket-test-export --output tasks.yml --vars-output secrets.yml
  assert_success
  assert_output --partial "no sensitive values to export"
  assert_output --partial "secrets.yml"
  assert [ -f tasks.yml ]
  assert [ ! -f secrets.yml ]
}

# dokku's scheduler-k3s:profiles:add accepts any alphanumeric name up to 32
# characters, but it derives each profile's node-sysctls helm release name as
# dokku-node-sysctls-profile-<name>, and helm requires that to be lowercase and
# at most 53 characters. docket refuses such a name for state present (#482), so
# exporting the profile faithfully would hand back a recipe docket validate
# rejects - and it rejects the whole file, not just that task (#483).
@test "docket export leaves out a scheduler-k3s profile helm cannot release (#483)" {
  require_dokku
  dokku --quiet scheduler-k3s:profiles:add docket-test-good --role worker
  if ! dokku --quiet scheduler-k3s:profiles:add DocketTestBad --role worker; then
    skip "dokku refused the uppercase profile name, so the export gap cannot be reproduced"
  fi

  run "$(docket_bin)" export --resource dokku_scheduler_k3s_profile --output "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  assert_output --partial "DocketTestBad"
  assert_output --partial "state 'absent'"

  run cat "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
  assert_output --partial "docket-test-good"
  assert_output --partial "state: present"
  refute_output --partial "DocketTestBad"

  # The whole point: the recipe that comes back is one the user can actually
  # apply, rather than one validate refuses with no explanation.
  run "$(docket_bin)" validate --tasks "$BATS_TEST_TMPDIR/tasks.yml"
  assert_success
}

@test "docket export --format hcl writes a tasks.hcl / tasks.vars.hcl pair" {
  require_dokku
  dokku apps:create docket-test-export
  # A config value is what gets lifted into the vars-file; without one
  # the export has no vars and writes no companion file at all.
  dokku config:set --no-restart docket-test-export API_KEY=abc123
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --app docket-test-export --format hcl
  assert_success
  assert [ -f tasks.hcl ]
  assert [ -f tasks.vars.hcl ]
  assert [ ! -f tasks.yml ]

  run head -1 tasks.hcl
  assert_output --partial "play"

  run "$(docket_bin)" validate --tasks tasks.hcl --vars-file tasks.vars.hcl
  assert_success
  assert_output --partial "is valid"

  # And what it wrote is canonical, so a `docket fmt --check` gate passes
  # over an exported recipe.
  run "$(docket_bin)" fmt --check tasks.hcl
  assert_success
}

@test "docket export --output - --format hcl round-trips into apply" {
  require_dokku
  dokku apps:create docket-test-export
  run bash -c "\"$(docket_bin)\" export --app docket-test-export --output - --format hcl | \"$(docket_bin)\" apply --tasks-format hcl --list-tasks -"
  assert_success
  assert_output --partial "docket-test-export"
}

@test "docket export warns when --format hcl writes a vars-file named .yml" {
  require_dokku
  dokku apps:create docket-test-export
  dokku config:set --no-restart docket-test-export API_KEY=abc123
  cd "$BATS_TEST_TMPDIR"
  # JSON5 gets no such warning: its vars-file is plain JSON, which is also
  # valid YAML. HCL is neither, so the named file would not load.
  run "$(docket_bin)" export --app docket-test-export --format hcl --output tasks.hcl --vars-output vars.yml
  assert_success
  assert_output --partial "vars.yml holds hcl"
  assert_output --partial "rename it vars.hcl"
}

@test "docket export emits no registry auth task for an app without credentials" {
  # The positive case needs a registry container to log in against, so it lives
  # in the Go integration tests, which manage one. What matters here is that the
  # common case stays quiet: an app with no registry login must not leave a task
  # behind, and must not declare inputs the operator has to go and ask about.
  require_dokku
  dokku apps:create docket-test-export
  cd "$BATS_TEST_TMPDIR"
  run "$(docket_bin)" export --app docket-test-export --output tasks.yml --vars-output tasks.vars.yml
  assert_success

  run grep -q 'dokku_registry_auth' tasks.yml
  assert_failure
  run grep -q 'registry_password' tasks.yml
  assert_failure
}

@test "docket export round-trips a multi-line config value (#688)" {
  require_dokku
  dokku apps:create docket-test-export
  dokku config:set --no-restart --encoded docket-test-export \
    "VALUE=$(printf 'line one\n\n  it'"'"'s "two"\nthree' | base64 | tr -d '\n')"
  cd "$BATS_TEST_TMPDIR"
  dokku config:get docket-test-export VALUE >original.txt

  run "$(docket_bin)" export --resource 'dokku_config[app=docket-test-export]' --output tasks.yml
  assert_success
  dokku config:unset --no-restart docket-test-export VALUE

  run "$(docket_bin)" apply --tasks tasks.yml --vars-file tasks.vars.yml
  assert_success
  dokku config:get docket-test-export VALUE >restored.txt
  run diff -u original.txt restored.txt
  assert_success
}

@test "docket export round-trips a value holding literal braces (#688)" {
  require_dokku
  dokku apps:create docket-test-export
  dokku registry:set docket-test-export image-repo-template 'dokku/{{.APP}}-prod'
  cd "$BATS_TEST_TMPDIR"

  run "$(docket_bin)" export --output tasks.yml \
    --resource 'dokku_registry_property[app=docket-test-export,property=image-repo-template]'
  assert_success
  dokku registry:set docket-test-export image-repo-template

  run "$(docket_bin)" apply --tasks tasks.yml
  assert_success
  run dokku registry:report docket-test-export --registry-image-repo-template
  assert_output 'dokku/{{.APP}}-prod'
}
