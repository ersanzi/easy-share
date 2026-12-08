# 部门级权限 — 空间级（片 1）+ 文档级可见性数据面（片 2）

- 日期：2026-09-06（用户拍板三项之二；设计定稿见 [`../../plans/2026-09-06-dept-permission.md`](../../plans/2026-09-06-dept-permission.md)）
- 状态：**片 1、片 2 数据面已完成**（Java 39 全绿 +7 用例；go 全绿；/query 联动核验后拆片 2b，见下）。

## 1. 设计要点（详见设计定稿，此处只记落定结论）

- 授权主体泛化：es_space_member 加 `member_type`（user/dept），`user_id` 列复用存主体 ID
  （列名不动、语义复用——存量数据默认 user 型零迁移）；唯一索引重建为
  `(space_id, member_type, user_id)`。
- **生效权限 = max(个人行, 所属部门行)**，write > read：显式个人授权不会被部门只读压窄，
  收窄要么删个人行、要么删部门行，规则可预期。
- 用户部门归属：只读投影 `sys_user(user_id, dept_id, user_name, nick_name)`（同进程同库，
  只读不动上游）；v1 精确匹配本部门，不含祖先链（重评估条件已记设计文档）。
- 部门下拉：只读投影 `sys_dept`（status='0' 且 del_flag='0'）。

## 2. 实现

| 位置 | 内容 |
| --- | --- |
| `deploy/ruoyi-db/easyshare-space-member-type.sql`（新） | ALTER 加列 + 重建唯一索引 |
| `domain/EsSpaceMember` + `SysUserDept`/`SysDeptRow` + 两个只读 Mapper | 主体泛化与系统表投影 |
| `SpaceService` | `grantSharedTo(memberType,…)`（泛化，旧签名委托）、`sharedPermissionOf` 升级为生效合并、`deptIdOf`/`listDepts` |
| `SpaceController` | `shared-members` 响应升级为 `List<MemberVo{memberType,memberId,permission,name}>`（name=昵称/部门名）；`shared-grant` 加 memberType（缺省 user，旧调用不变）；新增 `GET /admin/depts` |
| `internal/account/space.go` | SharedMembers 新结构 + **部署窗口期双格式兼容**（老 jar 返回 map 自动转换）；GrantShared 加 memberType；ListDepts |
| `internal/desktopapp/app.go` + Wails 级联 + `AdminPanel.vue` | AdminSharedMembers/AdminGrantShared/AdminListDepts 新签名；授权区拆「按账号」「按部门」两块（部门下拉 + 授权/撤销；提示生效规则） |

## 3. 验证

- Java 37/37（+5：生效合并取宽/部门独立授权/无授权/类型化插入/非法类型拒绝）。
- go build/test 全绿；前端 vitest 40（AdminPanel 测试契约同步：mock 状态链）、vue-tsc 干净。
- 真机：管理页部门授权操作 + 部门成员共享盘可见性，随下轮打包冒烟。

## 4. 片 2 文档级可见性 — 数据面已落地（2026-09-06 同日完成）

- DDL `easyshare-file-visibility.sql`：es_file 加 `visible_depts`（空=全体可见，逗号分隔部门 ID）；
- 登记：`presign-put` 请求体加可选 `visibleDepts`（仅共享空间语义，登记后写入目录层）；
- 设置：`POST /easyshare/drive/file-visibility`（操作者校验：个人=owner、共享=上传者本人）；
- **裁剪点收口在唯一列举出口**：`/objects` 共享列表按 `用户部门 ∈ visible_depts ∨ 上传者本人`
  过滤——网盘页/此电脑挂载盘/全局快搜文件路全部经此出口，自动生效；
- Go：`SetFileVisibility` 客户端 + `SetFileVisibility` 绑定（UI 入口待共享文件浏览片）；
- 测试 +2：操作者归属校验、过滤语义（部门命中/不中/上传者恒可见）。

## 5. /query 检索联动（片 2b，同日完成）

核验结论（先行核验，修正了"JWT 带 deptId"的原假设）：`/query` 的鉴权是**知识服务
本地 auth（2a auth.db）**，`request.state.user` 原本只含 username/role。联动按
三步全栈落地：

1. **auth 用户表加 dept 列**（SQLite 存量库自动补列）：`create_user(dept=)`/
   `set_user_dept`/`verify`/`get_user`/`resolve_token`/`list_users` 全链路携带；
   登录响应、`/auth/me`、用户列表均下发 dept（部门 ID 字符串，与 es_file
   visible_depts 同一表示）。
2. **入库透传**：`/documents/process` 请求加 `visible_depts`（部门 ID 列表）→
   job 行（visible_depts CSV，旧库自动补列）→ pipeline chunk metadata + manifest。
   安全性：声明者即归属者（owner 已被令牌锁定），伪造声明只能"藏自己的文件"，
   无越权读取面。
3. **检索裁剪**：`doc_visible_depts()`（JSON + Milvus 双后端）+ `visible_doc_ids`
   扩展——共享文档 visible_depts 非空时仅 `user.dept ∈ visible_depts` 可见；
   私有文档规则不变；admin 全见；未登录不过滤。

测试 +3：部门过滤端到端（同部门可见/异部门与无部门不可见/admin 全见）、
metadata+manifest 落痕、auth store dept 往返与旧库自动补列。pytest **147 全绿**。


es_file 加 `visible_depts`；网盘共享列表过滤；`/query` 检索按 visible_depts 裁剪
（核验控制面 JWT claims 是否含 deptId，无则登录态下发处补）；管理/上传入口设置可见性。
