// 跨栈架构边界与防回归守卫（Enforceable Architecture / Ratchet）。
//
// 目的：把架构治理已经确立的模块边界与规范化约束转化为机器可执行检查，
// 防止未来开发重新引入跨层访问、重复工具函数或平行协议客户端。
//
// 棘轮原则（Ratchet）：
//   - 允许清单仅登记存量待迁项；任何新增违规立即变红。
//   - 每完成一批重构迁移，必须同步缩小允许清单（直至 []）；如果允许清单中出现
//     “已清理但未从清单删掉”的过期项，同样报错，迫使清单持续收紧。
//
// 用法：
//   node scripts/diag/check-arch-boundaries.mjs
//   node scripts/diag/check-arch-boundaries.mjs --self-test
import fs from 'node:fs';
import path from 'node:path';

const repoRoot = process.cwd();

function listFiles(dir, predicate) {
  if (!fs.existsSync(dir)) return [];
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (['node_modules', '__tests__', 'dist', '.git', '.venv', 'target', 'build', 'platform'].includes(entry.name)) continue;
      out.push(...listFiles(full, predicate));
    } else if (predicate(full)) {
      out.push(full);
    }
  }
  return out;
}

const relPath = (abs) => path.relative(repoRoot, abs).replace(/\\/g, '/');

// 存量待治理棘轮清单：随治理任务 T-03 ~ T-13 逐项清零，禁止新增条目。
const RATCHET_ALLOWLIST = {
  // 已清零（T-09）：Service 禁止反向依赖任何 *Controller
  javaServiceImportsController: [],
  // T-11 / T-13 完成后清零
  javaControllerImportsMapper: [
    'platform-drive/src/main/java/org/dromara/easyshare/drive/DriveController.java',
    'platform-drive/src/main/java/org/dromara/easyshare/drive/SpaceController.java',
    'platform-drive/src/main/java/org/dromara/easyshare/drive/UserProfileController.java',
  ],
  // 已清零（T-09）：Controller 禁止抛裸 IllegalArgumentException，统一抛 ServiceException
  javaControllerThrowsRawIAE: [],
  // 已清零：前端组件禁止直接 import wailsjs/go/*，必须经由 services/core.ts
  frontendComponentImportsWailsGo: [],
  // 已清零（T-04）：前端组件/composable 统一走 services/runtime.ts，不直连 wailsjs/runtime
  frontendDirectWailsRuntime: [],
  // 已清零（T-03）：字节/日期格式化与文件类型分类统一收口到 frontend/src/utils/format.ts 与 fileMeta.ts
  frontendDuplicateByteFormatter: [],
  frontendDuplicateDateFormatter: [],
  frontendDuplicateFileMeta: [],
  // 已清零（T-06）：RuoYi 控制面协议层统一收口到 internal/ruoyi
  goDuplicateRuoyiEnvelope: [],
  goDuplicatePCClientID: [],
  // 已清零（T-14）：Python 控制面 HTTP、SQLite、OpenAI 客户端工厂与 422 常量全部收口
  pythonDuplicateUrllibRuoyi: [],
  pythonDeprecated422: [],
  pythonDuplicateSqliteConnect: [],
  pythonDuplicateOpenAIClient: [],
  // 含中文的 .ps1 必须带 UTF-8 BOM（AGENTS 关键坑：PS 5.1 按 GBK 读无 BOM 脚本）
  ps1MissingUtf8Bom: [
    'skills/minutes-from-transcript/scripts/install.ps1',
  ],
};

export function evaluateRatchet(ruleName, detectedFiles, allowlist) {
  const failures = [];
  const allowed = new Set(allowlist);
  const detected = new Set(detectedFiles);

  for (const file of detectedFiles) {
    if (!allowed.has(file)) {
      failures.push(`[${ruleName}] 新增架构边界违规：${file}`);
    }
  }
  for (const file of allowlist) {
    if (!detected.has(file)) {
      failures.push(`[${ruleName}] 允许清单中存在已修复的陈旧条目，请同步移除以收紧棘轮：${file}`);
    }
  }
  return failures;
}

