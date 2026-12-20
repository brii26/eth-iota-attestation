// Command oracle runs the off-chain attestation API server.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/brii26/eth-iota-attestation/oracle/internal/api"
	"github.com/brii26/eth-iota-attestation/oracle/internal/chain"
	"github.com/brii26/eth-iota-attestation/oracle/internal/listener"
	"github.com/brii26/eth-iota-attestation/oracle/internal/store"
	"github.com/brii26/eth-iota-attestation/oracle/internal/verify"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	port := env("ORACLE_PORT", "8080")
	sqlitePath := env("SQLITE_PATH", "attestations.sqlite")
	verdaccioURL := env("VERDACCIO_URL", "http://127.0.0.1:4873")
	rustfsEndpoint := env("RUSTFS_ENDPOINT", "http://127.0.0.1:9000")
	rustfsAccessKey := env("RUSTFS_ACCESS_KEY", "rustfsadmin")
	rustfsSecretKey := env("RUSTFS_SECRET_KEY", "rustfsdevpassword123")

	audience, allowlist := os.Getenv("OIDC_AUDIENCE"), os.Getenv("OIDC_APP_ALLOWLIST")
	pipelineEnabled := audience != "" || allowlist != ""

	maxAgeHours, _ := strconv.Atoi(env("MAX_GRYPE_DB_AGE_HOURS", "48"))
	rateLimitPerMinute, _ := strconv.Atoi(env("ORACLE_RATE_LIMIT_PER_MINUTE", "600"))
	rateLimitBurst, _ := strconv.Atoi(env("ORACLE_RATE_LIMIT_BURST", "60"))
	maxAge := time.Duration(maxAgeHours) * time.Hour

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	log.Printf("Connecting to SQLite index: %s", sqlitePath)
	idx, err := store.NewSQLiteIndex(sqlitePath)
	if err != nil {
		log.Fatalf("failed to init SQLite index: %v", err)
	}
	defer idx.Close()

	log.Printf("Connecting to RustFS S3: %s", rustfsEndpoint)
	s3Store, err := store.NewS3Store(ctx, store.S3Config{
		Endpoint:  rustfsEndpoint,
		AccessKey: rustfsAccessKey,
		SecretKey: rustfsSecretKey,
	})
	if err != nil {
		if pipelineEnabled {
			log.Fatalf("cannot enable attestation submissions without RustFS: %v", err)
		}
		log.Printf("warning: RustFS S3 store not available (%v)", err)
	}

	var blobStore verify.BlobStore
	if s3Store != nil {
		blobStore = s3Store
	}
	var ipfsSBOM *store.IPFSSBOMStore
	if endpoint := os.Getenv("IPFS_KUBO_URL"); endpoint != "" {
		ipfsSBOM, err = store.NewIPFSSBOMStore(s3Store, idx, endpoint, os.Getenv("IPFS_PUBLIC_SBOM_APPS"))
		if err != nil {
			log.Fatalf("invalid IPFS backup configuration: %v", err)
		}
		blobStore = ipfsSBOM
	}

	verdaccioClient := verify.NewVerdaccioClient(verdaccioURL)

	// Build network adapter router
	router := chain.NewRouter()

	// 1. Ethereum Private (Geth --dev)
	privRPC := env("ETHEREUM_PRIVATE_RPC_URL", "http://127.0.0.1:8545")
	privContract := env("ETHEREUM_PRIVATE_CONTRACT_ADDRESS", "")
	oracleKey := env("ETHEREUM_ORACLE_PRIVATE_KEY", "")

	if privContract != "" && oracleKey != "" {
		privAdapter, err := chain.NewEthereumAdapter(ctx, chain.EthereumConfig{
			Name:            "ethereum-private",
			Endpoints:       []string{privRPC},
			ContractAddress: privContract,
			PrivateKeyHex:   oracleKey,
			Index:           idx,
		})
		if err != nil {
			log.Printf("warning: failed to init ethereum-private adapter: %v", err)
		} else {
			router.Register(privAdapter)
			log.Printf("Registered chain adapter: ethereum-private (contract: %s, rpc: %s)", privContract, privRPC)
		}
	} else if !pipelineEnabled && os.Getenv("ORACLE_ENABLE_MOCK") == "1" {
		mockPriv := chain.NewMockAdapter()
		router.Register(mockPriv)
		log.Printf("Notice: ETHEREUM_ORACLE_PRIVATE_KEY or contract address not set; using mock adapter for local testing")
	}

	// 2. Ethereum Sepolia
	sepoliaRPC := env("ETHEREUM_SEPOLIA_RPC_URL", "")
	sepoliaBackupRPC := env("ETHEREUM_SEPOLIA_BACKUP_RPC_URL", "")
	sepoliaContract := env("ETHEREUM_SEPOLIA_CONTRACT_ADDRESS", "")

	if sepoliaContract != "" && sepoliaRPC != "" && oracleKey != "" {
		endpoints := []string{sepoliaRPC}
		if sepoliaBackupRPC != "" {
			endpoints = append(endpoints, sepoliaBackupRPC)
		}
		sepoliaAdapter, err := chain.NewEthereumAdapter(ctx, chain.EthereumConfig{
			Name:            "ethereum-sepolia",
			Endpoints:       endpoints,
			ContractAddress: sepoliaContract,
			PrivateKeyHex:   oracleKey,
			Index:           idx,
		})
		if err != nil {
			log.Printf("warning: failed to init ethereum-sepolia adapter: %v", err)
		} else {
			router.Register(sepoliaAdapter)
			log.Print("Registered chain adapter: ethereum-sepolia")
		}
	}

	var iotaAdapter *chain.IOTAAdapter
	if endpoint := os.Getenv("IOTA_SERVICE_URL"); endpoint != "" {
		// The first reconciliation of a new index reads every notarization the
		// trusted signers own; raise this limit for a signer with a long history.
		reconcileTimeout := 2 * time.Minute
		if value := os.Getenv("IOTA_RECONCILE_TIMEOUT"); value != "" {
			reconcileTimeout, err = time.ParseDuration(value)
			if err != nil || reconcileTimeout <= 0 {
				log.Fatalf("invalid IOTA_RECONCILE_TIMEOUT %q", value)
			}
		}
		iotaCtx, iotaCancel := context.WithTimeout(context.Background(), reconcileTimeout)
		iotaAdapter, err = chain.NewIOTAAdapter(iotaCtx, endpoint, os.Getenv("IOTA_SERVICE_TOKEN"), strings.Split(os.Getenv("IOTA_TRUSTED_SIGNERS"), ","), idx)
		if err == nil {
			err = iotaAdapter.Reconcile(iotaCtx)
		}
		iotaCancel()
		if err != nil {
			log.Fatalf("failed to initialize IOTA adapter: %v", err)
		}
		router.Register(iotaAdapter)
	}

	var authorizePipeline func(context.Context, string, string) bool
	if pipelineEnabled {
		pipeline, err := verify.NewPipelineVerifier(context.Background(), audience, allowlist)
		if err != nil {
			log.Fatalf("invalid GitHub OIDC configuration: %v", err)
		}
		authorizePipeline = pipeline.Authorize
	} else {
		log.Print("GitHub OIDC is unconfigured. Attestation submissions are disabled.")
	}

	server := api.NewServer(api.Config{
		AuthorizePipeline:  authorizePipeline,
		S3Store:            s3Store,
		IPFSSBOM:           ipfsSBOM,
		Index:              idx,
		Router:             router,
		VerdaccioClient:    verdaccioClient,
		MaxGrypeDBAge:      maxAge,
		RateLimitPerMinute: rateLimitPerMinute,
		RateLimitBurst:     rateLimitBurst,
	})

	// Start background on-chain verification listeners for Ethereum networks
	workerCtx, workerCancel := context.WithCancel(context.Background())
	defer workerCancel()
	if iotaAdapter != nil {
		go reconcile(workerCtx, iotaAdapter.Name(), iotaAdapter.Reconcile)
	}

	verifyEngine := verify.NewEngine(verify.EngineConfig{
		BlobStore:       blobStore,
		ArtifactFetcher: verdaccioClient,
		MaxGrypeDBAge:   maxAge,
	})

	for _, netName := range router.SupportedNetworks() {
		if strings.HasPrefix(netName, "ethereum-") {
			ad, err := router.Get(netName)
			if err == nil {
				var mintBadge chain.BadgeMinter
				if ethereum, ok := ad.(*chain.EthereumAdapter); ok {
					go reconcile(workerCtx, netName, ethereum.Reconcile)
					configKey := strings.ToUpper(strings.ReplaceAll(netName, "-", "_")) + "_BADGE_CONTRACT_ADDRESS"
					if address := os.Getenv(configKey); address != "" {
						badgeCtx, cancel := context.WithTimeout(workerCtx, 10*time.Second)
						mintBadge, err = ethereum.BadgeMinter(badgeCtx, address)
						cancel()
						if err != nil {
							log.Printf("Badge issuance unavailable on %s: %v", netName, err)
						}
					}
				}
				w := listener.NewWorker(listener.Config{
					Adapter:      ad,
					Engine:       verifyEngine,
					Index:        idx,
					Network:      netName,
					PollInterval: 3 * time.Second,
					MintBadge:    mintBadge,
				})
				go w.Start(workerCtx)
				log.Printf("Started on-chain verification listener for network: %s", netName)
			}
		}
	}

	httpServer := &http.Server{
		Addr:         ":" + port,
		Handler:      server,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 90 * time.Second,
	}

	stopChan := make(chan os.Signal, 1)
	signal.Notify(stopChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("Oracle service listening on http://127.0.0.1:%s", port)
		log.Printf("Supported networks: %v", router.SupportedNetworks())
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	<-stopChan
	log.Println("Shutting down oracle service...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("server shutdown error: %v", err)
	}
	log.Println("Oracle service stopped cleanly")
}

func reconcile(workerCtx context.Context, network string, recover func(context.Context) error) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(workerCtx, time.Minute)
		err := recover(ctx)
		cancel()
		if err != nil && workerCtx.Err() == nil {
			log.Printf("reconcile %s: %v", network, err)
		}
		select {
		case <-workerCtx.Done():
			return
		case <-ticker.C:
		}
	}
}
