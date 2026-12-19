package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Concurrent submissions write to the index from many goroutines, so every
// pooled connection must wait for the write lock instead of failing with
// SQLITE_BUSY.
func TestSQLiteIndexConcurrentWrites(t *testing.T) {
	index, err := NewSQLiteIndex(filepath.Join(t.TempDir(), "concurrent.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	ctx := context.Background()

	const writers = 32
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			record := AttestationRecord{
				Network: "ethereum-sepolia", App: "burst", Version: "1.0.0",
				ScanID: fmt.Sprintf("burst-%d", i), ArtifactHash: "artifact", SBOMHash: "sbom",
				ScanHash: "scan", Status: "pending", SubmittedAt: time.Now().UTC(),
			}
			if err := index.Save(ctx, record); err != nil {
				errs <- fmt.Errorf("save %s: %w", record.ScanID, err)
				return
			}
			transaction := EthereumTransaction{
				ScanID: record.ScanID, Hash: fmt.Sprintf("0x%064x", i),
				Raw: []byte{byte(i)}, Sender: "0xsender", Nonce: uint64(i),
			}
			if err := index.SaveEthereumTransaction(ctx, record.Network, transaction); err != nil {
				errs <- fmt.Errorf("save transaction %s: %w", record.ScanID, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
