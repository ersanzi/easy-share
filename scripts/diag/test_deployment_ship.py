"""真实执行 PowerShell 脚本，所有 Python/SSH/SCP 命令由函数替身截断。"""
from pathlib import Path
import os
import shutil
import subprocess
import tempfile
import unittest

REPO = Path(__file__).resolve().parents[2]
SHELL = shutil.which('pwsh') or shutil.which('powershell')


@unittest.skipUnless(SHELL, 'PowerShell unavailable locally; CI explicitly installs/uses pwsh')
class ShipContracts(unittest.TestCase):
    def scenario(self, mode):
        with tempfile.TemporaryDirectory(prefix='.deployment-ship-', dir=Path(__file__).parent) as temporary:
            root = Path(temporary)
            (root / 'scripts').mkdir()
            (root / 'deploy/server-linux').mkdir(parents=True)
            (root / 'deploy/ruoyi-db').mkdir()
            (root / 'platform/ruoyi-admin/target').mkdir(parents=True)
            shutil.copy2(REPO / 'scripts/ship-control-plane.ps1', root / 'scripts/ship-control-plane.ps1')
            (root / 'platform/ruoyi-admin/target/ruoyi-admin.jar').write_bytes(b'fake jar')
            (root / 'deploy/ruoyi-db/easyshare-drive.yml').write_text('safe fixture')
            (root / 'deploy/server-linux/ops.py').write_text('# fixture')
            sql = root / 'fixture.sql'
            sql.write_text('SELECT 1;')
            harness = r'''
param([string]$Root,[string]$Mode)
$ErrorActionPreference='Stop'
$global:trace = Join-Path $Root 'calls.txt'
$global:scenario = $Mode
$global:fixture = Join-Path $Root 'fixture.sql'
function global:FakePython {
  Add-Content -LiteralPath $global:trace -Value 'manifest'
  if($global:scenario -eq 'manifest-fail'){ $global:LASTEXITCODE=11; return }
  $output=$args[$args.Count-1]
  $source=$global:fixture
  if($global:scenario -eq 'missing-sql'){ $source += '.missing' }
  $hash=(Get-FileHash -LiteralPath $global:fixture -Algorithm SHA256).Hash.ToLowerInvariant()
  @{format=1;files=@(@{name='easyshare-fixture.sql';source=$source;sha256=$hash;kind='business'})} | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $output -Encoding UTF8
  $global:LASTEXITCODE=0
}
function global:ssh {
  Add-Content -LiteralPath $global:trace -Value ('ssh '+($args -join ' '))
  $global:LASTEXITCODE=0
  if($global:scenario -eq 'ssh-fail'){ $global:LASTEXITCODE=12 }
  if($global:scenario -eq 'publish-fail' -and ($args -join ' ') -match ' publish '){ $global:LASTEXITCODE=14 }
}
function global:scp {
  Add-Content -LiteralPath $global:trace -Value 'scp'
  $global:LASTEXITCODE=0
  if($global:scenario -eq 'scp-fail'){ $global:LASTEXITCODE=13 }
}
try {
 & (Join-Path $Root 'scripts/ship-control-plane.ps1') -SshTarget fake-host -Python FakePython -SkipBuild -SkipMarketSeed -ConfirmClientsUpgraded
 exit 0
} catch { Write-Output $_.Exception.Message; exit 1 }
'''
            path = root / 'harness.ps1'
            path.write_text(harness, encoding='utf-8-sig')
            result = subprocess.run([SHELL, '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
                                     '-File', str(path), '-Root', str(root), '-Mode', mode], capture_output=True)
            trace = (root / 'calls.txt').read_text(encoding='utf-8-sig') if (root / 'calls.txt').exists() else ''
            self.assertEqual(list((root / 'deploy/server-linux').glob('.ship-stage-*')), [])
            return result, trace

    def test_manifest_failure_never_contacts_remote(self):
        result, trace = self.scenario('manifest-fail')
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn('ssh', trace)

    def test_missing_sql_never_contacts_remote(self):
        result, trace = self.scenario('missing-sql')
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn('ssh', trace)

    def test_first_scp_failure_prevents_all_remote_mutations_after_upload(self):
        result, trace = self.scenario('scp-fail')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(trace.count('scp'), 1)
        self.assertNotIn(' publish ', trace)

    def test_remote_setup_failure_prevents_upload(self):
        result, trace = self.scenario('ssh-fail')
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn('scp', trace)

    def test_remote_migration_failure_is_nonzero(self):
        result, trace = self.scenario('publish-fail')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(' publish ', trace)

    def test_success_publishes_exact_hash_with_upgrade_confirmation(self):
        result, trace = self.scenario('success')
        self.assertEqual(result.returncode, 0, result.stdout.decode(errors='replace') + result.stderr.decode(errors='replace'))
        self.assertIn('--confirm-clients-upgraded', trace)
        self.assertIn('--sha256 ', trace)


