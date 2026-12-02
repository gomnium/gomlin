"""Verify that the generated Pages error document can recover from a nested URL."""
from html.parser import HTMLParser
import os
from pathlib import Path
import tomllib
from urllib.parse import urljoin, urlsplit


class ErrorPage(HTMLParser):
    def __init__(self, html):
        super().__init__()
        self.bases = []
        self.links = set()
        self.assets = set()
        self.feed(html)

    def handle_starttag(self, tag, attributes):
        attrs = dict(attributes)
        if tag == "base":
            self.bases.append(attrs["href"])
        elif tag == "a":
            self.links.add(attrs["href"])
        elif tag in {"img", "link"}:
            self.assets.add(attrs.get("src") or attrs["href"])


def check(site, project):
    page = ErrorPage((site / "404.html").read_text(encoding="utf-8"))
    if len(page.bases) != 1:
        raise ValueError("Expected one base URL in 404.html")
    if site_url := os.environ.get("CI_PAGES_URL", "").strip():
        expected = site_url.rstrip("/") + "/"
        if page.bases[0] != expected:
            raise ValueError(f"Expected 404 base {expected}, found {page.bases[0]}")
    request_url = "http://localhost/removed/old/page"
    base = urljoin(request_url, page.bases[0])
    if not page.bases[0].endswith("/") or not page.bases[0].startswith(("/", "http://", "https://")):
        raise ValueError(f"404 base must address the deployment root: {page.bases[0]}")
    prefix = urlsplit(base).path
    guide = project["extra"]["landing"]["guide"]
    if page.links != {"./", guide}:
        raise ValueError(f"Unexpected 404 navigation: {page.links}")
    if page.assets != {project["theme"]["favicon"], "assets/stylesheets/error.css"}:
        raise ValueError(f"Unexpected 404 assets: {page.assets}")
    for href in page.links | page.assets:
        resolved = urlsplit(urljoin(base, href))
        if resolved.netloc != urlsplit(base).netloc or not resolved.path.startswith(prefix):
            raise ValueError(f"404 target leaves the Pages deployment: {href}")
        destination = site / resolved.path.removeprefix(prefix)
        if destination.is_dir():
            destination /= "index.html"
        if not destination.is_file():
            raise ValueError(f"Missing 404 target: {destination}")


if __name__ == "__main__":
    root = Path(__file__).resolve().parents[2]
    config = tomllib.loads((root / "zensical.toml").read_text(encoding="utf-8"))
    check(root / "site", config["project"])
