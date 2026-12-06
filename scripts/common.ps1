# What the cluster scripts share. Dot-source it: . "$PSScriptRoot\common.ps1"
# Written for Windows PowerShell 5.1 and PowerShell 7 alike.

$script:ClusterName = 'aif'
$script:KubeContext = 'kind-aif'
$script:Namespace = 'aif'
$script:RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$script:ForwardPidFile = Join-Path ([IO.Path]::GetTempPath()) 'aif-cluster-forward.pid'
$script:ForwardLogFile = Join-Path ([IO.Path]::GetTempPath()) 'aif-cluster-forward.log'

# Assert-Tool stops with a clear message when a command is not on the PATH.
function Assert-Tool([string]$Name, [string]$Hint) {
    if (-not (Get-Command $Name -ErrorAction SilentlyContinue)) {
        throw "$Name is not installed or not on the PATH. $Hint"
    }
}

# Assert-DockerRunning stops when Docker is installed but its engine does not
# answer, which is what a Docker Desktop that is not started looks like. With
# Docker Desktop stopped, `docker info` can wait for minutes instead of
# failing, so it gets 20 seconds.
function Assert-DockerRunning {
    $docker = (Get-Command docker).Source
    $arguments = @('info', '--format', '{{.ServerVersion}}')
    $quiet = @{
        RedirectStandardOutput = [IO.Path]::GetTempFileName()
        RedirectStandardError  = [IO.Path]::GetTempFileName()
    }
    try {
        if ($env:OS -eq 'Windows_NT') {
            $p = Start-Process -FilePath $docker -ArgumentList $arguments -WindowStyle Hidden -PassThru @quiet
        } else {
            $p = Start-Process -FilePath $docker -ArgumentList $arguments -PassThru @quiet
        }
        if (-not $p.WaitForExit(20000)) {
            Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
            throw 'Docker does not answer within 20 seconds: start Docker Desktop (or the Docker engine) and try again.'
        }
        if ($p.ExitCode -ne 0) {
            throw 'Docker is installed but not running: start Docker Desktop (or the Docker engine) and try again.'
        }
    } finally {
        Remove-Item $quiet.RedirectStandardOutput, $quiet.RedirectStandardError -Force -ErrorAction SilentlyContinue
    }
}

# Test-Native runs a native command quietly and tells whether it exited 0.
# Windows PowerShell turns a native command's redirected stderr into errors,
# which stop a script; within here they are only dropped.
function Test-Native([scriptblock]$Command) {
    $eap = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        & $Command *> $null
        return ($LASTEXITCODE -eq 0)
    } finally {
        $ErrorActionPreference = $eap
    }
}

# Get-NativeOutput runs a native command and returns its standard output
# lines, dropping its standard error.
function Get-NativeOutput([scriptblock]$Command) {
    $eap = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $out = & $Command 2> $null
        return @($out | ForEach-Object { "$_" })
    } finally {
        $ErrorActionPreference = $eap
    }
}

# Invoke-Checked runs a native command with its output on the console, and
# stops when it fails.
function Invoke-Checked([string]$What, [scriptblock]$Command) {
    & $Command
    if ($LASTEXITCODE -ne 0) {
        throw "$What failed (exit code $LASTEXITCODE)."
    }
}

# Test-ClusterExists tells whether the kind cluster exists.
function Test-ClusterExists {
    return (Get-NativeOutput { kind get clusters }) -contains $script:ClusterName
}

# Stop-Forward stops the port-forward that cluster-up started, if it runs,
# with the kubectl it started (the whole process tree).
function Stop-Forward {
    if (-not (Test-Path $script:ForwardPidFile)) {
        return
    }
    $old = (Get-Content -Raw $script:ForwardPidFile).Trim()
    if ($old -match '^\d+$' -and (Get-Process -Id ([int]$old) -ErrorAction SilentlyContinue)) {
        if ($env:OS -eq 'Windows_NT') {
            Test-Native { taskkill /PID $old /T /F } | Out-Null
        } else {
            Stop-Process -Id ([int]$old) -Force -ErrorAction SilentlyContinue
        }
    }
    Remove-Item $script:ForwardPidFile -Force -ErrorAction SilentlyContinue
}

# Test-Health tells whether the Factory answers at a base URL.
function Test-Health([string]$Url) {
    try {
        $r = Invoke-WebRequest -UseBasicParsing -TimeoutSec 3 -Uri "$Url/api/health"
        return ($r.StatusCode -eq 200)
    } catch {
        return $false
    }
}
