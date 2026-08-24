# 使用文档（docs/usage.md）

> 日期：2026-08-24 · 对应代码版本：`695d647`
> 构建、配置、启动、运行模式与排障。架构原理见 `docs/architecture.md`，接口契约见 `docs/api.md`。

## 1. 环境准备

开发与运行环境统一为 **WSL2 Ubuntu 22.04**，仓库位于 `/mnt/d/agent/meeting`。

| 依赖 | 位置 | 说明 |
|---|---|---|
| Go 工具链 | `/mnt/d/agent/feino/.tools/go`（无系统 go） | `scripts/build.sh` 已自动加入 PATH |
| GOPATH（离线） | `/mnt/d/agent/feino/.gopath` | 依赖已缓存，`GOPROXY=off` 离线构建 |
| feino 二进制 | `/mnt/d/agent/feino/bin/feino-server` | go.mod `replace feino => /mnt/d/agent/feino` 复用其 `gen/agentv1` 桩 |
| ASR 二进制+模型 | `/mnt/d/vit/asr` | Paraformer-zh，模型在 `/home/hubinix/build/models/` |
| TTS 二进制+模型 | `/mnt/d/vit/tts` | vits-piper-zh_CN-huayan-medium |
| browser-mcp 二进制 | `/mnt/d/agent/browser-mcp/build/browser-mcp` | C++，自带 Chrome 控制 |
| protoc 桩 | `gen/asrv1`、`gen/ttsv1` | **已提交**，正常构建无需重新生成（重生成用 `scripts/gen-stubs.sh`） |

## 2. 构建

```bash
cd /mnt/d/agent/meeting
bash scripts/build.sh
# 产出：bin/orchestrator  bin/gen-speaker  bin/echo-minutes
```

`build.sh` 内置：`PATH` 加 feino 工具链、`GOPATH=/mnt/d/agent/feino/.gopath`、
`GOFLAGS=-mod=mod`、`GOSUMDB=off`、`GOPROXY=off`（离线）。无需 `go mod download`。

## 3. 配置（config.env）

```bash
cp config.env.example config.env   # 然后填入真实值（主要是 VISION_API_KEY）
```

运行前 `source config.env`（`scripts/run-orchestrator.sh` 会自动 source）。
以 `internal/config/config.go` 为准：

| 变量 | 默认 | 说明 |
|---|---|---|
| `BROWSER_MCP_URL` | `http://127.0.0.1:8765` | browser-mcp 地址 |
| `BROWSER_MCP_TOKEN` | 空 | JWT 内容（必填之一） |
| `BROWSER_MCP_TOKEN_FILE` | 空 | JWT 文件路径（TOKEN 为空时读取，如 `/mnt/d/agent/meeting/token.txt`） |
| `ASR_ADDR` | `127.0.0.1:50051` | vit/asr gRPC |
| `TTS_ADDR` | `127.0.0.1:50061` | vit/tts gRPC |
| `FEINO_ADDR` | `127.0.0.1:50052` | feino gRPC |
| `VISION_BASE_URL` | `https://api.minimaxi.com/v1` | 视觉模型 OpenAI 兼容端点 |
| `VISION_API_KEY` | 空 | **必填**（orchestrator 会议模式 / echo-minutes -url 缺它直接退出） |
| `VISION_MODEL` | `MiniMax-M3` | 不支持图片时换其他视觉模型，接口不变 |
| `VISION_MAX_STEPS` | `12` | 视觉入会最大步数 |
| `VISION_MIN_INTERVAL_MS` | `3000` | 视觉循环每轮最小间隔（=LLM 调用频率，调大省费用） |
| `SESSION_ID` | `meeting:test1` | feino 会话 ID |
| `RECORD_SECONDS` | `4.0` | 每轮录音时长（秒） |
| `IDLE_RECORD_GAP_MS` | `800` | 两轮录音之间的间隔 |
| `MIN_SPEAK_INTERVAL_S` | `6.0` | 两次发言最小间隔（防抢话） |
| `SPEAKER_SCRIPT` | `scripts/speaker.json` | 模拟参会人台词 |

## 4. 启动依赖服务

### 4.1 一键拉起（推荐）

```bash
bash scripts/start-all.sh              # ASR + TTS + feino + browser-mcp + 签发 JWT
bash scripts/start-all.sh --portproxy  # 顺带配 Windows portproxy（UAC 确认一次）
bash scripts/stop-all.sh               # 全部停止并等端口释放
```

- 四个服务 `nohup` 后台运行，日志在 `/tmp/meeting-logs/{asr,tts,feino,browser}.log`；
- 端口依次就绪后才返回，最后打印 browser-mcp `/api/status`；
- JWT 签发在 `/mnt/d/agent/meeting/token.txt`（已存在且非空则跳过）。
  **注意**：`~/.browser-mcp` 被清理后 JWT secret 会变，必须重新签发
  （`scripts/restart-browser.sh` 会自动重签）。

