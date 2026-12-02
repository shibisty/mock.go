#!/usr/bin/env python3
"""Records what a command does in the mkcert scenarios (testdata/mkcert/scenarios.json).

record.py <command...> -- <certinfo> <scenarios.json> <out.jsonl>

Each scenario runs in a fresh directory: the working directory, with CAROOT=$TMP/caroot,
HOME=$TMP/home, an empty PATH=$TMP/bin (so no trust store tools are found) and
TRUST_STORES=system unless the scenario sets other values. "run" steps run the command with
the arguments; "shell" steps run bash with the real PATH and $TMP set. After each run the record holds
the exit code, standard output and error, and every file in $TMP (but home/ and bin/) with
its mode and certinfo's summary. Paths are written $TMP, expiry dates <date>.
"""
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile

sep = sys.argv.index("--")
command = sys.argv[1:sep]
certinfo, scenarios_path, out_path = sys.argv[sep + 1:sep + 4]

DATE = re.compile(r"It will expire on \d{1,2} [A-Z][a-z]+ \d{4}")


def normalize(text, tmp):
    text = text.replace(os.path.realpath(tmp), "$TMP").replace(tmp, "$TMP")
    return DATE.sub("It will expire on <date>", text)


def files(tmp):
    out = {}
    ca = os.path.join(tmp, "caroot", "rootCA.pem")
    paths = []
    for root, dirs, names in os.walk(tmp):
        rel = os.path.relpath(root, tmp)
        if rel.split(os.sep)[0] in ("home", "bin", "java"):
            continue
        for n in names:
            paths.append(os.path.join(root, n))
    paths.sort()
    summaries = {}
    if paths:
        res = subprocess.run([certinfo, ca] + paths, capture_output=True, text=True)
        if res.returncode == 0:
            summaries = json.loads(res.stdout)
    for p in paths:
        rel = os.path.relpath(p, tmp).replace(os.sep, "/")
        out[rel] = {"mode": oct(os.stat(p).st_mode & 0o777), "summary": summaries.get(p)}
    return out


def main():
    scenarios = json.load(open(scenarios_path))
    with open(out_path, "w") as out:
        for sc in scenarios:
            tmp = tempfile.mkdtemp(prefix="mkcert-")
            try:
                for d in ("home", "bin"):
                    os.mkdir(os.path.join(tmp, d))
                env = {
                    "CAROOT": os.path.join(tmp, "caroot"),
                    "HOME": os.path.join(tmp, "home"),
                    "PATH": os.path.join(tmp, "bin"),
                    "TRUST_STORES": "system",
                    "LANG": "C",
                }
                for k, v in sc.get("env", {}).items():
                    env[k] = v.replace("$TMP", tmp)
                steps = []
                for step in sc["steps"]:
                    if "shell" in step:
                        senv = dict(env, PATH=os.environ["PATH"], TMP=tmp)
                        subprocess.run(["bash", "-c", step["shell"]], cwd=tmp, env=senv, check=True)
                        steps.append({"shell": step["shell"]})
                        continue
                    res = subprocess.run(command + step["run"], cwd=tmp, env=env, capture_output=True)
                    steps.append({
                        "run": step["run"],
                        "code": res.returncode,
                        "stdout": normalize(res.stdout.decode(), tmp),
                        "stderr": normalize(res.stderr.decode(), tmp),
                        "files": files(tmp),
                    })
                out.write(json.dumps({"name": sc["name"], "steps": steps}, ensure_ascii=False) + "\n")
            finally:
                subprocess.run(["chmod", "-R", "u+w", tmp])
                shutil.rmtree(tmp)


main()
