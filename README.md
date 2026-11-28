# Kubely

基于 Kubernetes 的团队内部 DevOps / 应用发布平台：多集群、多环境、RBAC，覆盖从代码构建到发布、渐进式交付和运行时观测。

## 架构

```
                 ┌──────────────── 管理集群 / 任意主机 ────────────────┐
 浏览器 ──HTTP/WS──▶ kubely-server (Gin)  ── PostgreSQL（元数据、发布、审计）
                 │   ├─ 托管 web/dist（KUBELY_WEB_DIR）                 │
                 │   ├─ Git / Registry Provider ──▶ GitHub/GitLab/Gitea、Harbor/ECR/ACR/Registry v2
                 │   ├─ OIDC / LDAP                                     │
                 │   └─ Prometheus 查询代理                             │
                 └──────────┬──────────────────────────────┬────────────┘
                 kubeconfig │ (client-go, 每集群缓存客户端)  │
            ┌───────────────▼──────────┐         ┌─────────▼──────────────┐
            │ 目标集群 × N              │         │ 构建集群（其中一个）     │
            │  Application CR           │         │  Tekton TaskRun         │
            │  kubely-operator ──▶ Deployment / Argo Rollout   │  git clone + Kaniko ──▶ 镜像仓库
            │   Service / Ingress / VirtualService             └────────────────────────┘
            └──────────────────────────┘
```

| 组件 | 技术 | 说明 |
| --- | --- | --- |
| kubely-server | Go 1.26, Gin, client-go v0.37, pgx v5, goose | API、权限、集成、构建调度、发布记录、审计、SSO；向目标集群写 `Application` CR |
| kubely-operator | controller-runtime v0.25 | 部署在每个目标集群，把 `kubely.io/v1alpha1 Application` 收敛为 Deployment 或 Argo Rollout，以及 Service、Ingress、VirtualService |
| web | React 19, TypeScript, Vite, shadcn (Base UI), Tailwind v4, xterm.js | 管理控制台，路由级按需加载 |

server 不在目标集群里常驻任何组件，只持有 kubeconfig；operator 只关心本集群的 CR，不访问 server。两者之间唯一的契约是 Application CRD（[config/crd/kubely.io_applications.yaml](config/crd/kubely.io_applications.yaml)）。

### 目录结构

| 路径 | 内容 |
| --- | --- |
| `cmd/server`、`cmd/operator` | 两个可执行程序入口；server 在这里以空导入注册各 Provider |
| `api/v1alpha1` | Application CRD 的 Go 类型与手写 DeepCopy |
| `internal/api` | HTTP 路由、中间件（认证、项目权限、审计）、各资源 handler |
| `internal/store` | PostgreSQL 访问层与内嵌迁移（`migrations/*.sql`） |
| `internal/auth` | JWT（HS256）签发校验、bcrypt 密码 |
| `internal/secret` | AES-256-GCM 加密 kubeconfig 与集成凭据 |
| `internal/cluster` | kubeconfig 校验、客户端缓存、连通性探测 |
| `internal/integration` | 从加密配置实例化 Git / Registry Provider |
| `internal/provider/{git,registry}` | Provider 接口、注册表和各实现 |
| `internal/build` | 生成并提交 Tekton TaskRun，读取状态和日志 |
| `internal/deploy` | 渲染 Application spec，server-side apply，Rollout 控制 |
| `internal/operator` | Reconciler 与各资源的渲染（Deployment、Service、Ingress、Rollout、VirtualService） |
| `internal/observe` | Pod、事件、日志、metrics-server 瞬时值、Prometheus 区间查询 |
| `internal/sso` | OIDC 与 LDAP 客户端 |
| `web/src` | `pages/` 页面、`components/` 布局与 UI 组件、`lib/` API 客户端和认证上下文 |
| `config/` | CRD 与 operator / 平台 / 构建 RBAC 清单 |
| `deploy/helm/kubely` | server 的 Helm Chart |

### 数据模型

迁移由 goose 管理并内嵌进二进制，server 启动时自动执行。

