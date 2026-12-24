# WorkflowFiesta Runner

A self-hosted runner for [WorkflowFiesta](https://github.com/testfiesta/workflowfiesta) that connects via HTTP polling and executes jobs on your own infrastructure. Supports Docker, Kubernetes, and local (no-container) execution.

## What it does

The runner:
1. Polls your WorkflowFiesta API for pending jobs every 3 seconds
2. Sends a heartbeat every 30 seconds to report status and capabilities
3. Runs the job script inside an isolated container (Docker or Kubernetes) or directly on the host (local mode)
4. Streams output back to the API in real time
5. Reports the exit code and final output when the job completes

## Execution modes

The runner auto-detects the environment:

- **Docker** (default on Linux/macOS) — pulls the image and runs a container via the Docker socket. Used when running directly on a host or inside Docker Compose.
- **Kubernetes** — creates a one-shot `Job` for each script, streams logs from the pod, and deletes the Job on completion. Activated automatically when `KUBERNETES_SERVICE_HOST` is set (i.e. inside any pod), or explicitly via `CONTAINER_RUNTIME=kubernetes`.
- **Local** — runs scripts directly on the host with layered security controls (approval gates, path allowlists, network restriction). Use `run-local` instead of `run`. Ideal for developer machines.

## Installation

### Download a pre-built binary

Pre-built binaries are published on the [releases page](https://github.com/testfiesta/workflowfiesta-runner/releases/latest):

| Platform | Variant | Filename |
|---|---|---|
| macOS Apple Silicon (arm64) | GUI | `workflowfiesta-runner-darwin-arm64-gui.app.zip` |
| macOS Apple Silicon (arm64) | Headless | `workflowfiesta-runner-darwin-arm64` |
| macOS Intel (amd64) | GUI | `workflowfiesta-runner-darwin-amd64-gui.app.zip` |
| macOS Intel (amd64) | Headless | `workflowfiesta-runner-darwin-amd64` |
| Linux x86-64 | GUI | `workflowfiesta-runner-linux-amd64-gui` |
| Linux x86-64 | Headless | `workflowfiesta-runner-linux-amd64` |
| Windows x86-64 | GUI | `workflowfiesta-runner-windows-amd64-gui.exe` |
| Windows x86-64 | Headless | `workflowfiesta-runner-windows-amd64.exe` |

> **GUI vs Headless:** GUI builds include a desktop wizard and system-tray icon (requires a display). Headless builds have no GUI dependencies and are ideal for servers and CI.

> **macOS GUI:** ships as a signed, notarized `WorkflowFiesta Runner.app`, zipped. Unzip and drag it into `/Applications` — it opens straight away, no Gatekeeper workaround needed.

```sh
# Linux amd64 example
curl -L https://github.com/testfiesta/workflowfiesta-runner/releases/latest/download/workflowfiesta-runner-linux-amd64 \
  -o /usr/local/bin/workflowfiesta-runner
chmod +x /usr/local/bin/workflowfiesta-runner
```

### Build from source

Requires Go 1.25+.

```sh
git clone https://github.com/testfiesta/workflowfiesta-runner
cd workflowfiesta-runner
make build
```

## Development

A `Makefile` is provided for all common development tasks:

```sh
make help                  # Show all available targets
make build                 # Build headless binary (default)
make build-gui             # Build GUI binary (requires CGO)
make test                  # Run all tests
make test-race             # Run tests with race detector
make test-cover            # Run tests with coverage report
make lint                  # Run golangci-lint
make check                 # fmt + vet + tests (pre-commit)
make docker                # Build Docker image
make build-all             # Cross-compile all headless variants
make clean                 # Remove build artifacts
```

Version is automatically embedded from git tags. Override with `make build VERSION=v1.2.3`.

## Registration

Before the runner can connect, register it with your WorkflowFiesta instance. Get a one-time registration code from the web UI: **Runners → "Set up a runner"**, name your runner, and copy the generated code (starts with `RNR-`).

```sh
workflowfiesta-runner register --code RNR-xxxxxxx-xxxxxxx-xxx
```

For self-hosted instances, add `--api-url`:

```sh
workflowfiesta-runner register \
  --code RNR-xxxxxxx-xxxxxxx-xxx \
  --api-url https://your-instance.workflowfiesta.com
```

This prints the runner UID, token, and export commands. Save them — the token is shown only once.

## Running

### On a host (Docker mode)

```sh
export WORKFLOWFIESTA_API_URL=https://app.workflowfiesta.com
export WORKFLOWFIESTA_TOKEN=<token from registration>
export WORKFLOWFIESTA_RUNNER_ID=<id from registration>
export WORKFLOWFIESTA_RUNNER_NAME=my-runner

workflowfiesta-runner run
```

### Local mode (no Docker)

Scripts execute directly on the host with approval gates and security controls.

```sh
# Headless (SSH / CI)
workflowfiesta-runner run-local --headless

# GUI mode (desktop — system tray + approval popups)
workflowfiesta-runner run-local
```

See [docs/local-mode.md](docs/local-mode.md) for full configuration.

### As a native Windows service

#### Quick install

In PowerShell opened with **Run as administrator**, using a [registration code](#registration):

```powershell
& ([scriptblock]::Create((irm https://github.com/fiestatools/workflowfiesta-runner/releases/latest/download/install-windows-server.ps1))) -Code <code>
```

The [script](scripts/install-windows-server.ps1) installs Git for Windows if it is missing, downloads the runner to `C:\Program Files\WorkflowFiesta` and verifies it, registers it, then installs and starts the service. Run it again without `-Code` to repair or upgrade the installation. It keeps your registration and configuration.

| Option | Purpose |
|---|---|
| `-ApiUrl <url>` | Use a self-hosted instance |
| `-Account <account>` | Use another virtual or managed service account |
| `-NoStart` | Install without starting, for example to set a domain account first |
| `-Version <tag>` | Install a specific release |

#### Manual install

Install Git for Windows for all users, and copy the headless runner executable to an administrator-managed directory such as `C:\Program Files\WorkflowFiesta`. Copy it rather than moving it: a file moved from `Downloads` keeps its private permissions, and the service then fails to start with "Access is denied". To repair a moved file, run `icacls <path-to-exe> /reset`.

In an elevated PowerShell window in that directory, using a [registration code](#registration):

```powershell
.\workflowfiesta-runner-windows-amd64.exe register --code <code> --credentials C:\ProgramData\WorkflowFiesta\credentials.env
.\workflowfiesta-runner-windows-amd64.exe service install
```

`register --credentials` saves the token in a new file that only administrators and SYSTEM can access. Without elevation, your own user can access it too. It does not overwrite an existing file. If the file cannot be saved after registering, the command prints the token and fails.

`service install` registers **WorkflowFiesta Runner** for automatic startup under the virtual account `NT SERVICE\WorkflowFiestaRunner`, and gives that account read access to the credentials and configuration. If there is no `runner.yaml`, it creates one, along with `work` and `logs` folders that the account can write to. New folders are closed to other users. It then lists anything that is still missing or invalid, and any existing file or folder that belongs to another user.

Before the first start:

1. Review `C:\ProgramData\WorkflowFiesta\runner.yaml`, the [local execution policy](docs/local-mode.md#windows-service). The default `confirm: destructive` policy can flag shell redirection (including `2>&1`) or a comparison containing `>`. The service immediately denies jobs that require an interactive decision and reports why. Run those jobs in an attended session or review their policy with the administrator. The service reads the file on each start and never changes it.
2. If you write `credentials.env` yourself, use one `KEY=value` per line. The service accepts UTF-8 (with or without a BOM) and BOM-marked UTF-16 from Windows PowerShell 5.1. Restrict access to administrators and the service account.
3. To use a domain user, set **Services → WorkflowFiesta Runner → Properties → Log On** and enter its credentials there. For a group managed service account provisioned for this host, the install command accepts `--account 'DOMAIN\Account$'`. Ensure the chosen identity has **Log on as a service** and the required resource permissions. For remote SQL Server with Integrated Security, grant the dedicated domain user or gMSA the required SQL permissions. On a domain-joined runner host, the default virtual account authenticates to remote servers as the computer account (`DOMAIN\HOST$`). Granting that account SQL access also grants it to other services using the same network identity. The local `NT SERVICE\WorkflowFiestaRunner` name applied to the same-host SQL pilot. [Microsoft’s virtual account guidance](https://learn.microsoft.com/en-us/sql/database-engine/configure-windows/configure-windows-service-accounts-and-permissions#virtual-accounts)

If you change the Log On account after installing, give the new account access to the files:

```powershell
$account = 'DOMAIN\User'
$dir = 'C:\ProgramData\WorkflowFiesta'
icacls $dir /grant "${account}:RX"
icacls "$dir\credentials.env" /grant "${account}:R"
icacls "$dir\runner.yaml" /grant "${account}:R"
icacls "$dir\work" /grant "${account}:(OI)(CI)M"
icacls "$dir\logs" /grant "${account}:(OI)(CI)M"
```

```powershell
Start-Service WorkflowFiestaRunner
Get-Service WorkflowFiestaRunner
```

For custom file locations, pass `--config` and `--credentials` to `service install`. To verify remote SQL access, dispatch a job after reboot using the intended database connection and check `SELECT ORIGINAL_LOGIN()` and a read from an authorized table.

#### Troubleshooting

The Windows Application event log has the full reason for startup failures, plus runtime warnings and errors (including poll failures and approval denials). Read it before uninstalling, because uninstall removes the event source:

```powershell
Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='WorkflowFiestaRunner'} -MaxEvents 5 | Format-List TimeCreated,Message
```

If several prerequisites are missing, the message lists all of them and the service-specific exit code is that of the first:

| Exit code | Meaning |
|---|---|
| 20001 | The event log could not be opened |
| 20002 | `runner.yaml` is missing, unreadable, or invalid |
| 20003 | `credentials.env` is missing, unreadable, or has no token |
| 20004 | Git Bash was not found. Install Git for Windows for all users |
| 20005 | The runner stopped with an error after starting |

V0.12.0 and earlier used 1 for the event log, 2 for any setup problem, and 3 for runtime errors. Windows shows unrelated text for those numbers, such as "The system cannot find the file specified".

If the log is empty, the runner may not have launched. Check the System event log for entries from Service Control Manager.

#### Uninstalling

```powershell
Stop-Service WorkflowFiestaRunner
.\workflowfiesta-runner-windows-amd64.exe service uninstall
```

Uninstall removes the service registration and its event source. Administrators manage the registration credentials, local configuration, and logs separately.

### As a Docker container

Mount the Docker socket so the runner can start job containers.

```sh
docker run -d \
  --name workflowfiesta-runner \
  --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e WORKFLOWFIESTA_API_URL=https://app.workflowfiesta.com \
  -e WORKFLOWFIESTA_TOKEN=<your-token> \
  -e WORKFLOWFIESTA_RUNNER_ID=<your-runner-id> \
  -e WORKFLOWFIESTA_RUNNER_NAME=my-runner \
  ghcr.io/testfiesta/workflowfiesta-runner:latest
```

Build the image locally:

```sh
docker build -t workflowfiesta-runner .
```

### On Kubernetes

Deploy the runner as a Deployment. No Docker socket mount is needed — the runner creates Kubernetes Jobs instead.

A purpose-built image and reference manifests live in [`deploy/k8s/`](deploy/k8s/). That image runs as a non-root user, defaults to `CONTAINER_RUNTIME=kubernetes`, and is published to `ghcr.io/fiestatools/workflowfiesta-runner-k8s`.

```sh
kubectl apply -f deploy/k8s/namespace.yaml
kubectl -n workflowfiesta create secret generic wf-runner-creds \
  --from-literal=token=<TOKEN> \
  --from-literal=runner-id=<RUNNER_ID>
kubectl apply -f deploy/k8s/serviceaccount.yaml
kubectl apply -f deploy/k8s/rbac.yaml
kubectl apply -f deploy/k8s/deployment.yaml
```

The runner pod needs a ServiceAccount with permission to manage `batch/jobs` and read `pods`/`pods/log`; `deploy/k8s/rbac.yaml` grants exactly that, scoped to one namespace. See [`deploy/k8s/README.md`](deploy/k8s/README.md) for configuration and caveats.

### Desktop GUI (double-click)

On macOS/Windows, double-click the GUI binary. If no token is saved, the first-run wizard opens automatically (paste code → configure permissions → done). On subsequent launches, the runner connects immediately and shows a system-tray icon.

## Environment variables

| Variable | Default | Description |
|---|---|---|
| `WORKFLOWFIESTA_TOKEN` | — | Runner authentication token (required) |
| `WORKFLOWFIESTA_API_URL` | `https://api.workflowfiesta.com` | Base URL of the WorkflowFiesta API |
| `WORKFLOWFIESTA_RUNNER_ID` | — | Runner ID obtained via `register` |
| `WORKFLOWFIESTA_RUNNER_NAME` | `unnamed-runner` | Human-readable name shown in the UI |
| `WORKFLOWFIESTA_LABELS` | — | Comma-separated labels (e.g. `linux,x86_64,gpu`) for job routing |
| `WORKFLOWFIESTA_MAX_CONCURRENT_JOBS` | `4` | Maximum simultaneous jobs |
| `CONTAINER_RUNTIME` | auto-detect | `docker`, `kubernetes`, or `local` |
| `DOCKER_SOCKET` | `/var/run/docker.sock` | Docker daemon socket path (Docker mode only) |
| `KUBERNETES_NAMESPACE` | `default` | Namespace in which to create Jobs (Kubernetes mode) |
| `KUBERNETES_IMAGE_PULL_SECRET` | — | `imagePullSecrets` name for private registries (Kubernetes mode) |
| `LOCAL_CONFIG_PATH` | `~/.workflowfiesta/runner.yaml` | Path to local executor config (local mode only) |

## Commands

```
workflowfiesta-runner run                         Start the runner (Docker/Kubernetes)
workflowfiesta-runner run-local [--headless]       Start in local executor mode
workflowfiesta-runner register --code <code>       Register using a one-time code
workflowfiesta-runner register-local               Register + configure local mode (GUI wizard)
workflowfiesta-runner init-local                   Configure local mode without re-registering (GUI wizard)
workflowfiesta-runner version                      Print version
```
