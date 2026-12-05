import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, writeFileSync, rmSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import { validatePlatformUrl, runCli } from '../check-platform-url.mjs'

const root = fileURLToPath(new URL('../../', import.meta.url))
const checker = path.join(root, 'scripts/check-platform-url.mjs')
const localEnv = { ...process.env, CI: '', GITHUB_ACTIONS: '', PLATFORM_URL: '', EASYSHARE_PLATFORM_URL: '' }

function fixture(t) {
  const dir = mkdtempSync(path.join(tmpdir(), 'easyshare-url-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  return path.join(dir, 'github-env')
}

test('release 只接受明确的 HTTPS origin 并统一大小写、端口和根斜线', () => {
  for (const [input, expected] of [
    ['https://Drive.Example.com:443/', 'https://drive.example.com'],
    ['https://drive.example.com:8443', 'https://drive.example.com:8443'],
    ['https://192.0.2.1', 'https://192.0.2.1'],
    ['https://[2001:db8::1]:8443/', 'https://[2001:db8::1]:8443'],
  ]) assert.equal(validatePlatformUrl(input), expected)
})

test('release 拒绝空配置、公网/内网 HTTP、localhost 和各种 loopback 字面形式', () => {
  for (const input of [undefined, null, '', ' ', 'http://192.0.2.1:8090', 'http://10.0.0.1', 'http://drive.example.com',
    'https://localhost', 'https://LOCALHOST.', 'https://worker.localhost', 'https://127.0.0.1', 'https://127.2.3.4',
    'https://127.1', 'https://2130706433', 'https://0x7f000001', 'https://0177.0.0.1',
    'https://[::1]', 'https://[0:0:0:0:0:0:0:1]', 'https://[::ffff:127.0.0.1]', 'https://[::7f00:1]',
    'https://0.0.0.0', 'https://[::]']) assert.throws(() => validatePlatformUrl(input), undefined, String(input))
})

test('本地未传使用源码默认，显式 HTTP 仅允许 loopback，不需要批准开关', () => {
  assert.equal(validatePlatformUrl(undefined, { mode: 'local' }), '')
  assert.equal(validatePlatformUrl('', { mode: 'local' }), '')
  for (const input of ['http://localhost:8090', 'http://127.0.0.1:8090', 'http://127.2.3.4', 'http://[::1]:8090',
    'http://[::ffff:127.0.0.1]', 'https://localhost', 'https://drive.example.com']) {
    assert.equal(validatePlatformUrl(input, { mode: 'local' }), new URL(input).origin)
  }
  for (const input of ['http://10.0.0.1', 'http://192.0.2.1', 'http://drive.example.com', 'http://0.0.0.0', 'http://[::]', 'http://localhost.example.com']) {
    assert.throws(() => validatePlatformUrl(input, { mode: 'local' }), /HTTP/)
  }
})

test('所有模式拒绝凭据、路径、query、fragment、空白及 URL 规范化绕过', () => {
  for (const mode of ['release', 'local', 'test-loopback']) {
    for (const input of ['https://user:password@localhost', 'https://@localhost', 'https://localhost/api',
      'https://localhost/?', 'https://localhost/#', 'https://localhost?token=secret', 'https://localhost#secret',
      'https://localhost/a/..', 'https://localhost/%2e', 'https://localhost//', 'https://local%68ost',
      'https://localhost\\', 'https://localhost\n', ' https://localhost', 'https://localhost\t', 'https://localhost\x00', 'https://localhost\x7f',
      'https://localhost:0', 'https://localhost:99999', 'https://local_host', 'https://$(whoami)',
      "https://host'quoted", 'https://host;command', 'https://host"quoted', '//localhost', 'file:///localhost']) {
      assert.throws(() => validatePlatformUrl(input, { mode }), undefined, mode + ' ' + input)
    }
  }
})

test('fixture 模式只允许 loopback，不能作为远端 HTTP/HTTPS 例外', () => {
  assert.equal(validatePlatformUrl('http://localhost:8090', { mode: 'test-loopback' }), 'http://localhost:8090')
  for (const value of ['', 'http://192.0.2.1', 'https://drive.example.com']) {
    assert.throws(() => validatePlatformUrl(value, { mode: 'test-loopback' }))
  }
})

test('CLI 从 env 读取，CI 自动严格且无法用本地开关降级', () => {
  assert.equal(runCli([], {}), '')
  assert.equal(runCli(['--env', 'EASYSHARE_PLATFORM_URL'], { EASYSHARE_PLATFORM_URL: 'http://localhost:8090' }), 'http://localhost:8090')
  for (const env of [{ GITHUB_ACTIONS: 'true' }, { CI: 'true' }]) {
    for (const value of [undefined, '', 'http://localhost:8090', 'http://192.0.2.1', 'https://localhost']) {
      assert.throws(() => runCli([], { ...env, PLATFORM_URL: value }))
    }
  }
  assert.throws(() => runCli(['--release'], {}), /未配置/)
  for (const argv of [['--local'], ['--test-loopback'], ['--release', '--release'], ['--env'], ['https://drive.example.com']]) {
    assert.throws(() => runCli(argv, {}))
  }
})

test('GITHUB_ENV 只写规范化地址，拒绝空配置/HTTP/换行注入时保持文件原样', t => {
  const output = fixture(t)
  writeFileSync(output, 'EXISTING=value\n')
  for (const value of ['', 'http://192.0.2.1', 'https://drive.example.com\nEVIL=1', 'https://user:private@drive.example.com']) {
    assert.throws(() => runCli(['--release', '--github-env'], { PLATFORM_URL: value, GITHUB_ENV: output }))
    assert.equal(readFileSync(output, 'utf8'), 'EXISTING=value\n')
  }
  runCli(['--release', '--github-env'], { PLATFORM_URL: 'https://Drive.Example.com:443/', GITHUB_ENV: output })
  assert.equal(readFileSync(output, 'utf8'), 'EXISTING=value\nPLATFORM_URL=https://drive.example.com\nEASYSHARE_PLATFORM_URL=https://drive.example.com\nEASYSHARE_LDFLAGS=-X easyshare/internal/config.defaultPlatformBaseURL=https://drive.example.com\n')
})

test('真实 Node CLI 拒绝不安全配置且不回显输入或污染 GITHUB_ENV', t => {
  const output = fixture(t)
  for (const value of ['', 'http://192.0.2.1', 'https://user:private-do-not-log@drive.example.com',
    'https://drive.example.com\nINJECTED=private-do-not-log']) {
    const result = spawnSync(process.execPath, [checker, '--release', '--github-env'], {
      env: { ...localEnv, PLATFORM_URL: value, GITHUB_ENV: output }, encoding: 'utf8', timeout: 10000,
    })
    assert.equal(result.status, 1, result.stderr)
    assert.equal(result.stdout, '')
    assert.doesNotMatch(result.stderr, /private-do-not-log|INJECTED|192\.0\.2\.1/)
    assert.equal(existsSync(output), false)
  }
})

// 执行真实构建入口，但通过进程内 node 替身在首个后续检查处停止，绝不编译/安装/联网。
const powershell = process.platform === 'win32' ? path.join(process.env.SystemRoot, 'System32/WindowsPowerShell/v1.0/powershell.exe') : 'pwsh'
const hasPowershell = spawnSync(powershell, ['-NoProfile', '-Command', 'exit 0'], { timeout: 10000 }).status === 0
const bash = process.platform === 'win32' ? [process.env.GIT_BASH, 'D:/Develop/Git/bin/bash.exe', 'C:/Program Files/Git/bin/bash.exe', 'D:/Program Files/Git/bin/bash.exe'].filter(Boolean).find(existsSync) : 'bash'
const hasBash = bash && spawnSync(bash, ['--version'], { timeout: 10000 }).status === 0
const cases = [
  { url: '', reachesBuild: true }, { url: 'http://localhost:8090', reachesBuild: true },
  { url: 'http://[::1]:8090', reachesBuild: true }, { url: 'https://Drive.Example.com:443/', reachesBuild: true },
  { url: 'http://192.0.2.1', reachesBuild: false }, { url: 'http://10.0.0.1', reachesBuild: false },
  { url: '', ci: true, reachesBuild: false }, { url: 'https://localhost', ci: true, reachesBuild: false },
  { url: 'http://localhost:8090', ci: true, reachesBuild: false },
  { url: 'https://drive.example.com', ci: true, reachesBuild: true },
  { url: 'http://192.0.2.1', explicit: true, reachesBuild: false },
  { url: 'http://localhost:8090', explicit: true, reachesBuild: true },
]
for (const platform of ['windows', 'mac']) {
  test(platform + ' 实际构建入口在不安全地址/CI 空配置时失败，本地默认和 loopback 可达后续检查', {
    skip: platform === 'windows' ? !hasPowershell : !hasBash, timeout: 60000,
  }, () => {
    const script = path.join(root, platform === 'windows' ? 'scripts/build.ps1' : 'scripts/build-mac.sh')
    const command = platform === 'windows' ? [
      '$ErrorActionPreference = "Stop"',
      'function makensis {}',
      'function node {',
      '  if ($args[0] -eq "scripts/check-platform-url.mjs") { & $env:TEST_NODE @args }',
      '  else { Write-Output "BUILD_REACHED"; exit 86 }',
      '}',
      'if ($env:TEST_EXPLICIT -eq "true") { & $env:TEST_BUILD_SCRIPT -PlatformUrl $env:EASYSHARE_PLATFORM_URL } else { & $env:TEST_BUILD_SCRIPT }',
      'exit $LASTEXITCODE',
    ].join('\n') : [
      'node() {',
      '  if [ "$1" = "scripts/check-platform-url.mjs" ]; then "$TEST_NODE" "$@"',
      '  else echo BUILD_REACHED; return 86; fi',
      '}',
      'export -f node',
      'bash "$TEST_BUILD_SCRIPT"',
    ].join('\n')
    for (const scenario of cases) {
      const result = spawnSync(platform === 'windows' ? powershell : bash,
        platform === 'windows' ? ['-NoProfile', '-ExecutionPolicy', 'Bypass', '-Command', command] : ['-c', command], {
          env: { ...localEnv, EASYSHARE_PLATFORM_URL: scenario.url, GITHUB_ACTIONS: scenario.ci ? 'true' : '',
            TEST_EXPLICIT: scenario.explicit ? 'true' : '', TEST_BUILD_SCRIPT: script.replaceAll('\\', '/'), TEST_NODE: process.execPath.replaceAll('\\', '/') },
          encoding: 'utf8', timeout: 15000,
        })
      assert.equal(result.status, scenario.reachesBuild ? 86 : 1, JSON.stringify(scenario) + '\n' + result.stdout + result.stderr)
      assert.equal(result.stdout.includes('BUILD_REACHED'), scenario.reachesBuild)
    }
  })
}

test('PowerShell 构建脚本保留 UTF-8 BOM', () => {
  assert.deepEqual([...readFileSync(path.join(root, 'scripts/build.ps1')).subarray(0, 3)], [0xef, 0xbb, 0xbf])
})