| 表 | 说明 |
| --- | --- |
| `users` | 本地或外部账号；`auth_source` 为 `local` / `ldap` / `oidc`，外部账号没有密码 |
| `clusters` | 加密的 kubeconfig、API 地址、`is_build_cluster`（全局至多一个）、`prometheus_url` |
| `integrations` | 类型（git / registry）、provider 名、加密的 JSON 配置 |
| `projects`、`project_members` | 项目与成员角色（owner / developer / viewer） |
| `environments` | 项目下的环境，绑定集群与命名空间，可标记为受保护 |
| `applications` | 应用：Git 集成与仓库、镜像仓库集成与仓库、构建配置（Dockerfile、上下文、自动构建分支） |
| `app_env_configs` | 每个应用在每个环境的部署配置（副本、端口、环境变量、资源、Ingress、策略） |
| `builds` | 构建记录：提交、触发方式、TaskRun 名、产出镜像、状态 |
| `releases` | 不可变的发布记录：完整 spec 快照、镜像、发起人、状态 |
| `audit_logs` | 审计记录：用户、项目、操作、对象、路径参数、HTTP 状态、IP |

### 认证与权限

- **登录**：本地账号用 bcrypt 校验后签发 JWT（`KUBELY_JWT_TTL`，默认 12h）。前端把 token 存在 localStorage，API 请求带 `Authorization: Bearer`。WebSocket 无法设置请求头，token 放在子协议里：`["kubely", "bearer.<jwt>"]`。
- **LDAP**：开启后，未知用户名和 `auth_source=ldap` 的用户走 LDAP。先用服务账号搜索用户 DN，再以用户身份绑定。只允许 `ldaps://` 或 StartTLS。
- **OIDC**：授权码流程，带 PKCE 和 nonce。`state`、`nonce`、`verifier` 放在 10 分钟有效、HMAC 签名的 HttpOnly cookie 中，server 不保存会话。回调成功后重定向到 `/login#token=...`，fragment 不会发到服务器也不会进访问日志，前端读取后立即清除。
- **外部账号**：首次登录自动创建；同名本地账号存在时拒绝登录，防止接管。IdP 管理员组（`KUBELY_OIDC_ADMIN_GROUP` / `KUBELY_LDAP_ADMIN_GROUP_DN`）只授予管理员，`KUBELY_SSO_MANAGE_ADMIN=true` 时也会撤销。
- **项目权限**：`projectAccess(minRole)` 中间件。非成员一律返回 404，不暴露项目是否存在。管理员拥有全部权限。

| 操作 | viewer | developer | owner |
| --- | :---: | :---: | :---: |
| 查看应用、构建、发布、Pod、日志、事件、监控 | ✓ | ✓ | ✓ |
| 创建 / 修改应用、触发构建 | | ✓ | ✓ |
| 非受保护环境：发布、回滚、改配置、推进 / 中止、Web 终端 | | ✓ | ✓ |
| 受保护环境的上述操作 | | | ✓ |
| 成员、环境管理，删除应用 / 项目，项目审计 | | | ✓ |

集群、集成、全局审计只有管理员能修改或查看。

### 凭据安全

- kubeconfig 和集成配置用 `KUBELY_ENCRYPTION_KEY`（32 字节）做 AES-256-GCM 加密后入库，API 永远不返回明文。
- 接入集群时拒绝使用 exec / auth-provider 插件的 kubeconfig，避免 server 执行任意命令；保存前先测试连通性。
- 构建中的 Git、镜像仓库凭据放进一次性 Secret，通过环境变量注入容器，不拼接进脚本。Secret 的 ownerReference 指向 TaskRun，随 TaskRun 一起回收。
- Webhook 按 Provider 校验：GitHub 和 Gitea 用 HMAC-SHA256 签名，GitLab 用常量时间比较 `X-Gitlab-Token`。
- Prometheus 查询语句固定在服务端（CPU、内存、重启），只代入校验过的命名空间和应用名，不接受用户传入的 PromQL。Prometheus 地址只允许 http(s)，且不能包含账号密码。

### Provider 抽象

Git 和镜像仓库都是"接口 + 注册表"：每个实现在 `init()` 里调用 `Register(name, factory)`，factory 接收 JSON 配置返回实例；`cmd/server/main.go` 用空导入启用它们。集成表只存 provider 名和加密配置，新增 Provider 不需要改 API、数据库或前端（前端集成页只多一个配置模板）。

