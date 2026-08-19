param([string]$Endpoint = 'http://127.0.0.1:8765/mcp')
$ErrorActionPreference='Stop'

function Invoke-Mcp([hashtable]$Body, [hashtable]$Headers=@{}) {
  $json = $Body | ConvertTo-Json -Depth 30 -Compress
  Invoke-RestMethod -Method Post -Uri $Endpoint -ContentType 'application/json' -Headers $Headers -Body $json
}

$headers = @{'Mcp-Protocol-Version'='2025-11-25'}

Write-Host "Testing MCP initialize (2025-11-25)..." -ForegroundColor Cyan
$init = Invoke-Mcp @{
  jsonrpc='2.0'; id=1; method='initialize'; params=@{
    protocolVersion='2025-11-25'; capabilities=@{}; clientInfo=@{name='LocalTest';version='1.0'}
  }
} $headers
if ($init.result.protocolVersion -ne '2025-11-25') { throw "Unexpected protocol version: $($init.result.protocolVersion)" }
Write-Host "Initialize OK" -ForegroundColor Green

Write-Host "`nTesting tools/list..." -ForegroundColor Cyan
$list = Invoke-Mcp @{jsonrpc='2.0';id=2;method='tools/list';params=@{}} $headers
$count = @($list.result.tools).Count
Write-Host ("Discovered tools: {0}" -f $count)
$list.result.tools | ForEach-Object { Write-Host ("  - " + $_.name) }
if ($count -lt 50) { throw "Expected Turbo/Agent tool set (>=50 tools), but server exposed only $count" }

Write-Host "`nTesting list_allowed_roots through tools/call..." -ForegroundColor Cyan
$roots = Invoke-Mcp @{
  jsonrpc='2.0';id=3;method='tools/call';params=@{name='list_allowed_roots';arguments=@{}}
} $headers
if ($roots.result.isError) { throw "list_allowed_roots returned isError=true: $($roots.result.content[0].text)" }
Write-Host "list_allowed_roots OK" -ForegroundColor Green
Write-Host $roots.result.content[0].text

Write-Host "`nTesting /health..." -ForegroundColor Cyan
$healthUri = $Endpoint -replace '/mcp$','/health'
$health = Invoke-RestMethod -Method Get -Uri $healthUri
Write-Host ("Health: version={0}, tools={1}, roots={2}" -f $health.version,$health.tool_count,$health.roots)
if (-not $health.ok) { throw "Health endpoint returned ok=false" }
if ([int]$health.tool_count -lt 50) { throw "Health endpoint reports too few tools: $($health.tool_count)" }

Write-Host "`nLOCAL MCP SMOKE TEST PASSED." -ForegroundColor Green
