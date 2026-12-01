// 控制面配置与迁移清单一致性守卫（Single Source of Truth）。
//
// 防止两类已经真实发生过漂移的事故：
//   1. SQL 迁移清单漂移：deploy/ruoyi-db/migrations.txt 是唯一顺序清单，
//      目录内所有 easyshare-*.sql 都必须登记其中且无重复/悬空项；
//      scripts/ship-control-plane.ps1 必须读取 migrations.txt，禁止硬编码 SQL 数组。
//   2. 匿名路由白名单漂移：RuoYi 路由级 SaRouter checkLogin 不认 @SaIgnore，
//      platform-drive 控制器上所有 @SaIgnore 端点都必须登记在
//      deploy/ruoyi-db/easyshare-drive.yml 的 security.excludes 中。
//
// 用法：
//   node scripts/diag/check-control-plane-config.mjs
//   node scripts/diag/check-control-plane-config.mjs --self-test
import fs from 'node:fs';
import path from 'node:path';

const repoRoot = process.cwd();

export function parseMigrationManifest(text) {
  const entries = [];
  const duplicates = [];
  const seen = new Set();
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line || line.startsWith('#')) continue;
    if (seen.has(line)) duplicates.push(line);
    seen.add(line);
    entries.push(line);
  }
  return { entries, duplicates };
}