| 类型 | Provider | 说明 |
| --- | --- | --- |
| Git | `github` | REST API，`X-Hub-Signature-256` |
| Git | `gitlab` | API v4，`PRIVATE-TOKEN`，支持子组路径 |
| Git | `gitea` | Gitea / Forgejo API v1，`X-Gitea-Signature` / `X-Forgejo-Signature` |
| 镜像仓库 | `harbor` | Harbor API v2，按项目列仓库，返回 digest 和推送时间 |
| 镜像仓库 | `registry` | 通用 OCI Distribution v2，支持 Basic 与 Bearer token 挑战，按 scope 缓存 token |
| 镜像仓库 | `acr` | 复用 `registry` 实现 |
| 镜像仓库 | `ecr` | 用 AWS SDK 获取授权令牌（到期前 10 分钟刷新），仓库列表用 DescribeRepositories；不填 AK/SK 时使用默认凭据链（IRSA、实例角色） |

### 构建流程

1. 手动触发，或 Webhook 推送到应用配置的自动构建分支。
2. server 通过 Git Provider 把分支解析成提交 SHA，生成镜像标签，写入 `builds` 记录。
3. 在构建集群的 `KUBELY_BUILD_NAMESPACE` 中创建凭据 Secret 和 TaskRun：`clone` 步骤（alpine/git，浅克隆指定 SHA）和 `build` 步骤（Kaniko 构建并推送）。
4. `WatchBuilds` 每 5 秒轮询进行中的构建，记录成功或失败。日志直接从 TaskRun 的 Pod 流式读取。
5. 构建成功后可在界面上一键发布该镜像。

### 发布流程

1. 选择环境，指定完整镜像引用或只填标签；只填标签时用应用的镜像仓库 Provider 拼出完整引用（不检查标签是否存在）。
2. `deploy.RenderSpec` 把环境配置和镜像合成 `ApplicationSpec`，先做策略校验，再写入不可变的 `releases` 记录。
3. 在目标命名空间（不存在则创建）上 server-side apply Application CR，field manager 为 `kubely`。
4. operator 收敛并回写 `status`（phase、副本数、当前步骤、权重、release ID），界面轮询展示。
5. 回滚会新建一个发布，内容复制历史发布的 spec。

### Operator 与发布策略

Reconciler 只处理 Application，拥有并 Watch 它生成的所有资源，所有生成物都带 ownerReference，删除 CR 时由垃圾回收清理。启动时用 RESTMapper 检测 Argo Rollouts 和 Istio CRD 是否存在，缺失时对应功能报错而不是崩溃。

| 策略 | 生成的资源 | 说明 |
| --- | --- | --- |
| `RollingUpdate`（默认） | Deployment | |
| `BlueGreen` | Argo Rollout、`<app>` 和 `<app>-preview` Service | `autoPromote` 控制是否自动切流，否则等待手动推进 |
| `Canary` | Argo Rollout | 步骤为 `setWeight` 或 `pause`（不填 duration 表示等待手动推进）；默认 20% → 暂停 → 50% → 60s → 100% |
| `Canary` + `trafficRouting.provider: nginx` | 另加 `<app>-canary` Service | Argo 基于应用 Ingress 生成 canary Ingress，按权重精确分流；要求配置 `ingress` |
| `Canary` + `trafficRouting.provider: istio` | 另加 `<app>-canary` Service 和 VirtualService | VirtualService 只创建一次，之后由 Argo 改权重；可指定 `gateways`、`hosts` |

实现细节：

- Rollout 和 VirtualService 通过 unstructured 对象操作，operator 编译时不依赖 Argo 和 Istio。
- 先创建 Service 再创建 Rollout（Argo 的要求），并保留 Argo 注入的 `rollouts-pod-template-hash` 选择器。
- 切换策略时新旧工作负载并存，新工作负载 Available 之后才删除旧的，过程中不断流。
- 渲染 Pod 模板时以线上对象为基础，避免 API Server 默认值导致反复更新。
- 推进、全量、中止、重试通过 patch Rollout 的 `spec.paused` 和 `status`（`pauseConditions`、`promoteFull`、`abort`）实现，等同 `kubectl argo rollouts` 的对应命令。

