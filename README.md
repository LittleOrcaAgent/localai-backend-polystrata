# localai-backend-polystrata

A [LocalAI](https://github.com/mudler/LocalAI) gRPC backend for [PolyStrata](https://github.com/simplexai-labs/PolyStrata).

PolyStrata ships its own OpenAI- and Anthropic-compatible HTTP server that covers every model family it runs. This backend starts that server on a loopback port and forwards LocalAI's requests to it, so no family, tokenizer or chat template is reimplemented here.

The image carries its own CPython with the runtime wheels, the PolyStrata tree and the ready-made `strata-poly` engine. Nothing is installed or downloaded while a model loads.

## Install it

LocalAI unpacks a backend image into `/backends/<name>` and runs `run.sh` there, as a process inside LocalAI's own rootfs. Unpack this one next to the others:

```sh
podman create --name polystrata-backend \
  ghcr.io/littleorcaagent/localai-backend-polystrata:latest-gpu-nvidia-cuda-13
podman cp polystrata-backend:/. \
  "$(podman volume inspect localai_backends --format '{{.Mountpoint}}')/polystrata"
podman rm polystrata-backend
```

LocalAI runs backends as its own user (uid 10001 by default), and it writes a run config into `app/terminal/` while a model starts. `podman cp` leaves the files owned by root, so hand them over:

```sh
podman exec -u 0 localai chown -R localai:localai /backends/polystrata
podman exec -u 0 localai chmod -R a+rX /backends/polystrata
```

Without this a model load stops with `PermissionError: '/backends/polystrata/app/terminal/strata-<model>.json.tmp'`. Replace the uid and gid with the ones LocalAI runs as, when it is not 10001.

## Use it

A model that runs on PolyStrata names the family and the size, and points at the folder holding the GGUF files:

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

`family` and `size` name the model; `terminal/setup.py --help` in the PolyStrata source lists all of them. `data_dir` is where PolyStrata keeps the packs it prepares, and it must be writable.

The model's folder is the parent of `parameters.model`, so a picture encoder placed beside the GGUF files is found without further configuration.

### Options this backend reads

| Option | Meaning |
| --- | --- |
| `family` | the model family |
| `size` | the quantization |
| `context` | the context window |
| `kv` | the KV cache type: `fp8`, `int8`, `q8_0`, `q4_0`, `k8v4` |
| `vision` | `yes`, `no`, `gpu` or `cpu` |
| `gpu` | the card index, or a list |
| `inkling_small_card` | `on` or `off` for Inkling 2 Mini |
| `data_dir` | where prepared packs and run configs live |
| `vision_tokens` | the most tokens one picture becomes |
| `app` | the PolyStrata tree, when it is not beside the binary |
| `python` | the interpreter, when it is not the bundled one |
| `model_path` | the GGUF folder, when `parameters.model` does not name it |

### LocalAI fields this backend reads

Where LocalAI has a field of its own, it is used instead of an option:

| Field | Effect |
| --- | --- |
| `context_size` | the context window |
| `reasoning_effort` | the thinking level sent with each request |
| `reasoning.disable` | turns thinking off |
| `chat_template_kwargs` | `reasoning_budget_tokens`, `reasoning_effort`, `enable_thinking` |
| `parameters.max_tokens` | the default output cap |
| `limit_mm_per_prompt` | how many images one request may carry |
| `rope_scaling`, `rope_freq_scale` | passed to PolyStrata's setup |
| `load_timeout` | the load budget; reported progress extends it |

## Requirements

- An NVIDIA GPU LocalAI can see, compute capability 7.5 or newer
- Driver 580 or newer: the engine is built with CUDA 13.0
- A CPU with AVX2
- LocalAI's own rootfs provides the CUDA libraries; this image carries none

## Build it

```sh
cd backend && go build -o ../polystrata-backend . && cd ..

POLYSTRATA_SRC=/path/to/PolyStrata \
POLYSTRATA_ENGINE=/path/to/engine-package \
POLYSTRATA_BACKEND="$PWD" \
POLYSTRATA_PBS=/path/to/cpython.tar.gz \
./build.sh
```

`build.sh` assembles the build context from those roots and builds the image. `--load` also unpacks it into the LocalAI backend volume, staged as `polystrata.new`; swapping it in is a separate step, and the ownership fix above applies there too.

The CPython archive is the standalone build the PolyStrata release's own Terminal package uses; `Dockerfile` pins its SHA-256.

## Licence

The image packs PolyStrata and its engine, both MIT. See each upstream repository for the model weights and their own terms.
