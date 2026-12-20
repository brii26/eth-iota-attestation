#!/usr/bin/env bash
# Run the issue #27 integration suite against the running Compose stack.
#
#   STACK_PIPELINE_REPO=owner/repo scripts/integration-test.sh [report.json]
#
# Needs the stack from `docker compose up -d --build --wait`, an authenticated
# `gh` with access to STACK_PIPELINE_REPO, that repository's attestation
# workflow configured for this host, and the oracle allowlist in .env naming
# it. The suite dispatches the workflow four times, revokes and re-authorizes
# the devnet oracle, stops and starts Geth, Verdaccio and RustFS, sets the
# repository variable ATTESTATION_NETWORK while it tests Sepolia, and restarts
# the oracle during a Sepolia submission. No key is printed.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${STACK_PIPELINE_REPO:?set STACK_PIPELINE_REPO to the GitHub repository the oracle allowlist trusts}"
report=$(realpath -m "${1:-${TMPDIR:-/tmp}/integration-report-$(date -u +%Y%m%dT%H%M%SZ).json}")

set -a
. ./.env
set +a

if [[ "${OIDC_APP_ALLOWLIST:-}" != *"\"$STACK_PIPELINE_REPO\""* ]]; then
  echo "OIDC_APP_ALLOWLIST in .env does not trust $STACK_PIPELINE_REPO" >&2
  exit 1
fi
if ! gh variable list -R "$STACK_PIPELINE_REPO" | grep -q '^ORACLE_URL'; then
  echo "$STACK_PIPELINE_REPO has no ORACLE_URL variable; configure its workflow first" >&2
  exit 1
fi
trap 'gh variable delete ATTESTATION_NETWORK -R "$STACK_PIPELINE_REPO" >/dev/null 2>&1 || true' EXIT

volume() { docker compose run --rm --no-deps -T --entrypoint cat deploy "$1"; }

export ATTESTATION_STACK_TEST=1
export STACK_COMPOSE_DIR=$PWD
export STACK_REPORT=$report
export STACK_ORACLE_URL="http://${PIPELINE_BIND_ADDRESS:-127.0.0.1}:${ORACLE_HOST_PORT:-8080}"
export STACK_PRIVATE_RPC_URL="http://127.0.0.1:${GETH_HOST_PORT:-8545}"
STACK_PRIVATE_REGISTRY=$(volume /deployment/ethereum-private.json | jq -er .contractAddress)
STACK_ADMIN_PRIVATE_KEY=$(volume /admin-key/private.key | tr -d '\r\n')
export STACK_PRIVATE_REGISTRY STACK_ADMIN_PRIVATE_KEY
export STACK_SEPOLIA_RPC_URL=${ETHEREUM_SEPOLIA_RPC_URL:-}
export STACK_SEPOLIA_REGISTRY=${ETHEREUM_SEPOLIA_CONTRACT_ADDRESS:-}
export RUSTFS_ENDPOINT="http://127.0.0.1:${RUSTFS_HOST_PORT:-9000}"
export RUSTFS_ACCESS_KEY=${RUSTFS_ACCESS_KEY:-rustfsadmin}
export RUSTFS_SECRET_KEY=${RUSTFS_SECRET_KEY:-rustfsdevpassword123}

echo "Testing the stack at $STACK_ORACLE_URL with $STACK_PIPELINE_REPO; report: $report"
go test -count=1 -timeout 90m -run '^TestStack$' -v ./oracle/internal/integration