### 4.2 手机串流隧道（仅 TightScreen 场景）

WSL Chrome 访问手机串流地址 `http://127.0.0.1:18000/` 需要双层隧道
（WSL python → Windows python → adb forward → 手机 tcp:8000）：

```bash
adb forward tcp:18000 tcp:8000       # Windows 侧先做好 adb forward
bash scripts/start-tunnel.sh         # 拉起双层隧道并 curl 验证
bash scripts/start-tunnel.sh --stop  # 停止
bash scripts/diag-tunnel.sh          # 诊断
bash scripts/probe-18000.sh          # 快速探测 18000 是否通
```

### 4.3 从 Windows 浏览器访问控制台

- 方式 A（免管理员）：直接访问 `http://<WSL_IP>:8080`；
- 方式 B：`bash scripts/portproxy.sh 8080 8765`（UAC 确认一次），之后用
  `http://127.0.0.1:8080`；WSL 重启后 IP 会变，需重跑。`portproxy.sh remove` 删除。

## 5. 运行编排器（bin/orchestrator）

```bash
cd /mnt/d/agent/meeting
source config.env        # 或用 scripts/run-orchestrator.sh 代替（自动 source）
```

| 模式 | 命令 | 说明 |
|---|---|---|
| HTTP 控制台（默认） | `./bin/orchestrator` | 起 `:8080`，网页上粘贴会议网址 →「开始会议」；网址留空则自动生成测试会议页 |
| CLI 直接入会 | `./bin/orchestrator --url http://127.0.0.1:18000/` | 前台同步运行一次会议，Ctrl-C 结束 |
| 只入会不发言 | 加 `--no-voice` | 视觉入会完成后即退出 |
| 只识别不发言 | 加 `--dry-run` | 跑 ASR→feino 只打印回复，不合成不注入 |
| 只测发声 | `./bin/orchestrator --speak-only "你好，我是 AI 参会者"` | 合成并注入这句话后退出（测 TTS→注入链路） |
| 只备会议页 | `./bin/orchestrator --page-only` | 合成模拟参会人语音、上传会议页，打印 URL 后退出 |
| 换端口 | 加 `--http :18080` | HTTP 模式监听地址（给了 `--url` 时不起 HTTP） |

HTTP 模式控制台功能（`internal/httpapi/control.html`）：保存网址、开始/停止、
phase 状态灯、最近 50 条事件滚动日志（2s 轮询）。无鉴权，仅本机使用。

CLI 模式下退出信号会停止语音闭环（feino `end_session` 由闭环 defer 处理）。

## 6. echo-minutes：端到端测试 + 会议纪要

```bash
./bin/echo-minutes                               # echo 自循环 3 分钟
./bin/echo-minutes -d 1 -seed "大家好"            # 自定义时长/开场白
./bin/echo-minutes -url http://127.0.0.1:18000/  # 真实会议 3 分钟
./bin/echo-minutes -d 5 -out out                 # 指定纪要输出目录
```

flag：`-d`（时长分钟，默认 3）、`-out`（输出目录，默认 `out`）、`-seed`（echo 开场白）、`-url`（会议模式）。

- **echo 模式（默认）**：打开 browser-mcp 自带 `/pages/echo.html`（麦克风回环页），
  TTS 说话 → 回环 → ASR 识别自己 → feino 回复 → 下一轮说出回复。
  录音用**独立 MCP 客户端**先开录音（1s 提前量 + 语音时长 + 1.5s 收尾），
  0.8s 后再注入播放，避免砍头；
- **会议模式（-url）**：视觉入会（含串流页上行旁路安装）→ 正式语音闭环；
  入会后自动截图存档 `out/joined-<时间戳>.png`；
- 两种模式结束后写 `out/minutes-<时间戳>.md`：元信息（会议地址/会话/起止/轮次）
  + 逐轮记录（TTS 说 / ASR 听到 / feino 回复）+ feino 生成的纪要总结。

## 7. gen-speaker：单独准备测试会议页

```bash
./bin/gen-speaker
# 输出 page_url 与各 speaker 语音 URL
```

按 `SPEAKER_SCRIPT`（`scripts/speaker.json`：room_title + 多段 {name, text}）逐段
TTS 合成 WAV（存 `out/speaker-NN.wav`），`media_upload` 上传，渲染
`web/meeting.html` 占位符后上传页面。orchestrator 在「未指定网址」时自动执行同样流程。

## 8. 冒烟自检

