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
name: qwen4-35b-a3b
backend: polystrata
load_timeout: 40m
options:
  - context:16384
  - vision:yes
  - gpu:0
  - data_dir:/models/polystrata-data
parameters:
  model: Qwen4-35B-A3B-GGUF/UD-IQ2_XS/Qwen4-35B-A3B-UD-IQ2_XS-00001-of-00002.gguf
template:
  chat_message: '{{.Content}}'
  use_tokenizer_template: false
```

`parameters.model` 就是模型文件。单个 GGUF、分片里的第一片、或者装着全部分片的目录，三种写法都一样：后端取文件所在的目录，让 PolyStrata 去读 GGUF 头部，这样它不需要认识模型名。同目录下的分片会被一起收进来。

`data_dir` 是 PolyStrata 存放预处理产物的目录，必须可写。

放在该目录下、名字是 PolyStrata 期望的那个图片编码器，不用额外配置就能认到：Qwen4 是 `mmproj-BF16.gguf`，Inkling 2 Mini 是 `mmproj-F16.gguf`。

### 本后端读取的 options

| option | 含义 |
| --- | --- |
| `family` | 模型家族，想钉死时用 |
| `size` | 量化档，想钉死时用 |
| `context` | 上下文窗口 |
| `kv` | KV 缓存类型：`fp8`、`int8`、`q8_0`、`q4_0`、`k8v4` |
| `vision` | `yes`、`no`、`gpu` 或 `cpu` |
| `gpu` | 显卡序号，或列表 |
| `inkling_small_card` | Inkling 2 Mini 的 `on` / `off` |
| `data_dir` | 预处理包与运行配置的位置 |
| `vision_tokens` | 单张图片最多转成多少 token |
| `mtp` | `on` / `off`：模型自带的草稿层 |
| `basinkv` | `on`：稀疏 KV 卸载，只在支持的家族上生效 |
| `vram_reserve_mib` | 专家缓存旁边留出的显存 |
| `drafter` | `mtp`、`dflash2` 或 `dfly2` |
| `parallel` | 同时服务的请求数 |
| `app` | PolyStrata 源码树，不在二进制旁边时用 |
| `python` | 解释器，不用自带那个时用 |
| `model_path` | 模型目录，`parameters.model` 没指定时用 |

### PolyStrata 自己的调优参数

下面这些原样交给 `setup.py`：值由它校验，能不能用由它按实际起的模型判断。option 一律写下划线。

| option | 对应的 setup.py 参数 |
| --- | --- |
| `warm_start` | `--warm-start [FILE]`：写 `on` 就是裸开关，也可以给一个已保存的请求文件 |
| `draft_vocab` | `--draft-vocab`：`cjk`、`en`、`cyrillic`、`fr`、`latin` 或 `arabic` |
| `kv_streaming` | `--kv-streaming`：`auto`、`on` 或 `off` |
| `low_ram` | `--low-ram`：`auto`、`on`、`off`、`resident` 或 `mmap` |
| `resident_budget_gib` | `--resident-budget-gib`：常驻内存的专家 GiB 数 |
| `gpus` | `--gpus`：共用一个模型的几张卡，如 `0,1` 或 `all` |
| `gpu_roles` | `--gpu-roles`：`1=main,0=helper` |
| `layer_split` | `--layer-split`：后面每张卡从第几层开始 |
| `replicas` | `--replicas`：独立引擎数，每组分一张（组）卡 |
| `replica_profile` | `--replica-profile`：一张卡一个引擎放在服务后面 |
| `no_remote_expert_opt` | `--no-remote-expert-opt` |
| `experimental_speed_projection` | `--experimental-speed-projection`：`on`、`off` 或 GGUF 路径 |
| `basinkv_resident` | `--basinkv-resident`：BasinKV 显存热区预算（token） |
| `basinkv_cap` | `--basinkv-cap`：每头每步最多接入的冷块数 |
| `basinkv_index` | `--basinkv-index`：`quest` 或 `sphere` |
| `basinkv_kv_quant` | `--basinkv-kv-quant`：`int8` 或 `wht_int4` |
| `basinkv_alpha` | `--basinkv-alpha`：Quest 收缩盒半径权重 |
| `basinkv_beta` | `--basinkv-beta`：SphereIndex 子空间半径权重 |

某个参数对它起的这个模型不适用时，由 PolyStrata 自己丢掉并给提示，本后端不替它判断。

`family` 与 `size` 可以不写：不写就由 GGUF 头部决定。写了 PolyStrata 会拿这对值去核对头部，对不上就明确报错停下。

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
