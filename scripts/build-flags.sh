#!/bin/sh
# Docker builds exclude .git, so CI supplies the exact checked-out revision.
set -eu
commit=${BUILD_COMMIT:-$(git rev-parse HEAD 2>/dev/null || true)}
built=${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
pkg=media-roller/src/media
printf '%s\n' "-X $pkg.buildVersion=${BUILD_VERSION:-Development} -X $pkg.buildCommit=$commit -X $pkg.buildDate=$built"
