"""Write the identity of the build being published by GitLab Pages."""
import json
import os
from pathlib import Path
import subprocess

env = os.environ
commit = env["CI_COMMIT_SHA"]
tags = subprocess.check_output(
    ["git", "tag", "--points-at", commit, "--sort=-version:refname", "--list", "v[0-9]*"],
    text=True,
).splitlines()
record = {
    "project": env["CI_PROJECT_PATH"].rsplit("/", 1)[-1],
    "commit": commit,
    "pipeline": int(env["CI_PIPELINE_ID"]),
    "tag": next(iter(tags), None),
}
Path("site").mkdir(exist_ok=True)
Path("site/version.json").write_text(json.dumps(record) + "\n", encoding="utf-8")
