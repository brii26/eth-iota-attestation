# Decentralized Software Artifact Attestation

An application for recording and verifying software artifact attestations, with
a comparative study of Ethereum and IOTA Rebased. Developed as a final project
for IF4035 Blockchain at Institut Teknologi Bandung.

The application records and verifies software releases on private Ethereum, Sepolia, and IOTA Rebased.

## Overview

A software release consists of a package, a Software Bill of Materials (SBOM),
and a vulnerability scan. The system binds SHA-256 hashes of these files to the
application name, version, scan ID, and recording oracle. Files remain off-chain.
The blockchain holds their fingerprints and attestation metadata.

Verification recomputes the hashes and checks the oracle's authorization to
establish whether the files match the attestation for the selected release.
An attestation proves that an authorized oracle recorded those hashes. It does
not establish that the vulnerability scan is correct or the software is safe.

## Architecture

The backend and oracle use a shared chain adapter so each request can target
Ethereum or IOTA without changing the publication and verification workflow.

```mermaid
flowchart LR
    CI["CI pipeline<br/>Syft + Grype"] -->|publish package| REG[("Verdaccio<br/>Artifacts")]
    CI -->|SBOM, scan, target network| ORA["Oracle"]
    ORA -->|fetch artifact| REG
    ORA -->|store SBOM and scan| S3[("RustFS<br/>SBOMs + scans")]
    ORA -->|index files and records| IDX[("SQLite")]
    ORA -->|write record| ADP["Chain adapter"]
    ADP --> ETH["Ethereum<br/>AttestationRegistry"]
    ADP --> IOTA["IOTA Rebased<br/>Notarization"]

    UI["Verifier dashboard"] -->|network, app, version| BE["Verification API"]
    BE -->|fetch artifact| REG
    BE -->|fetch SBOM and scan| S3
    BE -->|look up files and records| IDX
    BE -->|read record| ADP
    UI -->|read Ethereum records| ETH
    UI --> WALLET["MetaMask"]
    WALLET -->|oracle permissions and verification requests| ETH
```

### Attestation flow

1. A CI pipeline builds and publishes a package to Verdaccio, generates its SBOM
   with Syft, and scans it with Grype.
2. The oracle authenticates the pipeline, validates the submission, fetches the
   artifact from Verdaccio, and hashes the original bytes of all three files.
3. The oracle stores the SBOM and scan in RustFS, writes the attestation through
   the selected chain adapter, and maintains a rebuildable SQLite index.

### Verification flow

A user selects a network, application, and version in the dashboard. The backend
reads the attestation, retrieves the files, recomputes their hashes, and checks
the recording oracle's authorization. Results distinguish matching files,
modified files, an untrusted signer, missing records, and unavailable files.
Scan freshness is reported separately from integrity.

On Ethereum, MetaMask supports oracle permission management and on-chain
verification requests. The dashboard also reads contract records directly.

## Networks and evaluation

Private Ethereum using Geth supports functional testing and the demonstration.
The performance comparison uses Sepolia and the IOTA testnet with the same
dataset and client environment. Private-chain results are reported separately.

Ethereum uses an append-only registry with an oracle allowlist and duplicate
scan ID rejection. IOTA uses locked notarization objects. The oracle and SQLite index handle history
lookup and scan ID uniqueness. The IOTA service configures the delete-lock horizon.

## Research questions

- **RQ1:** Does binding hashes to application, version, scan ID, and oracle catch tampering that a hashes-only baseline misses?
- **RQ2:** How do cost, inclusion time, and finality compare on Sepolia and the IOTA testnet, and how does SBOM size affect processing time?

## Technology stack

| Layer | Technology |
| :--- | :--- |
| Frontend | React, Vite, TypeScript, Tailwind CSS, shadcn/ui |
| Backend API and oracle | Go, standard library `net/http` |
| Ethereum | Solidity, Hardhat 3 (compiler), go-ethereum bindings, MetaMask |
| IOTA Rebased | IOTA Notarization (TypeScript service) |
| Storage | Verdaccio, RustFS, SQLite |
| CI and scanning | GitHub Actions, Syft, Grype |
| Benchmark and infrastructure | Go `testing`, Docker Compose |

The backend, oracle, contract tests, deployment commands, and benchmarks use
Go. Hardhat compiles the contracts. The Go IOTA adapter calls a local
TypeScript service that uses the IOTA Notarization SDK.

## System requirements

- **Full stack via Docker Compose:** Docker Engine with Compose v2, `curl`, and a browser with MetaMask for administrator and on-chain verification flows. Compose runs pinned containers for Geth (`ethereum/client-go:v1.17.10`), Verdaccio 6, RustFS `1.0.4`, the Go oracle, and the nginx frontend (plus optional `ipfs/kubo:v0.43.1`).
- **Manual development and contract tooling:** Go `1.26` or newer (`go.mod`), Node.js `26` LTS (`.nvmrc`) with npm, and outbound HTTPS access for Hardhat Solidity compiler downloads (`0.8.28`), GitHub OIDC JWKS verification, and optional Sepolia or IOTA testnet RPCs.
- **CI attestation pipeline:** GitHub Actions runner with OIDC (`id-token: write`), Syft `v1.57.2`, Grype `v0.122.1`, and Tailscale ACL access to the host Verdaccio and oracle ports when running against a private host.

