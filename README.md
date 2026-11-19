# AgentHub

AgentHub 是一个用于学习企业级 Go 服务与 AI Agent 系统设计的渐进式项目。当前生产主线使用 [Eino](https://github.com/cloudwego/eino) 承担通用 Agent Runtime，AgentHub 负责产品入口、配置、用例、会话、持久化、安全和产品级观测。

## 当前可见能力

正式入口已接入 OpenAI 兼容模型，使用 Eino ReAct Agent 提供交互式多轮 CLI、真实模型工具调用、流式输出与 Callback 观察：

```bash
go run ./cmd/agenthub
```

当前 CLI 支持连续多轮输入和 `/tools` 工具目录命令，并同时接入本地工具与多个真实 MCP Server：受限的 `read_project_file` 可按需读取项目根目录内的常见 UTF-8 文本文件，绝对路径、目录穿越、符号链接逃逸、`.env` 和超过 64 KiB 的文件会被拒绝；`calculator` 与 `accounting` 两个独立 stdio MCP Server 都提供远程 `add_numbers`，AgentHub 通过 `calculator__add_numbers` 和 `accounting__add_numbers` 命名空间避免同名冲突。MCP Manager 根据可读的 Server 配置建立多个 Session，Eino Adapter 负责工具发现与远程调用，工具目录统一展示工具来源、所属 Server、启用状态、描述与参数 Schema。HTTP/SSE、会话持久化等正式能力及其验收范围以根学习计划为准。详细路线见 [`AGENTHUB_PLAN.md`](AGENTHUB_PLAN.md)。

## 正式 HTTP 请求指标（I.6.1—I.6.2）

在现有模型与数据库配置满足启动要求时，运行正式 HTTP 入口：

```bash
go run ./cmd/agenthub serve
```

`GET /metrics` 暴露 `agenthub_proposal_requests_total`，只统计匹配的 `POST /tech-proposal`，按最终 `status` 分组。原业务成功 200、输入错误 400、Workflow 错误 502 保持；普通 panic 经内层 Recovery 恢复为 500 后也计数。每个服务创建自己的 Registry；读取不清空，服务重建或重启重新累计。页面、聊天、导入、未知路径、错误方法和指标查询不计入此 Counter，指标不等同模型成功次数或客户端已接收次数。

默认端口为 8080；如设置了 `AGENTHUB_HTTP_PORT`，请使用实际配置端口。以下空任务请求不会执行 Workflow，但启动程序仍沿用已有模型、MCP、数据库和迁移流程：

```bash
curl -i http://127.0.0.1:8080/tech-proposal \
  -H 'Content-Type: application/json' \
  --data-binary '{}'
curl -sS http://127.0.0.1:8080/metrics
```

新的服务仅处理这一条目标请求后，Counter 含 `agenthub_proposal_requests_total{status="400"} 1`。同时暴露无标签 Histogram `agenthub_proposal_request_duration_seconds`：有限秒桶为 0.001、0.01、0.1、1、5、10、30，库补充 `+Inf`；`_count` 为观察次数，`_sum` 为秒单位总耗时，`_bucket` 为小于等于边界的累计次数。测量范围是指标中间件 `Next` 包住的下游处理，含 Handler、日志收尾及必要的 Recovery，不是完整网络往返或单独模型耗时；成功与错误响应都观察一次，排除范围与 Counter 相同。刚启动时 Histogram 已展示零值，不应要求整份指标正文为空。暴露格式为 Prometheus 文本格式，未接外部监控平台；本阶段指标能力在此收口。

本节可离线验证，不调用模型、数据库或迁移；选定测试使用正式 `NewServer` 与本地 Workflow 替身，包含随机端口真实 HTTP、Recovery、并发及故障 Collector，并验证 Histogram 累计桶、秒单位、下游计时和服务间独立性。不要将选定测试通过理解为全项目数据库测试通过。

```bash
go test ./internal/httpapi -run '^TestProduction(Metrics|Duration)' -count=1
go test -race ./internal/httpapi -run '^TestProduction(Metrics|Duration)' -count=1
```

## 本地模型配置

复制示例文件并填写自己的兼容接口配置：

```bash
cp .env.example .env
```

```dotenv
AGENTHUB_MODEL_API_KEY=your-api-key
AGENTHUB_MODEL_BASE_URL=https://your-provider.example/v1
AGENTHUB_MODEL_NAME=your-tool-calling-model
```

程序启动时会可选加载项目根目录的 `.env`；文件不存在时继续使用系统环境变量。已经由终端、容器或部署平台设置的环境变量优先，不会被 `.env` 覆盖。

`.env` 已被 Git 忽略，不得提交真实密钥。所选模型必须支持 OpenAI Chat Completions、Tools/Function Calling 和 Streaming。

## 目录定位

- `cmd/agenthub/`：唯一正式应用入口；后续生产能力从这里演进。
- `examples/`：Phase A、B 的可运行学习对照，不继续承载生产功能。
- `internal/`：持续演进的私有生产代码，目前包含会话上下文、工具目录、多 MCP Session Manager、命名空间工具代理与本地 stdio MCP Server；历史自研 Runtime 已迁入 `examples/selfbuilt-runtime/internal/`。
- `docs/`：产品蓝图、架构决策和长期学习图示。
- `configs/`：后续生产配置；教学示例专用配置与示例放在同一目录。

示例的用途和运行方式见 [`examples/README.md`](examples/README.md)。生产 Runtime 的选择依据见 [`ADR-0001`](docs/decisions/0001-use-eino-for-production-runtime.md)。

## 常用验证

```bash
go test ./...
go vet ./...
go build ./...
```

项目不会自动执行 `git push`。