### 可观测

- **Pod**：按 `app.kubernetes.io/instance` 标签筛选，显示状态、重启次数与原因；装了 metrics-server 时附带 CPU、内存瞬时值。
- **日志**：流式日志，可查看重启前容器的日志。
- **Web 终端**：WebSocket exec，优先 WebSocket 执行器，回退 SPDY；权限与发布权限一致，会话开闭写审计并记录时长。
- **事件**：应用相关的 Kubernetes 事件。
- **监控图表**：集群配置了 Prometheus 地址后，应用的“监控”页按 Pod 展示 CPU、内存、重启次数（每 5 分钟）的折线图，时间范围 1 小时到 7 天，支持表格视图。依赖 cAdvisor 和 kube-state-metrics 指标。

### 审计

`auditMiddleware` 挂在所有已认证路由上，在请求处理完后记录每个变更请求（POST / PUT / PATCH / DELETE）。操作名来自路由表（如 `release.create`、`rollout.promote`），未登记的路由按"方法 + 路由"记录，不会漏记。为避免泄露凭据，只记录路径参数，不记录请求体。另外单独记录登录成功和失败、终端会话。写入使用独立的 5 秒超时 context，请求被取消时也能写入。查询按 ID 倒序分页（keyset），每页最多 200 条。

### 前端

- `lib/api.ts`：fetch 封装，自动带 token，401 时清除 token 并广播登出事件。
- `lib/auth.tsx`：认证上下文（账号密码登录、SSO token 登录、登出）。
- 各页面用 `React.lazy` 按需加载，xterm.js 等大依赖只在应用详情页加载。
- 权限判断用 `useCan(project)`，与后端角色规则一致；后端始终会再次校验。

## 快速开始

```bash
docker compose up -d                     # PostgreSQL 16, Redis 7
export KUBELY_JWT_SECRET=$(openssl rand -hex 32)
export KUBELY_ENCRYPTION_KEY=$(openssl rand -hex 32)   # 丢失后已存储的凭据无法解密
export KUBELY_ADMIN_PASSWORD=change-me   # 首次启动时创建 admin
make server                              # 启动 API（:8080，自动执行数据库迁移）
make web                                 # 启动前端开发服务器（代理 /api 到 :8080）

# 目标集群
make install-crd
kubectl apply -f config/operator/operator.yaml
```

其他环境变量：`KUBELY_HTTP_ADDR`、`KUBELY_DATABASE_URL`、`KUBELY_JWT_TTL`、`KUBELY_ADMIN_USERNAME`、`KUBELY_BUILD_NAMESPACE`、`KUBELY_BUILD_GIT_IMAGE`、`KUBELY_BUILD_KANIKO_IMAGE`。

目标集群的可选依赖：Tekton Pipelines（构建集群）、Argo Rollouts（蓝绿 / 金丝雀）、metrics-server（CPU / 内存）。

常用命令：`make build`、`make vet`、`make test`、`make web-build`、`make build-operator`。

## 计划

### 已完成（第一期）

- [x] **基础**：本地账号 + JWT 登录，bcrypt 密码；kubeconfig 与集成凭据 AES-256-GCM 加密存储；goose 迁移内嵌
- [x] **多集群**：接入集群时校验连通性，拒绝 exec / auth-provider 插件型 kubeconfig；客户端缓存；可指定构建集群
- [x] **项目与 RBAC**：项目成员角色 owner / developer / viewer，管理员拥有全部权限；受保护环境的发布和配置修改仅限 owner；非成员返回 404
- [x] **集成抽象**：Git 与镜像仓库 Provider 注册机制，已实现 GitHub、Harbor
- [x] **应用与发布**：每个环境独立的部署配置；按镜像或标签发布（标签由镜像仓库 Provider 拼成完整引用）；发布历史与回滚
- [x] **Operator**：Application CRD，生成 Deployment / Service / Ingress，回写状态
- [x] **CI 构建**：Tekton TaskRun（git clone + Kaniko），手动触发或 GitHub Webhook（HMAC 校验），实时构建日志，一键发布构建产物
- [x] **发布策略**：基于 Argo Rollouts 的蓝绿（预览 Service，自动或手动切流）和金丝雀（自定义步骤）；推进、全量、中止、重试；策略切换不断流
- [x] **可观测**：Pod 列表（状态、重启原因、CPU / 内存）、实时日志与重启前日志、Web 终端（WebSocket exec，受权限控制并记录日志）、事件
- [x] 单元测试：provider、构建、operator、rollout、发布与策略校验、观测

