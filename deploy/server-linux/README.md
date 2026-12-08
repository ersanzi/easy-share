# EasyShare 企业单机部署与恢复

本目录提供 Linux 单机方案：PostgreSQL、Redis、RustFS、RuoYi 控制面由 Compose 管理，知识服务以 `easyshare` 非 root 用户运行。三个客户端入口使用企业 HTTPS 域名；数据库、Redis、RustFS 控制台、控制面和知识进程端口默认只监听本机。可接企业现有的内部 TLS 代理，脚本不购买域名、不签发证书、不自动放行防火墙。

同机已经部署 RustFS 时选择 `--storage-mode external`，复用其 S3 入口和独立 EasyShare 桶。外部模式的 Compose 只管理本产品的 PG、Redis、控制面和知识服务，RustFS 由原部署管理；启停、升级和备份均不操作共享存储容器。

2026-11-26：本文档及脚本仅完成纯本地替身回归，**没有执行真实部署、备份、恢复或生产连通性验证**。上线验收使用 [DEPLOY-CHECKLIST.md](DEPLOY-CHECKLIST.md)。

## 命令契约

全部命令入口是 `python3 deploy/server-linux/ops.py --root /opt/easyshare <命令>`。全局 `--root` 放在子命令前。失败返回非零；JSON/Prometheus 是可调用的状态出口。服务操作需要宿主运维权限；只读校验不需要外部服务授权。

| 命令 | 作用 |
| --- | --- |
| `init --public-url ... --knowledge-url ... --s3-url ...` | 仅新装生成配置，密码从环境变量读取或随机生成；已有配置只校验 |
| `install` / `deploy.sh` | 安装基础设施、独立知识版本目录、非 root systemd 单元；不建立知识本地账号 |
| `check-config` | 明确列出旧配置缺项、弱凭据、SSO 和持久目录差异，不静默补写 |
| `sql-manifest --repo ... --output ...` | 动态收集 SQL、解析依赖、生成 SHA-256 清单；不连接数据库 |
| `quiesce` | 停止旧控制面、知识和 RustFS 写入口，落盘停写时间，进入升级维护窗口 |
| `publish --incoming ... --sha256 ... --confirm-clients-upgraded` | 校验包、迁移、核对运行版本和业务就绪；由 ship 调用 |
| `resume --confirm-clients-upgraded` | 启动整套服务并验证；不允许越过未成功发布/未完成恢复状态 |
| `update-knowledge --revision <完整提交>` | 从本地已取得的 Git 提交建立独立代码和 venv，失败切回旧版；不 reset 共享仓库 |
| `health --format json\|prometheus` | 容器健康、运行 JAR 身份、真实业务接口、数据库 schema、知识进程版本 |
| `monitor --format json\|prometheus --max-backup-age 86400` | 健康 + 最近备份成功/失败/超期 + 维护状态；未做过备份也报未满足 |
| `backup --destination /backups/新目录` | 停写一致性备份，成功解冻后原子发布清单和目录 |
| `verify-backup --source /backups/目录` | 完整文件集合、大小、SHA-256、归档路径/链接校验 |
| `copy-backup --source ... --ssh-target user@backup-host --remote-dir /backups/新目录` | SSH/SCP 异机运输、远端逐文件复算、原子改名 |
| `target --project easyshare` | 显示 `主机名:绝对目录:Compose项目名`，供人工确认恢复目标 |
| `restore --source ... --confirm-target '主机名:/opt/easyshare:easyshare'` | 仅空目标恢复，默认保持停机；没有覆盖已有数据的快捷开关 |
| `thaw` | 读取中断备份留下的维护日志，仅恢复原先运行的服务 |

命令内部使用统一排他锁 `operations/operation.lock`。部署、备份、恢复不能并行；发现残留维护日志先处置。`quiesce` 是有意保持的升级停写，不属于 `thaw` 的恢复范围。

## 新装

