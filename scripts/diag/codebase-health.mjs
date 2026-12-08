// 用同一统计口径比较Git基线和工作区，生成可复核的源码规模证据。
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
const sourceExtensions = new Set(['.go', '.ts', '.tsx', '.js', '.jsx', '.mjs', '.cjs', '.vue', '.css', '.html', '.py', '.java', '.cpp', '.c', '.h', '.m', '.mm'])
const supportExtensions = new Set(['.ps1', '.sh', '.sql', '.nsi', '.nsh'])
const excluded = /^(frontend\/wailsjs\/|skills\/|build\/|evidence\/|docs\/assets\/)/
const testPath = /(_test\.go$|\/__tests__\/|\/tests\/|\/test\/|Test\.java$|\.test\.[cm]?[jt]sx?$|(^|\/)test_[^/]+\.py$)/
const args = process.argv.slice(2)
let ref
let output
for (let i = 0; i < args.length; i++) {
  if (args[i] === '--ref' && args[i + 1]) ref = args[++i]
  else if (args[i] === '--output' && args[i + 1]) output = args[++i]
  else throw new Error('用法：node scripts/diag/codebase-health.mjs [--ref HEAD] [--output report.json]')
}
const git = (args, options = {}) => execFileSync('git', args, { cwd: root, maxBuffer: 128 << 20, ...options })
const commit = git(['rev-parse', '--verify', '--end-of-options', ref ?? 'HEAD']).toString('utf8').trim()
const files = git(ref ? ['ls-tree', '-rz', '--name-only', commit] : ['ls-files', '-z', '--cached', '--others', '--exclude-standard'])
  .toString('utf8').split('\0').filter(Boolean)
  .filter(file => !excluded.test(file) && (sourceExtensions.has(path.extname(file)) || supportExtensions.has(path.extname(file))))
let contents
if (ref) {
  // 一次批量读取Git对象，避免每个文件各启动一个进程或检出/改动工作区。
  const batch = git(['cat-file', '--batch'], { input: files.map(file => `${commit}:${file}\n`).join('') })
  let cursor = 0
  contents = files.map(file => {
    const newline = batch.indexOf(10, cursor)
    const header = batch.subarray(cursor, newline).toString('ascii')
    const match = header.match(/^[a-f0-9]+ blob (\d+)$/)
    if (!match) throw new Error(`无法读取Git源码：${file} (${header})`)
    const size = Number(match[1])
    cursor = newline + 1
    const content = batch.subarray(cursor, cursor + size)
    cursor += size + 1
    return content
  })
} else {
  contents = files.map(file => readFileSync(path.join(root, file)))
}
const entries = files.map((file, index) => {
  const text = contents[index].toString('utf8').replace(/\r\n/g, '\n')
  const lines = text === '' ? [] : text.replace(/\n$/, '').split('\n')
  return { path: file, module: file.includes('/') ? file.split('/')[0] : 'desktop',
    category: supportExtensions.has(path.extname(file)) ? 'support' : 'source',
    test: testPath.test(file), lines: lines.length, nonemptyLines: lines.filter(line => line.trim()).length, bytes: contents[index].length }
})
const summarize = rows => ({ files: rows.length, lines: rows.reduce((sum, file) => sum + file.lines, 0),
  nonemptyLines: rows.reduce((sum, file) => sum + file.nonemptyLines, 0), bytes: rows.reduce((sum, file) => sum + file.bytes, 0) })
const source = entries.filter(file => file.category === 'source')
const modules = [...new Set(source.map(file => file.module))].map(module => {
  const rows = source.filter(file => file.module === module)
  return { module, ...summarize(rows), tests: summarize(rows.filter(file => file.test)) }
}).sort((left, right) => right.lines - left.lines)
const report = { version: 1, baselineCommit: commit, selection: ref ? 'git-ref' : 'working-tree',
  sourceExtensions: [...sourceExtensions], supportExtensions: [...supportExtensions], excluded: excluded.source,
  source: summarize(source), implementation: summarize(source.filter(file => !file.test)), tests: summarize(source.filter(file => file.test)),
  support: summarize(entries.filter(file => file.category === 'support')), modules,
  largest: source.filter(file => !file.test).sort((left, right) => right.lines - left.lines).slice(0, 20), entries }
if (output) {
  const target = path.resolve(root, output)
  mkdirSync(path.dirname(target), { recursive: true })
  writeFileSync(target, `${JSON.stringify(report, null, 2)}\n`, 'utf8')
}
console.log(JSON.stringify({ ...report, entries: undefined }, null, 2))
