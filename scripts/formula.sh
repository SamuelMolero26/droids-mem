#!/usr/bin/env bash
# Print the Homebrew formula for a release.
#
#   scripts/formula.sh vX.Y.Z DIST_DIR
#
# DIST_DIR holds the droids-mem-<tag>-<os>-<arch>.sha256 sidecars.
set -euo pipefail

TAG=$1 DIST=$2
REPO="SamuelMolero26/droids-mem"
BASE="https://github.com/$REPO/releases/download/$TAG"

sha() {
	local s
	s=$(awk '{print $1}' "$DIST/droids-mem-$TAG-$1.sha256")
	[[ "$s" =~ ^[0-9a-f]{64}$ ]] || { echo "bad sha256 for $1: '$s'" >&2; exit 1; }
	echo "$s"
}
DARWIN_ARM64=$(sha darwin-arm64)
DARWIN_AMD64=$(sha darwin-amd64)
LINUX_ARM64=$(sha linux-arm64)
LINUX_AMD64=$(sha linux-amd64)

# No `version` line: brew scans it from the URL, and `brew audit --strict`
# rejects the duplicate.
cat <<EOF
class DroidsMem < Formula
  desc "Persistent cross-session memory + native code graph for coding agents"
  homepage "https://github.com/$REPO"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "$BASE/droids-mem-$TAG-darwin-arm64"
      sha256 "$DARWIN_ARM64"
    else
      url "$BASE/droids-mem-$TAG-darwin-amd64"
      sha256 "$DARWIN_AMD64"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "$BASE/droids-mem-$TAG-linux-arm64"
      sha256 "$LINUX_ARM64"
    else
      url "$BASE/droids-mem-$TAG-linux-amd64"
      sha256 "$LINUX_AMD64"
    end
  end

  def install
    bin.install Dir["droids-mem-*"].first => "droids-mem"
  end

  test do
    assert_match "droids-mem", shell_output("#{bin}/droids-mem --version")
  end
end
EOF
