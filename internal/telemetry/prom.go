// Package telemetry is how a node answers "is it working?": a metrics endpoint in the Prometheus text format
// (written by hand: counters and gauges need nothing more), health and readiness endpoints, alerts that
// evaluate themselves and point at a runbook entry, and a structured logger with fixed keys.
//
// Two rules shape it.
//
//  1. No label can carry text a person typed, and none can multiply without bound. Every label name is on an
//     allow-list, every value is checked against a closed set or a strict pattern, and a family has at most
//     MaxSeries series. A series that breaks a rule is dropped and counted, never written.
//  2. Nothing here sends anything anywhere. It answers questions asked of it, on a loopback address.
package telemetry

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MaxSeries is the most series one metric family may have.
const MaxSeries = 32

var (
	nameRe = regexp.MustCompile(`^offgrid_[a-z][a-z0-9_]*$`)
	peerRe = regexp.MustCompile(`^[a-z0-9._:\[\]-]{1,64}$`)
	verRe  = regexp.MustCompile(`^[0-9A-Za-z._+-]{1,32}$`)
	closed = map[string]map[string]bool{
		"status":    set("open", "in_progress", "done", "queued", "running", "dead"),
		"state":     set("active", "revoked"),
		"volume":    set("db", "blobs"),
		"direction": set("pulled", "pushed"),
		"severity":  set("warning", "critical"),
		"class":     set("none", "offline", "unreachable", "timeout", "auth", "refused", "other"),
	}
	// AlertNames is filled by alerts.go: the only legal values of the "alert" label.
	alertNames = map[string]bool{}
)

func set(v ...string) map[string]bool {
	m := map[string]bool{}
	for _, s := range v {
		m[s] = true
	}
	return m
}

// AllowedLabels lists the label names a metric may carry.
func AllowedLabels() []string {
	out := []string{"peer", "version", "go", "alert"}
	for k := range closed {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func validLabel(name, value string) bool {
	switch name {
	case "peer":
		return peerRe.MatchString(value)
	case "version", "go":
		return verRe.MatchString(value)
	case "alert":
		return alertNames[value]
	}
	if c, ok := closed[name]; ok {
		return c[value]
	}
	return false
}

type series struct {
	labels [][2]string
	value  float64
}

type family struct {
	name, help, typ string
	series          []series
}

// Builder collects metrics and renders them. Problems are not errors: a bad series is dropped and remembered.
type Builder struct {
	fams     []*family
	byName   map[string]*family
	problems []string
}

// NewBuilder returns an empty Builder.
func NewBuilder() *Builder { return &Builder{byName: map[string]*family{}} }

// Gauge adds a gauge series. kv is label name, value, label name, value...
func (b *Builder) Gauge(name, help string, value float64, kv ...string) {
	b.add(name, help, "gauge", value, kv)
}

// Counter adds a counter series; the name must end in _total.
func (b *Builder) Counter(name, help string, value float64, kv ...string) {
	b.add(name, help, "counter", value, kv)
}

func (b *Builder) drop(format string, a ...any) {
	b.problems = append(b.problems, fmt.Sprintf(format, a...))
}

func (b *Builder) add(name, help, typ string, v float64, kv []string) {
	switch {
	case !nameRe.MatchString(name):
		b.drop("%q: bad metric name", name)
		return
	case typ == "counter" && !strings.HasSuffix(name, "_total"):
		b.drop("%s: a counter must end in _total", name)
		return
	case typ == "gauge" && strings.HasSuffix(name, "_total"):
		b.drop("%s: a gauge must not end in _total", name)
		return
	case math.IsNaN(v) || math.IsInf(v, 0):
		b.drop("%s: not a finite number", name)
		return
	case len(kv)%2 != 0:
		b.drop("%s: odd label list", name)
		return
	}
	s := series{value: v}
	seen := map[string]bool{}
	for i := 0; i < len(kv); i += 2 {
		if !validLabel(kv[i], kv[i+1]) || seen[kv[i]] {
			b.drop("%s: label %s=%q is not allowed", name, kv[i], clip(kv[i+1]))
			return
		}
		seen[kv[i]] = true
		s.labels = append(s.labels, [2]string{kv[i], kv[i+1]})
	}
	sort.Slice(s.labels, func(i, j int) bool { return s.labels[i][0] < s.labels[j][0] })
	f := b.byName[name]
	if f == nil {
		f = &family{name: name, help: help, typ: typ}
		b.byName[name] = f
		b.fams = append(b.fams, f)
	} else if f.typ != typ {
		b.drop("%s: used as both %s and %s", name, f.typ, typ)
		return
	}
	if len(f.series) >= MaxSeries {
		b.drop("%s: more than %d series", name, MaxSeries)
		return
	}
	for _, o := range f.series {
		if labelKey(o) == labelKey(s) {
			b.drop("%s: the same series twice", name)
			return
		}
	}
	f.series = append(f.series, s)
}

func clip(s string) string {
	if r := []rune(s); len(r) > 20 {
		return string(r[:20]) + "…"
	}
	return s
}

// Problems lists what was dropped and why (never the offending text beyond a short clip).
func (b *Builder) Problems() []string { return b.problems }

var helpEsc = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
var valEsc = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// Render writes the Prometheus text exposition format (version 0.0.4), families sorted by name.
func (b *Builder) Render() string {
	fams := append([]*family(nil), b.fams...)
	sort.Slice(fams, func(i, j int) bool { return fams[i].name < fams[j].name })
	var sb strings.Builder
	for _, f := range fams {
		fmt.Fprintf(&sb, "# HELP %s %s\n# TYPE %s %s\n", f.name, helpEsc.Replace(f.help), f.name, f.typ)
		ss := append([]series(nil), f.series...)
		sort.SliceStable(ss, func(i, j int) bool { return labelKey(ss[i]) < labelKey(ss[j]) })
		for _, s := range ss {
			sb.WriteString(f.name)
			if len(s.labels) > 0 {
				sb.WriteByte('{')
				for i, l := range s.labels {
					if i > 0 {
						sb.WriteByte(',')
					}
					fmt.Fprintf(&sb, `%s="%s"`, l[0], valEsc.Replace(l[1]))
				}
				sb.WriteByte('}')
			}
			sb.WriteByte(' ')
			sb.WriteString(strconv.FormatFloat(s.value, 'g', -1, 64))
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func labelKey(s series) string {
	var sb strings.Builder
	for _, l := range s.labels {
		sb.WriteString(l[0] + "=" + l[1] + ",")
	}
	return sb.String()
}