前置：Linux、Python 3.12+（含 venv/pip）、Docker Engine + Compose v2、Git、OpenSSH；准备同机 TLS 代理、三个可达域名及客户端信任的 CA。建议使用当前发行版，不再为已停止支持的旧系统强行钉兼容包。

目录约定：

```text
/opt/easyshare/
  repo/                         本产品仓库
  compose.yaml                  经审核的基础设施配置
  control-plane/                0600 env、JAR、SQL、发布元数据
  releases/<commit>/knowledge/  每版本独立代码与 venv
  current-knowledge -> releases/<commit>/knowledge
  state/knowledge/              索引、SQLite、会议、运行配置、模型缓存
  operations/                   排他锁、维护日志、备份监控状态
```

先在该目录准备产品仓库。下面仅示例命令；应在已经批准的维护窗口执行。

```bash
sudo bash /opt/easyshare/repo/deploy/server-linux/deploy.sh \
  --root /opt/easyshare \
  --public-url https://drive.example.com \
  --knowledge-url https://knowledge.example.com \
  --s3-url https://objects.example.com
```

`POSTGRES_PASSWORD`、`REDIS_PASSWORD`、`RUSTFS_ACCESS_KEY`、`RUSTFS_SECRET_KEY`、`CONTROL_PLANE_SERVICE_SECRET`、`INITIAL_ADMIN_PASSWORD` 可通过环境注入；未提供时生成高强度随机值。使用 sudo 时只显式保留这些需要注入的变量，避免误把开发机环境带到生产。密钥保存在 `control-plane/rustfs.env`，不打印到输出。`knowledge.env` 单独由 systemd 读取；它不依赖源码树的 `.env`。

复用已有 RustFS 的新装参数追加如下；`RUSTFS_ACCESS_KEY` 和 `RUSTFS_SECRET_KEY` 必须由已有服务创建并通过环境注入，不能使用随机生成的服务器根密钥。该账号只访问 `RUSTFS_BUCKET` 指定的桶，包含该桶的策略管理权限，以便备份时冻结本产品写入。`RUSTFS_CAPACITY_SOURCE` 指向对象实际落盘目录，控制面仅只读挂载它来探测容量。

```bash
--storage-mode external \
--internal-s3-url http://192.168.1.209:19000 \
--storage-capacity-source /home/rustfs2/data
```

公网 `--s3-url` 继续使用客户端签名域名；代理转发到已有 S3 端口并保持 Host、路径及查询串。已有安装切换须同步两份 env、外部 Compose 与代理，并先核验桶权限和实际读写；只改 URL 会遗留 RustFS 启动和数据卷依赖。

新库首次迁移后，按 `user_name=admin` 设置控制面随机初始密码，停用并随机化上游示例账号。初始化失败会保留待完成标记，后续不得绕过初始密码轮换。员工只使用组织在控制面配置的账号，知识服务设置 `AUTH_ENABLED=true`、`LOCAL_LAB_ENABLED=false`、`CONTROL_PLANE_URL=本机控制面地址`，不创建第二套本地账号。

按照 [tls-proxy.conf.example](tls-proxy.conf.example) 审核域名、证书路径、端口后安装到企业代理。S3 域名必须与 `RUSTFS_ENDPOINT` 完全一致；代理保留 Host、路径和查询串。生产知识入口屏蔽本地账号、实验和调试路由。RustFS 管理台默认仅本机 9001，可用管理员 SSH 隧道。代理在其他主机时，通过受限隧道或显式受防火墙保护的映射接入，不要直接把管理端口改为公网监听。

开发机准备好 `platform/` 后投递：

```powershell
powershell -ExecutionPolicy Bypass -File scripts/ship-control-plane.ps1 `
  -SshTarget ops@server -ServerDir /opt/easyshare -SkipMarketSeed
