//go:build !embedtunnel

package main

// Source-only and development builds intentionally contain no tunnel binary.
var embeddedTunnelClient []byte
