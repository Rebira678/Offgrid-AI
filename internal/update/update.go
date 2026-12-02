// Package update answers one question, only when asked: is there a newer release? It never downloads or installs
// anything and never runs in the background: an offline-first tool must not phone home on its own.
package update

import (
import (
	"fmt"
	"strings"
)
// DefaultURL is where releases are published.
const DefaultURL = "https://api.github.com/repos/Rebira678/Offgrid-AI/releases/latest"

const maxBody = 1 << 20

// Version is a parsed x.y.z with an optional pre-release suffix.
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

// Parse reads "1.2.3", "v1.2.3" or "1.2.3-rc1". Build metadata after + is ignored.
func Parse(s string) (Version, error) {
	raw := s
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, build, hasBuild := strings.Cut(s, "+")
	if hasBuild && build == "" {
		return Version{}, fmt.Errorf("update: %q is not a version like 1.2.3", raw)
	}
	core, pre, hasPre := strings.Cut(s, "-")
	if hasPre && !validPrerelease(pre) {
		return Version{}, fmt.Errorf("update: %q is not a version like 1.2.3", raw)
	}
	p0, rest, ok := strings.Cut(core, ".")
	if !ok {
		return Version{}, fmt.Errorf("update: %q is not a version like 1.2.3", raw)
	}
	p1, p2, ok := strings.Cut(rest, ".")
	if !ok || strings.ContainsRune(p2, '.') {
		return Version{}, fmt.Errorf("update: %q is not a version like 1.2.3", raw)
	}
	var n [3]int
	for i, p := range [3]string{p0, p1, p2} {
		v, ok := parseDecUint(p)
		if !ok {
			return Version{}, fmt.Errorf("update: %q is not a version like 1.2.3", raw)
		}
		n[i] = v
	}
	return Version{n[0], n[1], n[2], pre}, nil
}

// parseDecUint parses a canonical base-10 non-negative integer without leading zeros.
func parseDecUint(p string) (int, bool) {
	if p == "" || (len(p) > 1 && p[0] == '0') {
		return 0, false
	}
	var v int
	const maxDiv10 = int(^uint(0)>>1) / 10
	const maxMod10 = int(^uint(0)>>1) % 10
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		d := int(c - '0')
		if v > maxDiv10 || (v == maxDiv10 && d > maxMod10) {
			return 0, false
		}
		v = v*10 + d
	}
	return v, true
}

func validPrerelease(pre string) bool {
	if pre == "" {
		return false
	}
	for pre != "" {
		var id string
		var more bool
		id, pre, more = strings.Cut(pre, ".")
		if id == "" || (more && pre == "") {
			return false
		}
		allDigits := true
		for i := 0; i < len(id); i++ {
			c := id[i]
			if c < '0' || c > '9' {
				allDigits = false
			}
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-') {
				return false
			}
		}
		// SemVer 2.0 §9: numeric pre-release identifiers MUST NOT include leading zeroes.
		if allDigits && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

func isCanonicalUint(s string) bool {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func cmpUintStrings(a, b string) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// Compare returns -1, 0 or 1. A pre-release is older than its release, and numeric pre-release parts compare numerically.
func Compare(a, b Version) int {
	for _, p := range [][2]int{{a.Major, b.Major}, {a.Minor, b.Minor}, {a.Patch, b.Patch}} {
		if p[0] != p[1] {
			if p[0] < p[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case a.Pre == b.Pre:
		return 0
	case a.Pre == "":
		return 1
	case b.Pre == "":
		return -1
	}
	ap, bp := a.Pre, b.Pre
	for ap != "" || bp != "" {
		if ap == "" {
			return -1
		}
		if bp == "" {
			return 1
		}
		var ai, bi string
		ai, ap, _ = strings.Cut(ap, ".")
		bi, bp, _ = strings.Cut(bp, ".")
		if ai == bi {
			continue
		}
		aNum := isCanonicalUint(ai)
		bNum := isCanonicalUint(bi)
		switch {
		case aNum && bNum:
			return cmpUintStrings(ai, bi)
		case aNum:
			return -1 // numeric identifiers have lower precedence than non-numeric
		case bNum:
			return 1
		case ai < bi:
			return -1
		default:
			return 1
		}
	}
	return 0
}
