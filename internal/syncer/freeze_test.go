package syncer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// Wire freeze (Day 59). The server rejects request fields it does not know (DisallowUnknownFields), so adding a
// field to a wire struct breaks every older peer unless ProtocolVersion moves with it. This test pins the
// protocol numbers, the paths, and every JSON field of every wire struct. Any change must be deliberate:
// FREEZE_UPDATE=1 rewrites the file, and a change to a struct must come with a new ProtocolVersion.

type frozenWire struct {
	About       string   `json:"about"`
	Protocol    int      `json:"protocol"`
	MinProtocol int      `json:"min_protocol"`
	Header      string   `json:"header"`
	Paths       []string `json:"paths"`
	Fields      []string `json:"fields"`
}

func walkFields(t reflect.Type, prefix string, seen map[reflect.Type]bool, out *[]string) {
	for t.Kind() == reflect.Ptr || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || seen[t] || t.PkgPath() == "time" {
		return
	}
	seen[t] = true
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			walkFields(f.Type, prefix, seen, out)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		ft := f.Type
		*out = append(*out, prefix+t.Name()+"."+name+" "+normalizeFieldType(ft.String()))
		walkFields(ft, prefix, seen, out)
	}
}

// normalizeFieldType keeps Go 1.27+ type aliases compatible with the frozen wire manifest:
// in Go 1.27, encoding/json.RawMessage is an alias for encoding/json/jsontext.Value.
func normalizeFieldType(s string) string {
	return strings.ReplaceAll(s, "jsontext.Value", "json.RawMessage")
}

func currentWire() frozenWire {
	var fields []string
	seen := map[reflect.Type]bool{}
	for _, v := range []any{WireOp{}, SummaryResponse{}, OpsRequest{}, OpsResponse{}, PushRequest{}, PushResponse{}, ErrorResponse{}, EnrollRequest{}, EnrollResponse{}} {
		walkFields(reflect.TypeOf(v), "", seen, &fields)
	}
	sort.Strings(fields)
	paths := []string{PathSummary, PathOps, PathPush, PathEnroll}
	sort.Strings(paths)
	return frozenWire{
		About:    "The sync wire format of the beta. Changing a field without moving ProtocolVersion breaks older peers. See docs/freeze.md.",
		Protocol: ProtocolVersion, MinProtocol: MinProtocol, Header: HeaderProto, Paths: paths, Fields: fields,
	}
}

func diffWire(fz, cur frozenWire) []string {
	var bad []string
	if cur.Protocol <= 0 || cur.MinProtocol <= 0 || cur.MinProtocol > cur.Protocol {
		bad = append(bad, fmt.Sprintf("invalid protocol bounds: %d/%d", cur.MinProtocol, cur.Protocol))
	}
	if strings.TrimSpace(cur.Header) == "" {
		bad = append(bad, "wire header name must not be empty")
	}
	if hasDup(cur.Paths) {
		bad = append(bad, fmt.Sprintf("duplicate endpoint paths in %v", cur.Paths))
	}
	if hasDup(cur.Fields) {
		bad = append(bad, "duplicate wire fields detected")
	}
	if fz.Protocol != cur.Protocol || fz.MinProtocol != cur.MinProtocol || fz.Header != cur.Header {
		bad = append(bad, fmt.Sprintf("protocol numbers or header changed: frozen %d/%d %q, now %d/%d %q", fz.Protocol, fz.MinProtocol, fz.Header, cur.Protocol, cur.MinProtocol, cur.Header))
	}
	if !reflect.DeepEqual(fz.Paths, cur.Paths) {
		bad = append(bad, fmt.Sprintf("endpoint paths changed: frozen %v, now %v", fz.Paths, cur.Paths))
	}
	if !reflect.DeepEqual(fz.Fields, cur.Fields) {
		have := map[string]bool{}
		for _, f := range cur.Fields {
			have[f] = true
		}
		for _, f := range fz.Fields {
			if !have[f] {
				bad = append(bad, "wire field removed or changed: "+f)
			}
		}
		was := map[string]bool{}
		for _, f := range fz.Fields {
			was[f] = true
		}
		for _, f := range cur.Fields {
			if !was[f] {
				bad = append(bad, "wire field added without a protocol bump: "+f+" (the server rejects unknown fields)")
			}
		}
	}
	return bad
}

func TestWireFormatIsFrozen(t *testing.T) {
	cur := currentWire()
	path := filepath.Join("testdata", "freeze", "wire.json")
	if os.Getenv("FREEZE_UPDATE") == "1" {
		b, _ := json.MarshalIndent(cur, "", "  ")
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Skip("freeze file rewritten")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the freeze file is missing: %v", err)
	}
	var fz frozenWire
	if err := json.Unmarshal(raw, &fz); err != nil {
		t.Fatal(err)
	}
	if len(fz.Fields) == 0 || len(fz.Paths) == 0 {
		t.Fatal("the freeze file pins nothing")
	}
	for _, msg := range diffWire(fz, cur) {
		t.Error(msg)
	}
}