### 已完成（第二期）

- [x] **审计**：`audit_logs` 表；所有已认证的变更请求、登录（成功 / 失败）、终端会话开闭自动记录（只记录路径参数，不记录请求体）；管理员审计页与项目 owner 的项目审计标签页
- [x] **构建集群 RBAC**：`operator.yaml` 中 `kubely-builds` 命名空间的 taskruns、secrets、pods/log 权限
- [x] **Git Provider**：GitLab（含子组，`X-Gitlab-Token` 校验）、Gitea / Forgejo（HMAC 校验）
- [x] **镜像仓库**：通用 Registry v2（Bearer token 挑战）、ACR、ECR（自动刷新授权令牌，支持 IAM 默认凭据链）
- [x] **单点登录**：OIDC（授权码 + PKCE + nonce，组映射管理员）与 LDAP（服务账号搜索后用户绑定，仅 ldaps / StartTLS）；外部账号首次登录自动创建，与本地账号不互通
- [x] **金丝雀精确流量**：`strategy.trafficRouting.provider` 为 `nginx`（基于应用 Ingress）或 `istio`（operator 创建 VirtualService）；自动创建 `<app>-canary` Service
- [x] **监控指标**：集群可配置 Prometheus 地址；应用监控页展示 CPU / 内存 / 重启的时序图（服务端固定查询，不接受用户 PromQL）
- [x] **前端优化**：路由级代码分割
- [x] **部署交付**：`Dockerfile`（server + web 单镜像）与 Helm Chart（`deploy/helm/kubely`）

### 未完成

- [ ] **端到端验证**：尚未在真实数据库 + 集群（kind）+ Tekton + Argo Rollouts / Istio / nginx + Prometheus + OIDC / LDAP 上联调
- [ ] Helm Chart 尚未用 `helm lint` / 真实集群验证

## 部署

```bash
docker build -t kubely/server:0.1.0 .
docker build -f Dockerfile.operator -t kubely/operator:0.1.0 .
helm install kubely deploy/helm/kubely -n kubely-system --create-namespace \
  --set secret.existingSecret=kubely-secrets   # 包含 KUBELY_DATABASE_URL / KUBELY_JWT_SECRET / KUBELY_ENCRYPTION_KEY
```

## 单点登录配置

- OIDC：`KUBELY_OIDC_ISSUER`、`KUBELY_OIDC_CLIENT_ID`、`KUBELY_OIDC_CLIENT_SECRET`、`KUBELY_OIDC_REDIRECT_URL`（`https://<host>/api/v1/auth/oidc/callback`），可选 `KUBELY_OIDC_SCOPES`、`KUBELY_OIDC_USERNAME_CLAIM`、`KUBELY_OIDC_GROUPS_CLAIM`、`KUBELY_OIDC_ADMIN_GROUP`、`KUBELY_OIDC_NAME`
- LDAP：`KUBELY_LDAP_URL`、`KUBELY_LDAP_BIND_DN`、`KUBELY_LDAP_BIND_PASSWORD`、`KUBELY_LDAP_BASE_DN`，可选 `KUBELY_LDAP_START_TLS`、`KUBELY_LDAP_USER_FILTER`、`KUBELY_LDAP_NAME_ATTR`、`KUBELY_LDAP_EMAIL_ATTR`、`KUBELY_LDAP_ADMIN_GROUP_DN`、`KUBELY_LDAP_INSECURE_SKIP_VERIFY`
- `KUBELY_SSO_MANAGE_ADMIN=true`：登录时按 IdP 组同时撤销管理员（默认只授予）
- `KUBELY_WEB_DIR`：由 server 托管前端静态文件（镜像内已设置为 `/web`）
