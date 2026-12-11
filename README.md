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

`parameters.model` is the model file. A single GGUF, the first shard of a split one, or the folder holding them all work alike: the backend takes the file's folder and lets PolyStrata read the GGUF header, which is how it finds the model without a name it would have to recognise. Shards beside the file are picked up together.

`data_dir` is where PolyStrata keeps what it prepares, and it must be writable.

A picture encoder placed in that folder is found without further configuration when it carries the name PolyStrata expects: `mmproj-BF16.gguf` for Qwen4, `mmproj-F16.gguf` for Inkling 2 Mini.

### Options this backend reads

| Option | Meaning |
| --- | --- |
| `family` | the model family, when you want to pin it |
| `size` | the quantization, when you want to pin it |
| `context` | the context window |
| `kv` | the KV cache type: `fp8`, `int8`, `q8_0`, `q4_0`, `k8v4` |
| `vision` | `yes`, `no`, `gpu` or `cpu` |
| `gpu` | the card index, or a list |
| `inkling_small_card` | `on` or `off` for Inkling 2 Mini |
| `data_dir` | where prepared packs and run configs live |
| `vision_tokens` | the most tokens one picture becomes |
| `mtp` | `on` or `off`: the model's embedded draft layer |
| `basinkv` | `on`: sparse KV offload, on the families that support it |
| `vram_reserve_mib` | VRAM kept free beside the expert cache |
| `drafter` | `mtp`, `dflash2` or `dfly2` |
| `parallel` | requests served at once |
| `app` | the PolyStrata tree, when it is not beside the binary |
| `python` | the interpreter, when it is not the bundled one |
| `model_path` | the model folder, when `parameters.model` does not name it |

### PolyStrata's own tuning flags

These reach `setup.py` unchanged: it validates each value and decides whether the model it started can use it. Write the option with underscores, as below.

| Option | setup.py flag |
| --- | --- |
| `warm_start` | `--warm-start [FILE]`: `on` for the bare switch, or a saved request file |
| `draft_vocab` | `--draft-vocab`: `cjk`, `en`, `cyrillic`, `fr`, `latin` or `arabic` |
| `kv_streaming` | `--kv-streaming`: `auto`, `on` or `off` |
| `low_ram` | `--low-ram`: `auto`, `on`, `off`, `resident` or `mmap` |
| `resident_budget_gib` | `--resident-budget-gib`: GiB of experts kept in RAM |
| `gpus` | `--gpus`: the cards sharing one model, such as `0,1` or `all` |
| `gpu_roles` | `--gpu-roles`: `1=main,0=helper` |
| `layer_split` | `--layer-split`: where each later card's layers start |
| `replicas` | `--replicas`: independent engines, one per group of cards |
| `replica_profile` | `--replica-profile`: one engine per card behind the server |
| `no_remote_expert_opt` | `--no-remote-expert-opt` |
| `experimental_speed_projection` | `--experimental-speed-projection`: `on`, `off` or a GGUF path |
| `basinkv_resident` | `--basinkv-resident`: BasinKV hot-slab budget in tokens |
| `basinkv_cap` | `--basinkv-cap`: cold blocks admitted per head per step |
| `basinkv_index` | `--basinkv-index`: `quest` or `sphere` |
| `basinkv_kv_quant` | `--basinkv-kv-quant`: `int8` or `wht_int4` |
| `basinkv_alpha` | `--basinkv-alpha`: Quest shrunk-box radius weight |
| `basinkv_beta` | `--basinkv-beta`: SphereIndex subspace radius weight |

A flag PolyStrata does not offer for the model it started is dropped there with its own warning, not here.

`family` and `size` are optional: leave them out and the GGUF header decides. Set them and PolyStrata checks the pair against that header, stopping with a clear message when they disagree.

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
