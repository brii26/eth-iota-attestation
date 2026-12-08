# Final verification checklist

Fresh-clone checklist for issue `#20`, executed following `README.md` before the repository freeze.

## Verification status summary

| Area | Status | Scope / Condition |
| --- | --- | --- |
| Repository layout & secret scan | Passed | Verified from a clean clone of `main` |
| Go unit & simulated-chain tests (`go test ./...`) | Passed | Verified in clean clone; env-gated smoke/RQ1/RQ2 integration tests skipped when unset |
| TypeScript / Solidity / Vite builds | Passed | Verified locally (`npm run typecheck`, `hardhat build`, `vite build`, `notarization-spike.ts --check`) |
| Docker Compose, private Geth, & release smoke test | Pending | Docker daemon unavailable in current environment (`/var/run/docker.sock` missing) |
| Live GitHub Actions OIDC, MetaMask, RQ1/RQ2, paper & video | Pending | Requires tailnet secrets (`#15`), funded testnets (`#25`, `#18`), target host (`#27`), `paper/` (`#29`), and video (`#30`) |

## 1. Fresh clone and repository structure

Clone a clean working copy outside existing workspaces and verify the required layout:

```sh
git clone https://github.com/brii26/eth-iota-attestation.git /tmp/eth-iota-verify
cd /tmp/eth-iota-verify
ls -d frontend smart-contract oracle docs LICENSE README.md smart-contract/hardhat.config.ts
```

- [x] `frontend/`, `smart-contract/`, `oracle/`, `docs/`, `LICENSE`, `README.md`, and `smart-contract/hardhat.config.ts` exist.

## 2. Secret and untracked file check

Verify no `.env` files, private keys, or SQLite databases are tracked:

```sh
git ls-files | grep -E '(\.env($|\.)|\.key$|\.sqlite)' || true
git grep -nE '(BEGIN (RSA|EC|OPENSSH) PRIVATE KEY|ghp_[A-Za-z0-9]{20,}|tskey-[A-Za-z0-9-]+|ETHEREUM_.*PRIVATE_KEY=0x[0-9a-fA-F]{64})' || true
```

- [x] No tracked `.env`, private key, or SQLite database files found.
- [x] Repository public visibility and clean history confirmed prior to freeze.

## 3. Offline tests and builds

Run all unit tests and TypeScript/Solidity/frontend builds from the fresh clone:

```sh
go test ./...
(cd smart-contract && npm ci && npm run typecheck && npm run build)
(cd smart-contract/iota && npm ci && npm run typecheck && npm test)
(cd frontend && npm ci && npm run build)
```

- [x] `go test ./...` passes across `oracle/internal/{api,benchmark,chain,listener,store,verify}` and `smart-contract/registry`.
- [x] `smart-contract` typecheck and `hardhat build` (`solc 0.8.28`) succeed.
- [x] `smart-contract/iota` typecheck and offline payload test (`--check`) succeed.
- [x] `frontend` typecheck and `vite build` succeed.

## 4. Private chain, contract deploy, oracle, and dashboard (README flow)

Run on a clean host with Docker Engine and Compose v2:

```sh
docker compose up -d --build --wait
curl -fsS http://127.0.0.1:8080/api/v1/networks
curl -fsS http://127.0.0.1:8545 \
  -H 'Content-Type: application/json' \
  --data '{"jsonrpc":"2.0","id":1,"method":"eth_chainId","params":[]}'
```

- [ ] `docker compose up -d --build --wait` brings up `geth`, `verdaccio`, `rustfs`, `deploy`, `oracle`, and `frontend` healthy.
- [ ] `http://127.0.0.1:5173` serves the verifier dashboard and `/api/v1/networks` includes `ethereum-private`.
- [ ] Manual private deploy (`go run ./cmd/deploy-private`) and restart persistence check (`docker compose restart geth && go run ./cmd/verify-private`) succeed.
- [ ] Real release smoke test (`ATTESTATION_SMOKE_FIXTURE_DIR=... go test -count=1 -run '^TestLocalReleaseRoundTrip$' -v ./oracle/internal/api`) passes.

## 5. End-to-end attestation, tamper check, and MetaMask

- [ ] Push to `main` triggers `.github/workflows/attest.yml` over Tailscale (`#15`) and records an attestation on-chain.
- [ ] Dashboard verifies the attested release as `VALID` (`#13`, `#28`).
- [ ] Modifying artifact/SBOM/scan bytes produces `ARTIFACT_MISMATCH` / `SBOM_MISMATCH` / `SCAN_MISMATCH`.
- [ ] MetaMask connects to private Geth (`chainId` `1337`), authorizes/revokes an oracle, and submits `requestVerification` until fulfilled (`#14`, `#23`).

## 6. RQ1 and RQ2 reproducibility

- [ ] RQ1 matrix (`ATTESTATION_RQ1_CONFIG=... go test -count=1 -timeout 3h -run '^TestRQ1IntegrityMatrix$' -v ./oracle/internal/benchmark`) reproduces integrity results (`docs/benchmark-rq1.md`).
- [ ] RQ2 paired testnet runner (`ATTESTATION_RQ2_CONFIG=... go test -count=1 -timeout 3h -run '^TestRQ2TestnetComparison$' -v ./oracle/internal/benchmark`) runs against deployed Sepolia (`#25`) and IOTA testnet (`#18`), and exported JSON matches the numbers reported in the paper (`#29`).
- [ ] Integration evidence recorded in `docs/integration-results.md` (`#27`) and demo video link added to `README.md` (`#30`, `#19`).
