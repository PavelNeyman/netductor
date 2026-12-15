package upstream

import "strings"

// SingBoxPinnedVersion is the release we ship/cache/install by default (no "v" prefix).
//
// Pin rationale (2026-12): 1.14.9 — stable; generators use typed DNS, route actions
// (sniff/reject/hijack-dns), WG as endpoints, no independent_cache / legacy inbound sniff.
// Bump only with SHA map + install smoke on primary then secondary.
const SingBoxPinnedVersion = "1.14.9"

// SingBoxTarballSHA256: SHA-256 of official SagerNet release tarballs for SingBoxPinnedVersion.
// Key = linux-<arch> as in asset name (generic static builds, not glibc/musl variants).
var SingBoxTarballSHA256 = map[string]string{
	"linux-amd64":   "24cadd90f6907ea0c5786a7dd61a3bfc1aa6b6fd0c4455fcf8737b57f6018f33",
	"linux-arm64":   "4b5430e10694163a03abe0781213a4e1d9120394c21b65edcd6337d1b3a0d505",
	"linux-armv7":   "10c9e594182f92185281fd7c860d50541ccbff7c2b95bfb141e7c006ab8a3cba",
	"linux-mipsle":  "66c339a0264ce0c59dc849ae0dd0a820949beaa977585ee3ac8425a8900a8f3c",
	"linux-riscv64": "57866ecbc89e555e373bed8cdac946c98f5b0cd5662a94a46fa62899535c31a1",
}

// SingBoxSHA returns expected tarball hash for release arch (amd64, arm64, armv7, mipsle, …).
func SingBoxSHA(linuxArch string) string {
	return SingBoxTarballSHA256["linux-"+linuxArch]
}

// MatchSHA reports case-insensitive equality of hex digests.
func MatchSHA(got, want string) bool {
	return strings.EqualFold(strings.TrimSpace(got), strings.TrimSpace(want))
}
