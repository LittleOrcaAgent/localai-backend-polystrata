import json, sys
from pathlib import Path

req = Path(sys.argv[1])
lines = []
for name in ("requirements.txt", "requirements-monitor.txt"):
    for raw in (req / name).read_text(encoding="utf-8").splitlines():
        line = raw.split("#", 1)[0].strip()
        if line and line not in lines:
            lines.append(line)

stamp = Path(sys.prefix) / ".strata-pip.json"
stamp.write_text(json.dumps(sorted(set(lines)), indent=0), encoding="utf-8")
stamp.with_name(stamp.name + ".os").write_text(sys.platform, encoding="utf-8")
print("recorded", len(set(lines)), "requirements in", stamp)
