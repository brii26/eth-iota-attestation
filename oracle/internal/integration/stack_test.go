// Package integration runs the issue #27 scenarios against a running Compose
// stack: the GitHub pipeline, every verification status, network switching,
// dependency outages, a failed transaction and an oracle restart during a
// submission. scripts/integration-test.sh prepares the environment.
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brii26/eth-iota-attestation/smart-contract/registry"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const (
	private = "ethereum-private"
	sepolia = "ethereum-sepolia"
)

type result struct {
	Role     string    `json:"role"`
	Scenario string    `json:"scenario"`
	Expected string    `json:"expected"`
	Observed string    `json:"observed"`
	Pass     bool      `json:"pass"`
	Detail   string    `json:"detail,omitempty"`
	At       time.Time `json:"at"`
}

type ledger struct {
	network  string
	client   *ethclient.Client
	registry *registry.AttestationRegistry
}

type stack struct {
	t       *testing.T
	oracle  string
	dir     string
	repo    string
	app     string
	http    *http.Client
	private *ledger
	sepolia *ledger
	admin   *bind.TransactOpts
	blobs   *minio.Client
	started time.Time
	results []result
}

type pipelineRun struct {
	ID         int64
	Version    string
	Conclusion string
	URL        string
}

func TestStack(t *testing.T) {
	if os.Getenv("ATTESTATION_STACK_TEST") != "1" {
		t.Skip("set ATTESTATION_STACK_TEST=1 to test a running stack; see scripts/integration-test.sh")
	}
	s := newStack(t)

	expectedNetworks := private
	if s.sepolia != nil {
		expectedNetworks = private + "," + sepolia
	}
	s.check("verifier", "oracle serves the configured networks", expectedNetworks, s.networks(), "")

	// Pipeline: a workflow run from the allowlisted repository records an attestation.
	main := s.runPipeline(private, nil)
	s.check("pipeline", "workflow run attests a release", "success", main.Conclusion, main.URL)
	record := s.settled(private, main.Version, time.Minute)
	if !s.check("pipeline", "oracle index holds one included record", "1 included", summarize(record), main.Version) {
		t.FailNow()
	}
	scanID, recordID := field(record[0], "scanId"), field(record[0], "recordId")
	s.check("pipeline", "scan ID is recorded on chain", "true", s.scanUsed(s.private, scanID), scanID)

	// Pipeline: submissions without a valid GitHub Actions token are refused.
	s.unauthorizedPipeline()

	// Verifier: every verification status and the release history.
	s.check("verifier", "verify by record ID", "VALID", s.verify(private, main.Version, recordID), recordID)
	s.check("verifier", "verify latest record", "VALID", s.verify(private, main.Version, ""), "")
	s.check("verifier", "history lists the release", "included", s.historyStatus(private, main.Version), "")
	key := fmt.Sprintf("%s/%s/%s/%s.json", private, s.app, main.Version, scanID)
	restore := s.replaceBlob("sboms", key, appendByte)
	s.check("verifier", "SBOM changed in storage", "SBOM_MISMATCH", s.verify(private, main.Version, recordID), "")
	restore()
	restore = s.replaceBlob("scans", key, appendByte)
	s.check("verifier", "scan changed in storage", "SCAN_MISMATCH", s.verify(private, main.Version, recordID), "")
	restore()
	restore = s.tamperArtifact(main.Version)
	s.check("verifier", "package changed in the registry", "ARTIFACT_MISMATCH", s.verify(private, main.Version, recordID), "")
	restore()
	restore = s.replaceBlob("sboms", key, nil)
	s.check("verifier", "SBOM missing from storage", "FILE_UNAVAILABLE", s.verify(private, main.Version, recordID), "")
	restore()
	s.check("verifier", "version that was never attested", "RECORD_NOT_FOUND", s.verify(private, "0.0.0-not-attested", ""), "")
	s.check("verifier", "record ID with the wrong version", "RECORD_NOT_FOUND", s.verify(private, main.Version+"-other", recordID), "")
	s.check("verifier", "all files restored", "VALID", s.verify(private, main.Version, recordID), "")

	// Untrusted signer and a failed transaction while the oracle is revoked.
	oracle := common.HexToAddress(s.signer(private, main.Version, recordID))
	s.setOracle(oracle, false)
	reauthorize := true
	t.Cleanup(func() {
		if reauthorize {
			s.setOracle(oracle, true)
		}
	})
	s.check("verifier", "recording oracle revoked", "UNTRUSTED_SIGNER", s.verify(private, main.Version, recordID), oracle.Hex())
	revoked := s.runPipeline(private, nil)
	s.check("failure", "transaction from a revoked oracle: workflow", "failure", revoked.Conclusion, revoked.URL)
	failed := s.settled(private, revoked.Version, time.Minute)
	s.check("failure", "transaction from a revoked oracle: oracle index", "1 failed", summarize(failed), revoked.Version)
	if len(failed) == 1 {
		s.check("failure", "transaction from a revoked oracle: nothing on chain", "false", s.scanUsed(s.private, field(failed[0], "scanId")), "")
	}
	s.setOracle(oracle, true)
	reauthorize = false
	s.check("verifier", "oracle authorized again", "VALID", s.verify(private, main.Version, recordID), "")

	// Dependency outages during verification never produce a false status.
	s.withStopped("geth", func() {
		s.check("failure", "verify while the Ethereum RPC is down", "HTTP 500", s.verify(private, main.Version, recordID), "no status is reported")
	})
	s.withStopped("verdaccio", func() {
		s.check("failure", "verify while Verdaccio is down", "FILE_UNAVAILABLE", s.verify(private, main.Version, recordID), "")
	})
	s.withStopped("rustfs", func() {
		s.check("failure", "verify while RustFS is down", "FILE_UNAVAILABLE", s.verify(private, main.Version, recordID), "")
		storageDown := s.runPipeline(private, nil)
		s.check("failure", "submission while RustFS is down: workflow", "failure", storageDown.Conclusion, storageDown.URL)
		rejected := s.settled(private, storageDown.Version, time.Minute)
		s.check("failure", "submission while RustFS is down: oracle index", "1 failed", summarize(rejected), storageDown.Version)
		if len(rejected) == 1 {
			s.check("failure", "submission while RustFS is down: nothing on chain", "false", s.scanUsed(s.private, field(rejected[0], "scanId")), "")
		}
	})
	s.check("verifier", "dependencies back", "VALID", s.verify(private, main.Version, recordID), "")

	// Network switch and an oracle restart while a Sepolia write is pending.
	if s.sepolia == nil {
		t.Log("STACK_SEPOLIA_RPC_URL is unset; skipping the Sepolia scenarios")
		return
	}
	var restart string
	remote := s.runPipeline(sepolia, func(version string, finished <-chan struct{}) {
		restart = s.restartWhilePending(version, finished)
	})
	s.check("failure", "oracle restart during a Sepolia submission", "restarted while pending", restart, "workflow "+remote.Conclusion+" "+remote.URL)
	s.waitHealthy("oracle")
	recovered := s.settled(sepolia, remote.Version, 5*time.Minute)
	s.check("failure", "after the restart: oracle index", "1 included", summarize(recovered), remote.Version)
	if len(recovered) == 1 {
		remoteScan, remoteRecord := field(recovered[0], "scanId"), field(recovered[0], "recordId")
		s.check("failure", "after the restart: scan ID on Sepolia", "true", s.scanUsed(s.sepolia, remoteScan), remoteScan)
		s.check("failure", "after the restart: on-chain record matches", remoteScan, s.recordScan(s.sepolia, remoteRecord), "record "+remoteRecord)
		s.check("verifier", "switch network: verify on Sepolia", "VALID", s.verify(sepolia, remote.Version, remoteRecord), "")
		s.check("verifier", "switch network: Sepolia history", "included", s.historyStatus(sepolia, remote.Version), "")
	}
	s.check("verifier", "switch network: private release absent on Sepolia", "RECORD_NOT_FOUND", s.verify(sepolia, main.Version, ""), "")
}

