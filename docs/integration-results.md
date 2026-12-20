# Integration results

Issue #27: the full stack on a target machine, tested per role and under
failure. Recorded on 2026-12-20 against `main` with #77, #78, #81 and #82.

| Acceptance criterion | Result |
| --- | --- |
| The stack runs on the target machine and the runner reaches it over Tailscale | Met |
| Every role and scenario has a recorded result | Met: automated suite plus manual MetaMask walkthrough |
| Oracle failures are safe: no duplicate records and no false statuses | Met |
| The non-MetaMask tests rerun with one command | Met: `scripts/integration-test.sh` |

## Environment

| Item | Value |
| --- | --- |
| Target machine | Developer laptop, WSL2 Ubuntu 24.04.5, Docker Engine 29.9.2, Tailscale node `100.97.131.26`. The issue suggests a Raspberry Pi 4 or a VPS; none was available. |
| Deployment | `docker compose up -d --build --wait` with the Sepolia settings and the `iota` profile ([development setup](development.md)) |
| Exposed on the tailnet | Verdaccio (4873) and the oracle (18080) only; Geth, RustFS and the dashboard listen on loopback |
| Pipeline | GitHub-hosted runner from the fork `19623248Git/fork-eth-iota-attestation`, joined as `tag:ci`, authenticated with GitHub OIDC. Only a repository owner can set Actions secrets, so the fork stands in for the main repository. |
| Private Ethereum | Geth `--dev` v1.17.10, chain 1337, registry `0x863A590EEC0d2FE20499959BC899AB094221580e`, oracle `0x8ACc371288c872816f48B665D183dA8Ed2E5422C`, badge contract `0xf0cd05cd81f23a040576899f8553a8b73c015448` |
| Sepolia | Registry `0xb812fB22fE88C43D7552701efa027Ff0fE82BA9b`; the devnet oracle is also authorized there ([deployments](deployments.md)) |
| IOTA testnet | Notarization service in Compose, signer `0xe8867744b50ab44b69373b7b8dfe1cb320c187eba202fedb642eaa64934cbd78` |

## Automated suite

```sh
STACK_PIPELINE_REPO=19623248Git/fork-eth-iota-attestation scripts/integration-test.sh report.json
```

The run of 2026-12-20 08:39:54–08:47:45 UTC passed all 37 checks:

| Role | Scenario | Expected and observed |
| --- | --- | --- |
| Verifier | Networks served by the oracle | `ethereum-private`, `ethereum-sepolia` |
| Pipeline | Workflow run [50603029791](https://github.com/19623248Git/fork-eth-iota-attestation/actions/runs/50603029791) | Success; one included record; scan ID used on chain |
| Pipeline | Submission with no token, a random string, a forged JWT | HTTP 403 `ERR_UNAUTHORIZED_PIPELINE` each; nothing recorded |
| Verifier | Verify by record ID; verify latest | `VALID` |
| Verifier | Release history | Listed as `included` |
| Verifier | SBOM changed in storage | `SBOM_MISMATCH` |
| Verifier | Scan changed in storage | `SCAN_MISMATCH` |
| Verifier | Package changed in Verdaccio | `ARTIFACT_MISMATCH` |
| Verifier | SBOM removed from storage | `FILE_UNAVAILABLE` |
| Verifier | Version never attested; record ID with the wrong version | `RECORD_NOT_FOUND` |
| Verifier | Recording oracle revoked | `UNTRUSTED_SIGNER`, then `VALID` after re-authorization |
| Failure | Workflow run [50603220544](https://github.com/19623248Git/fork-eth-iota-attestation/actions/runs/50603220544) while the oracle is revoked | Workflow fails; index `failed`; scan ID not on chain |
| Failure | Verify with Geth stopped | HTTP 500 and no status |
| Failure | Verify with Verdaccio stopped; with RustFS stopped | `FILE_UNAVAILABLE` |
| Failure | Workflow run [50603421896](https://github.com/19623248Git/fork-eth-iota-attestation/actions/runs/50603421896) with RustFS stopped | Workflow fails; index `failed`; scan ID not on chain |
| Failure | Oracle restarted while a Sepolia write was signed and stored but unconfirmed (run [50603596041](https://github.com/19623248Git/fork-eth-iota-attestation/actions/runs/50603596041)) | Recovered to one included record (Sepolia record 184, transaction `0x6015f459892cfa241df9eb7f9c8d19eeadc294debe5b270dbe7d12c6db6714d7`) matching the chain |
| Verifier | Switch to Sepolia | `VALID` and listed in history; a private-chain release is `RECORD_NOT_FOUND` on Sepolia |

Every failure scenario ended either with the honest status `failed` and
nothing on chain, or with exactly one included record matching the chain.
No check produced a duplicate record or a `VALID` result for missing or
changed evidence.

## MetaMask and dashboard walkthrough

Done by hand in the dashboard with MetaMask, then checked on chain.

| Role | Steps | On-chain result |
| --- | --- | --- |
| Verifier | Found the private release, verified it (`VALID`, direct registry read agreeing), opened a `failed` record (not selectable), switched to Sepolia and verified a release there | — |
| User | Connected a wallet on the devnet and requested on-chain verification of record 2 | Transaction `0x0f50d7fe11bc173fbf5499b85bab17abb000ec79d4f1f6fef99d6bfd0a502b00`; request 1 fulfilled `Valid` by the oracle; one badge minted to the requester |
| Admin | Connected the Sepolia administrator, authorized and then revoked a test address | Transactions `0x46782a1f4247b0004daf3aabbb695ff6ad47a0616670053c2d68054ecda5843d` and `0x466fa8d44cd07dd62c24a37cfd2b1fe2ba6c66a76cd28fc69b3bdc680693b7b0`, each emitting `OracleAuthorizationChanged`; the test address ends unauthorized |

MetaMask's smart-account option upgraded the administrator account to an
EIP-7702 smart account in the first admin transaction. The calls went through
MetaMask's wrapper, and the registry still saw the administrator as the
caller.

## IOTA in the running stack

| Check | Result |
| --- | --- |
| Workflow run [50617783899](https://github.com/19623248Git/fork-eth-iota-attestation/actions/runs/50617783899) with `ATTESTATION_NETWORK=iota-testnet` | Included as notarization `0xd7b517b3ff32a2bc839f9fbac748eb423f5123df4bd6e1fae1ba06c07c2424c1`; one record |
| Dashboard verification of that release on IOTA Testnet | `VALID` |
| Dashboard verification of an RQ2 benchmark release whose files are in separate storage | Evidence unavailable: package `MATCH`, SBOM and scan `UNAVAILABLE` |

## Problems found and fixed

| Problem | Effect | Resolution |
| --- | --- | --- |
| An unclean Geth shutdown rewound the devnet while the oracle index kept its nonce floor | New devnet writes stayed `pending` behind a nonce gap; the first suite run stopped there, reporting `pending` rather than a false result | Reset the chain, deployment record and index together; documented in [development setup](development.md) |
| The dashboard's nginx resolved the oracle once at startup | HTTP 502 for every API call after the oracle container was recreated | Resolve per request through Docker DNS (#82) |
| IOTA reconciliation re-read every notarization the signer owned | With about 400 notarizations the oracle exceeded its 2-minute startup limit and exited | Skip indexed notarizations and make the startup limit configurable (#81); restarts now take about 20 s |
| A Sepolia transfer that creates an account needs more than 21,000 gas | The first funding transfer for the devnet oracle failed | Use the node's gas estimate (204,600 gas); recorded in [deployments](deployments.md) |