func TestWalkFieldsSeesNestedAndRenamedFields(t *testing.T) {
	type inner struct {
		A int `json:"a"`
	}
	type cyclic struct {
		Next *cyclic `json:"next"`
		When time.Time
	}
	type outer struct {
		In  *inner            `json:"in"`
		Xs  []inner           `json:"xs"`
		Map map[string]*inner `json:"mp"`
		Opt string            `json:",omitempty"`
		Skp int               `json:"-"`
		Cyc *cyclic           `json:"cyc"`
		Pri string
		_   struct{}
	}
	var got []string
	walkFields(reflect.TypeOf(outer{}), "", map[reflect.Type]bool{}, &got)
	joined := strings.Join(got, "|")
	for _, want := range []string{"outer.in", "outer.xs", "outer.mp", "outer.Opt", "outer.Pri", "inner.a", "cyclic.next", "cyclic.When"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	if strings.Contains(joined, "Skp") {
		t.Errorf("a json:\"-\" field was listed: %v", got)
	}
}

func TestWireFreezeDiffCatchesEveryDrift(t *testing.T) {
	base := frozenWire{
		Protocol: 2, MinProtocol: 2, Header: "X-Offgrid-Proto",
		Paths:  []string{"/sync/ops"},
		Fields: []string{"Op.seq int64"},
	}
	if got := diffWire(base, base); len(got) != 0 {
		t.Fatalf("identical wire failed: %v", got)
	}

	cases := map[string]frozenWire{
		"protocol changed":     {Protocol: 3, MinProtocol: 2, Header: base.Header, Paths: base.Paths, Fields: base.Fields},
		"min_protocol lowered": {Protocol: 2, MinProtocol: 1, Header: base.Header, Paths: base.Paths, Fields: base.Fields},
		"invalid bounds":       {Protocol: 1, MinProtocol: 2, Header: base.Header, Paths: base.Paths, Fields: base.Fields},
		"header renamed":       {Protocol: 2, MinProtocol: 2, Header: "X-Other", Paths: base.Paths, Fields: base.Fields},
		"path changed":         {Protocol: 2, MinProtocol: 2, Header: base.Header, Paths: []string{"/sync/v2/ops"}, Fields: base.Fields},
		"field added":          {Protocol: 2, MinProtocol: 2, Header: base.Header, Paths: base.Paths, Fields: []string{"Op.extra string", "Op.seq int64"}},
		"field removed":        {Protocol: 2, MinProtocol: 2, Header: base.Header, Paths: base.Paths, Fields: []string{}},
	}
	for name, cur := range cases {
		if got := diffWire(base, cur); len(got) == 0 {
			t.Errorf("%s was not caught by diffWire", name)
		}
	}

	// Empty header, duplicate paths, and duplicate fields must fail.
	extraCases := map[string]frozenWire{
		"empty header":     {Protocol: 2, MinProtocol: 2, Header: " ", Paths: base.Paths, Fields: base.Fields},
		"duplicate path":   {Protocol: 2, MinProtocol: 2, Header: base.Header, Paths: []string{"/sync/ops", "/sync/ops"}, Fields: base.Fields},
		"duplicate fields": {Protocol: 2, MinProtocol: 2, Header: base.Header, Paths: base.Paths, Fields: []string{"Op.seq int64", "Op.seq int64"}},
	}
	for name, cur := range extraCases {
		if got := diffWire(base, cur); len(got) == 0 {
			t.Errorf("%s was not caught by diffWire", name)
		}
	}

	// Anonymous embedded struct fields and literal dash json:"-," tags.
	type embedded struct {
		Emb int `json:"emb"`
	}
	type wrapper struct {
		embedded
		Dash string `json:"-,"`
		Skip string `json:"-"`
	}
	var wf []string
	walkFields(reflect.TypeOf(wrapper{}), "", map[reflect.Type]bool{}, &wf)
	joined := strings.Join(wf, "|")
	if !strings.Contains(joined, "embedded.emb") || !strings.Contains(joined, "wrapper.- ") || strings.Contains(joined, "Skip") {
		t.Fatalf("unexpected walkFields result for embedded/dash: %v", wf)
	}
	if got := normalizeFieldType("[]jsontext.Value"); got != "[]json.RawMessage" {
		t.Fatalf("normalizeFieldType = %q, want []json.RawMessage", got)
	}
}

func hasDup(ss []string) bool {
	seen := make(map[string]bool, len(ss))
	for _, s := range ss {
		if seen[s] {
			return true
		}
		seen[s] = true
	}
	return false
}
