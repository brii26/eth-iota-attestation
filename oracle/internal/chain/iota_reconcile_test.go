package chain

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brii26/eth-iota-attestation/oracle/internal/store"
)

// Reconciliation reads only notarizations missing from the index, so its cost
// does not grow with the signer's history.
func TestIOTAReconcileSkipsIndexedRecords(t *testing.T) {
	ctx := t.Context()
	index, err := store.NewSQLiteIndex(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	signer := "0x" + strings.Repeat("1", 64)
	token := strings.Repeat("t", 32)
	hash := "0x" + strings.Repeat("0", 64)
	now := time.Now().UTC().Truncate(time.Second)
	object := func(n int) string { return "0x" + strings.Repeat(string(rune('a'+n)), 64) }

	var mu sync.Mutex
	owned := []string{object(0), object(1)}
	reads := map[string]int{}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		respond := func(value any) { _ = json.NewEncoder(w).Encode(value) }
		switch {
		case r.URL.Path == "/network":
			respond(map[string]string{"name": "iota-testnet", "signer": signer})
		case r.URL.Path == "/records":
			respond(map[string][]string{"ids": owned})
		case strings.HasPrefix(r.URL.Path, "/record/"):
			id := strings.TrimPrefix(r.URL.Path, "/record/")
			reads[id]++
			respond(iotaRecord{
				iotaPayload: iotaPayload{1, "fixture", "1.0.0", "scan-" + id[2:6], hash, hash, hash},
				IOTAReceipt: store.IOTAReceipt{TxRef: "digest-" + id[2:6], RecordID: id, Signer: signer, IncludedAt: &now},
				Timestamp:   now,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()

	adapter, err := NewIOTAAdapter(ctx, service.URL, token, []string{signer}, index)
	if err != nil {
		t.Fatal(err)
	}
	reconcile := func() map[string]int {
		t.Helper()
		mu.Lock()
		clear(reads)
		mu.Unlock()
		if err := adapter.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return map[string]int{object(0): reads[object(0)], object(1): reads[object(1)], object(2): reads[object(2)]}
	}

	if got := reconcile(); got[object(0)] != 1 || got[object(1)] != 1 {
		t.Fatalf("first reconciliation should read both objects once: %v", got)
	}
	if got := reconcile(); got[object(0)] != 0 || got[object(1)] != 0 {
		t.Fatalf("indexed objects were read again: %v", got)
	}
	mu.Lock()
	owned = append(owned, object(2))
	mu.Unlock()
	if got := reconcile(); got[object(0)] != 0 || got[object(1)] != 0 || got[object(2)] != 1 {
		t.Fatalf("only the new object should be read: %v", got)
	}
	for _, n := range []int{0, 1, 2} {
		indexed, err := index.IOTARecordIndexed(ctx, adapter.Name(), object(n))
		if err != nil || !indexed {
			t.Fatalf("object %d not indexed: %v, %v", n, indexed, err)
		}
	}
}
