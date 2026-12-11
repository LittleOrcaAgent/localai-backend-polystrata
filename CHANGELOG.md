# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- PolyStrata's own tuning flags reach `setup.py` from a model's options: `warm_start`, `draft_vocab`, `kv_streaming`, `low_ram`, `resident_budget_gib`, `gpus`, `gpu_roles`, `layer_split`, `replicas`, `replica_profile`, `no_remote_expert_opt`, `experimental_speed_projection` and the six `basinkv_*` knobs. The backend passes them unchanged and `setup.py` validates each value, so a flag PolyStrata does not offer for the model it started is dropped there with its own warning.

### Changed

- The image builds on PolyStrata 0.2.20-poly.13. `--kv nvfp4` is accepted for Qwen4 without a local patch: the release takes it in `setup.py` and gates it on an NVIDIA card from Ampere on. The engine adds `--dmtp` and multi-segment `--batch` windows.

### Fixed

- A picture LocalAI hands over as bare base64 no longer depends on its first byte: JPEG payloads start with `/9j/`, which the old path test read as an absolute file path, so they reached PolyStrata unprefixed and it answered 400.

## [0.2.0] - 2026-12-05

### Added

- PolyStrata 0.2.20-poly.10, with Qwen4-35B-A3B among the models it runs.
- `mtp`, `basinkv`, `vram_reserve_mib`, `drafter` and `parallel` reach PolyStrata's setup.
- `limit_mm_per_prompt`, `rope_scaling` and `rope_freq_scale` are read from LocalAI's model fields.

### Changed

- `parameters.model` alone is enough: a single GGUF, the first shard of a split one or the folder holding them all are treated alike, and PolyStrata reads the GGUF header to find the model instead of matching a file name. `family` and `size` become optional pins that PolyStrata checks against that header.
- `load_timeout` replaces the backend's own ready timeout, so reported load progress extends LocalAI's budget.

### Fixed

- Thinking text no longer arrives empty when LocalAI asks for a stream: reasoning reaches the client and empty chunks are dropped.
- Pictures reach PolyStrata's encoder: LocalAI hands back bare base64, which now gets its data URL back before it is forwarded.

## [0.1.1] - 2026-12-05

### Fixed

- The README now gives the ownership step an unpacked backend needs. LocalAI writes a run config into `app/terminal/` as its own user, and a backend unpacked with `podman cp` is owned by root, so a model load stopped with a `PermissionError`.

## [0.1.0] - 2026-12-05

### Added

- A LocalAI gRPC backend that forwards to PolyStrata's own HTTP server, so every model family PolyStrata runs is available without reimplementing a tokenizer or chat template.
- The image carries its own CPython with the runtime wheels, the PolyStrata tree and the ready-made `strata-poly` engine, so a model load installs and downloads nothing.
- Image input: OpenAI `image_url` parts reach PolyStrata's picture encoder.
- Thinking controls: `reasoning_effort`, `reasoning.disable` and the thinking budget in `chat_template_kwargs`.
- Context, rope scaling and the image count per request are read from LocalAI's own model fields.