```

脚本会本地构建 JAR；已构建时可用 `-SkipBuild`。商城发布是独立可选动作，若启用，必须明确提供 HTTPS `-MarketUrl` 和环境注入的管理凭据。运行账号需要远端 Docker 和服务运维权限。

完成 TLS、控制面和客户端配置后执行 `ops.py resume`，再执行 `health`。安装阶段返回 `provisioned=true, ready=false`，不能当作全部部署就绪。员工指引在 `control-plane/USER-GUIDE.txt`，只包含正式域名和组织账号说明。

## 升级与 SQL 规则

- **生产上传协议变更禁止混跑。** 先关闭旧控制面、知识和对象写入口，由操作者核对所有旧实例实际配置及已签发 PUT/分片 URL，确认仍可能有效签名的**最大 TTL 上界**并等待排空（可能超过 900 秒），再同批升级控制面和全部桌面客户端。凭据轮换可以使旧签名提前失效，但本工具仍要求完整的已确认 TTL 窗口（最低 900 秒）；不以未经验证的“已换密钥”开关缩短它。
- 执行 `quiesce --confirm-old-presign-max-ttl-seconds N`，显式保证 N 覆盖全部旧签名最大 TTL（N 至少 900），记录到 `write-hold.json`。不能从新版本的 TTL 限制推断旧实例；无法核实上界就保持停写，不发布。等待满 N 秒且服务未被重新启动，`ship -ConfirmClientsUpgraded` 才放行；发布失败保留停写。先前曾重启写服务的窗口不能复用；重新执行 `quiesce` 会保留旧记录并按重新确认的最大 TTL 从头计时；旧日志没有 TTL 确认字段时发布和 resume 均拒绝。不要删日志试图绕过门禁。
- `publish` 验证数据库和新包后可恢复新控制面与对象服务；知识服务由 `resume` 恢复。此前必须已经完成旧客户端停用与配套版本升级。
- `easyshare-upload-publication.sql` 动态发现后紧接 `easyshare-upload-session.sql`；迁移新建的 `es_file.content_path` 与会话 staging/sealed 字段必须校验成功。此后原对象、暂存内容、历史版本都属于备份范围。
- 清单每次从 `deploy/ruoyi-db/easyshare-*.sql` 重新读取，保留历史依赖顺序并加入新文件；新文件可写 `-- depends-on: easyshare-xxx.sql`。新建表/ALTER/REFERENCES/INSERT/UPDATE 的表依赖可自动排序；复杂函数、跨列或数据语义依赖必须显式注明。
- 四份上游基础 SQL 和所有业务 SQL 在传输前、远端迁移前都验证存在且 SHA-256 相符。目录中有清单未收录的 SQL 也拒绝。连接库名/public schema 不符、部分基础表、迁移出错、迁移后表/新增列缺失全部失败，不再有 `|| echo skip`。
- SQL 不假装跨文件原子回滚。部分完成时报告首个失败文件，暂停发布，检查实际数据库再按幂等脚本修复或用备份恢复；不要简单换回旧 JAR 冒充数据库回滚。
- 发布强制新建控制面容器，核对实际挂载 JAR SHA-256 与该容器创建时的版本标签。业务探活要求 `/auth/code` 返回成功且验证码设置符合客户端协议、`/easyshare/plugins` 真正完成数据库查询；404、302、HTML 或 HTTP 200 内业务错误都失败。当前固定上游已移除 `/auth/tenant/list`，不再探测它。

升级示例：

```bash
# 仅当实际核实全部旧签名最大 TTL 不超过一小时，才使用此示例值；否则填写更大的上界。
python3 /opt/easyshare/repo/deploy/server-linux/ops.py --root /opt/easyshare quiesce --confirm-old-presign-max-ttl-seconds 3600
# 等到命令返回的 release_after，再同批升级；不要自动拉起旧服务。
```

```powershell
powershell -ExecutionPolicy Bypass -File scripts/ship-control-plane.ps1 `
  -SshTarget ops@server -SkipMarketSeed -ConfirmClientsUpgraded
```

```bash
python3 /opt/easyshare/repo/deploy/server-linux/ops.py --root /opt/easyshare resume --confirm-clients-upgraded
```