```bash
# browser-mcp 健康（期望 devices_ready / browser_running 为 true）
curl -s -H "Authorization: Bearer $(cat token.txt)" http://127.0.0.1:8765/api/status

# feino 冒烟
grpcurl -plaintext -d '{"method":"answer","text":"你好","session_id":"smoke"}' \
  127.0.0.1:50052 mediator.LlmService/Generate

# ASR / TTS 冒烟（各自仓库自带样例）
cd /mnt/d/vit/asr && ./build/tests/test_once tests/samples/2-zh-en.wav
cd /mnt/d/vit/tts && ./build/tests/grpc_smoke_test localhost:50061 \
   keys/jwt_private.pem "你好世界" /tmp/tts_smoke.wav

# 编排器链路自检
./bin/orchestrator --speak-only "链路自检"      # TTS→注入
./bin/echo-minutes -d 1                          # 全链路 echo 自循环 1 分钟

# 串流页视觉入会冒烟（不起控制台也可直接看日志）
bash scripts/test-tightscreen.sh
```

## 9. 排障速查

### 9.1 会议里听不到 AI 发言（TightScreen 场景）

按此顺序排查：

1. **旁路是否装上**：编排器日志应有 `mic uplink bypass installed frames_sent=N`；
   没有则看是否有 `上行旁路无音频帧发出` 报错；
2. **`__upSent` 是否增长**：`python3 scripts/uplink-own.py stat`
   （`sent` 持续递增说明页面在发帧；不增长用 `python3 scripts/uplink-own.py start` 手工装一次再观察）；
3. **手机媒体音量**：链路末端是 App 扬声器外放 → 空气耦合 → 物理麦克风，
   手机媒体音量太小或静音会直接导致会议里听不到；
4. 隧道是否存活：`bash scripts/diag-tight.sh` 看 18000/18010 端口与 tunnel.py 进程；
5. 页面自带采集本来就无效（0 帧），不要指望 `#btnMic`；页面 #btnMic 状态不影响旁路。

### 9.2 其他常见问题

| 现象 | 检查 |
|---|---|
| MCP 401 / token 无效 | 重新签发：`cd /mnt/d/agent/browser-mcp && ./build/browser-mcp token issue --subject meeting --expires 365d --out /mnt/d/agent/meeting/token.txt`；`~/.browser-mcp` 清理后必须重签 |
| Chrome 反复崩溃 / 截图持续失败 | `bash scripts/restart-browser.sh`（清 profile + 重启 + 重签 token）；编排器侧截图失败会重试 3 次并自动 reload 页面；勿用 `xvfb-run --headed`（Xauthority 不传递导致崩溃），用默认 headless=new |
| `devices_ready:false` | PulseAudio 未就绪，看 `/tmp/meeting-logs/browser.log` |
| 录到静音 / ASR 一直空 | 确认已入会且页面在发声（测试页 join 后才播模拟语音）；PCM < 32000 字节（≈1s）会被跳过；`parec` 直测虚拟扬声器 monitor |
| 视觉 API EOF / 空响应 / 非法 JSON | 编排器每轮自动重试 1 次并降级 wait，可自愈；持续失败检查 `VISION_API_KEY` / `VISION_MODEL` 是否支持图片；`scripts/test-vision-api.sh` 单独验证 |
| 视觉循环卡在连接页 | 多为模型反复点 `#connectBtn`：`tightScreenStatus` 会否决 done；看日志 `visual done rejected` |
| 串流断连 | 页面会 1s 一次自动重连，编排器容忍 8s；超过则入会失败。检查 `start-tunnel.sh` 隧道与 adb forward |
| feino 连不上 | 确认启动时 `GRPC_ADDR=:50052`（与 ASR 50051 冲突）；`ss -tlnp \| grep 50052` |
| TTS 报错 | 确认 `LD_LIBRARY_PATH` 含 sherpa lib、`TTS_LOCAL_MODEL_DIR` 正确（start-all.sh 已内置） |
| 页面 404 | media id 每轮运行都会变：重新跑 orchestrator / gen-speaker 上传并 navigate |
| HTTP 模式 start 返回 409 | 会议已在运行，先 stop |

## 10. 运行产物

| 路径 | 内容 |
|---|---|
| `out/minutes-<时间戳>.md` | echo-minutes 会议纪要（两种模式） |
| `out/joined-<时间戳>.png` | echo-minutes 会议模式入会后截图 |
| `out/meeting.html` / `out/speaker-NN.wav` | 渲染后的会议页 / 模拟参会人语音（上传源文件） |
| `joined.png`（browser-mcp 媒体目录） | orchestrator 入会后截图（经 `screenshot save`） |
| `/tmp/meeting-logs/*.log` | 各依赖服务与隧道日志 |
