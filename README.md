# Kubely

基于 Kubernetes 的团队内部 DevOps / 应用发布平台：多集群、多环境、RBAC，覆盖从代码构建到发布、渐进式交付和运行时观测。

## 架构

| 组件 | 技术 | 说明 |
| --- | --- | --- |
| kubely-server | Go, Gin, client-go, pgx/PostgreSQL | API、权限、构建调度、发布记录；向目标集群写 `Application` CR |
| kubely-operator | controller-runtime | 部署在每个目标集群，把 `kubely.io/v1alpha1 Application` 转成 Deployment / Argo Rollout、Service、Ingress |
| web | React, TypeScript, shadcn (Base UI), Tailwind, xterm.js | 管理控制台 |

发布是声明式的：server 通过 server-side apply 写入 Application CR，operator 负责收敛并回写状态。发布历史不可变，回滚会新建一个复制旧版本 spec 的发布。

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
- [x] **应用与发布**：每个环境独立的部署配置；按镜像或标签发布（标签经镜像仓库校验）；发布历史与回滚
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
