package sqlstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Schema freeze (Day 59). From the beta on, a database written by any build can be opened by every later build,
// so a migration that has shipped is never edited. This test pins a hash of each migration's version, name and
// text. A later migration may be ADDED (that is how the schema grows, and golden_test.go then demands its golden
// database); changing or removing one that is pinned fails here.
//
// To record a deliberate change that has never reached a user, run with FREEZE_UPDATE=1 and say why in the
// pull request. After the beta tag there is no such case.

const freezeFile = "freeze/migrations.json"

type frozenMigrations struct {
	About      string            `json:"about"`
	Migrations map[string]string `json:"migrations"` // version -> sha256(version|name|sql)
}

func migrationHash(m migration) string {
	h := sha256.New()
	h.Write([]byte(strconv.Itoa(m.Version) + "\x00" + m.Name + "\x00" + m.SQL))
	return hex.EncodeToString(h.Sum(nil))
}

func currentMigrationHashes() map[string]string {
	out := map[string]string{}
	for _, m := range migrations {
		out[strconv.Itoa(m.Version)] = migrationHash(m)
	}
	return out
}

func diffMigrations(fz frozenMigrations, cur map[string]string) []string {
	var bad []string
	for v, want := range fz.Migrations {
		got, ok := cur[v]
		if !ok {
			bad = append(bad, "migration "+v+" is pinned but no longer exists: databases written by the beta could not be upgraded")
		} else if got != want {
			bad = append(bad, "migration "+v+" was edited after the freeze: add a new migration instead of changing a shipped one")
		}
	}
	sort.Strings(bad)
	return bad
}

func TestFrozenMigrationsAreUnchanged(t *testing.T) {
	cur := currentMigrationHashes()
	path := filepath.Join("testdata", freezeFile)
	if os.Getenv("FREEZE_UPDATE") == "1" {
		b, _ := json.MarshalIndent(frozenMigrations{
			About:      "Hash of every migration that has shipped. Never edit one; add a new migration. See docs/freeze.md.",
			Migrations: cur,
		}, "", "  ")
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Skip("freeze file rewritten")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the freeze file is missing: %v", err)
	}
	var fz frozenMigrations
	if err := json.Unmarshal(raw, &fz); err != nil {
		t.Fatal(err)
	}
	if len(fz.Migrations) == 0 {
		t.Fatal("the freeze file pins nothing")
	}
	for _, msg := range diffMigrations(fz, cur) {
		t.Error(msg)
	}
}

