#!/usr/bin/env bash
# Download the pinned Bombadil release to DEST and verify its digest.
#
#   scripts/bombadil.sh DEST
set -euo pipefail

VERSION=v0.8.0
case "$(uname -s)-$(uname -m)" in
Darwin-arm64) asset=bombadil-aarch64-darwin want=2ea26a68ac9b5296a8828ff138fb17a3343f7e8cf50647e9d1a81074505f995c ;;
Linux-x86_64) asset=bombadil-x86_64-linux want=d9d1d2832cb23c874744a4f20526d2064ce8571c31f8ecd01ddf8e1c44da4814 ;;
Linux-aarch64) asset=bombadil-aarch64-linux want=8ac5e26b609296ec7017480220baf310617b9a799352c6fd5e723b2a30d246d3 ;;
*) echo "no Bombadil build for $(uname -sm)" >&2; exit 1 ;;
esac
curl -fsSL --retry 3 -o "$1" "https://github.com/antithesishq/bombadil/releases/download/$VERSION/$asset"
got=$(shasum -a 256 "$1" | cut -d' ' -f1)
[ "$got" = "$want" ] || { rm -f "$1"; echo "bombadil digest mismatch: $got" >&2; exit 1; }
chmod +x "$1"