@unittest.skipUnless(SHELL and shutil.which('go'), 'PowerShell and Go required for executable build fixture')
class BuildContracts(unittest.TestCase):
    def scenario(self, mode):
        with tempfile.TemporaryDirectory(prefix='.build-contract-', dir=REPO / 'build') as temporary:
            root = Path(temporary).resolve()
            self.assertTrue(root.is_relative_to((REPO / 'build').resolve()))
            (root / 'scripts').mkdir()
            (root / 'frontend').mkdir()
            (root / 'build/bin').mkdir(parents=True)
            (root / 'gopath/bin').mkdir(parents=True)
            shutil.copy2(REPO / 'scripts/build.ps1', root / 'scripts/build.ps1')
            # 编排用例的 Wails 与二进制都是替身，因此版本闸门也由独立脚本替身接入。
            # 真正 PE 资源的读回由 Windows 打包 CI 执行；这里验证闸门被调用且失败向上传播。
            (root / 'scripts/check-windows-product-version.ps1').write_text(
                "if ($env:BUILD_FIXTURE_BAD_VERSION -eq '1') { throw 'Fixture product version mismatch' }\n"
                "Write-Output 'Fixture product version verified'\n", encoding='utf-8-sig')
            for name in ['easyshare.exe', 'easyshare-core.exe', 'EasyShare-amd64-installer.exe']:
                item = root / 'build/bin' / name
                item.write_bytes(b'old')
                os.utime(item, (1, 1))
            fake_source = root / 'fake_wails.go'
            fake_source.write_text('package main\nimport "os"\nfunc main(){if os.Getenv("BUILD_FIXTURE_FRESH")=="1"{os.WriteFile("build/bin/EasyShare-amd64-installer.exe",[]byte("new"),0600)}}', encoding='utf-8')
            compile_result = subprocess.run([shutil.which('go'), 'build', '-o', str(root / 'gopath/bin/wails.exe'), str(fake_source)], capture_output=True, timeout=60)
            self.assertEqual(compile_result.returncode, 0, compile_result.stderr.decode(errors='replace'))
            quoted_root = str(root).replace("'", "''")
            nsis = "function makensis { $global:LASTEXITCODE=0 }" if mode != 'missing' else """
function Get-Command { param([string]$Name)
 if ($Name -eq 'makensis') { return $null }
 Microsoft.PowerShell.Core\\Get-Command $Name
}
$env:ProgramFiles = '%ROOT%/no-tools'
${env:ProgramFiles(x86)} = '%ROOT%/no-tools'
""".replace('%ROOT%', quoted_root)
            go_body = "throw 'Build unexpectedly reached Go'" if mode == 'missing' else "if ($args[0] -eq 'env') { '%ROOT%/gopath' }; $global:LASTEXITCODE=0".replace('%ROOT%', quoted_root)
            wrapper = f"""
$ErrorActionPreference='Stop'
function node {{ $global:LASTEXITCODE=0 }}
function npm {{ $global:LASTEXITCODE=0 }}
function go {{ {go_body} }}
{nsis}
$env:BUILD_FIXTURE_FRESH = '{1 if mode in ('fresh', 'bad-version') else 0}'
$env:BUILD_FIXTURE_BAD_VERSION = '{1 if mode == 'bad-version' else 0}'
try {{ & '{quoted_root}/scripts/build.ps1'; exit $LASTEXITCODE }}
catch {{ Write-Output $_.Exception.Message; exit 1 }}
"""
            runner = root / 'run.ps1'
            runner.write_text(wrapper, encoding='utf-8-sig')
            result = subprocess.run([SHELL, '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(runner)], capture_output=True, timeout=30)
            output = result.stdout.decode(errors='replace') + result.stderr.decode(errors='replace')
            return result.returncode, output, (root / 'build/bin/EasyShare-amd64-installer.exe').read_bytes()

    def test_missing_nsis_fails_before_build(self):
        code, output, _ = self.scenario('missing')
        self.assertNotEqual(code, 0)
        self.assertIn('NSIS', output)
        self.assertNotIn('Build unexpectedly reached Go', output)

    def test_stale_installer_is_not_success(self):
        code, _, artifact = self.scenario('stale')
        self.assertNotEqual(code, 0, 'old installer accepted after builder generated nothing')
        self.assertEqual(artifact, b'old')

    def test_new_installer_is_accepted(self):
        code, output, artifact = self.scenario('fresh')
        self.assertEqual(code, 0, output)
        self.assertEqual(artifact, b'new')
        self.assertIn('Fixture product version verified', output)

    def test_bad_product_version_never_reports_build_success(self):
        code, output, artifact = self.scenario('bad-version')
        self.assertNotEqual(code, 0)
        self.assertEqual(artifact, b'new')
        self.assertIn('Fixture product version mismatch', output)
        self.assertNotIn('EasyShare build completed.', output)


if __name__ == '__main__':
    unittest.main()
