// Package diag builds the support bundle: a zip a person can attach to a bug report without reading it first.
//
// What goes in it is decided by construction, not by scrubbing: the store reports only counts, versions and
// short identifiers (sqlstore.StoreDiag has no field that could hold text a person typed), environment variables
// are listed by NAME only, and key and hook files are described by size and permissions, never read. The one
// thing that is scrubbed is free text from the doctor's findings, which may mention paths: the data folder and the
// home folder are replaced. A test greps a bundle made from a database full of recognisable text and secrets.
package diag

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"offgrid/internal/doctor"
	"offgrid/internal/store/sqlstore"
)

// Inputs says what to collect. Every field may be empty.
type Inputs struct {
	Version   string
	Store     *sqlstore.Store // nil: the bundle says the database could not be opened
	StoreErr  error
	DBPath    string
	Doctor    []doctor.Check
	Env       []string // os.Environ()
	HooksPath string
	Files     []string // other files to describe by name, size and mode (keys, session secrets)
	Now       time.Time
}

// FileInfo describes a file without reading it.
type FileInfo struct {
	Name   string `json:"name"`
	Exists bool   `json:"exists"`
	Bytes  int64  `json:"bytes"`
	Mode   string `json:"mode"`
}

// HookInfo describes the webhook configuration: counts only, no URLs (they can carry tokens) and no secrets.
type HookInfo struct {
	Hooks       int            `json:"hooks"`
	IncludeText int            `json:"hooks_that_send_text"`
	EventTypes  map[string]int `json:"event_types"`
}

// Report is report.json.
type Report struct {
	GeneratedAt string              `json:"generated_at"`
	Program     string              `json:"program"`
	Go          string              `json:"go"`
	OS          string              `json:"os"`
	Arch        string              `json:"arch"`
	CPUs        int                 `json:"cpus"`
	Store       *sqlstore.StoreDiag `json:"store,omitempty"`
	StoreError  string              `json:"store_error,omitempty"`
	Doctor      []doctor.Check      `json:"doctor"`
	EnvNames    []string            `json:"environment_variables_set"`
	Files       []FileInfo          `json:"files"`
	Webhooks    *HookInfo           `json:"webhooks,omitempty"`
}

const readme = `Offgrid support bundle

This file was made by "offgrid diag". It is meant to be safe to attach to a bug report.

What is in report.json: program and Go versions, operating system, the doctor's findings, counts of tasks by
status and priority, how many ops and notes and attachments there are (not what they say), op kinds, replica
names and their highest sequence number, how many members there are and a short prefix of each device ID, the
names (not values) of OFFGRID_ environment variables that are set, and the size and permissions of key files.

What is NOT in it: task titles, sites, notes, attachment names or contents, member names, key material, session
secrets, webhook URLs or secrets, environment variable values, and the folder names of your data.

You can check: unzip it and read report.json. It is plain JSON.
`

// Build returns the zip.
func Build(ctx context.Context, in Inputs) ([]byte, error) {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	home, _ := os.UserHomeDir()
	dataDir := ""
	if in.DBPath != "" {
		if abs, err := filepath.Abs(in.DBPath); err == nil {
			dataDir = filepath.Dir(abs)
		}
	}
	r := Report{GeneratedAt: in.Now.UTC().Format(time.RFC3339), Program: in.Version, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(),
		Doctor: make([]doctor.Check, 0, len(in.Doctor)), EnvNames: []string{}, Files: []FileInfo{}}
	for _, c := range in.Doctor {
		c.Detail, c.Fix = scrub(c.Detail, dataDir, home), scrub(c.Fix, dataDir, home)
		r.Doctor = append(r.Doctor, c)
	}
	switch {
	case in.Store != nil:
		sd, err := in.Store.Diagnostics(ctx, in.Now)
		if err != nil {
			r.StoreError = scrub(err.Error(), dataDir, home)
		} else {
			r.Store = &sd
		}
	case in.StoreErr != nil:
		r.StoreError = scrub(in.StoreErr.Error(), dataDir, home)
	}
	envSeen := make(map[string]bool)
	for _, kv := range in.Env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "OFFGRID_") {
			if !envSeen[k] {
				envSeen[k] = true
				r.EnvNames = append(r.EnvNames, k)
			}
		}
	}
	sort.Strings(r.EnvNames)
	files := append([]string(nil), in.Files...)
	if in.DBPath != "" {
		files = append(files, in.DBPath, in.DBPath+"-wal")
	}
	if in.HooksPath != "" {
		files = append(files, in.HooksPath)
	}
	seen := map[string]bool{}
	r.Files = make([]FileInfo, 0, len(files))
	for _, f := range files {
		if abs, err := filepath.Abs(f); err == nil {
			f = abs
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		fi := FileInfo{Name: filepath.Base(f)}
		if st, err := os.Stat(f); err == nil {
			fi.Exists, fi.Bytes, fi.Mode = true, st.Size(), fmt.Sprintf("%04o", st.Mode().Perm())
		}
		r.Files = append(r.Files, fi)
	}
	if in.HooksPath != "" {
		r.Webhooks = describeHooks(in.HooksPath)
	}
	j, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range []struct {
		name string
		data []byte
	}{{"README.txt", []byte(readme)}, {"report.json", append(j, '\n')}} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: in.Now.UTC()})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// scrub replaces the data folder and the home folder in a finding's text.
func scrub(s, dataDir, home string) string {
	if dataDir != "" {
		s = strings.ReplaceAll(s, dataDir, "<data>")
	}
	if home != "" && home != "/" {
		s = strings.ReplaceAll(s, home, "~")
	}
	return s
}

// describeHooks reads the hooks file only to count what it holds. Anything unexpected becomes "unreadable".
func describeHooks(path string) *HookInfo {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var f struct {
		Hooks []struct {
			Events      []string `json:"events"`
			IncludeText bool     `json:"include_text"`
		} `json:"hooks"`
	}
	if json.Unmarshal(b, &f) != nil {
		return &HookInfo{EventTypes: map[string]int{"unreadable": 1}}
	}
	h := &HookInfo{Hooks: len(f.Hooks), EventTypes: map[string]int{}}
	for _, k := range f.Hooks {
		if k.IncludeText {
			h.IncludeText++
		}
		if len(k.Events) == 0 {
			h.EventTypes["all"]++
		}
		for _, e := range k.Events {
			h.EventTypes[e]++
		}
	}
	return h
}
