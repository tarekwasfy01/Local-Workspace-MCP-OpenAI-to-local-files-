//go:build embedtunnel

package main

import _ "embed"

// build_assets/tunnel-client.exe is created temporarily by Build-OneFile.bat
// from a user-supplied tunnel-client binary and removed after the build.
//
//go:embed build_assets/tunnel-client.exe
var embeddedTunnelClient []byte
