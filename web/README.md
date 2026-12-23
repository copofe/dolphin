# Dolphin 控制台

控制台使用 Solid 2.0、TypeScript、Vite、Tailwind CSS v4 与自研 DialKit × Oreo UI 组件库（基于 `@ui-sdk/solid`）。Go 通过 `embed.go` 嵌入 `dist`，入口为 `/admin/`。生产环境无需运行 Node 服务，更新前端后需要重新构建 Go 二进制。

## 并发和频率限制

在「供应商与插件 → 账号管理」中添加或编辑账号。账号可单独测试和停用。连接配置只包含实例级设置。每个账号的语音合成与识别共用并发和 RPM，多个密钥共用供应商额度时需手动拆分。下游应用在「API 密钥」中单独调整限额。两项均为 0 或留空时不限。

同一优先级先选并发使用率低的可用账号。账号满载后尝试其他账号及已配置的容灾目标，全部满载时 HTTP 返回 429，WebSocket 返回 `CONCURRENCY_LIMITED` 错误。降低限额不会中断已有会话。计数在单个进程内生效，重启后清零，限额保存在 SQLite。「用量与延迟」每 3 秒刷新当前并发、峰值和拒绝数。

实例使用 `PUT /admin/api/providers/{id}` 保存连接。通过该实例下的 `POST /accounts` 新增账号，`PATCH /accounts/{account_id}` 更新，`DELETE /accounts/{account_id}` 删除，`POST /accounts/{account_id}/test` 测试。账号的 `config` 按字段合并，省略保留，传入 null 清除。敏感字段只返回已配置的字段名。开发库采用新表结构，请使用新的 SQLite 文件，不迁移旧数据。

## 本地验证

在仓库根目录执行以下命令。浏览器验收需要 Python 3、agent-browser 和 Chromium。

```sh
npm ci --prefix web
npm --prefix web test
make e2e
```

验收脚本使用随机本机端口、临时数据库和模拟语音上游，结束时关闭浏览器与测试进程。可通过 `DOLPHIN_UI_TEST_BINARY` 指定已嵌入最新资源的测试二进制，直接运行 `sh scripts/ui_e2e_test.sh`。脚本不验证真实供应商、麦克风或其他浏览器。

## 维护约定

- `main.tsx` 管理登录状态与 `@solidjs/router` v2 路由，业务页面按需加载。供应商详情使用 `/admin/providers?id=...`，插件、测试台、路由、密钥、用量与系统运维分别使用 `/admin/plugins`、`/admin/playground`、`/admin/routes`、`/admin/keys`、`/admin/usage` 和 `/admin/system`（`/admin/ui-kit` 仅在开发模式下注册，不打入生产包）。管理请求统一通过 `src/lib/api.ts` 发送，收到 401 后重新检查管理会话。
- `src/lib/query.ts` 与 `src/lib/queryKeys.ts` 提供基于 Solid 2 信号的轻量数据缓存、请求去重与统一缓存键定义；`src/lib/` 保持纯无头逻辑，不依赖 UI 组件。
- 业务按领域目录拆分：`features/providers`（实例与账号）、`features/plugins`（外部插件）、`features/routes`（模型路由与模拟器）、`features/playground`（合成、识别、音色克隆/设计）、`features/keys`（API 密钥）、`features/usage`（用量与实时并发）和 `features/system`（系统操作与审计日志）。音频交互组件位于 `src/components/audio/`。
- `src/ui` 实现完整的 DialKit × Oreo 风格组件库（基于 `@ui-sdk/solid` 原语与 Tailwind v4），涵盖 Foundations、Primitives、DialKit 触感参数控件、表单、导航、浮层反馈与数据展示，支持 Light / Dark 双主题。
- `@ui-sdk/core` 与 `@ui-sdk/solid` 锁定相同的 Beta 版本。升级时对照 `node_modules/@ui-sdk/solid/docs/` 并回归键盘焦点、表单、切换和取消操作。
- 样式与明暗色变量在 `src/style.css`，Geist 字体和 LobeHub 供应商图标随构建分发。`src/architecture.test.ts` 与 `src/style.test.ts` 在 `npm test` 中自动校验模块边界与样式规范。
