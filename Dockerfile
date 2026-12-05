# syntax=docker/dockerfile:1
# The LocalAI gRPC backend for PolyStrata.
#
# LocalAI unpacks a backend image into /backends/<name> and starts run.sh there,
# as a process inside LocalAI's own rootfs.  That rootfs is Ubuntu 24.04 with no
# pip and no numpy, which is why PolyStrata's setup step failed there.  So this
# image carries everything it needs and installs nothing at run time: its own
# CPython with the runtime wheels, the PolyStrata tree and the engine.
#
# The final image is scratch: it is a file container, and the shell that starts
# run.sh comes from LocalAI's rootfs, the way every other backend image works.

ARG BASE_IMAGE=docker.io/library/ubuntu:24.04

FROM ${BASE_IMAGE} AS builder

ARG POLYSTRATA_VERSION
ARG PYTHON_SHA256=5864001bf969db329fadc2b654c4878c6027d170c6bd77e28f88666260bcaf63

ENV DEBIAN_FRONTEND=noninteractive \
    PYTHONUNBUFFERED=1 \
    PYTHONNOUSERSITE=1 \
    LANG=C.UTF-8 \
    PYTHONDONTWRITEBYTECODE=1

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates libgomp1 libatomic1 libnuma1 zlib1g \
 && rm -rf /var/lib/apt/lists/*

WORKDIR /out

# The standalone CPython, pinned to the interpreter the PolyStrata release's own
# Terminal archive carries (tools/packaging/package_terminal.py, PYTHON_PINS).
COPY pbs/cpython.tar.gz /tmp/cpython.tar.gz
RUN printf '%s  /tmp/cpython.tar.gz\n' "${PYTHON_SHA256}" | sha256sum -c - \
 && tar -xzf /tmp/cpython.tar.gz -C /out \
 && rm /tmp/cpython.tar.gz \
 && /out/python/bin/python3 -V

# The PolyStrata tree.  It carries the engine sources on purpose: setup.py
# fingerprints them, and an engine whose BUILD.json matches is never fetched.
COPY app /out/app

# The runtime wheels, straight from the release's own pinned requirements.
RUN /out/python/bin/python3 -m pip install \
      --no-cache-dir --disable-pip-version-check --no-compile \
      -r /out/app/terminal/requirements.txt \
      -r /out/app/terminal/requirements-monitor.txt

# The record that makes setup.py's pip step a no-op: it reads this stamp under
# sys.prefix and stops when every requirement it wants is already in it.
COPY seed-pip.py /tmp/seed-pip.py
RUN /out/python/bin/python3 /tmp/seed-pip.py /out/app/terminal && rm /tmp/seed-pip.py

COPY polystrata-backend run.sh /out/

# Everything the runtime needs must be in the image, so the checks run here,
# where there is a shell: the wheels import, the stamp matches this system, both
# engines resolve every library but the GPU driver's, and run.sh is valid.
RUN set -eu; \
    /out/python/bin/python3 -c "import numpy, jinja2, regex, yaml, tqdm, requests, PIL, psutil, textual"; \
    /out/python/bin/python3 - <<'PY'
import json, sys
from pathlib import Path
stamp = Path(sys.prefix) / ".strata-pip.json"
marker = stamp.with_name(stamp.name + ".os")
assert stamp.is_file(), "no %s" % stamp
assert marker.read_text().strip() == sys.platform, "%s names another system" % marker
built = set(json.loads(stamp.read_text()))
want = set()
for name in ("requirements.txt", "requirements-monitor.txt"):
    for raw in (Path("/out/app/terminal") / name).read_text().splitlines():
        line = raw.split("#", 1)[0].strip()
        if line:
            want.add(line)
missing = want - built
assert not missing, "the setup step would run pip for: %s" % sorted(missing)
print("setup.py's pip step is skipped;", len(built), "requirements recorded")
PY

RUN set -eu; \
    engine=/out/app/terminal/engine-poly; \
    test -x "$engine/strata-poly" || { echo "the image carries no engine"; exit 1; }; \
    for f in "$engine/strata-poly" "$engine/strata-vision"; do \
      miss=$(ldd "$f" 2>/dev/null | grep 'not found' | grep -v -E 'libcuda\.so|libnvidia|libcublas|libcudart' || true); \
      if [ -n "$miss" ]; then echo "$(basename "$f") cannot find: $miss"; exit 1; fi; \
    done; \
    echo "the engines resolve every library but the CUDA ones LocalAI's rootfs provides"

RUN set -eu; \
    out=$(/out/python/bin/python3 /out/app/terminal/setup.py --help 2>&1) || { echo "$out"; exit 1; }; \
    case "$out" in *--family*) ;; *) echo "setup.py did not answer its own usage: $out"; exit 1;; esac; \
    echo "setup.py runs on the bundled interpreter"

RUN /bin/sh -n /out/run.sh \
 && chmod 0755 /out/run.sh /out/polystrata-backend \
 && find /out -name '__pycache__' -prune -exec rm -rf {} + \
 && rm -rf /out/python/share/man /out/python/lib/python3.12/test \
 && cp /out/app/LICENSE /out/LICENSE

FROM scratch

LABEL org.opencontainers.image.title="PolyStrata LocalAI backend" \
      org.opencontainers.image.description="PolyStrata as a LocalAI gRPC backend, with its own interpreter" \
      org.opencontainers.image.version="${POLYSTRATA_VERSION}" \
      org.opencontainers.image.source="https://github.com/simplexai-labs/PolyStrata" \
      org.opencontainers.image.licenses="MIT"

COPY --from=builder /out/run.sh /run.sh
COPY --from=builder /out/polystrata-backend /polystrata-backend
COPY --from=builder /out/LICENSE /LICENSE
COPY --from=builder /out/python /python
COPY --from=builder /out/app /app

# LocalAI starts this as: run.sh --addr <host>:<port>
ENTRYPOINT ["/run.sh"]
CMD ["--addr", "localhost:50051"]
