param([string]$Endpoint = 'http://127.0.0.1:8765/mcp')
$ErrorActionPreference='Stop'

function Invoke-Mcp([hashtable]$Body, [hashtable]$Headers=@{}) {
  $json = $Body | ConvertTo-Json -Depth 12 -Compress
  Invoke-RestMethod -Method Post -Uri $Endpoint -ContentType 'application/json' -Headers $Headers -Body $json
}

Write-Host "Testing legacy initialize..." -ForegroundColor Cyan
$init = Invoke-Mcp @{
  jsonrpc='2.0'; id=1; method='initialize'; params=@{
    protocolVersion='2025-06-18'; capabilities=@{}; clientInfo=@{name='LocalTest';version='1.0'}
  }
}
$init | ConvertTo-Json -Depth 12

Write-Host "`nTesting tools/list..." -ForegroundColor Cyan
$list = Invoke-Mcp @{jsonrpc='2.0';id=2;method='tools/list';params=@{}}
Write-Host ("Discovered tools: {0}" -f $list.result.tools.Count)
$list.result.tools | ForEach-Object { Write-Host ("  - " + $_.name) }

Write-Host "`nTesting modern server/discover..." -ForegroundColor Cyan
$meta = @{
  'io.modelcontextprotocol/protocolVersion'='2026-07-28'
  'io.modelcontextprotocol/clientInfo'=@{name='LocalTest';version='1.0'}
  'io.modelcontextprotocol/clientCapabilities'=@{}
}
$disc = Invoke-Mcp @{jsonrpc='2.0';id=3;method='server/discover';params=@{_meta=$meta}} @{'Mcp-Protocol-Version'='2026-07-28'}
$disc | ConvertTo-Json -Depth 12

Write-Host "`nMCP smoke test complete." -ForegroundColor Green
