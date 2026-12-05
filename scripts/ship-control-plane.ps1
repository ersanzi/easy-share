# 企业控制面投递：完整校验/打包 → 独立暂存 → 维护门禁/迁移/版本就绪。
# 升级前 quiesce 必须显式确认旧预签名最大 TTL 并等满（至少 900 秒，不默认旧实例为 15 分钟）；客户端同批升级。
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$SshTarget,
    [string]$ServerDir = '/opt/easyshare',
    [string]$JavaHome = $env:JAVA_HOME,
    [string]$Python = 'python',
    [string]$MarketUrl = '',
    [string]$MarketUsername = 'admin',
    [string]$MarketPassword = $env:EASYSHARE_MARKET_PASSWORD,
    [switch]$SkipBuild,
    [switch]$SkipMarketSeed,
    [switch]$ConfirmClientsUpgraded,
    [switch]$RefreshTemplates
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$repoRoot = Split-Path -Parent $PSScriptRoot
$kit = Join-Path $repoRoot 'deploy/server-linux'
$jar = Join-Path $repoRoot 'platform/ruoyi-admin/target/ruoyi-admin.jar'
if ($SshTarget -notmatch '^[a-zA-Z0-9_][a-zA-Z0-9_.@-]*$') { throw 'SSH目标仅支持明确的主机别名或 user@host' }
if ($ServerDir -notmatch '^/[a-zA-Z0-9_./-]+$' -or $ServerDir.Split('/') -contains '..') { throw 'ServerDir 必须是无空格的绝对 Linux 路径' }
if (-not $SkipMarketSeed) {
    if ([string]::IsNullOrWhiteSpace($MarketPassword)) { throw '上架凭据通过 EASYSHARE_MARKET_PASSWORD 注入；不需要上架时传 -SkipMarketSeed' }
    if ($MarketUrl -notmatch '^https://[^/]+/?$') { throw '上架必须显式提供生产 HTTPS -MarketUrl' }
}
function Invoke-Checked {
    param([string]$Executable, [string[]]$Arguments)
    & $Executable @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Executable 执行失败（退出码 $LASTEXITCODE），停止发布" }
}
if (-not $SkipBuild) {
    if ($JavaHome) { $env:JAVA_HOME = $JavaHome }
    Push-Location (Join-Path $repoRoot 'platform')
    try {
        Invoke-Checked -Executable '.\mvnw.cmd' -Arguments @('-B','-ntp','-pl','ruoyi-admin','-am','clean','package','-DskipTests')
    } finally { Pop-Location }
}
if (-not (Test-Path -LiteralPath $jar -PathType Leaf)) { throw "缺少 JAR：$jar" }
$releaseHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $jar).Hash.ToLowerInvariant()
$stage = Join-Path $kit ('.ship-stage-' + [guid]::NewGuid().ToString('N'))
$remote = "$ServerDir/incoming/$releaseHash"
New-Item -ItemType Directory -Path (Join-Path $stage 'sql') -Force | Out-Null
try {
    $manifestPath = Join-Path $stage 'sql/sql-manifest.json'
    Invoke-Checked -Executable $Python -Arguments @((Join-Path $kit 'ops.py'),'sql-manifest','--repo',$repoRoot,'--output',$manifestPath)
    $manifest = Get-Content -Raw -Encoding UTF8 -LiteralPath $manifestPath | ConvertFrom-Json
    foreach ($entry in $manifest.files) {
        if (-not (Test-Path -LiteralPath $entry.source -PathType Leaf)) { throw "缺少SQL：$($entry.name)" }
        Copy-Item -LiteralPath $entry.source -Destination (Join-Path $stage "sql/$($entry.name)")
        $copiedHash = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $stage "sql/$($entry.name)")).Hash.ToLowerInvariant()
        if ($copiedHash -ne $entry.sha256) { throw "SQL在打包过程中变化：$($entry.name)" }
    }
    Copy-Item -LiteralPath $jar -Destination (Join-Path $stage 'ruoyi-admin.jar')
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $stage 'ruoyi-admin.jar')).Hash.ToLowerInvariant() -ne $releaseHash) { throw 'JAR在打包过程中变化' }
    Copy-Item -LiteralPath (Join-Path $repoRoot 'deploy/ruoyi-db/easyshare-drive.yml') -Destination $stage
    $remote = "$remote-$([guid]::NewGuid().ToString('N'))"
    Invoke-Checked -Executable 'ssh' -Arguments @($SshTarget,"test -f $ServerDir/compose.yaml && mkdir -p $ServerDir/incoming && mkdir -m 700 $remote")
    Invoke-Checked -Executable 'scp' -Arguments @('-r',"$stage/.","${SshTarget}:$remote/")
    Invoke-Checked -Executable 'scp' -Arguments @((Join-Path $kit 'ops.py'),"${SshTarget}:$remote/ops.py")
    $flags = ''
    if ($ConfirmClientsUpgraded) { $flags += ' --confirm-clients-upgraded' }
    if ($RefreshTemplates) { $flags += ' --refresh-templates' }
    Invoke-Checked -Executable 'ssh' -Arguments @($SshTarget,"python3 $remote/ops.py --root $ServerDir publish --incoming $remote --sha256 $releaseHash$flags")
    if (-not $SkipMarketSeed) {
        & (Join-Path $PSScriptRoot 'publish-official-plugins.ps1') -PlatformUrl $MarketUrl -Username $MarketUsername -Password $MarketPassword
        if ($LASTEXITCODE -ne 0) { throw '版本就绪，但插件上架失败；单独重试上架，不重跑数据库迁移' }
    }
    Write-Host "控制面运行包已核验：$releaseHash"
    Write-Host "完成客户端升级与 HTTPS 检查后：python3 $remote/ops.py --root $ServerDir resume --confirm-clients-upgraded"
} finally {
    # 删除前验证绝对路径仍位于本次暂存范围。
    $resolvedStage = [IO.Path]::GetFullPath($stage)
    $resolvedKit = [IO.Path]::GetFullPath($kit).TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
    if ($resolvedStage.StartsWith($resolvedKit, [StringComparison]::OrdinalIgnoreCase) -and (Split-Path $resolvedStage -Leaf).StartsWith('.ship-stage-')) {
        Remove-Item -LiteralPath $resolvedStage -Recurse -Force
    }
}
