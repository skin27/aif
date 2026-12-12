<#
.SYNOPSIS
Makes the local kind cluster "aif" with the Factory in it, and forwards the
Factory to http://127.0.0.1:18080.

.DESCRIPTION
Idempotent: run it again to roll the Factory onto what changed.
Steps: create the kind cluster (unless it exists); with -Dev, build dif:dev
from a DIF checkout and aif:dev from this repository and load both into kind;
make the Secret aif-workbench-token with a random value (unless it exists);
apply deploy/kind/open (deploy/k8s with the Factory in open mode on its pod's
loopback, on the released images, which the nodes pull from ghcr.io) or, with
-Dev, deploy/kind/dev (the same on the images just built); wait until the
Factory is ready; port-forward its Service in the background, restarting the
forward when the Factory's pod is replaced.

Needs Docker (running), kind and kubectl on the PATH.

.PARAMETER Dev
Run images built from source: build dif:dev and aif:dev, load them into kind
and apply deploy/kind/dev. Also $env:AIF_DEV=1. Run it again after a change
to rebuild and roll out.

.PARAMETER DifDir
The DIF checkout to build dif:dev from (-Dev). Default: $env:AIF_DIF_DIR,
else ../dif next to this repository.

.PARAMETER DifDockerfile
The Dockerfile for dif:dev (-Dev). Default: $env:AIF_DIF_DOCKERFILE, else
DIF's own, the Dockerfile in the DIF checkout.

.PARAMETER Port
The local port of the forward. Default 18080.

.PARAMETER SkipBuild
Use the images dif:dev and aif:dev already loaded into the cluster; do not
build or load. Implies -Dev.
#>
[CmdletBinding()]
param(
    [string]$DifDir = $env:AIF_DIF_DIR,
    [string]$DifDockerfile = $env:AIF_DIF_DOCKERFILE,
    [int]$Port = 18080,
    [switch]$Dev,
    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'common.ps1')

try {
    Assert-Tool docker 'Install Docker Desktop: https://docs.docker.com/desktop/'
    Assert-Tool kind 'Install kind: https://kind.sigs.k8s.io/docs/user/quick-start/#installation'
    Assert-Tool kubectl 'Install kubectl: https://kubernetes.io/docs/tasks/tools/'
    Assert-DockerRunning

    if ($SkipBuild -or $env:AIF_DEV -eq '1') { $Dev = $true }
    $build = $Dev -and -not $SkipBuild
    if (-not $DifDir) { $DifDir = Join-Path $RepoRoot '..\dif' }
    if ($build) {
        if (-not (Test-Path (Join-Path $DifDir 'go.mod'))) {
            throw "No DIF checkout at $DifDir. Give -DifDir or set AIF_DIF_DIR."
        }
        $DifDir = (Resolve-Path $DifDir).Path
        if (-not $DifDockerfile) { $DifDockerfile = Join-Path $DifDir 'Dockerfile' }
        if (-not (Test-Path $DifDockerfile)) {
            throw "No Dockerfile at $DifDockerfile."
        }
    }

    # 1. The cluster.
    if (Test-ClusterExists) {
        Write-Host "The kind cluster '$ClusterName' exists."
    } else {
        Write-Host "Creating the kind cluster '$ClusterName' (one control plane, two workers)..."
        Invoke-Checked 'kind create cluster' {
            kind create cluster --name $ClusterName --config (Join-Path $RepoRoot 'deploy\kind\cluster.yaml') --wait 180s
        }
    }

    # 2. With -Dev, the images, built and loaded into every node. Otherwise
    # the nodes pull the released images when the Factory is applied.
    if ($build) {
        Write-Host "Building dif:dev from $DifDir..."
        Invoke-Checked 'docker build dif:dev' { docker build -t dif:dev -f $DifDockerfile $DifDir }
        Write-Host 'Building aif:dev...'
        Invoke-Checked 'docker build aif:dev' { docker build -t aif:dev $RepoRoot }
        Write-Host 'Loading the images into the cluster...'
        Invoke-Checked 'kind load docker-image' { kind load docker-image dif:dev aif:dev --name $ClusterName }
    }

    # 3. The namespace, then the workbench token, which the Deployment needs.
    Invoke-Checked 'kubectl apply namespace' {
        kubectl --context $KubeContext apply -f (Join-Path $RepoRoot 'deploy\k8s\namespace.yaml')
    }
    if (Test-Native { kubectl --context $KubeContext -n $Namespace get secret aif-workbench-token }) {
        Write-Host 'The Secret aif-workbench-token exists; it is kept.'
    } else {
        # 32 random bytes as 64 hex characters, through a file that is
        # removed at once: never on a command line, never in the repository.
        $bytes = New-Object byte[] 32
        $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
        $rng.GetBytes($bytes)
        $rng.Dispose()
        $token = -join ($bytes | ForEach-Object { $_.ToString('x2') })
        $file = [IO.Path]::GetTempFileName()
        try {
            [IO.File]::WriteAllText($file, $token)
            Invoke-Checked 'kubectl create secret' {
                kubectl --context $KubeContext -n $Namespace create secret generic aif-workbench-token "--from-file=token=$file"
            }
        } finally {
            Remove-Item $file -Force -ErrorAction SilentlyContinue
        }
    }

    # 4. The Factory. With images just built, a Deployment that existed is
    # restarted, so that its pod runs them (the tag dev does not change).
    $overlay = if ($Dev) { 'dev' } else { 'open' }
    $existed = Test-Native { kubectl --context $KubeContext -n $Namespace get deployment aif-factory }
    Invoke-Checked "kubectl apply -k deploy/kind/$overlay" { kubectl --context $KubeContext apply -k (Join-Path $RepoRoot "deploy\kind\$overlay") }
    if ($existed -and $build) {
        Invoke-Checked 'kubectl rollout restart' { kubectl --context $KubeContext -n $Namespace rollout restart deployment/aif-factory }
    }
    Write-Host 'Waiting for the Factory to be ready...'
    Invoke-Checked 'kubectl rollout status' {
        kubectl --context $KubeContext -n $Namespace rollout status deployment/aif-factory --timeout=300s
    }

    # 5. The forward, in the background.
    Stop-Forward
    $shell = (Get-Process -Id $PID).Path
    $forward = Join-Path $PSScriptRoot 'cluster-forward.ps1'
    $arguments = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "`"$forward`"", '-Port', "$Port")
    if ($env:OS -eq 'Windows_NT') {
        $proc = Start-Process -FilePath $shell -ArgumentList $arguments -WindowStyle Hidden -PassThru
    } else {
        $proc = Start-Process -FilePath $shell -ArgumentList $arguments -PassThru
    }
    Set-Content -Path $ForwardPidFile -Value $proc.Id -Encoding ascii

    $url = "http://127.0.0.1:$Port"
    $deadline = (Get-Date).AddSeconds(60)
    while (-not (Test-Health $url)) {
        if ((Get-Date) -gt $deadline) {
            throw "The Factory is ready in the cluster but does not answer at $url. Is the port taken? The forward logs to $ForwardLogFile and kubectl's output next to it."
        }
        Start-Sleep -Seconds 1
    }
    Write-Host ''
    Write-Host "AIF is at $url"
    Write-Host 'Seed the demo integrations:  powershell -ExecutionPolicy Bypass -File scripts\cluster-seed.ps1'
    Write-Host 'Remove it all:               powershell -ExecutionPolicy Bypass -File scripts\cluster-down.ps1'
} catch {
    Write-Host "cluster-up: $($_.Exception.Message)" -ForegroundColor Red
    exit 1
}
