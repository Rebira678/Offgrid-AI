package telemetry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"offgrid/internal/netfault"
	"offgrid/internal/syncer"
)

func TestPeerLabelEdgeMatrix(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"http://127.0.0.1:8080", "127.0.0.1:8080"},
		{"https://DESKTOP-NODE:7878/path?query=1", "desktop-node:7878"},
		{"http://user:secret@10.0.0.1:9090", "10.0.0.1:9090"},
		{"http://[::1]:8443", "[::1]:8443"},
		{"not-a-valid-url", "invalid"},
		{"", "invalid"},
		{"http://host-with-unicode-🚀:8080", "other"},
	}

	for _, tc := range cases {
		got := PeerLabel(tc.input)
		if got != tc.want {
			t.Errorf("PeerLabel(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestClassifyErrMatrix(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil_error", nil, "none"},
		{"partitioned", netfault.ErrPartitioned, "offline"},
		{"bad_signature", syncer.ErrBadSignature, "auth"},
		{"remote_401", &syncer.RemoteError{Status: http.StatusUnauthorized}, "auth"},
		{"remote_403", &syncer.RemoteError{Status: http.StatusForbidden}, "auth"},
		{"remote_500", &syncer.RemoteError{Status: http.StatusInternalServerError}, "refused"},
		{"deadline_exceeded", context.DeadlineExceeded, "timeout"},
		{"url_error", &url.Error{Op: "Get", URL: "http://127.0.0.1", Err: errors.New("connection failed")}, "unreachable"},
		{"net_op_error", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("dial failed")}, "unreachable"},
		{"unclassified_error", errors.New("some custom error"), "other"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyErr(tc.err)
			if got != tc.want {
				t.Errorf("ClassifyErr(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestReadPeersHostileAndOversizedFiles(t *testing.T) {
	dir := t.TempDir()

	// 1. Valid peer status
	validData := `{"peer":"127.0.0.1:8001","last_error_class":"none"}`
	if err := os.WriteFile(filepath.Join(dir, "127.0.0.1_8001.json"), []byte(validData), 0600); err != nil {
		t.Fatal(err)
	}

	// 2. Oversized file (> 4096 bytes)
	hugeData := fmt.Sprintf(`{"peer":"127.0.0.1:8002","last_error_class":"none","pad":"%s"}`, string(make([]byte, 5000)))
	if err := os.WriteFile(filepath.Join(dir, "huge.json"), []byte(hugeData), 0600); err != nil {
		t.Fatal(err)
	}

	// 3. Corrupted JSON
	if err := os.WriteFile(filepath.Join(dir, "corrupt.json"), []byte("{not-valid-json"), 0600); err != nil {
		t.Fatal(err)
	}

	// 4. Illegal last_error_class
	badClassData := `{"peer":"127.0.0.1:8003","last_error_class":"unauthorized_class"}`
	if err := os.WriteFile(filepath.Join(dir, "bad_class.json"), []byte(badClassData), 0600); err != nil {
		t.Fatal(err)
	}

	// 5. Illegal peer label
	badPeerData := `{"peer":"bad-peer-with-symbols!@#","last_error_class":"none"}`
	if err := os.WriteFile(filepath.Join(dir, "bad_peer.json"), []byte(badPeerData), 0600); err != nil {
		t.Fatal(err)
	}

	// 6. Non-json file
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte(validData), 0600); err != nil {
		t.Fatal(err)
	}

	peers, ignored := ReadPeers(dir)
	if len(peers) != 1 {
		t.Fatalf("expected exactly 1 valid peer, got %d: %+v", len(peers), peers)
	}
	if peers[0].Peer != "127.0.0.1:8001" {
		t.Errorf("unexpected peer parsed: %+v", peers[0])
	}
	if ignored != 0 {
		t.Errorf("expected 0 ignored overflow peers, got %d", ignored)
	}
}

func TestSyncRecorderConcurrentRecordStress(t *testing.T) {
	dir := t.TempDir()
	rec := &SyncRecorder{
		Dir:        dir,
		Peer:       "http://127.0.0.1:9090",
		WriteEvery: 10 * time.Millisecond,
	}

	var wg sync.WaitGroup
	workers := 10
	iterations := 25

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				var err error
				if (workerID+i)%2 == 1 {
					err = errors.New("transient error")
				}
				_ = rec.Record(Round{
					Pulled:   i,
					Pushed:   i * 2,
					Duration: time.Duration(i) * time.Millisecond,
					Err:      err,
				})
			}
		}(w)
	}

	wg.Wait()
	if err := rec.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	peers, _ := ReadPeers(dir)
	if len(peers) != 1 {
		t.Fatalf("expected 1 peer status after concurrent records, got %d", len(peers))
	}
	if peers[0].Peer != "127.0.0.1:9090" {
		t.Errorf("unexpected peer in file: %s", peers[0].Peer)
	}
}
