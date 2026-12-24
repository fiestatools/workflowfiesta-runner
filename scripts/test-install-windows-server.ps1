# End-to-end test for install-windows-server.ps1. It installs a real service, so
# run it only on a disposable machine, as administrator, with Git installed.
param([Parameter(Mandatory)][string]$Binary)

$ErrorActionPreference = 'Stop'
$installer = Join-Path $PSScriptRoot 'install-windows-server.ps1'
$dataDir = Join-Path $env:ProgramData 'WorkflowFiesta'
$installDir = Join-Path $env:ProgramFiles 'WorkflowFiesta'
$credentials = Join-Path $dataDir 'credentials.env'
$policy = Join-Path $dataDir 'runner.yaml'
$service = 'WorkflowFiestaRunner'

if ((Test-Path $dataDir) -or (Get-Service $service -ErrorAction SilentlyContinue)) {
    throw 'WorkflowFiesta is already set up on this machine. Use a clean one.'
}

function Assert([bool]$Condition, [string]$Message) {
    if (-not $Condition) { throw "FAILED: $Message" }
    Write-Host "ok: $Message"
}

# Minimal WorkflowFiesta API that logs each request path.
$api = "http://localhost:47831"
$log = Join-Path ([IO.Path]::GetTempPath()) 'mock-api.log'
Set-Content -LiteralPath $log -Value 'start'
$mock = Start-Job -ArgumentList $api, $log -ScriptBlock {
    param($api, $log)
    $listener = New-Object Net.HttpListener
    $listener.Prefixes.Add("$api/")
    $listener.Start()
    while ($true) {
        $context = $listener.GetContext()
        $path = $context.Request.Url.AbsolutePath
        $body = (New-Object IO.StreamReader $context.Request.InputStream).ReadToEnd()
        Add-Content -LiteralPath $log -Value $path
        if ($path -eq '/stop') { $context.Response.Close(); break }
        $status, $reply = switch -Wildcard ($path) {
            '*/register' { if ($body -match 'RNR-good') { 201, '{"uid":"id-1","token":"tok-1","name":"ci"}' } else { 400, '{"error":"bad code"}' } }
            '*/heartbeat' { 200, '{"ok":true,"orgId":"org-1"}' }
            '*/jobs/next' { 204, '' }
            default { 200, '[]' }
        }
        $context.Response.StatusCode = $status
        $bytes = [Text.Encoding]::UTF8.GetBytes($reply)
        $context.Response.OutputStream.Write($bytes, 0, $bytes.Length)
        $context.Response.Close()
    }
}

function Get-RequestCount([string]$Path) { @(Get-Content -LiteralPath $log | Where-Object { $_ -like "*$Path" }).Count }
function Install([hashtable]$Options = @{}) {
    # Run it the way customers do, from downloaded text.
    & ([scriptblock]::Create((Get-Content -LiteralPath $installer -Raw))) -LocalBinary $Binary -ApiUrl $api @Options
}
function Assert-InstallError([string]$Expected, [string]$Message, [hashtable]$Options = @{}) {
    $actual = Get-InstallError $Options
    if ($actual -notlike "*$Expected*") { throw "FAILED: $Message. Expected an error containing '$Expected', got '$actual'" }
    Write-Host "ok: $Message"
}
function Get-InstallError([hashtable]$Options = @{}) {
    try { Install $Options } catch { return $_.Exception.Message }
    return ''
}

try {
    for ($i = 0; $i -lt 20 -and (Get-RequestCount '/ready') -eq 0; $i++) {
        try { $null = Invoke-WebRequest "$api/ready" -UseBasicParsing } catch { Start-Sleep 1 }
    }
    Assert ((Get-RequestCount '/ready') -gt 0) 'mock API is running'

    Assert-InstallError 'registration code is required' 'a new machine needs a code'
    Assert-InstallError 'Registration failed' 'a rejected code stops the install' @{ Code = 'RNR-bad' }
    Assert (-not (Test-Path $credentials)) 'a rejected code leaves no credentials'
    Assert (-not (Get-Service $service -ErrorAction SilentlyContinue)) 'a rejected code installs no service'

    Install @{ Code = 'RNR-good' }
    Assert ((Get-Service $service).Status -eq 'Running') 'the service is running'
    Assert ((Get-RequestCount '/heartbeat') -gt 0) 'the service reached the API'
    Assert (Test-Path $policy) 'the policy file was created'

    $before = (Get-FileHash $credentials, $policy).Hash -join ','
    $registrations = Get-RequestCount '/register'
    Install
    Assert ((Get-Service $service).Status -eq 'Running') 'the service runs after a second install'
    Assert (((Get-FileHash $credentials, $policy).Hash -join ',') -eq $before) 'a second install keeps the files'
    Assert ((Get-RequestCount '/register') -eq $registrations) 'a second install does not register again'

    Stop-Service $service
    Remove-Item -LiteralPath $policy
    Install
    Assert (Test-Path $policy) 'a missing policy file is created again'
    Assert ((Get-Service $service).Status -eq 'Running') 'the service runs after a repair'

    Set-Content -LiteralPath $credentials -Value '' # Keeps the file's permissions.
    Assert-InstallError 'WORKFLOWFIESTA_TOKEN' 'a failed start shows the reason'
} finally {
    Stop-Service $service -ErrorAction SilentlyContinue
    $exe = Join-Path $installDir 'workflowfiesta-runner-windows-amd64.exe'
    if ((Get-Service $service -ErrorAction SilentlyContinue) -and (Test-Path $exe)) { & $exe service uninstall }
    Remove-Item $installDir, $dataDir -Recurse -Force -ErrorAction SilentlyContinue
    # Stop-Job hangs while the listener waits for a request, so ask it to stop.
    try { $null = Invoke-WebRequest "$api/stop" -UseBasicParsing } catch { Write-Warning "Mock API did not stop: $_" }
    $null = Wait-Job $mock -Timeout 10
    Receive-Job $mock -ErrorAction Continue
    Remove-Job $mock -Force
}
Write-Host 'All install script tests passed.'
