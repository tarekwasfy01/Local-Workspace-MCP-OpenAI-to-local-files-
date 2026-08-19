//go:build windows

package main

import (
	_ "embed"
	"os"
	"path/filepath"
)

//go:embed LICENSE
var localLicense []byte

//go:embed licenses/Apache-2.0.txt
var tunnelApacheLicense []byte

//go:embed licenses/THIRD-PARTY-NOTICES.txt
var thirdPartyNotices []byte

//go:embed licenses/go-webview2-MIT.txt
var goWebView2License []byte

func extractLicenseBundle() (string, error) {
	dir := filepath.Join(appDataDir(), "licenses")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "LICENSES.txt")
	data := append([]byte("LOCAL WORKSPACE MCP — MIT LICENSE\r\n\r\n"), localLicense...)
	data = append(data, []byte("\r\n\r\nTHIRD-PARTY NOTICES\r\n\r\n")...)
	data = append(data, thirdPartyNotices...)
	data = append(data, []byte("\r\n\r\nOPENAI TUNNEL-CLIENT — APACHE LICENSE 2.0\r\n\r\n")...)
	data = append(data, tunnelApacheLicense...)
	data = append(data, []byte("\r\n\r\nGO-WEBVIEW2 — MIT LICENSE\r\n\r\n")...)
	data = append(data, goWebView2License...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return "", err
	}
	return path, nil
}
