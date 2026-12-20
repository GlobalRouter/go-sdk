# GlobalRouter Go SDK examples

These examples follow the public GlobalRouter docs at:

```text
https://test-global-router.xiaoniuds.com/zh-CN/docs
```

They use a mock `http.Client` by default, so running them prints the SDK request and a mock response without calling GlobalRouter.

Run from `gr_sdk_demo/go_sdk`:

```bash
go run ./examples/create-chat-completion
go run ./examples/create-images
go run ./examples/create-image-task
go run ./examples/generate-gemini-image
go run ./examples/create-video
go run ./examples/create-seed-audio
go run ./examples/estimate-video-price
```

## Files

- `create-chat-completion/` -> `POST /api/v1/chat/completions`, via `client.Chat.Create(...)`.
- `create-images/` -> `POST /api/v1/images`, via `client.Images.Generate(...)`.
- `create-image-task/` -> `POST /api/v1/image-tasks`, via `client.Images.CreateTask(...)`.
- `generate-gemini-image/` -> `POST /v1beta/models/{model}:generateContent`, via `client.Images.GenerateContent(...)`.
- `create-video/` -> `POST /api/v1/videos`, via `client.Videos.Generate(...)`.
- `create-seed-audio/` -> `POST /doubao/api/v3/tts/create`, via `client.Audio.CreateSeedAudio(...)`.
- `estimate-video-price/` -> `POST /api/v1/videos/price-estimate`, via `client.Videos.EstimatePrice(...)`.

视频预估示例需要 `GLOBALROUTER_API_KEY`。不设 `GLOBALROUTER_VIDEO_MODEL` 和
`GLOBALROUTER_VIDEO_RESOLUTION` 时查询所有可访问视频模型；仅设模型时查询该模型的全部
已配置分辨率。分辨率不能单独设置。可选通过 `GLOBALROUTER_ROUTING_STRATEGY` 设置
`X-Routing-Strategy`。`data` 始终是数组，每条包含每秒刊例价和路由折后价（字符串）。
该请求不创建任务、不调用供应商，也不锁定后续生成价格。

SeedAudio provider selection is server-side: the SDK sends only the
GlobalRouter Bearer key and official request fields, while GlobalRouter routes
the request through its dedicated `doubao_audio` provider.

The examples include only public request shapes shown in the GlobalRouter docs.
Request examples do not select a Provider. Before submitting, make sure the
model is configured and server-side policy or fallback can execute it.


### ADL H3

默认仅展示请求；人工确认费用后执行 `go run ./examples/adl-h3 -submit -idempotency-key <稳定请求键>`。使用管理员已配置且可执行的 `MiniMax-H3` 模型；请求不指定 Provider 或工作流，实际渠道及可用工作流由服务端策略和配置决定。各工作流的素材、duration 和 resolution 以服务端元数据为准。

仅通过 `/api/v1/videos` 创建和查询，content 入口为 `/api/v1/videos/{id}/content`；不支持 Seedance、原生 H3 和 generic task 创建或重试。按预扣时刻（北京时间时段）的冻结规则及请求 duration 计费；待对账时 `usage.cost` 为 null。收费 POST 不自动重试，网络结果未知时先用原幂等键确认任务，不更换键重复生成。