旧部署配置升级必须先停服务并记录旧值。`check-config` 会列出缺项，不生成替代旧密码。PG/Redis 旧弱密码应先通过其管理接口轮换，再更新 env；PG 的 `POSTGRES_PASSWORD` 只作用于空数据目录，改 env 不会修改现有角色密码。RustFS 签名凭据要与新控制面/知识服务同步，既有签名必须等待过期或确实失效。

把原 `repo/knowledge/data`（包括 SQLite WAL/SHM、会议文件、索引、运行配置）在停机后完整迁往 `state/knowledge`；逐项更新 `STATE_PATHS` 对应的 env 字段。脚本拒绝遗留的源码 `.env`、外部 Milvus 和监听目录持久状态，必须先制定单独备份/一致性方案，不会宣称这些未纳管资源已被备份。现有的 Compose、驱动配置和 systemd 文件不同会要求人工审核；只有显式 `--refresh-templates` 才应用新模板，并保留 `.before-*` 文件。`COMPOSE_PROJECT_NAME` 必须沿用实际旧项目名，不能靠换名称新建空卷掩盖原数据。

知识代码更新从已获取的完整提交建立独立目录和 venv；不 fetch、不覆盖未提交改动。失败切回旧代码和旧依赖，持久数据从不回退。若版本会改变持久状态格式，需先验证旧版兼容性或用恢复方案，不能只依赖代码回切。

## 一致性备份

```bash
python3 /opt/easyshare/repo/deploy/server-linux/ops.py --root /opt/easyshare \
  backup --destination /backups/easyshare/2026-11-25T020000
python3 /opt/easyshare/repo/deploy/server-linux/ops.py \
  verify-backup --source /backups/easyshare/2026-11-25T020000
```

备份前整套业务健康必须满足。先记录原服务状态，再停止知识、控制面、RustFS、Redis，PG 导出 `pg_dump -Fc` 与全局角色后干净关闭，归档完整 PG/Redis/RustFS 原始数据卷。这样 PostgreSQL 元数据与对象/版本处于同一停写窗口；不依赖只复制“当前可见 S3 文件”的方案。外部数据库维护、绕过控制面的写入和其他宿主进程也必须纳入维护纪律。

外部存储模式采用格式 2 备份：停止本产品写入服务，持久保存原桶策略，并临时对 EasyShare 桶拒绝对象写入、删除和标签变更；共享 RustFS 和其他桶保持运行。`objects.tar` 保存全部对象键、正文、大小、SHA256、内容头和标签，包含不可变内容、历史、回收站及知识原件；完成后逐项回验并恢复原桶策略。此逻辑备份要求专用桶从未启用 S3 版本化且没有未完成分片上传，不能省略 S3 内部版本或未完成分片来假装完整备份。格式 1 受管整卷备份继续可校验和恢复。

策略或进程中断留下 `operations/external-storage-freeze.json` 时，先检查故障，再执行 `thaw`；共享桶策略发生其他管理员修改时工具保留现场，拒绝覆写。外部备份恢复必须显式提供另一个空桶的 `--storage-endpoint`、`--storage-bucket`、`--storage-capacity-source` 及环境注入的 `RESTORE_RUSTFS_ACCESS_KEY`、`RESTORE_RUSTFS_SECRET_KEY`。禁止恢复到正在使用的源桶；恢复后服务保持停止，审核客户端入口和权限后单独 resume。

备份包含：

- `postgres.tar` + `postgres.dump` + `postgres-globals.sql`：原始卷、逻辑库和角色。
- `rustfs.tar`：整卷，包括对象内部格式、暂存、已封存内容、历史/删除标记、版本和内部元数据。
- `redis.tar`：持久会话与缓存状态。
- `knowledge.tar`：全部纳管索引、SQLite 和 WAL、会议原文件、运行设置、模型缓存。
- `knowledge-code.tar` + `knowledge-requirements.txt`：实际运行代码与已安装依赖版本快照，重建 venv 时使用快照。
- `configuration.tar`：Compose、完整控制面目录（含 JAR、SQL、发布身份和密钥）、部署工具副本。
- `manifest.json`：组件集合、大小、SHA-256、镜像内容 ID、源主机、提交和时间。

