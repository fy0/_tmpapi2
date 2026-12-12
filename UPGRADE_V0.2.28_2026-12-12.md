# Sub2API Fork v0.2.28 升级记录（2026-12-12）

## 范围与合并

- Fork 起点为 main `50e1662f3`，版本为 v0.2.23。
- 上游最新正式版为 2026-12-07 发布的 v0.2.28，标签指向 `aa5d53fe8`，内置 VERSION 为 `0.2.28`。[上游版本](https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.28)
- 在 `D:/codes/2026/sub2api-upgrade-v0228` 的 `upgrade/sub2api-v0.2.28-20261212` 分支验收。中间合并提交用于保留版本演进记录。

| 版本 | 合并提交 | Fork 适配 |
| --- | --- | --- |
| v0.2.24 | `5dc847857` | 账户测试自定义提示词、Responses 生图分流 |
| v0.2.25 | `854f58f0f` | 信任模式、账号备注更新和错误规则 |
| v0.2.26 | `2af3b58b9` | 网关冷却策略与信任模式 |
| v0.2.27 | `6cbcb1ee3` | Codex WS 输入归一化与 Fork 499 恢复 |
| v0.2.28 | `90adbec00` | Ollama Cloud、API Key 错误处理、CC Switch 传输与镜像选择、迁移顺延 |

另同步标签发布后的上游安全修复 `a47c0f645`，Fork 提交为 `8e61a8848`，将 Go 升级至 1.27.5 并同步 golang.org/x 系列依赖。其余上游未发布的业务提交不在此次升级范围内。

## 数据库迁移

逐版比较上游全部 SQL 文件名和 Git blob。v0.2.23 至 v0.2.27 各有 305 个 SQL，期间无增删改。v0.2.28 增加 1 个 SQL，总数为 306，高水位仍是 252。Fork 基线有 315 个 SQL，高水位为 265。历史上游中有七个已顺延迁移与 Fork 字节不同，差异均为既有单行注释，本批保持原样。

| 上游 | Fork | 文件字节 SHA-256 | schema_migrations checksum |
| --- | --- | --- | --- |
| `243_ollama_cloud_channel_monitor_provider.sql` | `266_ollama_cloud_channel_monitor_provider.sql` | `71bbc7247112b678a35bfd10b21cbbe8f1e28bfd5053ebe9d723f268fc312a9e` | `6d5c11e66f256cda8bd9faa0ae57cf30f06f62beb9341490a54e81e93c81cf5c` |

执行器按名称排序，使用 `strings.TrimSpace` 后的 SQL 计算数据库 checksum。Fork 266 依赖 125/128 创建的监控表和 238 最后建立的十项 provider 白名单，在同一事务内扩展两张监控表的已验证 CHECK，为现有值的超集，不改业务数据。Fork 249 已移除 `user_platform_quotas` 和 `composite_model_routes` 的平台 CHECK，这两项继续由应用校验。新增迁移的字节与上游完全一致，内含上游注释原有的编号。

Git SQL 树对比只出现新增 266。原有 315 项文件名和 SQL 字节不变，历史兼容别名不变，未新增旧名别名。测试中的文件引用已更新，Ent 两个 provider 枚举与数据库 CHECK 一致。顺序回归校验历史聚合 SHA-256、266 的上游字节及原上游文件名缺席。

## 验证

- 已通过 Git SQL 树比对、原始新旧 blob 字节核验和 `git diff --check`。
- 首轮远程 CI 暴露网关恢复接口、测试构造参数和 Go 版本断言不兼容，已在升级分支修正。
- 保留上游错误透传的脱敏结构化字段及 compact SSE 终态。恢复层缓冲首输出时继续发送普通透传 SSE 心跳，让显式 529 和超出恢复预算的流内容量错误走既有换号策略。HTTP Bridge 保留无重试规则的失败终态，由续链检查拒绝不可解析的上一响应。连接重置、上游超时、真实取消和不可重放的请求体沿用 Fork 恢复边界。

- 最终代码提交 `40048c88d` 的 [CI 48933969454](https://github.com/fy0/_tmpapi2/actions/runs/48933969454) 通过后端全量单元测试和集成测试（含容器 PostgreSQL）、Go lint、前端 lint / 类型检查及 31 个文件共 644 项关键测试、部署脚本检查与发布辅助脚本测试。[安全扫描 48933969413](https://github.com/fy0/_tmpapi2/actions/runs/48933969413) 的前后端任务均通过。
- 验收后快进合入本地 main。远程提交仅更新升级分支，原主工作区未跟踪的 `nul` 已保留。

## 上线与回退

**数据库上线未放行。** 当前无生产 PostgreSQL 的 schema_migrations、结构核对结果、完整备份或真实快照演练。未访问或变更生产数据库。

部署前核对历史迁移记录、已有别名 checksum、两张监控表的 CHECK 和存量 provider。备份 PostgreSQL、Redis、配置及密钥，在生产 PostgreSQL 快照的隔离副本按真实历史升级，再核对 266 的应用记录和 checksum、原有与 Ollama Cloud 监控的读写、重复启动以及正常回退。遇到未知 checksum、对象不一致或部分执行时停止并人工核对。回退按演练过的备份恢复流程确定停写窗口和恢复点。取得明确部署确认后方可上线。
