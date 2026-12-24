<#
.SYNOPSIS
Installs the WorkflowFiesta runner as a Windows service. Safe to run again to
repair or upgrade an installation.

.EXAMPLE
& ([scriptblock]::Create((irm https://workflowfiesta.com/install-windows-server.ps1))) -Code RNR-xxxx
#>
[CmdletBinding()]
param(
    # One-time registration code. Not needed if this machine is already registered.
    [string]$Code,
    # WorkflowFiesta API URL. Change it for self-hosted instances.
    [string]$ApiUrl = 'https://api.workflowfiesta.com',
    # Virtual or managed service account. Only used when the service is first installed.
    [string]$Account,
    # Install without starting the service.
    [switch]$NoStart,
    # Release tag to install, such as V0.13.0.
    [string]$Version = 'latest',
    # Testing only: install this file instead of a release, without verifying it.
    [string]$LocalBinary
)

# Keep this file ASCII: Windows PowerShell 5.1 misreads UTF-8 without a BOM.
# Use throw, never exit: exit would close the administrator's window.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # Progress makes 5.1 downloads very slow.
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$serviceName = 'WorkflowFiestaRunner'
$asset = 'workflowfiesta-runner-windows-amd64.exe'
$releases = 'https://github.com/fiestatools/workflowfiesta-runner/releases'
$installDir = Join-Path $env:ProgramFiles 'WorkflowFiesta'
$exe = Join-Path $installDir $asset
$dataDir = Join-Path $env:ProgramData 'WorkflowFiesta'
$credentials = Join-Path $dataDir 'credentials.env'
$policy = Join-Path $dataDir 'runner.yaml'
$bash = Join-Path $env:ProgramFiles 'Git\bin\bash.exe'

$gitVersion = '2.56.1.2'
$gitUrl = "https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/Git-$gitVersion-64-bit.exe"
$gitSha256 = '4666c08263a3d9e2b2631cc27a4b4b4fac67ce9815470b8fe10219dc09bd8b1f'

function Write-Step([string]$Message) { Write-Host "==> $Message" -ForegroundColor Cyan }

# Runs a program, shows its output and returns its exit code. Error output must
# not be fatal: the runner prints normal messages there.
function Invoke-Program([string]$File, [string[]]$Arguments) {
    $ErrorActionPreference = 'Continue'
    & $File @Arguments | Out-Host
    return $LASTEXITCODE
}

function Save-Url([string]$Url, [string]$Path) {
    try {
        Invoke-WebRequest -Uri $Url -OutFile $Path -UseBasicParsing
    } catch {
        throw "Could not download ${Url}: $($_.Exception.Message)"
    }
}

function Assert-Sha256([string]$Path, [string]$Expected) {
    $actual = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash
    if ($actual -ne $Expected) { throw "Checksum mismatch for ${Path}: expected $Expected, got $actual." }
}

function Install-Git {
    if (Test-Path -LiteralPath $bash) { return }

    # Windows Server 2022 and earlier do not include winget.
    $winget = Get-Command winget -ErrorAction SilentlyContinue
    if ($winget) {
        Write-Step 'Installing Git for Windows with winget'
        $null = Invoke-Program $winget.Source @('install', '--id', 'Git.Git', '--exact', '--source', 'winget', '--scope', 'machine',
            '--silent', '--accept-package-agreements', '--accept-source-agreements')
        if (Test-Path -LiteralPath $bash) { return }
        Write-Warning 'winget did not install Git for all users. Downloading the installer instead.'
    }

    Write-Step "Downloading Git for Windows $gitVersion"
    # Program Files, not TEMP: other users cannot swap the file before it runs.
    $installer = Join-Path $installDir 'git-installer.exe'
    try {
        Save-Url $gitUrl $installer
        Assert-Sha256 $installer $gitSha256
        Write-Step 'Installing Git for Windows'
        $process = Start-Process -FilePath $installer -ArgumentList '/VERYSILENT', '/NORESTART', '/NOCANCEL', '/SP-', '/ALLUSERS' -Wait -PassThru
        if (-not (Test-Path -LiteralPath $bash)) {
            throw "Git for Windows was not installed to $bash (installer exit code $($process.ExitCode)). Install it for all users, then run this script again."
        }
    } finally {
        Remove-Item -LiteralPath $installer -Force -ErrorAction SilentlyContinue
    }
}

# Puts a verified runner at $Path.
function Save-Runner([string]$Path) {
    if ($LocalBinary) {
        Write-Warning "Installing $LocalBinary without verifying it. Use -LocalBinary for testing only."
        Copy-Item -LiteralPath $LocalBinary -Destination $Path
        return
    }

    $base = if ($Version -eq 'latest') { "$releases/latest/download" } else { "$releases/download/$Version" }
    Write-Step "Downloading the runner ($Version)"
    $checksums = "$Path.checksums"
    try {
        Save-Url "$base/$asset" $Path
        Save-Url "$base/checksums.txt" $checksums
        $line = Get-Content -LiteralPath $checksums | Where-Object { $_ -match "^[0-9a-f]{64}\s+\*?$([regex]::Escape($asset))$" } | Select-Object -First 1
        if (-not $line) { throw "checksums.txt has no entry for $asset." }
        Assert-Sha256 $Path ($line -split '\s+')[0]
    } finally {
        Remove-Item -LiteralPath $checksums -Force -ErrorAction SilentlyContinue
    }
    $signature = Get-AuthenticodeSignature -LiteralPath $Path
    if ($signature.Status -ne 'Valid' -or $signature.SignerCertificate.Subject -notmatch '(^|, )O=Test Fiesta LLC(,|$)') {
        throw "The runner's signature could not be verified: $($signature.Status). $($signature.StatusMessage)"
    }
}

# --- Checks. Nothing is changed until these pass. ---

$identity = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $identity.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run this in a PowerShell window opened with "Run as administrator".'
}
if (-not [Environment]::Is64BitProcess) {
    throw 'Run this in 64-bit PowerShell on 64-bit Windows.'
}
$registered = Test-Path -LiteralPath $credentials
if (-not $Code -and -not $registered) {
    throw 'A registration code is required. In WorkflowFiesta, open Runners, choose "Set up a runner", then run this again with -Code <code>.'
}
$service = Get-CimInstance Win32_Service -Filter "Name='$serviceName'"
if ($service -and ($service.PathName -notlike "*$exe*" -or $service.PathName -notlike "*$credentials*")) {
    throw "$serviceName is already installed with different paths:`n  $($service.PathName)`nStop it, run that program with 'service uninstall', then run this script again."
}
# 'service install' creates the policy, so a missing one means reinstalling the
# service. That is only possible for accounts that need no password.
$reinstall = $service -and -not (Test-Path -LiteralPath $policy)
if ($reinstall -and $service.StartName -notmatch '^NT SERVICE\\|\$$') {
    throw "$policy is missing. Create it before running this script again, because the service uses $($service.StartName), whose password this script cannot set."
}

# --- Install ---

New-Item -ItemType Directory -Force -Path $installDir | Out-Null
Install-Git

# Download into the final folder so the file gets that folder's permissions.
# A file moved from a user's folder stays private and the service cannot run it.
$download = Join-Path $installDir 'runner-download.exe'
try {
    Save-Runner $download
    # Also proves that the program runs on this machine before replacing anything.
    $help = (& $download register --help) -join "`n"
    if ($LASTEXITCODE -ne 0) { throw "The runner does not run on this machine (exit code $LASTEXITCODE)." }
    if (-not $help.Contains('--credentials')) { throw 'This runner version is too old for this script. Use a newer -Version.' }

    $wasRunning = $service -and $service.State -eq 'Running'
    if ($wasRunning) {
        Write-Step 'Stopping the service to replace the runner'
        Stop-Service $serviceName
        Wait-Process -Id $service.ProcessId -Timeout 30 -ErrorAction SilentlyContinue
    }
    # The old program can stay locked for a moment after the service stops, for
    # example by antivirus, so keep trying.
    $deadline = (Get-Date).AddSeconds(30)
    while ($true) {
        try {
            Move-Item -LiteralPath $download -Destination $exe -Force
            break
        } catch {
            $reason = $_.Exception.Message
            if ((Get-Date) -lt $deadline) {
                Start-Sleep -Milliseconds 500
                continue
            }
            if ($wasRunning) {
                # Must not hide the reason above.
                try { Start-Service $serviceName } catch { Write-Warning "The service could not be restarted: $($_.Exception.Message)" }
            }
            throw "Could not replace ${exe}: $reason"
        }
    }
} finally {
    Remove-Item -LiteralPath $download -Force -ErrorAction SilentlyContinue
}

if ($registered) {
    Write-Step "Keeping the existing registration in $credentials"
    if ($Code) { Write-Warning 'The registration code was not used.' }
} else {
    Write-Step 'Registering the runner'
    if ((Invoke-Program $exe @('register', '--code', $Code, '--api-url', $ApiUrl, '--credentials', $credentials)) -ne 0) {
        throw 'Registration failed. See the message above.'
    }
}

if ($reinstall) {
    Write-Step "Reinstalling the service to create $policy"
    if (-not $Account) { $Account = $service.StartName }
    Stop-Service $serviceName
    if ((Invoke-Program $exe @('service', 'uninstall')) -ne 0) { throw 'The old service could not be removed. See the message above.' }
    $service = $null
}
if ($service) {
    if ($Account) { Write-Warning 'The service already exists, so -Account was ignored. Change it in Services > WorkflowFiesta Runner > Log On.' }
} else {
    Write-Step 'Installing the service'
    $arguments = @('service', 'install')
    if ($Account) { $arguments += @('--account', $Account) }
    if ((Invoke-Program $exe $arguments) -ne 0) { throw 'The service could not be installed. See the message above.' }
}

if (-not $NoStart) {
    Write-Step 'Starting the service'
    $startedAt = Get-Date
    try { Start-Service $serviceName } catch { Write-Verbose $_.Exception.Message }
    Start-Sleep -Seconds 5 # Setup problems stop the service shortly after it starts.
    if ((Get-Service $serviceName).Status -ne 'Running') {
        $reasons = @(Get-WinEvent -FilterHashtable @{ LogName = 'Application'; ProviderName = $serviceName; StartTime = $startedAt } -ErrorAction SilentlyContinue |
                ForEach-Object { $_.Message })
        if (-not $reasons) { $reasons = @('No message was logged. Check the System event log for entries from Service Control Manager.') }
        throw "The service is installed but did not start:`n$($reasons -join "`n")"
    }
}

Write-Host ''
Write-Host "WorkflowFiesta runner service: $((Get-Service $serviceName).Status)" -ForegroundColor Green
$null = Invoke-Program $exe @('version')
Write-Host "  Program: $exe"
Write-Host "  Policy:  $policy"
Write-Host 'By default the service denies scripts that look destructive, including output redirection such as 2>&1.'
Write-Host "To change this, edit the policy file, then run: Restart-Service $serviceName"
if ($NoStart) { Write-Host "Start the service with: Start-Service $serviceName" }