先写同一父目录下的 `.partial-*`，校验全部内容、恢复原服务并重新验证健康后，才 fsync 清单并原子改名为最终目录。中途失败没有可用的发布清单。失败不会自动删掉现场；禁止把 `.partial` 改名当有效备份。备份所在存储的剩余空间要覆盖整个数据集，目的地必须位于整个安装根目录之外，防止递归归档。

普通异常/SIGTERM/SIGINT 会解冻原来运行的服务；原本停止的服务不擅自启动。解冻某个服务失败仍继续尝试其他服务，并保留 `maintenance.json`。断电/SIGKILL 无法保证 finally 执行，恢复供电后检查日志，执行 `thaw`，再 `health`。备份失败永远返回非零且更新 `operations/backup.json`。

归档包含所有凭据和用户内容：使用权限受控、加密的备份存储。清单 SHA-256 用于损坏检测，不是抵抗恶意篡改的签名；传输源、清单和 SSH 主机密钥必须可信。

## 异机复制与恢复

```bash
python3 /opt/easyshare/repo/deploy/server-linux/ops.py copy-backup \
  --source /backups/easyshare/2026-11-25T020000 \
  --ssh-target backup@recovery-host --remote-dir /backups/easyshare/2026-11-25T020000
```

远端需要 Python 3.12+。SCP 任一步失败即退出，远端只有 `.partial-*`；远端独立检查集合、大小和 hash 后才发布目录。不会复制服务器的运维锁。不要在同一个正在运行的备份目录内修改文件。

恢复机须使用与备份一致的 CPU 架构及兼容的 Python 3.12，预先装好 Docker/Compose、Python venv 和 TLS 代理；把清单记录的镜像 **精确内容 ID** 通过可信镜像仓库或 `docker image save`/`docker image load` 带过去。仅拉同名可变 tag 不算满足；恢复前逐个 `docker image inspect <清单ID>`。备份中的 `ARCHIVE_IMAGE` 也须提前准备。Python 依赖需可从批准的包镜像获取；下载失败会保持停机，不能跳过安装假装恢复成功。

```bash
python3 /path/to/ops.py --root /opt/easyshare target --project easyshare
# 人工核对机器、目录和项目名，再填写上一条显示的身份；不要自动代入。
python3 /path/to/ops.py --root /opt/easyshare restore \
  --source /backups/easyshare/2026-11-25T020000 \
  --confirm-target 'recovery-host:/opt/easyshare:easyshare'
```

默认拒绝已有同项目容器、任何同前缀卷、目标配置/状态/发布目录及无关数据。目标最多预先放 `repo/` 与 `operations/`；没有 `--force` 或自动清库。验证全部归档后才写目标，自动为目标根目录重定位知识状态路径，保持原凭据，生成 `image-lock.yaml` 固定运行镜像 ID。归档禁止绝对路径、`..`、符号/硬链接和设备文件；外置 PG tablespace 等布局需要专门方案，不能静默漏掉。

恢复成功仍保持停机，核对域名、证书、客户端批次、组织访问权限后 `resume`。验证包含 JAR、schema、对象服务、知识进程的真实版本和业务响应。中途失败保留 `restore-incomplete.json` 和停止的目标；禁止在半套恢复上启动服务。保留现场，选择另一个空目标或经人工审计后清理本次目标，不会自动销毁数据。恢复原始 PG/RustFS 卷只适用于相同引擎镜像；跨大版本升级另用逻辑导出和引擎迁移程序，不在本工具中隐式进行。

## 可调用监控

```bash
python3 /opt/easyshare/repo/deploy/server-linux/ops.py --root /opt/easyshare health --format json
python3 /opt/easyshare/repo/deploy/server-linux/ops.py --root /opt/easyshare monitor --format prometheus --max-backup-age 86400
```

