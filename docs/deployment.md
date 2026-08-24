# 环境准备、构建、启动与排障（docs/deployment.md）

开发与运行环境统一为 **WSL2 Ubuntu 22.04**（本机 WSL IP `172.22.17.227`）。

## 1. 已核实的环境事实（2026-08-21）

| 项 | 位置 | 状态 |
|---|---|---|
| Go 工具链 | `/mnt/d/agent/feino/.tools/go`（无系统 go） | ✓ 可用 |
| feino 二进制 | `/mnt/d/agent/feino/bin/feino-server` | ✓ 已构建 |
| ASR 二进制 | `/mnt/d/vit/asr/build/asr_server` | ✓ 已构建 |
| ASR 模型 | `/home/hubinix/build/models/{paraformer-zh,silero_vad.onnx,eres2net/model.onnx,gtcrn_simple.onnx,voiceprints.db}` | ✓ |
| ASR sherpa 库 | `/mnt/d/vit/asr/build/deps/sherpa-onnx-v1.13.4-linux-x64-shared/lib` | ✓ |
| TTS 二进制 | `/mnt/d/vit/tts/build/tts_server` | ✓ 已构建 |
| TTS 模型 | `/mnt/d/vit/tts/models/vits-piper-zh_CN-huayan-medium` | ✓ |
| TTS sherpa 库 | `/mnt/d/vit/tts/deps/sherpa-onnx-v1.13.4/lib` | ✓ |
| browser-mcp 二进制 | `/mnt/d/agent/browser-mcp/build/browser-mcp`（ELF） | ✓ 已构建 |
| Chrome / ffmpeg / espeak-ng / xvfb | `/usr/bin/` | ✓ |
| DISPLAY | 空 | 需 xvfb-run |
| protoc（WSL apt） | 3.12.4 | 够用 |
| protoc（WinGet，跨调） | `/mnt/c/Users/hubinix/AppData/Local/Microsoft/WinGet/Packages/Google.Protobuf_.../protoc.exe` | 35.0 |
| protoc-gen-go 插件 | 无 | 需 `go install` |

## 2. 一次性环境准备

```bash
# 1) protoc Go 插件（用 feino 自带工具链）
export PATH=/mnt/d/agent/feino/.tools/go/bin:$PATH
export GOPATH=/mnt/d/agent/feino/.gopath
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.6
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
export PATH=$GOPATH/bin:$PATH        # protoc-gen-go 所在

# 2) 生成 asr/tts Go 桩（scripts/gen-stubs.sh 封装）
#    使用 WSL protoc（或跨调 Windows protoc 35）
```

## 3. 构建编排器

```bash
cd /mnt/d/agent/meeting
export PATH=/mnt/d/agent/feino/.tools/go/bin:$PATH
go mod download
bash scripts/build.sh                 # go build ./cmd/... → bin/
```

> go.mod 通过 `replace feino => /mnt/d/agent/feino` 复用 feino 的 `gen/agentv1` 桩，
> 不需要复制或重新生成 feino 的 proto。

## 4. 一键启动全部服务（scripts/start-all.sh）

| 步骤 | 命令 |
|---|---|
| 1. ASR | `bash /mnt/d/vit/asr/scripts/run.sh`（默认 0.0.0.0:50051，模型路径已内置） |
| 2. TTS | `cd /mnt/d/vit/tts && TTS_LOCAL_ENABLED=true TTS_LOCAL_BACKEND=sherpa TTS_LOCAL_MODEL_DIR=$PWD/models/vits-piper-zh_CN-huayan-medium LD_LIBRARY_PATH=$PWD/deps/sherpa-onnx-v1.13.4/lib:$LD_LIBRARY_PATH GRPC_BIND=0.0.0.0:50061 ./build/tts_server` |
| 3. feino | `cd /mnt/d/agent/feino && source config.env && GRPC_ADDR=:50052 ./bin/feino-server`（**端口覆盖**，避开 ASR 50051） |
| 4. browser-mcp | `cd /mnt/d/agent/browser-mcp && ./build/browser-mcp start --port 8765`（**headless=new 默认模式**；本机实测 headless 下音频环回可用，官方 e2e 25 项全过。**不要用 `xvfb-run --headed`**：WSLg `:0` 不可靠且 xvfb-run 的 Xauthority 不会传给 Chrome） |
| 5. JWT | `cd /mnt/d/agent/browser-mcp && ./build/browser-mcp token issue --subject meeting --expires 365d --out /mnt/d/agent/meeting/token.txt` |
| 6. 自检 | 见 §5 |

`start-all.sh` 用 `nohup ... &` 后台拉起，日志写入 `/tmp/meeting-{asr,tts,feino,browser}.log`；
各服务健康检查通过后才返回 0。

### 从 Windows 浏览器访问控制台

