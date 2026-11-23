"""Replays a sequence of requests against one server and writes the answers
as JSON lines: replay.py BASE OUT < requests."""
import json, os, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from compare import token, ask  # noqa: E402

base, out = sys.argv[1], sys.argv[2]
tok = token(base)
with open(out, "w") as f:
    for line in sys.stdin.read().splitlines():
        if not line.strip() or line.startswith("#"):
            continue
        method, path, *rest = line.split(None, 2)
        status, body = ask(base, tok, path, method, json.loads(rest[0]) if rest else None)
        f.write(json.dumps({"req": line, "status": status, "body": body}) + "\n")
