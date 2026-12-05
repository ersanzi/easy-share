param(
    [string]$ExpectedVersion,
    [string]$Root = (Split-Path -Parent $PSScriptRoot)
)

$ErrorActionPreference = 'Stop'
if (-not $ExpectedVersion) {
    $ExpectedVersion = (Get-Content -LiteralPath (Join-Path $Root 'wails.json') -Raw -Encoding UTF8 | ConvertFrom-Json).info.productVersion
}
if (-not $ExpectedVersion) { throw 'Expected product version is missing.' }
$parts = $ExpectedVersion -split '\.'

# 本地构建与 CI 共用实际 PE 资源校验，不能只核对配置或安装包的版本。
foreach ($relative in @('build/bin/easyshare.exe', 'build/bin/EasyShare-amd64-installer.exe')) {
    $file = Get-Item -LiteralPath (Join-Path $Root $relative) -ErrorAction Stop
    $info = [System.Diagnostics.FileVersionInfo]::GetVersionInfo($file.FullName)
    $actual = $info.ProductVersion
    if ($actual -ne $ExpectedVersion -or $info.FileVersion -ne $ExpectedVersion) {
        throw "Product version mismatch: $relative; expected=$ExpectedVersion; actual='$actual'"
    }
    if ($parts.Count -eq 3 -and $ExpectedVersion -match '^\d+\.\d+\.\d+$') {
        # 固定数值版本也必须一致，避免字符串正确而系统看到 0.0.0.0。
        $numeric = @($info.ProductMajorPart, $info.ProductMinorPart, $info.ProductBuildPart) -join '.'
        if ($numeric -ne $ExpectedVersion -or $info.ProductPrivatePart -ne 0) {
            throw "Fixed product version mismatch: $relative; expected=$ExpectedVersion; actual=$numeric"
        }
    }
    Write-Output "Product version verified: $relative ($actual)"
}