## Deployment and setup

### Quick start (full Compose stack)

Start private Geth, Verdaccio, RustFS, the deployment initializer, the Go oracle, and the frontend from the repository root:

```sh
docker compose up -d --build --wait
curl -fsS http://127.0.0.1:8080/api/v1/networks
```

Open the dashboard at `http://127.0.0.1:5173`. The `deploy` service generates disposable private-chain admin and oracle keys, deploys `AttestationRegistry`, authorizes the oracle, and writes a smoke attestation. Named Docker volumes keep chain state, deployment metadata, and the oracle index across restarts. Use `docker compose stop` rather than killing Geth abruptly so chain state flushes cleanly.

### 1. Run the private Ethereum chain

Start only the private Geth developer node (`chainId` `1337` / `0x539`, RPC on `127.0.0.1:8545`) and verify the RPC responds:

```sh
docker compose up -d --wait geth
curl -fsS http://127.0.0.1:8545 \
  -H 'Content-Type: application/json' \
  --data '{"jsonrpc":"2.0","id":1,"method":"eth_chainId","params":[]}'
```

Restarting the container (`docker compose restart geth`) preserves the chain via the `geth-data` volume. See [the private Geth guide](docs/private-geth.md) for MetaMask network setup (`http://127.0.0.1:8545`, chain ID `1337`) and recovery details.

### 2. Deploy the smart contract to the private chain

In the Compose stack, the `deploy` service handles contract deployment automatically. To deploy manually against the running Geth node:

```sh
cd smart-contract
cp .env.example .env && chmod 600 .env
# Set ETHEREUM_ADMIN_PRIVATE_KEY, ETHEREUM_ORACLE_PRIVATE_KEY, and FUND_DEV_ACCOUNTS=1
go run ./cmd/deploy-private
go run ./cmd/verify-private
```

`deploy-private` deploys `AttestationRegistry`, authorizes the oracle address, records one smoke attestation, and saves public deployment metadata to `smart-contract/deployments/ethereum-private.json`. Run `go test ./smart-contract/registry` for simulated-chain contract tests, or `npm ci && npm run build && go generate ./registry` inside `smart-contract/` when updating Solidity sources.

### 3. Deploy and integrate the oracle

Start backing services (`docker compose up -d --wait geth verdaccio rustfs`) if running the oracle directly on the host, then configure `oracle/.env` from `oracle/.env.example`:

```sh
cp oracle/.env.example oracle/.env && chmod 600 oracle/.env
# Set ETHEREUM_PRIVATE_CONTRACT_ADDRESS, ETHEREUM_ORACLE_PRIVATE_KEY, OIDC_AUDIENCE, and OIDC_APP_ALLOWLIST
go run ./oracle/cmd/oracle
```

To enable IOTA, run the TypeScript service in `smart-contract/iota/` (`npm ci && npm start`, configured via `smart-contract/iota/.env.example`) and set `IOTA_SERVICE_URL`, `IOTA_SERVICE_TOKEN`, and `IOTA_TRUSTED_SIGNERS` for the Go oracle. For GitHub Actions OIDC pipeline integration over Tailscale, configure `PIPELINE_BIND_ADDRESS`, `OIDC_AUDIENCE`, `OIDC_APP_ALLOWLIST`, and the repository variables/secrets documented in [the oracle setup guide](oracle/README.md) and [network deployments](docs/deployments.md). See [the development guide](docs/development.md) for optional IPFS backup (`--profile ipfs`) and `AttestationBadge` deployment.

### Documentation index

- [User guide by role](docs/user-guide.md)
- [Network deployments and runner access](docs/deployments.md)
- [Oracle setup and CI authorization](oracle/README.md)
- [RQ1 integrity matrix](docs/benchmark-rq1.md) and [RQ2 testnet benchmark](docs/benchmark-rq2.md)
- [Private Geth deployment and MetaMask](docs/private-geth.md)
- [IOTA setup and notarization behavior](docs/spike-iota.md)
- [Manual development and contract tests](docs/development.md)

## Demo video

[Watch the presentation and demo video](https://itbdsti.sharepoint.com/:v:/r/sites/IF4035BlockchainSem120262027/_layouts/15/stream.aspx?id=%2Fsites%2FIF4035BlockchainSem120262027%2FShared%20Documents%2FGeneral%2FG%2D02%2FVideo%2Fvideo%2Dfinal%2Dkelompok2%2Emp4&share=cQps9uFKUEkHQoLV%5FGvS2ixGEgUBv5vc2Hl40Yxdoh1OZT%5Fkww) (24:46, hosted on the IF4035 Microsoft Teams site, ITB account required).

| Time | Part |
| --- | --- |
| 0:03 | Problem analysis and system design (Frederiko Eldad Mugiyono) |
| 10:23 | Implementation decisions and RQ1/RQ2 evaluation (Brian Ricardo Tamin) |
| 18:08 | Demo: attestation, verification, MetaMask roles, and on-chain logs (Nathan Jovial Hartono) |

## License

[MIT](LICENSE).
