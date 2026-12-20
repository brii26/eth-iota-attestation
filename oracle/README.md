# Oracle and backend

The Go backend API, oracle service, chain adapters, verification engine, and
benchmark runners live under `oracle/` and share the repository root `go.mod`.

The HTTP API uses the standard library `net/http` router (`cmd/oracle/`).

| Path | Responsibility |
| --- | --- |
| `cmd/oracle/` | HTTP API server, index reconciliation, and verification listener entry point |
| `cmd/baseline/` | Three-hash baseline CLI for RQ1 comparisons |
| `cmd/verify-storage/` | Health check CLI for Verdaccio and RustFS |
| `internal/api/` | Ingestion/verification handlers, OIDC middleware, and smoke tests |
| `internal/chain/` | Chain adapter interface, Ethereum + recovery + badge clients, IOTA HTTP client, RPC failover, and nonce manager |
| `internal/listener/` | On-chain `VerificationRequested` listener, fulfillment worker, and badge minter |
| `internal/store/` | SQLite attestation/chain index, RustFS S3 client, and optional Kubo IPFS SBOM backup |
| `internal/verify/` | SHA-256 hashing, GitHub OIDC token validation, Grype DB freshness, and verification statuses |
| `internal/benchmark/` | RQ1 integrity matrix and RQ2 Sepolia vs. IOTA testnet runners |

The oracle authenticates CI submissions via GitHub Actions OIDC, fetches
packages from Verdaccio, hashes the original bytes of the package, SBOM, and
scan report, stores the SBOM and scan in RustFS (with optional IPFS SBOM backup),
maintains a rebuildable SQLite index, and writes attestations to Ethereum
(`smart-contract/registry`) or IOTA Rebased (via the local TypeScript service in
`smart-contract/iota/`).

Configure environment variables from [`.env.example`](.env.example) and run
from the repository root with `go run ./oracle/cmd/oracle` (or `go test ./oracle/...`
for unit tests). See the [project overview](../README.md) for the full stack.

## Rate limiting

Every API request takes a token from a bucket kept per client address. Set
`ORACLE_RATE_LIMIT_PER_MINUTE` (default 600) and `ORACLE_RATE_LIMIT_BURST`
(default 60). A request over the limit gets HTTP 429 with
`ERR_RATE_LIMITED` and a `Retry-After` header. Set the rate to 0 to disable
the limit. The limiter uses the connection address and ignores
`X-Forwarded-For`, so clients behind one proxy share a bucket.

## GitHub Actions OIDC

Submissions require a GitHub Actions ID token. Set `OIDC_AUDIENCE` to an
application-specific audience and set `OIDC_APP_ALLOWLIST` to a JSON map
from package names to their permitted repository and workflow ref:

```json
{
  "@attestation/demo": {
    "repository": "brii26/eth-iota-attestation",
    "workflowRef": "brii26/eth-iota-attestation/.github/workflows/attest.yml@refs/heads/main"
  }
}
```

Configure repository variables `OIDC_AUDIENCE`, `ORACLE_URL`,
`VERDACCIO_URL`, and optionally `ATTESTATION_NETWORK`. Configure secrets
`TS_OAUTH_CLIENT_ID`, `TS_OAUTH_SECRET`, and `VERDACCIO_TOKEN`. The registry
and oracle URLs must be reachable from the runner through the tailnet. Expose
only their application ports to `tag:ci` in the tailnet policy. The oracle
host needs outbound HTTPS to GitHub's OIDC issuer for signing keys.

The workflow packs the example package with a unique prerelease version,
publishes to Verdaccio, creates CycloneDX and Grype reports, and submits the
original report bytes using the base64 JSON fields. The existing embedded
JSON fields remain supported. Use only one representation per request.
