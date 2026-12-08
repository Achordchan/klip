package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"klip/internal/model"
	"klip/internal/snapshot"
	"klip/internal/syncclient"
)

// blobFiles writes n blob files and returns them as an export lists them.
func blobFiles(t *testing.T, n int) []snapshot.Blob {
	t.Helper()
	dir := t.TempDir()
	out := make([]snapshot.Blob, n)
	for i := range out {
		p := filepath.Join(dir, fmt.Sprintf("b%d", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("blob %d", i)), 0o600); err != nil {
			t.Fatal(err)
		}
		out[i] = snapshot.Blob{SHA256: fmt.Sprintf("%064x", i+1), SourcePath: p}
	}
	return out
}

// Several blobs are on their way at once, never more than blobUploads, and
// the count shown goes up one by one to the total.
func TestBlobsAreUploadedSideBySide(t *testing.T) {
	var now, most atomic.Int32
	var mu sync.Mutex
	got := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || !strings.HasPrefix(r.URL.Path, "/sync/blobs/") {
			http.NotFound(w, r)
			return
		}
		n := now.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		io.Copy(io.Discard, r.Body)
		time.Sleep(30 * time.Millisecond) // the round trip that one at a time waits for
		mu.Lock()
		got[strings.TrimPrefix(r.URL.Path, "/sync/blobs/")] = true
		mu.Unlock()
		now.Add(-1)
		io.WriteString(w, `{"existing":false}`)
	}))
	defer srv.Close()
	syn := unitSyncer(t, srv, signedIn(model.DefaultSettings()), &unitHistory{})
	blobs := blobFiles(t, 12)

	var seen []Progress
	err := syn.uploadBlobs(context.Background(), func(p Progress) { seen = append(seen, p) }, "token", "", blobs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(blobs) {
		t.Fatalf("%d of %d blobs sent", len(got), len(blobs))
	}
	if m := most.Load(); m < 2 || m > blobUploads {
		t.Errorf("%d uploads at once; want 2..%d", m, blobUploads)
	}
	if len(seen) != len(blobs)+1 {
		t.Fatalf("%d progress reports for %d blobs", len(seen), len(blobs))
	}
	for i, p := range seen {
		if p.Code != "upload_blobs" || p.Done != i || p.Total != len(blobs) {
			t.Fatalf("report %d: %+v", i, p)
		}
		if p.Percent < 68 || p.Percent > 83 {
			t.Fatalf("report %d: percent %d outside the step", i, p.Percent)
		}
	}
}

// The first failure stops the uploads still to go and is the error returned,
// not the cancellation that the uploads in flight end with.
func TestBlobUploadStopsAtTheFirstFailure(t *testing.T) {
	var tries atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if tries.Add(1) == 3 {
			w.WriteHeader(http.StatusInsufficientStorage)
			io.WriteString(w, `{"code":"storage_limit_exceeded","error":"over the limit"}`)
			return
		}
		time.Sleep(20 * time.Millisecond)
		io.WriteString(w, `{"existing":false}`)
	}))
	defer srv.Close()
	syn := unitSyncer(t, srv, signedIn(model.DefaultSettings()), &unitHistory{})
	blobs := blobFiles(t, 40)

	err := syn.uploadBlobs(context.Background(), nil, "token", "", blobs)
	if !syncclient.IsStatus(err, http.StatusInsufficientStorage) {
		t.Fatalf("err = %v; want the server's refusal", err)
	}
	if n := tries.Load(); n >= int32(len(blobs)) {
		t.Errorf("all %d blobs were tried after a failure", n)
	}
}

// A sync that is stopped ends its uploads with the reason it was stopped.
func TestBlobUploadEndsWhenTheSyncIsStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var tries atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if tries.Add(1) == 2 {
			cancel()
		}
		io.WriteString(w, `{"existing":false}`)
	}))
	defer srv.Close()
	syn := unitSyncer(t, srv, signedIn(model.DefaultSettings()), &unitHistory{})

	err := syn.uploadBlobs(ctx, nil, "token", "", blobFiles(t, 40))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v; want the cancellation", err)
	}
	if n := tries.Load(); n >= 40 {
		t.Errorf("all %d blobs were tried after the sync stopped", n)
	}
}
