package sqlstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

func validateMigrationSequence(ms []migration) error {
	for i, m := range ms {
		if m.Version != i+1 {
			return fmt.Errorf("migration at index %d has version %d: versions must be 1,2,3 with no gaps", i, m.Version)
		}
		if strings.TrimSpace(m.Name) == "" {
			return fmt.Errorf("migration %d has an empty name", m.Version)
		}
		if strings.TrimSpace(m.SQL) == "" {
			return fmt.Errorf("migration %d has empty SQL", m.Version)
		}
	}
	return nil
}

func TestMigrationsAreNumberedWithoutGaps(t *testing.T) {
	if err := validateMigrationSequence(migrations); err != nil {
		t.Fatal(err)
	}
	// Every migration must have a corresponding golden database file.
	for _, m := range migrations {
		if _, err := os.Stat(goldenPath(m.Version)); err != nil {
			t.Errorf("migration %d (%s) is missing golden database %s: %v", m.Version, m.Name, goldenPath(m.Version), err)
		}
	}
}

func TestMigrationSequenceValidationCatchesGapsDuplicatesAndEmpties(t *testing.T) {
	badCases := map[string][]migration{
		"gap":          {{Version: 1, Name: "init", SQL: "CREATE TABLE t(a INT);"}, {Version: 3, Name: "v3", SQL: "ALTER TABLE t ADD b INT;"}},
		"duplicate":    {{Version: 1, Name: "init", SQL: "CREATE TABLE t(a INT);"}, {Version: 1, Name: "dup", SQL: "CREATE TABLE u(a INT);"}},
		"out of order": {{Version: 2, Name: "v2", SQL: "SELECT 1;"}, {Version: 1, Name: "v1", SQL: "SELECT 1;"}},
		"non-1 start":  {{Version: 2, Name: "v2", SQL: "SELECT 1;"}},
		"empty name":   {{Version: 1, Name: "  ", SQL: "SELECT 1;"}},
		"empty sql":    {{Version: 1, Name: "init", SQL: " \n\t "}},
	}
	for name, ms := range badCases {
		if err := validateMigrationSequence(ms); err == nil {
			t.Errorf("%s unexpectedly passed validation", name)
		}
	}
}

func TestMigrationHashSeesAnyChange(t *testing.T) {
	m := migrations[0]
	base := migrationHash(m)
	for name, mod := range map[string]migration{
		"name":    {m.Version, m.Name + " ", m.SQL},
		"sql":     {m.Version, m.Name, m.SQL + " "},
		"version": {m.Version + 1, m.Name, m.SQL},
	} {
		if migrationHash(mod) == base {
			t.Errorf("a change to the %s does not change the hash", name)
		}
	}
}

func TestFreezeDiffAllowsGrowthAndCatchesEditsOrRemovals(t *testing.T) {
	fz := frozenMigrations{Migrations: map[string]string{"1": "h1", "2": "h2"}}

	// Adding migration 3 is allowed.
	grown := map[string]string{"1": "h1", "2": "h2", "3": "h3"}
	if got := diffMigrations(fz, grown); len(got) != 0 {
		t.Fatalf("adding a new migration must be allowed, got %v", got)
	}

	// Editing migration 2 or removing migration 1 fails.
	broken := map[string]string{"2": "h2-edited"}
	got := diffMigrations(fz, broken)
	if len(got) != 2 || !strings.Contains(got[0], "no longer exists") || !strings.Contains(got[1], "edited after the freeze") {
		t.Fatalf("expected removal + edit errors, got %v", got)
	}
}
