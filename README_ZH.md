# localai-backend-polystrata

[PolyStrata](https://github.com/simplexai-labs/PolyStrata) 的 [LocalAI](https://github.com/mudler/LocalAI) gRPC 后端。

PolyStrata 自带一套兼容 OpenAI 与 Anthropic 的 HTTP 服务，覆盖它支持的全部模型家族。这个后端把那套服务起在回环端口上，把 LocalAI 的请求转过去，所以这里不重写任何家族、分词或对话模板。

镜像自带 CPython 与运行期依赖、PolyStrata 源码树和预编译的 `strata-poly` 引擎。加载模型时什么都不装、什么都不下。

## 安装

LocalAI 会把后端镜像解包到 `/backends/<名字>`，然后在那里跑 `run.sh`，进程用的是 LocalAI 自己的 rootfs。把它解到别的后端旁边：

```sh
podman create --name polystrata-backend \
  ghcr.io/littleorcaagent/localai-backend-polystrata:latest-gpu-nvidia-cuda-13
podman cp polystrata-backend:/. \
  "$(podman volume inspect localai_backends --format '{{.Mountpoint}}')/polystrata"
podman rm polystrata-backend
```

LocalAI 以自己的用户身份（默认 uid 10001）跑后端，模型启动时会往 `app/terminal/` 写运行配置。`podman cp` 解出来的文件属主是 root，所以要交出去：

```sh
podman exec -u 0 localai chown -R localai:localai /backends/polystrata
podman exec -u 0 localai chmod -R a+rX /backends/polystrata
```

不做这一步，加载模型会停在 `PermissionError: '/backends/polystrata/app/terminal/strata-<模型名>.json.tmp'`。LocalAI 不是以 10001 运行时，把 uid 和 gid 换成它实际的。

## 使用

跑在 PolyStrata 上的模型要写家族和量化档，并指向放 GGUF 文件的目录：

```yaml
name: inkling-2-mini
backend: polystrata
load_timeout: 30m
options:
  - family:inkling
  - size:UD-Q2_K_XL
  - context:64000
  - kv:fp8
  - vision:yes
  - gpu:0
  - inkling_small_card:off
  - data_dir:/models/polystrata-data
parameters:
  model: inkling/Inkling-2-Mini-UD-Q2_K_XL.gguf
template:
  chat_message: '{{.Content}}'
  use_tokenizer_template: false
```

`family` 与 `size` 指定模型，完整列表见 PolyStrata 源码里 `terminal/setup.py --help`。`data_dir` 是 PolyStrata 存放预处理包的目录，必须可写。

模型目录就是 `parameters.model` 的父目录，所以放在 GGUF 旁边的图片编码器不用额外配置就能认到。

### 本后端读取的 options

| option | 含义 |
| --- | --- |
| `family` | 模型家族 |
| `size` | 量化档 |
| `context` | 上下文窗口 |
| `kv` | KV 缓存类型：`fp8`、`int8`、`q8_0`、`q4_0`、`k8v4` |
| `vision` | `yes`、`no`、`gpu` 或 `cpu` |
| `gpu` | 显卡序号，或列表 |
| `inkling_small_card` | Inkling 2 Mini 的 `on` / `off` |
| `data_dir` | 预处理包与运行配置的位置 |
| `vision_tokens` | 单张图片最多转成多少 token |
| `app` | PolyStrata 源码树，不在二进制旁边时用 |
| `python` | 解释器，不用自带那个时用 |
| `model_path` | GGUF 目录，`parameters.model` 没指定时用 |

### 本后端读取的 LocalAI 字段

LocalAI 自己有对应字段的，优先用它，不必写 option：

| 字段 | 作用 |
| --- | --- |
| `context_size` | 上下文窗口 |
| `reasoning_effort` | 每次请求带的思考档位 |
| `reasoning.disable` | 关掉思考 |
| `chat_template_kwargs` | `reasoning_budget_tokens`、`reasoning_effort`、`enable_thinking` |
| `parameters.max_tokens` | 默认输出上限 |
| `limit_mm_per_prompt` | 单次请求最多几张图 |
| `rope_scaling`、`rope_freq_scale` | 传给 PolyStrata 的 setup |
| `load_timeout` | 加载预算，有进度上报就自动续期 |

## 要求

- LocalAI 能看到一块 NVIDIA 显卡，计算能力 7.5 或更高
- 驱动 580 或更新：引擎用 CUDA 13.0 编译
- 支持 AVX2 的 CPU
- CUDA 库由 LocalAI 自己的 rootfs 提供，这个镜像里不带

## 构建

```sh
cd backend && go build -o ../polystrata-backend . && cd ..

POLYSTRATA_SRC=/path/to/PolyStrata \
POLYSTRATA_ENGINE=/path/to/engine-package \
POLYSTRATA_BACKEND="$PWD" \
POLYSTRATA_PBS=/path/to/cpython.tar.gz \
./build.sh
```

`build.sh` 按这几个路径拼出构建上下文再出镜像。加 `--load` 还会顺手解包到 LocalAI 的后端卷，落在 `polystrata.new`；换上去是另一步，上面那条属主修正同样适用。

CPython 压缩包用的是 PolyStrata 发布版自带 Terminal 包所用的那个独立构建，SHA-256 钉在 `Dockerfile` 里。

## 许可

镜像打包了 PolyStrata 与它的引擎，都是 MIT。模型权重及其条款见各自的上游仓库。
