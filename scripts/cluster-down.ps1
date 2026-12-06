<#
.SYNOPSIS
Stops the forward and deletes the kind cluster "aif", with everything in it:
the Factory, its database volume and every integration.

.DESCRIPTION
Idempotent: without a cluster it only says so. The images aif:dev and dif:dev
stay in Docker.
#>
[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'common.ps1')

try {
    Stop-Forward
    Assert-Tool kind 'Install kind: https://kind.sigs.k8s.io/docs/user/quick-start/#installation'
    Assert-Tool docker 'Install Docker Desktop: https://docs.docker.com/desktop/'
    Assert-DockerRunning
    if (Test-ClusterExists) {
        Invoke-Checked 'kind delete cluster' { kind delete cluster --name $ClusterName }
        Write-Host "The kind cluster '$ClusterName' is deleted."
    } else {
        Write-Host "There is no kind cluster '$ClusterName'."
    }
} catch {
    Write-Host "cluster-down: $($_.Exception.Message)" -ForegroundColor Red
    exit 1
}
