import { appendFileSync } from 'node:fs'
import { isIP } from 'node:net'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

// 仅校验地址字面值，不做 DNS 或网络探测；输出统一为可安全传给 ldflags 的 origin。
function isLoopback(hostname) {
  const host = hostname.replace(/^\[|\]$/g, '').replace(/\.$/, '').toLowerCase()
  if (host === 'localhost' || host.endsWith('.localhost')) return true
  if (isIP(host) === 4) return host.startsWith('127.')
  if (host === '::1') return true
  // WHATWG URL 会将 IPv4 映射地址规范化为十六进制 IPv6。
  const mapped = /^::(?:ffff:)?([0-9a-f]{1,4}):([0-9a-f]{1,4})$/.exec(host)
  return Boolean(mapped && (parseInt(mapped[1], 16) >>> 8) === 127)
}

export function validatePlatformUrl(value, { mode = 'release' } = {}) {
  if (!['release', 'local', 'test-loopback'].includes(mode)) throw new Error('未知控制面 URL 校验模式')
  if (value === undefined || value === null || value === '') {
    if (mode === 'local') return ''
    throw new Error('PLATFORM_URL 未配置：发布必须显式提供 HTTPS origin')
  }
  // 在 URL 规范化前拒绝空白、反斜线、路径、空 query/hash、空凭据和转义主机。
  if (typeof value !== 'string' || /[\x00-\x20\x7f]/.test(value) || !/^https?:\/\/[^/?#\\\s@%]+\/?$/i.test(value)) {
    throw new Error('控制面 URL 必须为纯 HTTP/HTTPS origin，不得含凭据、路径、空白、query 或 fragment')
  }
  let url
  try { url = new URL(value) } catch { throw new Error('控制面 URL 格式无效') }
  const host = url.hostname.replace(/^\[|\]$/g, '')
  const dns = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.?$/i
  if ((!isIP(host) && (!dns.test(host) || host.length > 253)) || url.port === '0' || url.pathname !== '/') {
    throw new Error('控制面 URL 主机或端口无效')
  }
  const loopback = isLoopback(url.hostname)
  if (mode === 'release' && (url.protocol !== 'https:' || loopback || ['0.0.0.0', '::'].includes(host))) {
    throw new Error('发布控制面必须使用 HTTPS 且不能指向 localhost、loopback 或未指定地址')
  }
  if (mode === 'test-loopback' && !loopback) throw new Error('测试发布 helper 仅允许 loopback origin')
  if (url.protocol === 'http:' && !loopback) throw new Error('HTTP 控制面仅允许本地 loopback 开发地址')
  return url.origin
}

export function runCli(argv = process.argv.slice(2), env = process.env) {
  let release = false
  let githubEnv = false
  let envName = 'PLATFORM_URL'
  const seen = new Set()
  for (let index = 0; index < argv.length; index++) {
    const flag = argv[index]
    if (seen.has(flag)) throw new Error('控制面校验参数重复')
    seen.add(flag)
    if (flag === '--release') release = true
    else if (flag === '--github-env') githubEnv = true
    else if (flag === '--env' && /^[A-Z][A-Z0-9_]*$/.test(argv[index + 1] ?? '')) envName = argv[++index]
    else throw new Error('用法：check-platform-url.mjs [--release] [--env NAME] [--github-env]')
  }
  release ||= githubEnv || [env.GITHUB_ACTIONS, env.CI].some(value => Boolean(value) && value !== 'false')
  const origin = validatePlatformUrl(env[envName], { mode: release ? 'release' : 'local' })
  if (githubEnv) {
    if (!env.GITHUB_ENV) throw new Error('缺少 GITHUB_ENV，无法导出已验证的构建地址')
    appendFileSync(env.GITHUB_ENV, 'PLATFORM_URL=' + origin + '\nEASYSHARE_PLATFORM_URL=' + origin +
      '\nEASYSHARE_LDFLAGS=-X easyshare/internal/config.defaultPlatformBaseURL=' + origin + '\n', 'utf8')
  }
  return origin
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  try {
    const origin = runCli()
    if (origin) console.log(origin)
  } catch (error) {
    // 只输出固定诊断，不回显可能包含凭据或 shell 注入内容的输入。
    console.error(error.message)
    process.exitCode = 1
  }
}
