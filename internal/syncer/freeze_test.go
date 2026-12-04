package syncer

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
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
		*out = append(*out, prefix+t.Name()+"."+name+" "+ft.String())
		walkFields(ft, prefix, seen, out)
	}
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

