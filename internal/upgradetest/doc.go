// Package upgradetest holds the upgrade test (G6): an instance created by a released binary is started with the
// binary of the current build on the same data directory. The test drives both binaries over HTTP only, as an operator
// and the members' browsers would; it has no code of its own outside the test file.
//
// The test is skipped unless both binaries are given:
//
//	OSFM_UPGRADE_FROM=/path/to/osfm-<released version> OSFM_UPGRADE_TO=/path/to/osfm go test ./internal/upgradetest
//
// CI runs it in the "Binary (embedded web app)" job with the linux/amd64 binary of the v0.1.0-rc.1 release, checked
// against the release's SHA256SUMS (.github/workflows/ci.yml).
package upgradetest