func newStack(t *testing.T) *stack {
	s := &stack{
		t:       t,
		oracle:  strings.TrimRight(need(t, "STACK_ORACLE_URL"), "/"),
		dir:     need(t, "STACK_COMPOSE_DIR"),
		repo:    need(t, "STACK_PIPELINE_REPO"),
		app:     envOr("STACK_APP", "@attestation/demo"),
		http:    &http.Client{Timeout: 2 * time.Minute},
		started: time.Now().UTC(),
	}
	s.private = dial(t, private, need(t, "STACK_PRIVATE_RPC_URL"), need(t, "STACK_PRIVATE_REGISTRY"))
	if rpc := os.Getenv("STACK_SEPOLIA_RPC_URL"); rpc != "" {
		s.sepolia = dial(t, sepolia, rpc, need(t, "STACK_SEPOLIA_REGISTRY"))
	}
	key, err := crypto.HexToECDSA(strings.TrimPrefix(need(t, "STACK_ADMIN_PRIVATE_KEY"), "0x"))
	if err != nil {
		t.Fatal("STACK_ADMIN_PRIVATE_KEY is not a private key")
	}
	chainID, err := s.private.client.ChainID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.admin, err = bind.NewKeyedTransactorWithChainID(key, chainID); err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(need(t, "RUSTFS_ENDPOINT"))
	if err != nil {
		t.Fatal(err)
	}
	s.blobs, err = minio.New(endpoint.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(need(t, "RUSTFS_ACCESS_KEY"), need(t, "RUSTFS_SECRET_KEY"), ""),
		Secure: endpoint.Scheme == "https",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.writeReport)
	return s
}

