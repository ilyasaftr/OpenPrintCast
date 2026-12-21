#!/bin/sh
# Regenerates rsrc_windows_{amd64,arm64}.syso (exe icon, manifest and version
# strings) from winres.json and assets/icon.ico. go-winres is run pinned and
# is not a module dependency. The committed files carry version 0.0.0.0; the
# release workflow regenerates them with --file-version/--product-version set
# to the release's numeric version before building.
cd "$(dirname "$0")/.." && go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,arm64