指标：`easyshare_ready`、`easyshare_backup_ok`、`easyshare_backup_last_success_timestamp_seconds`、`easyshare_maintenance`。备份失败或超期为 0、命令非零，适配计划任务/监控 exec；可由现有 node_exporter textfile collector 的运维包装原子落文件。脚本没有额外开放管理 HTTP 端口。告警必须同时监测时间戳，避免监控进程本身停摆留下旧绿灯。

## 本地与 CI 回归

```text
python -B -m unittest discover -s scripts/diag -p "test_deployment*.py" -v
```

测试调用真实业务编排和 PowerShell 脚本，但 Docker/HTTP/SSH/SCP/systemd/pip 全部是本地替身。临时数据只放 `scripts/diag/.deployment-*` 并清理；不会运行真实备份、部署或数据库迁移。

独立 `.github/workflows/backend-regression.yml` 在每日计划、dev/master push/PR 和手动触发时运行 Go 后端、Java 模块和部署契约。Java 从公开 `dromara/RuoYi-Vue-Plus` 获取固定提交 `79bd1db16fe52595099dfe34da53dc026a620843`，由 `prepare-platform.py` 在干净 checkout 中加入本仓 `platform-drive` 与 PG 驱动；不依赖开发机被 gitignore 的配置。拉取、Maven、报告缺失或全部跳过均失败。Java 不可用不会让任务显示为“测试通过”。本次没有执行真实 Go/Java 回归或触发 GitHub Actions，须以实际 workflow 运行证据为准。


## 桌面构建 / 发布地址门禁

Windows/macOS 的 tag 与手动发布 workflow 都必须配置仓库变量 `vars.PLATFORM_URL`，例如 `https://drive.example.com`。构建和在线更新发布任务共用 `scripts/check-platform-url.mjs`：只接受 HTTPS 纯 origin（可带端口和一个根斜线，会规范化），拒绝凭据、路径、query、fragment、localhost、loopback 和空配置；没有公网 HTTP 回退。变量仅经 workflow env 进入 Node，校验后才写入 GITHUB_ENV 和 ldflags，不把仓库变量展开到 shell 源码。

本地开发不传地址仍使用源码默认 `http://localhost:8090`。Windows 可传 `-PlatformUrl https://drive.example.com`，macOS 可设 `EASYSHARE_PLATFORM_URL=https://drive.example.com`（Windows 也接受此环境变量）。显式 HTTP 仅允许 localhost、127/8、::1 等 loopback；公司内网 IP 的 HTTP 同样拒绝，不需要也没有批准开关。CI 环境自动使用严格模式。运行时 `internal/config` 未变更，已部署客户端的配置行为保持原样。

手工发布 `scripts/publish-release.mjs` 也使用相同严格门禁，在读取安装包和登录前拒绝不安全目标。`EASYSHARE_RELEASE_URL` / `PLATFORM_URL` / `--platform-url` 均受约束；没有生产 HTTP 例外。测试通过依赖注入的 `allowLoopbackForTests` helper 访问本机 fixture，该 helper 只接受 loopback，CLI/环境变量不开放测试豁免。

定向本地回归（不构建安装包、不发布、不触发 CI）：

~~~text
node scripts/diag/check-release-pipeline.mjs
node --test scripts/diag/release-version.test.mjs scripts/diag/publish-release.test.mjs scripts/diag/platform-url.test.mjs
python -B -m unittest discover -s scripts/diag -p "test_deployment*.py" -v
~~~

知识服务发布、恢复启动及监控的业务就绪检查使用 `GET /ready`，必须 HTTP 200 且 `status: "ready"`；`not_ready`、503、404 和跳转都失败。`checks` 的内部键只供诊断，不绑定到部署契约。`/health` 保留为存活诊断，不作为业务就绪证据。真实部署、恢复、线上 TLS 连通性、Go/Java 和 GitHub workflow 仍需另行取得执行证据。
