package npm

import (
	"regexp"
	"strings"
)

var (
	identifiers = regexp.MustCompile(`^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$`)
	digits      = regexp.MustCompile(`^[0-9]+$`)
)

// Split a registry key into the three numeric components and any prerelease
// identifiers. Build metadata must be valid but does not affect precedence.
func versionParts(key string) []string {
	version, build, hasBuild := strings.Cut(strings.TrimPrefix(key, "v"), "+")
	if hasBuild && !identifiers.MatchString(build) {
		return nil
	}
	core, pre, hasPre := strings.Cut(version, "-")
	parts := strings.SplitN(core, ".", 4)
	if len(parts) != 3 {
		return nil
	}
	if hasPre {
		if !identifiers.MatchString(pre) {
			return nil
		}
		parts = append(parts, strings.Split(pre, ".")...)
	}
	for i, part := range parts {
		if digits.MatchString(part) {
			if len(part) > 1 && part[0] == '0' {
				return nil
			}
		} else if i < 3 {
			return nil
		}
	}
	return parts
}

func compareVersions(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] == b[i] {
			continue
		}
		an, bn := digits.MatchString(a[i]), digits.MatchString(b[i])
		switch {
		case an && !bn:
			return -1
		case !an && bn:
			return 1
		case an && len(a[i]) != len(b[i]):
			// Compare by digit count first so large numbers cannot overflow.
			return len(a[i]) - len(b[i])
		default:
			return strings.Compare(a[i], b[i])
		}
	}
	// A release outranks its prereleases. For otherwise equal prereleases
	// the longer sequence of identifiers wins.
	if len(a) == 3 && len(b) > 3 {
		return 1
	}
	if len(a) > 3 && len(b) == 3 {
		return -1
	}
	return len(a) - len(b)
}