export function checkMigrationManifest({ manifestText, actualSqlFiles, shipScriptText }) {
  const failures = [];
  const { entries, duplicates } = parseMigrationManifest(manifestText);
  for (const dup of duplicates) {
    failures.push(`migrations.txt 存在重复登记：${dup}`);
  }
  const actualSet = new Set(actualSqlFiles);
  const manifestSet = new Set(entries);
  for (const file of entries) {
    if (!actualSet.has(file)) {
      failures.push(`migrations.txt 登记的文件不存在：deploy/ruoyi-db/${file}`);
    }
  }
  for (const file of actualSqlFiles) {
    if (!manifestSet.has(file)) {
      failures.push(`deploy/ruoyi-db/${file} 未登记到 deploy/ruoyi-db/migrations.txt`);
    }
  }
  if (!shipScriptText.includes('migrations.txt')) {
    failures.push('scripts/ship-control-plane.ps1 未读取 deploy/ruoyi-db/migrations.txt');
  }
  if (/\$easyshareSql\s*=\s*@\s*\(\s*"easyshare-/.test(shipScriptText)) {
    failures.push('scripts/ship-control-plane.ps1 仍在硬编码 $easyshareSql 数组，请统一读取 migrations.txt');
  }
  return failures;
}

export function parseSecurityExcludes(ymlText) {
  const excludes = [];
  let inSecurity = false;
  let inExcludes = false;
  for (const raw of ymlText.split(/\r?\n/)) {
    const line = raw.replace(/#.*$/, '');
    if (/^security:\s*$/.test(line)) {
      inSecurity = true;
      inExcludes = false;
      continue;
    }
    if (inSecurity && /^\S/.test(line) && line.trim()) {
      inSecurity = false;
      inExcludes = false;
    }
    if (inSecurity && /^\s+excludes:\s*$/.test(line)) {
      inExcludes = true;
      continue;
    }
    if (inExcludes) {
      const m = line.match(/^\s+-\s+(.+?)\s*$/);
      if (m) {
        excludes.push(m[1].replace(/^['"]|['"]$/g, ''));
      } else if (line.trim() && !/^\s+-/.test(line)) {
        inExcludes = false;
      }
    }
  }
  return excludes;
}

function joinPath(base, sub) {
  const a = (base || '').replace(/\/+$/, '');
  const b = (sub || '').replace(/^\/+/, '');
  const combined = b ? `${a}/${b}` : a || '/';
  return combined.startsWith('/') ? combined : `/${combined}`;
}

function normalizePathPattern(route) {
  return route.replace(/\{[^}]+\}/g, '*');
}

export function extractSaIgnoreRoutes(javaSource, fileLabel = '') {
  const classMatch = javaSource.match(/@RequestMapping\(\s*(?:value\s*=\s*)?"([^"]+)"\s*\)/);
  const base = classMatch ? classMatch[1] : '';
  const lines = javaSource.split(/\r?\n/);
  const routes = [];
  for (let i = 0; i < lines.length; i++) {
    const trimmed = lines[i].trim();
    if (!/^@SaIgnore\b/.test(trimmed)) continue;
    // 在接下来的 4 行内寻找 Spring Mapping 注解
    let found = null;
    for (let j = i + 1; j < Math.min(lines.length, i + 6); j++) {
      const m = lines[j].match(/@(?:Get|Post|Put|Delete|Patch|Request)Mapping(?:\(\s*(?:(?:value|path)\s*=\s*)?"([^"]*)"\s*\)|\(\s*\))?/);
      if (m) {
        found = m[1] ?? '';
        break;
      }
    }
    if (found !== null) {
      routes.push({
        file: fileLabel,
        line: i + 1,
        pattern: normalizePathPattern(joinPath(base, found)),
      });
    }
  }
  return routes;
}

export function checkSaIgnoreExcludes({ routes, excludes }) {
  const excludeSet = new Set(excludes);
  const failures = [];
  for (const r of routes) {
    if (!excludeSet.has(r.pattern)) {
      failures.push(`${r.file}:${r.line} 标注了 @SaIgnore (${r.pattern})，但 deploy/ruoyi-db/easyshare-drive.yml 的 security.excludes 未收录`);
    }
  }
  return failures;
}

function collectJavaFiles(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...collectJavaFiles(full));
    else if (entry.name.endsWith('.java')) out.push(full);
  }
  return out;
}

function runSelfTest() {
  const cases = [
    {
      name: '遗漏 SQL 迁移文件必须报错',
      expectFail: true,
      run: () => checkMigrationManifest({
        manifestText: 'easyshare-a.sql\n',
        actualSqlFiles: ['easyshare-a.sql', 'easyshare-b.sql'],
        shipScriptText: 'Get-Content migrations.txt',
      }),
    },
    {
      name: '悬空迁移登记必须报错',
      expectFail: true,
      run: () => checkMigrationManifest({
        manifestText: 'easyshare-a.sql\neasyshare-missing.sql\n',
        actualSqlFiles: ['easyshare-a.sql'],
        shipScriptText: 'Get-Content migrations.txt',
      }),
    },
    {
      name: 'ship-control-plane.ps1 硬编码数组必须报错',
      expectFail: true,
      run: () => checkMigrationManifest({
        manifestText: 'easyshare-a.sql\n',
        actualSqlFiles: ['easyshare-a.sql'],
        shipScriptText: '$easyshareSql = @("easyshare-a.sql")\n# migrations.txt',
      }),
    },
    {
      name: '合法迁移清单必须放过',
      expectFail: false,
      run: () => checkMigrationManifest({
        manifestText: '# comment\neasyshare-a.sql\neasyshare-b.sql\n',
        actualSqlFiles: ['easyshare-a.sql', 'easyshare-b.sql'],
        shipScriptText: '$manifestPath = "deploy\\ruoyi-db\\migrations.txt"',
      }),
    },
    {
      name: '遗漏 @SaIgnore 白名单路由必须报错',
      expectFail: true,
      run: () => {
        const routes = extractSaIgnoreRoutes(`
          @RequestMapping("/easyshare/profile")
          public class FooController {
            @SaIgnore
            @GetMapping("/avatars/{userId}")
            public void avatar() {}
          }
        `, 'FooController.java');
        const excludes = parseSecurityExcludes('security:\n  excludes:\n    - /easyshare/app/latest\n');
        return checkSaIgnoreExcludes({ routes, excludes });
      },
    },
    {
      name: '已收录 @SaIgnore 路由必须放过',
      expectFail: false,
      run: () => {
        const routes = extractSaIgnoreRoutes(`
          @RequestMapping("/easyshare/profile")
          public class FooController {
            @SaIgnore
            @GetMapping("/avatars/{userId}")
            public void avatar() {}
          }
        `, 'FooController.java');
        const excludes = parseSecurityExcludes('security:\n  excludes:\n    - /easyshare/profile/avatars/*\n');
        return checkSaIgnoreExcludes({ routes, excludes });
      },
    },
  ];

  let bad = 0;
  for (const c of cases) {
    const failures = c.run();
    const ok = c.expectFail ? failures.length > 0 : failures.length === 0;
    console.log(`${ok ? '✓' : '✗'} ${c.name}（期望${c.expectFail ? '失败' : '通过'}，实得失败 ${failures.length}）`);
    if (!ok) bad++;
  }
  if (bad > 0) process.exit(1);
  console.log('\n自检通过：控制面配置守卫全部断言有效');
}

function runCheck() {
  const ruoyiDir = path.join(repoRoot, 'deploy', 'ruoyi-db');
  const manifestPath = path.join(ruoyiDir, 'migrations.txt');
  const ymlPath = path.join(ruoyiDir, 'easyshare-drive.yml');
  const shipPath = path.join(repoRoot, 'scripts', 'ship-control-plane.ps1');
  const javaRoot = path.join(repoRoot, 'platform-drive', 'src', 'main', 'java');

  const manifestText = fs.readFileSync(manifestPath, 'utf8');
  const actualSqlFiles = fs.readdirSync(ruoyiDir)
    .filter((f) => /^easyshare-.*\.sql$/i.test(f))
    .sort();
  const shipScriptText = fs.readFileSync(shipPath, 'utf8');

  const migrationFailures = checkMigrationManifest({ manifestText, actualSqlFiles, shipScriptText });

  const excludes = parseSecurityExcludes(fs.readFileSync(ymlPath, 'utf8'));
  const routes = [];
  for (const file of collectJavaFiles(javaRoot)) {
    const rel = path.relative(repoRoot, file).replace(/\\/g, '/');
    routes.push(...extractSaIgnoreRoutes(fs.readFileSync(file, 'utf8'), rel));
  }
  const routeFailures = checkSaIgnoreExcludes({ routes, excludes });

  const failures = [...migrationFailures, ...routeFailures];
  console.log(`控制面配置检查：${actualSqlFiles.length} 个业务 SQL 迁移，${routes.length} 条 @SaIgnore 匿名路由，失败 ${failures.length} 条`);
  if (failures.length > 0) {
    for (const f of failures) console.error(`  - ${f}`);
    process.exit(1);
  }
  console.log('全部控制面配置与迁移清单一致');
}

if (process.argv.includes('--self-test')) {
  runSelfTest();
} else {
  runCheck();
}
