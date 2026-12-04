#!/usr/bin/env bats

load test_helper

# These tests put a fake `ssh` first on PATH, so they need neither a remote
# host nor a local dokku. The fake's app web has a multi-line config value and
# a registry template holding braces; planning an exported recipe against the
# same server has to find both unchanged (#688).

setup() {
  docket_build
  # Under /tmp rather than $BATS_TEST_TMPDIR: a unix socket path is capped at
  # around 104 bytes on macOS, and docket puts its sockets under TMPDIR.
  SOCKET_DIR="$(mktemp -d /tmp/docket-sock.XXXXXX)"
  FAKE_BIN="$BATS_TEST_TMPDIR/fake-bin"
  mkdir -p "$FAKE_BIN"
  cat >"$FAKE_BIN/ssh" <<'EOF'
#!/usr/bin/env bash
socket=""
exit_master=0
while [ $# -gt 0 ]; do
  case "$1" in
    -o)
      case "$2" in ControlPath=*) socket="${2#ControlPath=}" ;; esac
      shift 2
      ;;
    -O)
      [ "$2" = "exit" ] && exit_master=1
      shift 2
      ;;
    -p | -i) shift 2 ;;
    --) shift; break ;;
    *) shift ;;
  esac
done
if [ "$exit_master" -eq 1 ]; then
  rm -f "$socket"
  exit 0
fi
touch "$socket"
case "$*" in
  "dokku version") printf '0.38.31\n' ;;
  "dokku --quiet config:export --format json web")
    printf '%s\n' '{"KEY":"-----BEGIN KEY-----\nline one\n\n  it'"'"'s \"two\"\n-----END KEY-----"}'
    ;;
  "dokku registry:report web --format json" | "dokku --quiet registry:report web --format json")
    printf '%s\n' '{"image-repo-template":"dokku/{{.APP}}-prod"}'
    ;;
esac
exit 0
EOF
  chmod +x "$FAKE_BIN/ssh"
}

teardown() {
  rm -rf "${SOCKET_DIR:-}"
}

# run_fake_ssh runs docket with the fake ssh first on PATH and its sockets in
# SOCKET_DIR.
run_fake_ssh() {
  PATH="$FAKE_BIN:$PATH" TMPDIR="$SOCKET_DIR" run "$(docket_bin)" "$@"
}

# export_and_plan exports app web in format $1 and plans it back.
export_and_plan() {
  cd "$BATS_TEST_TMPDIR"
  run_fake_ssh export --host dokku@fake.invalid --format "$1" --output "tasks.$2" \
    --resource 'dokku_config[app=web]' \
    --resource 'dokku_registry_property[app=web,property=image-repo-template]'
  assert_success

  run_fake_ssh plan --host dokku@fake.invalid --tasks "tasks.$2" --vars-file "tasks.vars.$2" --detailed-exitcode
  assert_success
  assert_output --partial "2 in sync"
}

@test "docket plan finds no drift in an exported yaml pair" {
  export_and_plan yaml yml
}

@test "docket plan finds no drift in an exported json5 pair" {
  export_and_plan json5 json
}

@test "docket plan finds no drift in an exported hcl pair" {
  export_and_plan hcl hcl
}
