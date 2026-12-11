# =====================================================================
# clothp2 deploy script (Docker Caddy mount fix)
#
# Key: the Caddy container bind-mounts host /app/clothP-2/dist to /srv/clothpm.
# Do not replace the whole dist directory with mv (inode change makes the
# container keep serving the old content). Clear and refill dist in place,
# then restart caddy2 to refresh the cache.
#
# Usage (PowerShell from the src directory):
#   .\deploy\deploy_v2.ps1                       # build and deploy frontend + backend
#   .\deploy\deploy_v2.ps1 -WebOnly              # deploy frontend only
#   .\deploy\deploy_v2.ps1 -BackendOnly          # deploy backend only
# =====================================================================
param(
  [string]$ServerHost = '106.52.168.135',
  [string]$ServerUser = 'root',
  [int]   $SshPort    = 22,
  [string]$AppDir     = '/app/clothP-2',
  [string]$Service    = 'clothp2',
  [int]   $Port       = 18390,
  [switch]$WebOnly,
  [switch]$BackendOnly
)
$ErrorActionPreference = 'Stop'
# Remote bash needs UTF-8 without BOM and LF only, otherwise set -e is seen as \357\273\277set
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$Root     = $PSScriptRoot | Split-Path
$BuildDir = Join-Path $Root 'deploy\build'
$Stamp    = Get-Date -Format 'yyyyMMddHHmmss'
function Step($m) { Write-Host "`n==> $m" -ForegroundColor Cyan }
New-Item -ItemType Directory -Force -Path $BuildDir | Out-Null

Step 'Dual-write check'
& (Join-Path $PSScriptRoot 'check_dualwrite.ps1')
if ($LASTEXITCODE -ne 0) { throw 'Dual-write check failed' }

$doWeb = -not $BackendOnly
$doBackend = -not $WebOnly

if ($doWeb) {
  Step 'Build frontend'
  Push-Location (Join-Path $Root 'web'); npm run build; Pop-Location
  if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed' }
  Push-Location $Root
  tar -czf 'deploy/build/web.tgz' -C 'web/dist' .
  Pop-Location
  if ($LASTEXITCODE -ne 0) { throw 'Frontend package failed' }
}
if ($doBackend) {
  Step 'Cross-build backend'
  Push-Location $Root
  $env:GOOS='linux'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
  go build -trimpath -ldflags '-s -w' -o (Join-Path $BuildDir 'clothp-linux-amd64') ./cmd/server
  $code=$LASTEXITCODE; Remove-Item Env:GOOS,Env:GOARCH,Env:CGO_ENABLED -ErrorAction SilentlyContinue
  Pop-Location
  if ($code -ne 0) { throw 'Backend build failed' }
}

Step 'Upload'
$SshArgs=@('-o','BatchMode=yes','-o','ConnectTimeout=10','-o','ServerAliveInterval=15','-o','ServerAliveCountMax=3','-p',"$SshPort")
$ScpArgs=@('-o','BatchMode=yes','-o','ConnectTimeout=10','-o','ServerAliveInterval=15','-o','ServerAliveCountMax=3','-P',"$SshPort")
ssh @SshArgs "$ServerUser@$ServerHost" 'mkdir -p /tmp/clothp2-deploy'
if ($LASTEXITCODE -ne 0) { throw 'SSH connection failed' }
if ($doWeb) { scp @ScpArgs (Join-Path $BuildDir 'web.tgz') "${ServerUser}@${ServerHost}:/tmp/clothp2-deploy/web.tgz" }
if ($doBackend) { scp @ScpArgs (Join-Path $BuildDir 'clothp-linux-amd64') "${ServerUser}@${ServerHost}:/tmp/clothp2-deploy/clothp-linux-amd64" }
if ($LASTEXITCODE -ne 0) { throw 'SCP upload failed' }

$doWebInt = if ($doWeb) { '1' } else { '0' }
$doBackendInt = if ($doBackend) { '1' } else { '0' }
$Remote = @'
set -e
APP=__APP__; SVC=__SVC__; PORT=__PORT__; TS=__TS__; DO_WEB=__DOWEB__; DO_BACKEND=__DOBACKEND__
cd "$APP"
if [ "$DO_WEB" = "1" ]; then
  # Overwrite dist in place to preserve the inode visible to Docker bind mount
  rm -rf /tmp/web.incoming; mkdir -p /tmp/web.incoming
  tar xzf /tmp/clothp2-deploy/web.tgz -C /tmp/web.incoming
  cp -a "$APP/dist" "$APP/dist.content-bak-$TS"
  find "$APP/dist" -mindepth 1 -maxdepth 1 -exec rm -rf {} +
  cp -a /tmp/web.incoming/. "$APP/dist"/
  rm -rf /tmp/web.incoming
  docker restart caddy2 >/dev/null 2>&1 || true
  echo "web redeployed, caddy2 restarted"
fi
if [ "$DO_BACKEND" = "1" ]; then
  cp "$APP/clothp-linux-amd64" "$APP/clothp-linux-amd64.bak-$TS"
  mv /tmp/clothp2-deploy/clothp-linux-amd64 "$APP/clothp-linux-amd64"
  chmod +x "$APP/clothp-linux-amd64"
  systemctl restart "$SVC"
fi
sleep 3
echo "SERVICE=$(systemctl is-active "$SVC" || true)"
curl -fsS "http://127.0.0.1:$PORT/api/v1/system/health/ready" && echo " <- ready on :$PORT"
echo "--- served index hash ---"
curl -fsS "http://127.0.0.1:18389/" | grep -o 'index-[A-Za-z0-9_-]*\.js' | head -1 || true
'@
$Remote = $Remote.Replace('__APP__',$AppDir).Replace('__SVC__',$Service).Replace('__PORT__',"$Port").Replace('__TS__',$Stamp).Replace('__DOWEB__',$doWebInt).Replace('__DOBACKEND__',$doBackendInt)
$Remote = $Remote.Replace("`r", '')
$RemoteB64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Remote))
ssh @SshArgs "$ServerUser@$ServerHost" "echo $RemoteB64 | base64 -d | bash -s"
if ($LASTEXITCODE -ne 0) { throw 'Remote deploy failed' }
ssh @SshArgs "$ServerUser@$ServerHost" 'rm -rf /tmp/clothp2-deploy'
Write-Host "`n==> Done" -ForegroundColor Green
