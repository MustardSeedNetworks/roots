// SPDX-License-Identifier: BUSL-1.1

// Package buildinfo is the fleet's build-metadata contract: which product a
// binary is, the four fields a release is stamped with, and the
// unauthenticated GET /__version document that reports them, so an operator
// can verify which binary is running and that its UI was embedded, and a
// launcher probing a port can tell which product answered.
//
// The ldflags variables stay in each product's internal/version package, since
// -X can only set a package-level string and the import path is the product's.
// A product builds an [Info] from them and hands it to [Info.Resolve] and
// [Handler]; the wire contract lives here once.
package buildinfo

import (
	"runtime/debug"
	"strings"
)

const (
	shortCommitLen = 7
	// DefaultVersion is reported when neither ldflags nor the toolchain
	// supplied a version.
	DefaultVersion = "dev"
	// Unknown is reported for a product, commit, build time or UI hash that is
	// not known.
	Unknown = "unknown"
)

// Info is the build metadata. The JSON keys are the contract shared by every
// product's /__version.
type Info struct {
	// Product is the fleet name ("seed", "stem", "niac", "trellis"), a
	// constant the product sets rather than an ldflags stamp. The products'
	// fallback port windows overlap, so a port alone does not say which
	// product is behind it.
	Product     string `json:"product"`
	Version     string `json:"version"`
	Commit      string `json:"commit"`
	BuildTime   string `json:"buildTime"`
	UIBuildHash string `json:"uiBuildHash"`
}

// Resolve fills what ldflags left empty. A stamped Version is authoritative and
// is not mixed with VCS data; without one, the Go toolchain's build info (a
// module built locally) is used. Every field is non-empty afterwards, so the
// response shape never varies.
func (i Info) Resolve() Info {
	info, _ := debug.ReadBuildInfo()
	return i.resolve(info)
}

func (i Info) resolve(bi *debug.BuildInfo) Info {
	if i.Product == "" {
		i.Product = Unknown
	}
	if i.Version == "" {
		i.Version, i.Commit, i.BuildTime = fromBuildInfo(bi)
	}
	if i.Commit == "" {
		i.Commit = Unknown
	}
	if i.BuildTime == "" {
		i.BuildTime = Unknown
	}
	if i.UIBuildHash == "" {
		i.UIBuildHash = Unknown
	}
	return i
}

// fromBuildInfo reads the module version and VCS stamp. vcs.modified is
// deliberately ignored: the go tool already stamps "+dirty" onto Main.Version
// for a modified tree.
func fromBuildInfo(bi *debug.BuildInfo) (version, commit, buildTime string) {
	version, commit, buildTime = DefaultVersion, Unknown, Unknown
	if bi == nil {
		return version, commit, buildTime
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" {
		version = v
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value[:min(len(s.Value), shortCommitLen)]
		case "vcs.time":
			buildTime = s.Value
		}
	}
	return version, commit, buildTime
}

// ReleaseTrain is the calendar release train, YYYY.MM, derived from an
// RFC 3339 build time, or [Unknown] when the build time is not one.
func ReleaseTrain(buildTime string) string {
	const yearMonth = len("2006-01")
	if len(buildTime) < yearMonth || buildTime == Unknown {
		return Unknown
	}
	return strings.ReplaceAll(buildTime[:yearMonth], "-", ".")
}