编排器运行在 WSL 内，Windows 侧 `127.0.0.1` 不是 WSL：

- **方式 A（推荐，免管理员）**：直接访问 `http://<WSL_IP>:8080`（如 `http://172.22.17.227:8080`）；
- **方式 B（portproxy，需 UAC 确认一次）**：`bash scripts/portproxy.sh 8080 8765`，
  之后 Windows 浏览器用 `http://127.0.0.1:8080` 即可（8765 用于打开媒体/截图 URL）。
  WSL 重启后 IP 会变化，重跑一次刷新；`bash scripts/start-all.sh --portproxy` 可顺带执行。

## 5. 启动自检（冒烟）

```bash
# browser-mcp
curl -s -H "Authorization: Bearer $(cat /mnt/d/agent/meeting/token.txt)" \
     http://127.0.0.1:8765/api/status
# 期望 {"browser_running":true,"devices_ready":true,...}

# ASR
cd /mnt/d/vit/asr && ./build/tests/test_once tests/samples/2-zh-en.wav
# TTS
cd /mnt/d/vit/tts && ./build/tests/grpc_smoke_test localhost:50061 \
   keys/jwt_private.pem "你好世界" /tmp/tts_smoke.wav
# feino
grpcurl -plaintext -d '{"method":"answer","text":"你好","session_id":"smoke"}' \
   127.0.0.1:50052 mediator.LlmService/Generate
```

## 6. 运行编排器

```bash
cd /mnt/d/agent/meeting
source config.env                      # 或 export 覆盖
./bin/orchestrator                     # 默认 HTTP 模式：打开 http://127.0.0.1:8080 人工输入网址并点击开始（Ctrl-C 退出）
./bin/orchestrator --url https://...   # CLI 模式：直接操作指定会议网址，前台运行
./bin/orchestrator --http :18080       # 换端口起 HTTP 控制服务
./bin/orchestrator --url "" --dry-run  # 自动测试页 + 只跑 ASR→feino，不合成不注入
./bin/orchestrator --speak-only "你好，我是 AI 参会者"   # 只测 TTS→注入
./bin/orchestrator --no-voice          # 只做视觉入会
```

HTTP 模式退出（Ctrl-C）时自动：停止会议（若有）、`feino end_session`、截图留档到 `out/final.png`。

## 7. 排障速查

| 现象 | 检查 |
|---|---|
| MCP 401 / token 无效 | 重新 `token issue`；`browser-mcp token verify`（`~/.browser-mcp` 被清后必须重新签发） |
| Chrome 反复崩溃（`X connection error` / zygote 挂） | 曾因 `xvfb-run` 的 Xauthority 未传给 Chrome 导致；用 headless 默认模式 + `BROWSER_CLEAN_PROFILE=true` 清理损坏 profile（scripts/restart-browser.sh） |
| `devices_ready:false` | PulseAudio 启动失败，看 `/tmp/meeting-logs/browser.log`；`pactl` 用私有实例（`PULSE_SERVER=unix:$HOME/.browser-mcp/pulse-runtime/pulse/native`） |
| 录到静音 | 页面是否 join 后持续播放；`parec --device=vadk_spk_<id>.monitor` 直测；确认 Chrome 非崩溃 |
| 注入听不到（页面无 mic_input） | **页面 WebAudio 图必须连到 destination 才被渲染**（见 meeting-page.md §7 静音增益保活）；`inject_audio wait=true` 阻塞说明在播 |
| ASR 返回空 | 音频 <1s；采样率非 16k；检查 WAV 头剥离是否正确（`record_browser_audio` 自带头） |
| feino 连不上 | 确认启动时 `GRPC_ADDR=:50052`；`ss -tlnp | grep 50052` |
| 视觉 LLM 间歇 `context canceled` | 多为测试 `timeout` 的 SIGTERM 所致；编排器已内置 3 次重试 + 降级 wait |
| 页面 404 | media 上传 id 变化：每轮运行重新 upload 并 navigate |
| TTS 报错 | 确认 `LD_LIBRARY_PATH` 含 sherpa lib；`TTS_LOCAL_MODEL_DIR` 路径正确；`GRPC_AUTH_ENABLED=false` |

## 8. 已知边界

- MiniMax-M3 视觉能力未验证：`VISION_MODEL` 需替换为支持图片的模型（如 MiniMax-VL 或 OpenAI 兼容模型）时，仅改配置不改代码；
- `record_browser_audio` 捕获整浏览器输出：多个模拟说话人同时播放会混音，ASR 输出为混合文本（模拟真实会议，可接受）；
- ASR 说话人识别（speaker_id）本仓库暂不使用（未注册声纹），只取 `full_text`；
- 模拟参会人台词为固定脚本（`scripts/speaker.json`），如需真实会议场景可替换台词或改用浏览器播放真实音频源。
