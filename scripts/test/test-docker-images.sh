#!/usr/bin/env bash
set -euo pipefail

runtime_image="${ACTOVO_TEST_RUNTIME_IMAGE:-actovo:test-runtime}"
dev_image="${ACTOVO_TEST_DEV_IMAGE:-actovo:test-dev}"
build_images="${ACTOVO_TEST_BUILD:-true}"
pull_images="${ACTOVO_TEST_PULL:-}"
expected_version="${ACTOVO_EXPECT_IMAGE_VERSION:-}"
build_commit="${ACTOVO_TEST_BUILD_COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || printf unknown)}"
build_date="${ACTOVO_TEST_BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
max_runtime_bytes="${ACTOVO_TEST_MAX_RUNTIME_BYTES:-700000000}"
max_dev_bytes="${ACTOVO_TEST_MAX_DEV_BYTES:-1100000000}"

runtime_container=""
test_volume=""
work_dir="$(mktemp -d)"

cleanup() {
  if [[ -n "$runtime_container" ]]; then
    docker rm -f "$runtime_container" >/dev/null 2>&1 || true
  fi
  if [[ -n "$test_volume" ]]; then
    docker volume rm -f "$test_volume" >/dev/null 2>&1 || true
  fi
  rm -rf "$work_dir"
}
trap cleanup EXIT

wait_for_healthy() {
  local container="$1"
  local label="$2"
  local health_state=""
  for attempt in $(seq 1 45); do
    if [[ "$(docker inspect --format '{{.State.Running}}' "$container")" == "false" ]]; then
      docker logs "$container"
      return 1
    fi
    health_state="$(docker inspect --format '{{.State.Health.Status}}' "$container")"
    printf '%s health[%s]=%s\n' "$label" "$attempt" "$health_state"
    if [[ "$health_state" == "healthy" ]]; then
      return 0
    fi
    if [[ "$health_state" == "unhealthy" ]]; then
      docker logs "$container"
      return 1
    fi
    sleep 1
  done
  docker logs "$container"
  return 1
}

assert_image_size() {
  local image="$1"
  local maximum="$2"
  local label="$3"
  local size
  size="$(docker image inspect "$image" --format '{{.Size}}')"
  printf '%s image size=%s bytes\n' "$label" "$size"
  if (( size > maximum )); then
    printf '%s image exceeds limit %s bytes\n' "$label" "$maximum" >&2
    return 1
  fi
}

if [[ -z "$pull_images" ]]; then
  if [[ "$build_images" == "true" ]]; then
    pull_images="false"
  else
    pull_images="true"
  fi
fi

if [[ "$build_images" == "true" ]]; then
  docker_build_args=(
    --build-arg "BUILD_COMMIT=$build_commit"
    --build-arg "BUILD_DATE=$build_date"
  )
  docker build "${docker_build_args[@]}" --target runtime -t "$runtime_image" .
  docker build "${docker_build_args[@]}" --target dev -t "$dev_image" .
elif [[ "$build_images" != "false" ]]; then
  printf 'ACTOVO_TEST_BUILD must be true or false\n' >&2
  exit 1
fi

if [[ "$pull_images" == "true" ]]; then
  docker pull "$runtime_image"
  docker pull "$dev_image"
elif [[ "$pull_images" != "false" ]]; then
  printf 'ACTOVO_TEST_PULL must be true or false\n' >&2
  exit 1
fi

printf '%s\n' 'runtime-test-token' > "$work_dir/actovo-mcp.secret"
chmod 0644 "$work_dir/actovo-mcp.secret"
ACTOVO_IMAGE="$runtime_image" \
ACTOVO_MCP_TOKEN_FILE="$work_dir/actovo-mcp.secret" \
ACTOVO_PUBLISH_PORT=18767 \
  docker compose config >"$work_dir/compose.yml"
grep -q '/home/actovo/.actovo' "$work_dir/compose.yml"
grep -q '/home/actovo/ACTOVO' "$work_dir/compose.yml"
grep -q 'actovo-healthcheck' "$work_dir/compose.yml"
grep -Eq 'published: "?18767"?' "$work_dir/compose.yml"
grep -q 'target: 8765' "$work_dir/compose.yml"

