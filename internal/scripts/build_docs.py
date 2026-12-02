"""Build or serve the docs with the checked-out revision recorded in the page."""
import argparse
from datetime import date
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import tomllib
import sys
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[2]


def roadmap_config(path):
    """Convert dated JSON entries into ordered Zensical template data."""
    rows = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(rows, list):
        raise ValueError(f"{path}: expected a JSON array")
    milestones = []
    for index, row in enumerate(rows, start=1):
        fields = ("date", "title", "description")
        if not isinstance(row, dict) or not all(
            isinstance(row.get(key), str) and row[key].strip() for key in fields
        ):
            raise ValueError(f"{path}: entry {index} needs a date, title and description")
        try:
            target = date.fromisoformat(row["date"])
            if target.isoformat() != row["date"]:
                raise ValueError
        except ValueError as error:
            raise ValueError(f"{path}: entry {index} needs a YYYY-MM-DD date") from error
        values = {key: row[key] for key in fields}
        values["label"] = f"{target.day} {target:%b %Y}"
        block = "\n[[project.extra.roadmap]]\n" + "".join(
            f"{key} = {json.dumps(value, ensure_ascii=False)}\n" for key, value in values.items()
        )
        milestones.append((target, block))
    return "".join(block for _, block in sorted(milestones, key=lambda item: item[0]))


def with_site_url(source: str, site_url: str) -> str:
    """Set a single-line site_url in [project], preserving the other settings."""
    parsed = urlsplit(site_url)
    if parsed.scheme not in {"http", "https"} or not parsed.netloc:
        raise ValueError("CI_PAGES_URL must be an absolute HTTP(S) URL")
    if parsed.query or parsed.fragment or parsed.username or parsed.password:
        raise ValueError("CI_PAGES_URL must not contain credentials, query or fragment")
    site_url = site_url.rstrip("/") + "/"
    project = re.search(r"^\[project\][ \t]*(?:#.*)?$", source, flags=re.MULTILINE)
    if project is None:
        raise ValueError("zensical.toml must contain a [project] table")
    start = project.end()
    next_table = re.search(r"^\s*\[", source[start:], flags=re.MULTILINE)
    end = start + next_table.start() if next_table else len(source)
    settings = source[start:end]
    value = "site_url = " + json.dumps(site_url, ensure_ascii=False)
    existing = re.compile(r"^[ \t]*site_url[ \t]*=.*$", flags=re.MULTILINE)
    if existing.search(settings):
        settings = existing.sub(lambda _: value, settings, count=1)
    else:
        settings = "\n" + value + settings
    result = source[:start] + settings + source[end:]
    if tomllib.loads(result)["project"]["site_url"] != site_url:
        raise ValueError("Could not set the canonical Pages URL")
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("build", "serve", "stamp"), default="build", nargs="?")
    parser.add_argument("--defer-version", action="store_true", help="Render a cacheable CI landing page")
    args, options = parser.parse_known_args()
    if args.command == "build" and not options:
        options = ["--clean", "--strict"]

    if os.environ.get("GITLAB_CI"):
        sha = os.environ["CI_COMMIT_SHA"]
        version = f"build.{int(os.environ['CI_PIPELINE_IID'])}"
    else:
        def git(*args):
            return subprocess.check_output(["git", *args], text=True, cwd=ROOT).strip()
        sha = git("rev-parse", "HEAD")
        version = f"local.{int(git('rev-list', '--count', 'HEAD'))}"

    if not re.fullmatch(r"[0-9a-f]{40,64}", sha):
        raise ValueError("Expected a Git commit hash")
    markers = {"GOMLIN_BUILD_VERSION": version, "GOMLIN_BUILD_SHA": sha, "GOMLIN_SHORT_SHA": sha[:8]}
    if args.command == "stamp":
        path = ROOT / "site/index.html"
        html = path.read_text(encoding="utf-8")
        for marker, value in markers.items():
            if html.count(marker) != 1:
                raise ValueError(f"Expected one {marker} placeholder in the cached landing page")
            html = html.replace(marker, value)
        path.write_text(html, encoding="utf-8")
        return
    short_sha = sha[:8]
    if args.defer_version:
        version, sha, short_sha = markers.keys()
    with tempfile.NamedTemporaryFile(mode="w", suffix=".toml", dir=ROOT) as config:
        source = (ROOT / "zensical.toml").read_text()
        if site_url := os.environ.get("CI_PAGES_URL", "").strip():
            source = with_site_url(source, site_url)
        config.write(source)
        roadmap = tomllib.loads(source)["project"].get("extra", {}).get("landing", {}).get("roadmap_file")
        if roadmap:
            config.write(roadmap_config(ROOT / roadmap))
        config.write(f'\n[project.extra.build]\nversion = "{version}"\nsha = "{sha}"\nshort_sha = "{short_sha}"\n')
        config.flush()
        subprocess.run([sys.executable, "-m", "zensical", args.command, "-f", config.name, *options], cwd=ROOT, check=True)


if __name__ == "__main__":
    main()
