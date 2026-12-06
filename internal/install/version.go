package install

import (
	"cmp"
	"regexp"
	"strings"
)

// InstallPlan identifies the running build, the verified installed build, and
// the version decision shown before any program or PATH changes.
type InstallPlan struct {
	Installed, Target, Action string
	// InstalledSHA256 is empty when there is no verified installation manifest.
	InstalledSHA256 string
	// TargetSHA256 identifies the running executable selected for installation.
	TargetSHA256 string
}

// Semantic version identifiers can exceed a machine integer. Compare numeric
// identifiers by length and then digits after rejecting leading zeroes.
var releaseVersion = regexp.MustCompile("^v?(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\\.[0-9A-Za-z-]+)*))?(?:\\+[0-9A-Za-z-]+(?:\\.[0-9A-Za-z-]+)*)?$")

func numeric(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
func parseVersion(s string) []string {
	parts := releaseVersion.FindStringSubmatch(s)
	if parts != nil {
		for _, id := range strings.Split(parts[4], ".") {
			if numeric(id) && len(id) > 1 && id[0] == '0' {
				return nil
			}
		}
	}
	return parts
}
func compareIdentifier(a, b string) int {
	an, bn := numeric(a), numeric(b)
	switch {
	case an && bn:
		if n := cmp.Compare(len(a), len(b)); n != 0 {
			return n
		}
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}
func compareReleases(a, b []string) int {
	for i := 1; i <= 3; i++ {
		if n := compareIdentifier(a[i], b[i]); n != 0 {
			return n
		}
	}
	if a[4] == "" || b[4] == "" {
		return cmp.Compare(len(b[4]), len(a[4]))
	}
	left, right := strings.Split(a[4], "."), strings.Split(b[4], ".")
	for i := 0; i < min(len(left), len(right)); i++ {
		if n := compareIdentifier(left[i], right[i]); n != 0 {
			return n
		}
	}
	return cmp.Compare(len(left), len(right))
}
func versionPlan(target string, previous Manifest, exists bool, hash string) InstallPlan {
	plan := InstallPlan{Target: target, TargetSHA256: hash, Installed: previous.Version, Action: "Install"}
	if !exists {
		plan.Installed = "Not installed"
		return plan
	}
	plan.InstalledSHA256 = previous.BinarySHA256
	a, b := parseVersion(target), parseVersion(previous.Version)
	switch {
	case a == nil || b == nil:
		plan.Action = "Unknown"
		if previous.BinarySHA256 == hash && previous.Version == target {
			plan.Action = "Reinstall"
		}
	default:
		order := compareReleases(a, b)
		switch {
		case order > 0:
			plan.Action = "Upgrade"
		case order < 0:
			plan.Action = "Downgrade"
		default:
			plan.Action = "Reinstall"
		}
	}
	return plan
}