ACTOVO_MCP_TOKEN_FILE="$work_dir/actovo-mcp.secret" \
TUNNEL_TOKEN=compose-tunnel-token \
ACTOVO_IMAGE="$runtime_image" \
  docker compose \
    --profile cloudflare-quick \
    --profile cloudflare-named \
    config >"$work_dir/cloudflare-compose.yml"
grep -q 'cloudflared-quick' "$work_dir/cloudflare-compose.yml"
grep -q 'cloudflared-named' "$work_dir/cloudflare-compose.yml"
grep -q 'http://actovo:8765' "$work_dir/cloudflare-compose.yml"
grep -q 'compose-tunnel-token' "$work_dir/cloudflare-compose.yml"

assert_image_size "$runtime_image" "$max_runtime_bytes" runtime
assert_image_size "$dev_image" "$max_dev_bytes" dev

test "$(docker run --rm "$runtime_image" id -u)" = "10001"
test "$(docker run --rm "$runtime_image" id -g)" = "10001"
if docker run --rm "$runtime_image" sh -c 'command -v go'; then
  printf 'runtime image unexpectedly contains Go\n' >&2
  exit 1
fi
docker run --rm "$runtime_image" sh -c '
  node --version >/dev/null
  npm --version >/dev/null
  pnpm --version >/dev/null
  python3 --version >/dev/null
  git --version >/dev/null
  rg --version >/dev/null
  fd --version >/dev/null
'

if [[ "$build_images" == "true" ]]; then
  version_output="$(docker run --rm --entrypoint actovo "$runtime_image" --version)"
  printf '%s\n' "$version_output"
  grep -Fq "commit: ${build_commit:0:12}" <<<"$version_output"
  grep -Fq "built: $build_date" <<<"$version_output"
fi

if [[ -n "$expected_version" ]]; then
  actual_version="$(docker image inspect "$runtime_image" --format '{{ index .Config.Labels "org.opencontainers.image.version" }}')"
  test "$actual_version" = "$expected_version"
  actual_dev_version="$(docker image inspect "$dev_image" --format '{{ index .Config.Labels "org.opencontainers.image.version" }}')"
  test "$actual_dev_version" = "dev-$expected_version"
fi

test_volume="actovo-image-test-${RANDOM}-${RANDOM}"
docker volume create "$test_volume" >/dev/null
docker run --rm -v "$test_volume:/home/actovo/.actovo" "$runtime_image" sh -c '
  touch "$HOME/.actovo/write-test"
  test "$(stat -c %u "$HOME/.actovo/write-test")" = "10001"
  test "$(stat -c %g "$HOME/.actovo/write-test")" = "10001"
'
docker volume rm -f "$test_volume" >/dev/null
test_volume=""

runtime_container="$(docker run -d -v "$work_dir/actovo-mcp.secret:/run/secrets/actovo_mcp_token:ro" "$runtime_image")"
wait_for_healthy "$runtime_container" runtime
docker exec -i -e ACTOVO_AUTH_TOKEN=runtime-test-token "$runtime_container" sh -s \
  <packaging/docker/smoke-docker.sh
docker exec "$runtime_container" sh -c '
  test -f "$HOME/.actovo/skills/.system/.actovo-system-skills.marker"
  for skill in actovo-user-guide skill-authoring skill-installation; do
    state="$HOME/.actovo/skills/.state/$skill.json"
    test "$(jq -r .system "$state")" = "true"
    test -n "$(jq -r .active_version "$state")"
    test -f "$HOME/.actovo/skills/.system/$skill/SKILL.md"
  done
'
docker rm -f "$runtime_container" >/dev/null
runtime_container=""

test "$(docker run --rm "$dev_image" id -u)" = "10001"
test "$(docker run --rm "$dev_image" id -g)" = "10001"
docker run --rm "$dev_image" sh -c '
  go version
  cc --version >/dev/null
  c++ --version >/dev/null
  tmp="$(mktemp -d)"
  printf "package main\nfunc main() {}\n" >"$tmp/main.go"
  go build -o "$tmp/go-smoke" "$tmp/main.go"
  printf "int main(void) { return 0; }\n" | cc -x c - -o "$tmp/c-smoke"
  "$tmp/go-smoke"
  "$tmp/c-smoke"
'

printf 'ACTOVO Docker image verification passed\n'