func dial(t *testing.T, network, rpc, address string) *ledger {
	client, err := ethclient.DialContext(t.Context(), rpc)
	if err != nil {
		t.Fatalf("%s RPC: %v", network, err)
	}
	contract, err := registry.NewAttestationRegistry(common.HexToAddress(address), client)
	if err != nil {
		t.Fatal(err)
	}
	return &ledger{network: network, client: client, registry: contract}
}

// check records a scenario result and fails the test if it does not match.
func (s *stack) check(role, scenario, expected, observed, detail string) bool {
	s.t.Helper()
	r := result{Role: role, Scenario: scenario, Expected: expected, Observed: observed,
		Pass: expected == observed, Detail: detail, At: time.Now().UTC()}
	s.results = append(s.results, r)
	if r.Pass {
		s.t.Logf("PASS %s / %s: %s", role, scenario, observed)
	} else {
		s.t.Errorf("FAIL %s / %s: expected %q, observed %q %s", role, scenario, expected, observed, detail)
	}
	return r.Pass
}

func (s *stack) writeReport() {
	output := os.Getenv("STACK_REPORT")
	if output == "" {
		return
	}
	passed := 0
	for _, r := range s.results {
		if r.Pass {
			passed++
		}
	}
	report, err := json.MarshalIndent(map[string]any{
		"startedAt": s.started, "finishedAt": time.Now().UTC(), "pipelineRepository": s.repo,
		"passed": passed, "failed": len(s.results) - passed, "results": s.results,
	}, "", "  ")
	if err == nil {
		err = os.WriteFile(output, append(report, '\n'), 0o644)
	}
	if err != nil {
		s.t.Errorf("write report: %v", err)
	}
}

func (s *stack) do(method, target string, body any, token string) (int, map[string]any, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, s.oracle+target, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := s.http.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	var decoded map[string]any
	_ = json.NewDecoder(response.Body).Decode(&decoded)
	return response.StatusCode, decoded, nil
}

