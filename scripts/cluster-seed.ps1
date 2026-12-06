<#
.SYNOPSIS
Creates the demo integrations of slice 4 through the Factory's API, and plays
them.

.DESCRIPTION
Idempotent: an integration that exists is kept as it is, and played when it
is stopped. The three:

  ticker    deploy/seed/ticker.dil     a timer: a singleton
  receiver  deploy/seed/receiver.dil   an HTTP (AS2) listener: scalable; it
                                       idles, since no Service exposes it yet
  orders    examples/orders.dil        four flows fed by a timer: a singleton

Needs only the Factory's URL, not Docker or kubectl.

.PARAMETER Url
The Factory. Default: $env:AIF_CLUSTER_URL, else http://127.0.0.1:18080 (the
forward of cluster-up).
#>
[CmdletBinding()]
param(
    [string]$Url = $env:AIF_CLUSTER_URL
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'common.ps1')
Add-Type -AssemblyName System.Net.Http

if (-not $Url) { $Url = 'http://127.0.0.1:18080' }
$Url = $Url.TrimEnd('/')

$seeds = @(
    @{ Id = 'ticker'; Name = 'Ticker'; File = 'deploy\seed\ticker.dil' },
    @{ Id = 'receiver'; Name = 'Document receiver'; File = 'deploy\seed\receiver.dil' },
    @{ Id = 'orders'; Name = 'Orders'; File = 'examples\orders.dil' }
)

$client = [System.Net.Http.HttpClient]::new()
$client.Timeout = [TimeSpan]::FromSeconds(120)

# Send-Api sends a request and returns its status and its decoded JSON body.
function Send-Api([string]$Method, [string]$Path, $Body) {
    $request = [System.Net.Http.HttpRequestMessage]::new([System.Net.Http.HttpMethod]::new($Method), "$Url$Path")
    if ($null -ne $Body) {
        $json = $Body | ConvertTo-Json -Compress -Depth 5
        $request.Content = [System.Net.Http.StringContent]::new($json, [Text.Encoding]::UTF8, 'application/json')
    }
    try {
        $response = $client.SendAsync($request).GetAwaiter().GetResult()
    } catch {
        throw "The Factory does not answer at $Url ($($_.Exception.InnerException.Message)). Is cluster-up's forward running?"
    }
    $text = $response.Content.ReadAsStringAsync().GetAwaiter().GetResult()
    $data = $null
    if ($text) {
        try { $data = $text | ConvertFrom-Json } catch { $data = $null }
    }
    return @{ Status = [int]$response.StatusCode; Data = $data; Text = $text }
}

try {
    if (-not (Test-Health $Url)) {
        throw "The Factory does not answer at $Url. Run scripts\cluster-up.ps1 first (powershell -ExecutionPolicy Bypass -File scripts\cluster-up.ps1), or give -Url."
    }
    foreach ($seed in $seeds) {
        $id = $seed.Id
        $got = Send-Api 'GET' "/api/integrations/$id" $null
        if ($got.Status -eq 404) {
            $source = [IO.File]::ReadAllText((Join-Path $RepoRoot $seed.File))
            $made = Send-Api 'POST' '/api/integrations' @{ id = $id; name = $seed.Name; source = $source }
            if ($made.Status -ne 201) {
                throw "Creating $id answered $($made.Status): $($made.Text)"
            }
            Write-Host "Created $id from $($seed.File)."
            $got = Send-Api 'GET' "/api/integrations/$id" $null
        } elseif ($got.Status -eq 200) {
            Write-Host "$id exists; it is kept."
        } else {
            throw "Reading $id answered $($got.Status): $($got.Text)"
        }
        if ($got.Data.desiredState -ne 'running') {
            $played = Send-Api 'POST' "/api/integrations/$id/play" $null
            if ($played.Status -ne 202) {
                throw "Playing $id answered $($played.Status): $($played.Text)"
            }
            Write-Host "Played $id."
        }
    }
    Write-Host ''
    $list = Send-Api 'GET' '/api/integrations' $null
    foreach ($s in $list.Data.integrations) {
        Write-Host ("{0,-10} {1,-9} {2,-9} replicas {3}/{4}  processed {5}" -f $s.id, $s.state, $s.scaling.class, $s.replicas.ready, $s.replicas.desired, $s.counters.processed)
    }
    Write-Host "Open $Url to watch them."
} catch {
    Write-Host "cluster-seed: $($_.Exception.Message)" -ForegroundColor Red
    exit 1
} finally {
    $client.Dispose()
}
