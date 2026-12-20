# Network deployments

## Private Ethereum

Use the [private Geth guide](private-geth.md) for local deployment and the
functional demo. Keep private-chain results separate from testnet measurements.

## Sepolia

After the registry version is frozen, configure `ETHEREUM_SEPOLIA_RPC_URL`,
`ETHEREUM_ADMIN_PRIVATE_KEY`, and `ETHEREUM_ORACLE_PRIVATE_KEY` in the
environment. Use separate funded Sepolia accounts. The command validates chain
ID 11155111, deploys the registry, authorizes the oracle, and waits for its smoke
record to finalize.

```sh
go run ./smart-contract/cmd/deploy-sepolia
```

Set `ETHEREUM_SEPOLIA_CONTRACT_ADDRESS` to the resulting contract address.
Configure `ETHEREUM_SEPOLIA_BACKUP_RPC_URL` for oracle failover. Keep the
public deployment JSON together with the Git commit and the Solidity version
used to build the bindings. The current deployment is recorded below.

Budget the oracle balance using the measured gas per write, the number of
planned writes, and the expected fee cap. Include deployment and authorization
in the separate admin balance. The deployment output includes the smoke write
gas used so the team can refine the estimate before running the benchmark.

### Current Sepolia deployment

Deployed on 2026-12-19 from commit `f826116888414baee2bc2eebf78b68adb73f3ce0`.
Use the registry address for `ETHEREUM_SEPOLIA_CONTRACT_ADDRESS` in the oracle
environment and `VITE_SEPOLIA_REGISTRY` in the frontend.

| Item | Value |
| --- | --- |
| Registry | `0xb812fB22fE88C43D7552701efa027Ff0fE82BA9b` |
| Chain ID | 11155111 |
| Administrator | `0xCeBF2b563d638bE973D42B1beBaA94874c299A06` |
| Oracle | `0x9A2a7d41813fB5d88B940587699290628677d8Cb` |
| Compiler | Solidity 0.8.28, EVM `cancun`, optimizer enabled with 200 runs |
| Bytecode | `Bin` in `smart-contract/registry/registry.go` at the commit above |

| Step | Transaction | Block | Gas used |
| --- | --- | ---: | ---: |
| Deploy registry | `0x77401d664e7cacf9458b1cb54b3ee3219644db34b6bb036a3331f14c3e83aaf0` | 12368940 | 10,996,755 |
| Authorize oracle | `0x0010908d26750c7e98694d029f6b50e711abefc0c737f7f367e531e859633bf1` | 12368941 | 127,757 |
| Smoke `addRecord` | `0x1317c7599ad1e1f188b15a0a4d6d2782a3282634a071f1de528aa174fadd8dc3` | 12368942 | 1,681,049 |

The smoke record uses app `sepolia-smoke`, version `1.0.0`, and scan ID
`sepolia-smoke-` followed by the deployment transaction hash. Its block
finalized and the command read the record back unchanged. All three
transactions paid an effective gas price of 23 wei.

On 2026-12-20 the administrator also authorized the private devnet's oracle
`0x8ACc371288c872816f48B665D183dA8Ed2E5422C` (transaction
`0x5e6a6b81f158e1b05048be01176dc0d6f3df85c2ba5c106dd32bd7daa8224914`, block
12375012), so the Compose oracle can serve Sepolia with its development key.
It was funded with 0.05 SepETH in transaction
`0x94f940ec502f05d389ab7af9b2d564f7d9cd0aa31bd13776edf36a79be0852f9`. A
transfer that creates an account used 204,600 gas on Sepolia, not 21,000.

The registry was deployed from the committed binding. Its executable code
matches a fresh Hardhat build of the same source, but the trailing compiler
metadata hash differs. Compare bytecode or verify the source against the
binding at the deployment commit, not a rebuilt artifact.

### Sepolia oracle budget

On Sepolia, `addRecord` used 1,681,049 gas, more than the 1,356,091 measured
on the simulated ledger in the [gas report](gas-and-security.md). One RQ2 run
with the documented configuration (bursts 1, 4 and 8, two repetitions, three
size classes) submits 78 writes per network, about 131.1 million gas.

| Gas price | Oracle cost per RQ2 run |
| --- | ---: |
| 23 wei, observed at deployment | about 0.000000003 SepETH |
| 1 gwei | about 0.131 SepETH |
| 10 gwei | about 1.311 SepETH |

After deployment the oracle held 1.5275 SepETH and the administrator held
1.35 SepETH. That covers about eleven runs at 1 gwei. Check the gas price
before each run and scale the bursts if fees rise.

## IOTA testnet

Use a funded oracle account with the settings in the [IOTA guide](spike-iota.md).
Budget for both computation and storage. Record the notarization package ID,
checkpoint, and delete-lock configuration with the benchmark results.

### Current IOTA testnet configuration

Recorded on 2026-12-19. Use the signer address for `IOTA_TRUSTED_SIGNERS` in
the oracle environment.

| Item | Value |
| --- | --- |
| RPC | `https://api.testnet.iota.cafe` |
| Oracle signer | `0xe8867744b50ab44b69373b7b8dfe1cb320c187eba202fedb642eaa64934cbd78` |
| Notarization package | `0x00412bd469b7f980227c6c574090348239852e43aa07818b315854fdd8a2d25f`, resolved automatically on testnet |
| SDK | `@iota/notarization` 0.1.15, `@iota/iota-sdk` 1.17.0 |
| Delete lock | `IOTA_DELETE_LOCK_SECONDS=31536000` (one year) |
| Reference gas price | 1,000 nanos |

The first notarization written through the oracle is object
`0x4ef96ae51d5055d2dc7d25ae8af8dd0fef666f249b856be265eb032d4038c843`,
created by transaction `GSyKyZyd8PAaPgr2ha6uqRsBZGGwCNDXGffZVCUCQLbs` at
checkpoint 305850362.

### IOTA oracle budget

One notarization written by the oracle cost:

| Component | IOTA |
| --- | ---: |
| Computation | 0.0010000 |
| Storage | 0.0064448 |
| Storage rebate | -0.0009804 |
| Net cost per write | 0.0064644 |

One RQ2 run with the documented configuration submits 78 writes per network,
about 0.504 IOTA. The RQ1 integrity matrix with ten fixtures spent 0.3498
IOTA. After both, the oracle held 9.6437 IOTA, which covers about nineteen
RQ2 runs. The storage deposit of each notarization stays locked until the
object is destroyed after its delete lock expires, so budget storage as spent
for the duration of the benchmark. Request more tokens from the testnet
faucet if the balance falls below the planned runs.


## Pipeline access over Tailscale

Install Tailscale on the target host and add that machine to the tailnet.
Set `PIPELINE_BIND_ADDRESS` in the repository root environment file to its
Tailscale IP. Compose publishes the Verdaccio and oracle ports on that
address. Use the same address in the GitHub repository's `VERDACCIO_URL`
and `ORACLE_URL` variables. If the verifier runs on the target host, the
frontend still uses the private Docker network for API calls.

Tag the runner with `tag:ci` and scope its tailnet access to that host's
Verdaccio and oracle TCP ports, 4873 and 8080 by default. Configure the
GitHub OIDC settings using the [oracle guide](../oracle/README.md). Run
the workflow and confirm it reaches both services and writes a record.