func (s *stack) networks() string {
	code, body, err := s.do(http.MethodGet, "/api/v1/networks", nil, "")
	if err != nil || code != http.StatusOK {
		return fmt.Sprintf("HTTP %d %v", code, err)
	}
	var names []string
	list, _ := body["networks"].([]any)
	for _, item := range list {
		names = append(names, fmt.Sprint(item))
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func (s *stack) verifyResponse(network, version, recordID string) (string, map[string]any) {
	request := map[string]string{"network": network, "app": s.app, "version": version}
	if recordID != "" {
		request["recordId"] = recordID
	}
	code, body, err := s.do(http.MethodPost, "/api/v1/verify", request, "")
	if err != nil {
		return "error: " + err.Error(), nil
	}
	if code != http.StatusOK {
		return fmt.Sprintf("HTTP %d", code), body
	}
	return field(body, "status"), body
}

func (s *stack) verify(network, version, recordID string) string {
	status, _ := s.verifyResponse(network, version, recordID)
	return status
}

func (s *stack) signer(network, version, recordID string) string {
	status, body := s.verifyResponse(network, version, recordID)
	if status != "VALID" {
		s.t.Fatalf("cannot read the recording oracle: verification returned %s", status)
	}
	return field(body, "signer")
}

func (s *stack) records(network, version string) ([]map[string]any, error) {
	query := url.Values{"network": {network}, "app": {s.app}, "limit": {"100"}}
	if version != "" {
		query.Set("version", version)
	}
	code, body, err := s.do(http.MethodGet, "/api/v1/records?"+query.Encode(), nil, "")
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("records: HTTP %d", code)
	}
	raw, _ := body["records"].([]any)
	list := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if record, ok := item.(map[string]any); ok {
			list = append(list, record)
		}
	}
	return list, nil
}

// settled waits until the release's records are no longer pending.
func (s *stack) settled(network, version string, wait time.Duration) []map[string]any {
	s.t.Helper()
	deadline := time.Now().Add(wait)
	for {
		list, err := s.records(network, version)
		pending := err != nil
		for _, record := range list {
			pending = pending || field(record, "status") == "pending"
		}
		if !pending || time.Now().After(deadline) {
			return list
		}
		time.Sleep(2 * time.Second)
	}
}

func (s *stack) historyStatus(network, version string) string {
	list, err := s.records(network, "")
	if err != nil {
		return err.Error()
	}
	for _, record := range list {
		if field(record, "version") == version {
			return field(record, "status")
		}
	}
	return "not listed"
}

func (s *stack) unauthorizedPipeline() {
	body := map[string]any{
		"network": private, "app": s.app, "version": "0.0.0-unauthorized", "scanId": "stack-test-unauthorized",
		"claimedHashes": map[string]string{"artifact": strings.Repeat("0", 64), "sbom": strings.Repeat("1", 64), "scan": strings.Repeat("2", 64)},
		"sbom":          map[string]string{"bomFormat": "CycloneDX"},
		"scan":          map[string]any{"matches": []any{}},
	}
	forged := "eyJhbGciOiJSUzI1NiIsImtpZCI6ImZha2UifQ." +
		"eyJpc3MiOiJodHRwczovL3Rva2VuLmFjdGlvbnMuZ2l0aHVidXNlcmNvbnRlbnQuY29tIiwiZXhwIjo5OTk5OTk5OTk5fQ.Zm9yZ2Vk"
	for _, token := range []struct{ name, value string }{
		{"no token", ""}, {"random string", "not-a-real-token"}, {"forged JWT", forged},
	} {
		code, response, err := s.do(http.MethodPost, "/api/v1/attestations", body, token.value)
		observed := fmt.Sprintf("HTTP %d %s", code, errorCode(response))
		if err != nil {
			observed = err.Error()
		}
		s.check("pipeline", "unauthorized submission: "+token.name, "HTTP 403 ERR_UNAUTHORIZED_PIPELINE", observed, "")
	}
	code, _, err := s.do(http.MethodGet, "/api/v1/attestations/"+private+"/stack-test-unauthorized", nil, "")
	observed := fmt.Sprintf("HTTP %d", code)
	if err != nil {
		observed = err.Error()
	}
	s.check("pipeline", "unauthorized submissions are not recorded", "HTTP 404", observed, "")
}

