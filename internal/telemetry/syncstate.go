package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"offgrid/internal/netfault"
	"offgrid/internal/syncer"
)

// What a sync loop leaves behind so that another process (the metrics server, `offgrid health`) can tell how
// sync is going. One small file per peer in "<db>.sync/", written by the one loop that syncs with that peer, so
// no two processes ever write the same file. It holds a host and port, times, counts and an error CLASS: never an
// error message (which could carry a URL or a token) and never anything from a task.

// SyncDir is where the per-peer status files for a database live.
func SyncDir(db string) string { return db + ".sync" }

// MaxPeers is how many peer files are read; more are counted and ignored.
const MaxPeers = 16

// PeerStatus is one peer's file.
type PeerStatus struct {
	Peer          string    `json:"peer"` // host:port, lower case
	FirstSeen     time.Time `json:"first_seen"`
	LastAttempt   time.Time `json:"last_attempt"`
	LastOK        time.Time `json:"last_ok"` // zero: never succeeded
	Failures      int       `json:"consecutive_failures"`
	Rounds        int64     `json:"rounds"`
	RoundFailures int64     `json:"round_failures"`
	Pulled        int64     `json:"pulled"`
	Pushed        int64     `json:"pushed"`
	LastClass     string    `json:"last_error_class"` // none, offline, unreachable, timeout, auth, refused, other
	LastRoundMS   int64     `json:"last_round_ms"`
}

// PeerLabel turns a peer URL into the label used in files and metrics: host:port, lower case, nothing else.
func PeerLabel(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "invalid"
	}
	h := strings.ToLower(u.Host)
	if !peerRe.MatchString(h) {
		return "other"
	}
	return h
}

// ClassifyErr names the kind of failure without keeping its text.
func ClassifyErr(err error) string {
	var re *syncer.RemoteError
	var ne net.Error
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, netfault.ErrPartitioned):
		return "offline"
	case errors.Is(err, syncer.ErrBadSignature):
		return "auth"
	case errors.As(err, &re):
		if re.Status == http.StatusUnauthorized || re.Status == http.StatusForbidden {
			return "auth"
		}
		return "refused"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.As(err, new(*net.OpError)), errors.As(err, new(*url.Error)):
		return "unreachable"
	}
	return "other"
}

// Round is what one sync round did.
type Round struct {
	Pulled, Pushed int
	Duration       time.Duration
	Err            error
}

// SyncRecorder keeps one peer's status file up to date. To spare flash storage on small boxes it writes when
// something changed (the first round, a success after failures, a failure after success, a new error class) and
// otherwise at most once per WriteEvery; a success is therefore never more than WriteEvery late in the file.
type SyncRecorder struct {
	Dir        string
	Peer       string // the peer's URL; only host:port is kept
	Now        func() time.Time
	WriteEvery time.Duration // zero means 30s
	Disabled   bool          // record nothing (no database file to sit next to)

	mu        sync.Mutex
	st        PeerStatus
	loaded    bool
	lastWrite time.Time
}

func (r *SyncRecorder) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *SyncRecorder) path() string {
	label := PeerLabel(r.Peer)
	safe := strings.NewReplacer(":", "_", "[", "", "]", "").Replace(label)
	return filepath.Join(r.Dir, safe+".json")
}

// Record notes one finished round and writes the file if it should. A write failure is returned and is not fatal:
// monitoring must never stop the sync.
func (r *SyncRecorder) Record(rd Round) error {
	if r.Disabled {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now().UTC()
	if !r.loaded {
		r.loaded = true
		if b, err := os.ReadFile(r.path()); err == nil {
			_ = json.Unmarshal(b, &r.st)
		}
		if r.st.FirstSeen.IsZero() {
			r.st.FirstSeen = now
		}
		r.st.Peer = PeerLabel(r.Peer)
	}
	prevClass, prevFailing := r.st.LastClass, r.st.Failures > 0
	r.st.Rounds++
	r.st.LastAttempt = now
	r.st.LastRoundMS = rd.Duration.Milliseconds()
	class := ClassifyErr(rd.Err)
	if rd.Err == nil {
		r.st.LastOK, r.st.Failures, r.st.LastClass = now, 0, "none"
		r.st.Pulled += int64(rd.Pulled)
		r.st.Pushed += int64(rd.Pushed)
	} else {
		r.st.Failures++
		r.st.RoundFailures++
		r.st.LastClass = class
	}
	every := r.WriteEvery
	if every == 0 {
		every = 30 * time.Second
	}
	changed := prevFailing != (r.st.Failures > 0) || prevClass != r.st.LastClass
	if !changed && now.Sub(r.lastWrite) < every {
		return nil
	}
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(r.st)
	if err := writeAtomic(r.path(), b); err != nil {
		return err
	}
	r.lastWrite = now
	return nil
}

// Flush writes the current status regardless of the throttle (call it when the loop stops).
func (r *SyncRecorder) Flush() error {
	if r.Disabled {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		return nil
	}
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(r.st)
	return writeAtomic(r.path(), b)
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sync-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error { tmp.Close(); os.Remove(name); return err }
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// ReadPeers reads the status files in dir: at most MaxPeers, sorted by peer label, ignoring any file that is not
// a valid status. ignored counts the files left out for being too many.
func ReadPeers(dir string) (peers []PeerStatus, ignored int) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil || len(b) > 4096 {
			continue
		}
		var p PeerStatus
		if json.Unmarshal(b, &p) != nil || !peerRe.MatchString(p.Peer) || !validLabel("class", p.LastClass) {
			continue
		}
		dup := false
		for _, o := range peers {
			dup = dup || o.Peer == p.Peer
		}
		if !dup {
			peers = append(peers, p)
		}
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].Peer < peers[j].Peer })
	if len(peers) > MaxPeers {
		ignored = len(peers) - MaxPeers
		peers = peers[:MaxPeers]
	}
	return peers, ignored
}
