# User guide

The dashboard verifies a released npm package, its software bill of materials
(SBOM), and its vulnerability scan. The ledger records their fingerprints and
the oracle that attested them.

## Install and start

Install Docker Engine and Docker Compose. From the repository root, start the
development stack.

```sh
docker compose up -d --build --wait
```

The deployment service starts the registry on private Ethereum, funds the
development oracle, and writes a smoke record. The frontend is at
`http://127.0.0.1:5173`. The oracle is at `http://127.0.0.1:8080`. Set host
port overrides in `.env` if needed.

For manual development, see the [Geth guide](private-geth.md),
[oracle configuration](../oracle/README.md), and [frontend setup](../frontend/README.md).
The [IOTA guide](spike-iota.md) covers launching the IOTA service and registering
it with the oracle. A funded testnet signing account is required for IOTA writes.

Each role below lists the steps, then the screenshot of the result. Lines
marked *Screenshot pending* are placeholders until the image is added to
`docs/images/`.

## Publish as a pipeline owner

1. Set the repository's OIDC audience and configure the oracle allowlist for the
   package name, repository and workflow ref.
2. Set the Verdaccio and oracle URLs and create the repository secrets listed in
   the [OIDC configuration](../oracle/README.md). The hosted runner must reach
   the two application ports through the tailnet.
3. In GitHub Actions, open **Attest example artifact** and run it from `main`,
   or push a release change to `main`.
4. Open **Submit attestation** in the workflow logs. A successful run prints the
   network, scan ID, transaction reference, record ID, and status `included`.
   Use the package version from the publish step when searching the dashboard.

> *Screenshot pending:* `images/pipeline-run.png`, a successful
> **Attest example artifact** run with the **Submit attestation** step open.

> *Screenshot pending:* `images/pipeline-record.png`, the new release found
> in the dashboard with one included record.

## Verify a release

The verifier needs no wallet.

1. Select the network and enter the exact npm package name and version.
2. Choose **Find release**. The record history lists every submission for that
   version with its status. Select an included record from history, or leave
   the latest record selected.

   > *Screenshot pending:* `images/verifier-find.png`, the record history
   > after **Find release** on Private Ethereum.

3. Choose **Verify latest** or **Verify selected record**. Review each file
   check, the recording oracle, and the scan freshness. On Ethereum, the app
   compares the API result with a direct registry read. A valid release shows
   `VALID` with the package, SBOM, and scan all marked as matching.

   ![A real release verified against private Geth](images/verifier-private.png)

   > *Screenshot pending:* `images/verifier-valid.png`, the `VALID` result
   > with the three file checks and the recording oracle.

4. A failed submission, for example one sent by a revoked oracle, appears in
   the history as failed and cannot be selected for verification.

   > *Screenshot pending:* `images/verifier-failed-record.png`, a failed record
   > in the history.

5. To check another network, select it, for example Sepolia, and repeat
   **Find release** and **Verify latest** with a version attested there.

   > *Screenshot pending:* `images/verifier-sepolia.png`, a `VALID` result on
   > Sepolia.

## Manage Ethereum oracle permissions

1. Select an Ethereum network and click **Connect MetaMask**. Approve the
   network switch if prompted. For private Geth, add chain ID `1337` with RPC
   `http://127.0.0.1:8545` and currency `ETH`. If another account is
   connected, click **Disconnect** first and switch accounts in MetaMask.
2. Select the account that deployed the registry. Enter the oracle address in
   **Oracle address**.
3. Click **Authorize**, confirm in MetaMask, and wait for the receipt. The
   dashboard shows "Oracle authorized."

   > *Screenshot pending:* `images/admin-authorize.png`, the confirmation after
   > authorizing an oracle.

4. To withdraw the permission, enter the same address, click **Revoke**, and
   confirm. The dashboard shows "Oracle permission revoked."

   > *Screenshot pending:* `images/admin-revoke.png`, the confirmation after
   > revoking an oracle.

Revoking an oracle has two effects. New writes from that oracle fail and
leave nothing on chain, and records it wrote earlier verify as
`UNTRUSTED_SIGNER` until it is authorized again. Practise with a test address,
not an oracle that signs records in use.

For a Compose development deployment, the administrator key is in the
`admin-key` Docker volume. Import it only into a disposable development
wallet. For a manually deployed registry, use the development administrator
account from the [Geth guide](private-geth.md).

## Request verification with MetaMask

1. Find a release on an Ethereum network and choose an included record.
   Verifying the latest record first also selects it for the on-chain request.
2. Click **Connect MetaMask**, pick the account, and approve the network switch
   if prompted.

   > *Screenshot pending:* `images/user-connect.png`, the wallet panel after
   > connecting.

3. Click **Request on-chain verification** and confirm in MetaMask. The wallet
   needs enough ETH on that network to send the request.
4. The panel shows "Verification requested." and then the request ID with
   **Awaiting oracle**. Within seconds the oracle answers on chain, and the
   panel shows the result and the oracle that fulfilled it.

   ![Oracle permissions and request controls in the Ethereum wallet panel](images/wallet-private.png)

   > *Screenshot pending:* `images/user-request-fulfilled.png`, a fulfilled
   > request with a valid result.

5. When the result is `VALID` and a badge contract is configured, the oracle
   mints a non-transferable badge to the requesting wallet in a separate
   transaction. It appears under **Attestation badges** a few seconds later.
   Other results do not mint a badge, and a failed mint does not change the
   verification result.

   > *Screenshot pending:* `images/user-badge.png`, the badge in the
   > **Attestation badges** panel.

## Read the result

| Status | Meaning |
| --- | --- |
| `VALID` | The three retrieved files match the record and the recording oracle is trusted. |
| `ARTIFACT_MISMATCH` | The package bytes differ from the attested package. |
| `SBOM_MISMATCH` | The SBOM bytes differ from the attested SBOM. |
| `SCAN_MISMATCH` | The scan bytes differ from the attested scan. |
| `UNTRUSTED_SIGNER` | The recording oracle is outside the current trust policy. |
| `RECORD_NOT_FOUND` | The network has no matching record for the selection. |
| `FILE_UNAVAILABLE` | A file or indexed IOTA object could not be retrieved. |

> *Screenshot pending:* `images/verifier-mismatch.png`, an example mismatch
> result such as `ARTIFACT_MISMATCH`.

A stale flag describes the Grype database's age or missing build information.
It is separate from the comparison of file bytes. The block timestamp shows
when the attestation was recorded.

## Troubleshooting

- **Wrong wallet network** · Switch to the chain selected in the dashboard and
  check the chain ID and RPC URL.
- **Oracle permission denied** · Connect the registry administrator account
  before authorizing or revoking an oracle.
- **No record on the selected network** · Check the exact name, version, and
  network logged by the pipeline.
- **Evidence unavailable** · Check Verdaccio, RustFS, and the IOTA object
  availability. The Compose smoke record can be read from the ledger, while a
  published release is required to verify the three evidence files.
- **Pipeline rejected** · Compare repository, workflow ref, app name, and
  audience to the oracle allowlist.
- **MetaMask reports a nonce error on private Geth** · The development chain
  was reset under the same chain ID. In MetaMask open Settings, Advanced, and
  choose **Clear activity tab data**.
- **No badge after a valid request** · Check that the badge contract is
  deployed and its address is set for the network, then wait a few seconds for
  the separate mint transaction.