function stripJavaComments(src) {
  return src.replace(/\/\*[\s\S]*?\*\//g, '').replace(/\/\/.*$/gm, '');
}

function scanRepo() {
  const javaServiceRoot = path.join(repoRoot, 'platform-drive/src/main/java/org/dromara/easyshare/drive/service');
  const javaRoot = path.join(repoRoot, 'platform-drive/src/main/java/org/dromara/easyshare/drive');
  const frontendSrc = path.join(repoRoot, 'frontend/src');
  const goInternal = path.join(repoRoot, 'internal');
  const pyApp = path.join(repoRoot, 'knowledge/app');

  const javaServiceImportsController = listFiles(javaServiceRoot, (f) => f.endsWith('.java'))
    .filter((f) => /\b[A-Z][A-Za-z0-9_]*Controller\b/.test(stripJavaComments(fs.readFileSync(f, 'utf8'))))
    .map(relPath)
    .sort();

  const javaControllers = fs.existsSync(javaRoot)
    ? fs.readdirSync(javaRoot)
        .filter((name) => name.endsWith('Controller.java'))
        .map((name) => path.join(javaRoot, name))
    : [];

  const javaControllerImportsMapper = javaControllers
    .filter((f) => /\borg\.dromara\.easyshare\.drive\.mapper\./.test(stripJavaComments(fs.readFileSync(f, 'utf8'))))
    .map(relPath)
    .sort();

  const javaControllerThrowsRawIAE = javaControllers
    .filter((f) => /throw\s+new\s+IllegalArgumentException\b/.test(stripJavaComments(fs.readFileSync(f, 'utf8'))))
    .map(relPath)
    .sort();

  const vueFiles = listFiles(frontendSrc, (f) => f.endsWith('.vue'));
  const frontendTsAndVue = listFiles(frontendSrc, (f) => (f.endsWith('.vue') || f.endsWith('.ts')) && !f.endsWith('.test.ts'));

  const frontendComponentImportsWailsGo = vueFiles
    .filter((f) => /wailsjs\/go\//.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const frontendDirectWailsRuntime = frontendTsAndVue
    .filter((f) => !relPath(f).startsWith('frontend/src/services/'))
    .filter((f) => /wailsjs\/runtime\/runtime/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const frontendDuplicateByteFormatter = vueFiles
    .filter((f) => /\b(?:const|function)\s+(?:formatBytes|formatSize)\b/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const frontendDuplicateDateFormatter = vueFiles
    .filter((f) => /\b(?:const|function)\s+(?:formatDate|formatDateTime)\b/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const frontendDuplicateFileMeta = vueFiles
    .filter((f) => /\b(?:const|function)\s+(?:fileKind|fileTypeLabel)\b/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const goDuplicateRuoyiEnvelope = listFiles(goInternal, (f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .filter((f) => !relPath(f).startsWith('internal/ruoyi/'))
    .filter((f) => /\btype\s+(?:ruoyiResp|ruoyiEnvelope)\s+struct\b/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const goDuplicatePCClientID = listFiles(goInternal, (f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .filter((f) => !relPath(f).startsWith('internal/ruoyi/'))
    .filter((f) => /\bpcClientID\b|e5cd7e4891bf95d1d19206ce24a7b32e/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const pyAppFiles = listFiles(pyApp, (f) => f.endsWith('.py'));
  const pythonDuplicateUrllibRuoyi = pyAppFiles
    .filter((f) => relPath(f) !== 'knowledge/app/auth/ruoyi_http.py')
    .filter((f) => /\burllib\.request\.urlopen\b/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const pythonDeprecated422 = pyAppFiles
    .filter((f) => /\bHTTP_422_UNPROCESSABLE_ENTITY\b/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const pythonDuplicateSqliteConnect = pyAppFiles
    .filter((f) => relPath(f) !== 'knowledge/app/db.py')
    .filter((f) => /\bsqlite3\.connect\s*\(/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const pythonDuplicateOpenAIClient = pyAppFiles
    .filter((f) => relPath(f) !== 'knowledge/app/openai_client.py')
    .filter((f) => /\bOpenAI\s*\(/.test(fs.readFileSync(f, 'utf8')))
    .map(relPath)
    .sort();

  const ps1MissingUtf8Bom = listFiles(repoRoot, (f) => f.endsWith('.ps1') && !relPath(f).startsWith('platform/'))
    .filter((f) => {
      const buf = fs.readFileSync(f);
      const hasBom = buf.length >= 3 && buf[0] === 0xef && buf[1] === 0xbb && buf[2] === 0xbf;
      if (hasBom) return false;
      for (let i = 0; i < buf.length; i++) {
        if (buf[i] > 127) return true;
      }
      return false;
    })
    .map(relPath)
    .sort();

  return {
    javaServiceImportsController,
    javaControllerImportsMapper,
    javaControllerThrowsRawIAE,
    frontendComponentImportsWailsGo,
    frontendDirectWailsRuntime,
    frontendDuplicateByteFormatter,
    frontendDuplicateDateFormatter,
    frontendDuplicateFileMeta,
    goDuplicateRuoyiEnvelope,
    goDuplicatePCClientID,
    pythonDuplicateUrllibRuoyi,
    pythonDeprecated422,
    pythonDuplicateSqliteConnect,
    pythonDuplicateOpenAIClient,
    ps1MissingUtf8Bom,
  };
}

function runSelfTest() {
  const cases = [
    {
      name: '新增不在允许清单中的违规必须报错',
      expectFail: true,
      run: () => evaluateRatchet('demo', ['a.ts', 'b.ts'], ['a.ts']),
    },
    {
      name: '已修复但未从允许清单删除的条目必须报错以收紧棘轮',
      expectFail: true,
      run: () => evaluateRatchet('demo', [], ['a.ts']),
    },
    {
      name: '与允许清单精确一致必须通过',
      expectFail: false,
      run: () => evaluateRatchet('demo', ['a.ts'], ['a.ts']),
    },
  ];
  let bad = 0;
  for (const c of cases) {
    const failures = c.run();
    const ok = c.expectFail ? failures.length > 0 : failures.length === 0;
    console.log(`${ok ? '✓' : '✗'} ${c.name}（实得失败 ${failures.length}）`);
    if (!ok) bad++;
  }
  if (bad > 0) process.exit(1);
  console.log('\n自检通过：架构边界棘轮守卫全部断言有效');
}

function runCheck() {
  const findings = scanRepo();
  const failures = [];
  for (const [rule, allowlist] of Object.entries(RATCHET_ALLOWLIST)) {
    failures.push(...evaluateRatchet(rule, findings[rule] || [], allowlist));
  }
  const ruleCount = Object.keys(RATCHET_ALLOWLIST).length;
  const remainingDebt = Object.values(RATCHET_ALLOWLIST).reduce((sum, list) => sum + list.length, 0);
  console.log(`架构边界守卫：${ruleCount} 条规则，存量待清零棘轮项 ${remainingDebt} 个，违规 ${failures.length} 条`);
  if (failures.length > 0) {
    for (const f of failures) console.error(`  - ${f}`);
    process.exit(1);
  }
  console.log('全部架构边界规则通过');
}

if (process.argv.includes('--self-test')) {
  runSelfTest();
} else {
  runCheck();
}
