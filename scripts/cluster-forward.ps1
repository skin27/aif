<#
.SYNOPSIS
Forwards the Factory's Service to 127.0.0.1, and keeps forwarding when the
Factory's pod is replaced. cluster-up starts it in the background; cluster-down
stops it.

.DESCRIPTION
`kubectl port-forward svc/...` binds to one pod, chosen when it starts. When
that pod goes (a restart, a new image, the acceptance test deleting it), the
forward breaks. This loop starts kubectl again whenever it exits, or when the
Factory stops answering through it for three checks in a row. It ends by
itself when the kind cluster is gone. It logs to aif-cluster-forward.log in
the temporary directory, and kubectl's own output next to it.
#>
[CmdletBinding()]
param(
    [int]$Port = 18080
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'common.ps1')

function Write-ForwardLog([string]$Line) {
    try {
        Add-Content -Path $ForwardLogFile -Value "$(Get-Date -Format o) $Line"
    } catch {
        # A log line is not worth stopping the forward for.
    }
}

$url = "http://127.0.0.1:$Port"
$kubectl = (Get-Command kubectl).Source
while (Test-ClusterExists) {
    Write-ForwardLog "forwarding svc/aif-factory to $url"
    $arguments = @('--context', $KubeContext, '-n', $Namespace, 'port-forward', 'svc/aif-factory', "$($Port):8080", '--address', '127.0.0.1')
    $redirect = @{
        RedirectStandardOutput = "$ForwardLogFile.kubectl.out"
        RedirectStandardError  = "$ForwardLogFile.kubectl.err"
    }
    if ($env:OS -eq 'Windows_NT') {
        $kc = Start-Process -FilePath $kubectl -ArgumentList $arguments -WindowStyle Hidden -PassThru @redirect
    } else {
        $kc = Start-Process -FilePath $kubectl -ArgumentList $arguments -PassThru @redirect
    }
    $failures = 0
    Start-Sleep -Seconds 2
    while (-not $kc.HasExited) {
        if (Test-Health $url) {
            $failures = 0
        } else {
            $failures++
        }
        if ($failures -ge 3) {
            Write-ForwardLog 'the Factory does not answer through the forward; starting it again'
            Stop-Process -Id $kc.Id -Force -ErrorAction SilentlyContinue
            break
        }
        Start-Sleep -Seconds 2
    }
    Start-Sleep -Seconds 1
}
Write-ForwardLog "the kind cluster '$ClusterName' is gone; the forward ends"