func (s *stack) gh(args ...string) (string, error) {
	out, err := exec.Command("gh", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (s *stack) latestDispatch() (int64, string) {
	out, err := s.gh("run", "list", "-R", s.repo, "--workflow", "attest.yml", "--event", "workflow_dispatch",
		"--limit", "5", "--json", "databaseId,url")
	if err != nil {
		return 0, ""
	}
	var runs []struct {
		DatabaseID int64  `json:"databaseId"`
		URL        string `json:"url"`
	}
	_ = json.Unmarshal([]byte(out), &runs)
	var id int64
	var link string
	for _, run := range runs {
		if run.DatabaseID > id {
			id, link = run.DatabaseID, run.URL
		}
	}
	return id, link
}

// runPipeline dispatches the attestation workflow for a network and waits for
// it to finish. during, if set, runs while the workflow is in progress.
func (s *stack) runPipeline(network string, during func(version string, finished <-chan struct{})) pipelineRun {
	s.t.Helper()
	if network == private {
		_, _ = s.gh("variable", "delete", "ATTESTATION_NETWORK", "-R", s.repo)
	} else {
		if out, err := s.gh("variable", "set", "ATTESTATION_NETWORK", "-R", s.repo, "--body", network); err != nil {
			s.t.Fatalf("set ATTESTATION_NETWORK: %v: %s", err, out)
		}
		defer s.gh("variable", "delete", "ATTESTATION_NETWORK", "-R", s.repo)
	}
	previous, _ := s.latestDispatch()
	if out, err := s.gh("workflow", "run", "attest.yml", "-R", s.repo, "--ref", "main"); err != nil {
		s.t.Fatalf("dispatch the workflow: %v: %s", err, out)
	}
	var run pipelineRun
	for deadline := time.Now().Add(2 * time.Minute); run.ID <= previous; {
		if time.Now().After(deadline) {
			s.t.Fatal("the dispatched workflow run did not appear")
		}
		time.Sleep(3 * time.Second)
		run.ID, run.URL = s.latestDispatch()
	}
	run.Version = fmt.Sprintf("1.0.0-ci.%d.1", run.ID)
	s.t.Logf("workflow run %s for %s on %s", run.URL, run.Version, network)

	finished, hookDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(hookDone)
		if during != nil {
			during(run.Version, finished)
		}
	}()
	for deadline := time.Now().Add(20 * time.Minute); run.Conclusion == ""; {
		if time.Now().After(deadline) {
			close(finished)
			<-hookDone
			s.t.Fatalf("workflow run %d did not finish", run.ID)
		}
		time.Sleep(5 * time.Second)
		out, err := s.gh("run", "view", strconv.FormatInt(run.ID, 10), "-R", s.repo, "--json", "status,conclusion")
		var state struct{ Status, Conclusion string }
		if err == nil && json.Unmarshal([]byte(out), &state) == nil && state.Status == "completed" {
			run.Conclusion = state.Conclusion
		}
	}
	close(finished)
	<-hookDone
	return run
}

// restartWhilePending restarts the oracle once the release's chain write is
// signed and stored but not yet confirmed.
func (s *stack) restartWhilePending(version string, finished <-chan struct{}) string {
	for {
		select {
		case <-finished:
			return "workflow finished before a pending write was seen"
		default:
		}
		list, err := s.records(sepolia, version)
		if err == nil && len(list) == 1 {
			switch status := field(list[0], "status"); {
			case status == "pending" && field(list[0], "txRef") != "":
				cmd := exec.Command("docker", "compose", "restart", "oracle")
				cmd.Dir = s.dir
				if out, err := cmd.CombinedOutput(); err != nil {
					return fmt.Sprintf("restart failed: %v: %s", err, out)
				}
				return "restarted while pending"
			case status != "pending":
				return "write was " + status + " before the restart"
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func (s *stack) compose(args ...string) {
	s.t.Helper()
	cmd := exec.Command("docker", append([]string{"compose"}, args...)...)
	cmd.Dir = s.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		s.t.Fatalf("docker compose %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func (s *stack) waitHealthy(service string) {
	s.t.Helper()
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		cmd := exec.Command("docker", "compose", "ps", "--format", "json", service)
		cmd.Dir = s.dir
		out, err := cmd.Output()
		if err != nil {
			continue
		}
		var state struct{ State, Health string }
		line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		if strings.HasPrefix(line, "[") {
			var states []struct{ State, Health string }
			if json.Unmarshal([]byte(line), &states) == nil && len(states) > 0 {
				state = states[0]
			}
		} else {
			_ = json.Unmarshal([]byte(line), &state)
		}
		if state.State == "running" && (state.Health == "" || state.Health == "healthy") {
			return
		}
	}
	s.t.Fatalf("%s did not become healthy", service)
}

// withStopped stops a Compose service for the duration of fn.
func (s *stack) withStopped(service string, fn func()) {
	s.t.Helper()
	s.compose("stop", service)
	defer func() {
		s.compose("start", service)
		s.waitHealthy(service)
		s.waitHealthy("oracle")
	}()
	fn()
}

func appendByte(data []byte) []byte { return append(append([]byte{}, data...), '\n') }

// replaceBlob changes or, with a nil change, removes a stored object and
// returns a function that restores the original bytes.
func (s *stack) replaceBlob(bucket, key string, change func([]byte) []byte) func() {
	s.t.Helper()
	ctx := context.Background()
	object, err := s.blobs.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		s.t.Fatal(err)
	}
	original, err := io.ReadAll(object)
	object.Close()
	if err != nil {
		s.t.Fatalf("read %s/%s: %v", bucket, key, err)
	}
	put := func(data []byte) {
		if _, err := s.blobs.PutObject(ctx, bucket, key, bytes.NewReader(data), int64(len(data)),
			minio.PutObjectOptions{ContentType: "application/json"}); err != nil {
			s.t.Fatalf("write %s/%s: %v", bucket, key, err)
		}
	}
	if change == nil {
		if err := s.blobs.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{}); err != nil {
			s.t.Fatal(err)
		}
	} else {
		put(change(original))
	}
	return func() { put(original) }
}

// tamperArtifact appends bytes to the published package in Verdaccio's storage.
func (s *stack) tamperArtifact(version string) func() {
	s.t.Helper()
	name := s.app[strings.LastIndex(s.app, "/")+1:]
	file := path.Join("/verdaccio/storage/data", s.app, name+"-"+version+".tgz")
	s.compose("exec", "-T", "verdaccio", "sh", "-c", `cp "$1" "$1.orig" && printf tampered >> "$1"`, "sh", file)
	return func() { s.compose("exec", "-T", "verdaccio", "sh", "-c", `mv "$1.orig" "$1"`, "sh", file) }
}

func (s *stack) setOracle(oracle common.Address, authorize bool) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	opts := *s.admin
	opts.Context = ctx
	var tx *types.Transaction
	var err error
	if authorize {
		tx, err = s.private.registry.AuthorizeOracle(&opts, oracle)
	} else {
		tx, err = s.private.registry.RevokeOracle(&opts, oracle)
	}
	if err != nil {
		s.t.Fatalf("change oracle permission: %v", err)
	}
	receipt, err := bind.WaitMined(ctx, s.private.client, tx)
	if err != nil || receipt.Status != types.ReceiptStatusSuccessful {
		s.t.Fatalf("oracle permission transaction %s failed: %v", tx.Hash(), err)
	}
}

func (s *stack) scanUsed(l *ledger, scanID string) string {
	used, err := l.registry.IsScanIdUsed(&bind.CallOpts{Context: context.Background()}, scanID)
	if err != nil {
		return "error: " + err.Error()
	}
	return strconv.FormatBool(used)
}

func (s *stack) recordScan(l *ledger, recordID string) string {
	id, ok := new(big.Int).SetString(recordID, 10)
	if !ok {
		return "invalid record ID " + recordID
	}
	record, err := l.registry.GetRecord(&bind.CallOpts{Context: context.Background()}, id)
	if err != nil {
		return "error: " + err.Error()
	}
	return record.ScanId
}

func summarize(records []map[string]any) string {
	if len(records) != 1 {
		return fmt.Sprintf("%d records", len(records))
	}
	return "1 " + field(records[0], "status")
}

func field(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if value, ok := m[key]; ok && value != nil {
		return fmt.Sprint(value)
	}
	return ""
}

func errorCode(body map[string]any) string {
	if inner, ok := body["error"].(map[string]any); ok {
		return field(inner, "code")
	}
	return ""
}

func need(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Fatalf("%s is required", name)
	}
	return value
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
