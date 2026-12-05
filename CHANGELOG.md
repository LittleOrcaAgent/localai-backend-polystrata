# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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
