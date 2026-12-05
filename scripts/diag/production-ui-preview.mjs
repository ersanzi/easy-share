// 生产优化后的真实 Vue + 独立 Wails 替身，仅供本机状态和性能验收。
import { readFile, mkdir } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { build, preview } from '../../frontend/node_modules/vite/dist/node/index.js'
import { transform } from '../../frontend/node_modules/esbuild/lib/main.js'

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
const source = path.join(repo, 'docs/design/oil-ui-redesign/preview')
const output = process.argv[2] ? path.resolve(process.argv[2]) : path.join(repo, 'build/production-ui-preview')
const relativeOutput = path.relative(path.join(repo, 'build'), output)
if (!relativeOutput || relativeOutput.startsWith('..') || path.isAbsolute(relativeOutput)) throw new Error('预览输出必须位于仓库 build 子目录')
await mkdir(output, { recursive: true })
const mock = await transform(await readFile(path.join(source, 'mock.ts'), 'utf8'), { loader:'ts', target:'es2022', format:'esm' })
await build({
  root: source,
  configFile: path.join(source, 'vite.config.ts'),
  plugins: [{
    name: 'isolated-production-fixture',
    transformIndexHtml: { order:'pre', handler: html => html.replace(/<script type="module" src="\.\/mock\.ts"><\/script>/, '') },
    generateBundle() { this.emitFile({ type:'asset', fileName:'mock.js', source:mock.code }) },
  }, {
    name: 'load-fixture-before-app',
    transformIndexHtml: { order:'post', handler: () => [{ tag:'script', attrs:{ type:'module', src:'/mock.js' }, injectTo:'head-prepend' }] },
  }],
  build: { outDir: output, emptyOutDir: false },
})
if (process.argv.includes('--build-only')) process.exit(0)
const server = await preview({ configFile:false, root:source, build:{ outDir:output }, preview:{ host:'127.0.0.1', port:5179, strictPort:true } })
server.printUrls()
const stop = () => { server.httpServer.close(); process.exit() }
process.once('SIGINT', stop)
process.once('SIGTERM', stop)
