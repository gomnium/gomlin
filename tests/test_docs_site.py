"""Check the published HTML after running zensical build."""
import json
import os
import subprocess
import tempfile
import tomllib
import unittest
from html.parser import HTMLParser
from pathlib import Path

from internal.scripts.build_docs import roadmap_config


class Page(HTMLParser):
    def __init__(self, path):
        super().__init__()
        self.links = []
        self.dates = []
        self.articles = 0
        self.feed(path.read_text())

    def handle_starttag(self, tag, attrs):
        if tag == "a":
            self.links.append(dict(attrs))
        elif tag == "time":
            self.dates.append(dict(attrs).get("datetime"))
        elif tag == "article":
            self.articles += 1


class DocumentationSite(unittest.TestCase):
    def test_landing_leads_to_guide(self):
        page = Page(Path("site/index.html"))
        self.assertTrue(any(a.get("class") == "landing-brand" for a in page.links))
        self.assertEqual(page.articles, 0)
        guide, = [a for a in page.links if a.get("class") == "landing-guide"]
        self.assertEqual((Path("site") / guide["href"]).resolve(), Path("site/guide").resolve())
        topics = [a["href"] for a in page.links if a.get("class") == "landing-docs-link"]
        self.assertEqual(topics, ["./getting-started/", "./features/issues/", "./reference/"])
        for target in topics:
            self.assertTrue((Path("site") / target / "index.html").is_file(), target)
        self.assertIn("./getting-started/", [a.get("href") for a in page.links])
        self.assertTrue(any(a.get("href") == "https://zensical.org/" for a in page.links))

    def test_hero_repository_and_roadmap(self):
        page = Page(Path("site/index.html"))
        repository = [a["href"] for a in page.links if a.get("class") == "landing-repo"]
        self.assertEqual(repository, ["https://github.com/gomnium/gomlin"])
        milestones = json.loads(Path("docs/roadmap.json").read_text())
        self.assertEqual(page.dates, sorted(item["date"] for item in milestones))

    def test_roadmap_sorts_dates_and_preserves_ties(self):
        rows = [
            {"date": "2027-03-15", "title": "Later", "description": "Third"},
            {"date": "2027-01-15", "title": 'First "preview"', "description": "First"},
            {"date": "2027-01-15", "title": "Second", "description": "Second"},
        ]
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "roadmap.json"
            path.write_text(json.dumps(rows))
            ordered = tomllib.loads(roadmap_config(path))["project"]["extra"]["roadmap"]
            self.assertEqual([row["title"] for row in ordered], ['First "preview"', "Second", "Later"])
            path.write_text("[]")
            self.assertEqual(roadmap_config(path), "")
            rows[0]["date"] = "2027-02-30"
            path.write_text(json.dumps(rows))
            with self.assertRaisesRegex(ValueError, "entry 1"):
                roadmap_config(path)

    def test_hero_explains_the_product_before_the_animation(self):
        html = Path("site/index.html").read_text()
        project = tomllib.loads(Path("zensical.toml").read_text())["project"]
        lead = f'<p class="landing-description">{project["site_description"]}</p>'
        self.assertIn(lead, html)
        self.assertLess(html.index(lead), html.index('class="landing-copy"'))

    def test_version_points_to_published_commit(self):
        html = Path("site/index.html").read_text()
        if os.environ.get("GITLAB_CI"):
            sha = os.environ["CI_COMMIT_SHA"]
            self.assertIn(f"build.{os.environ['CI_PIPELINE_IID']}</strong>", html)
        else:
            sha = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
        self.assertIn(f"<code>{sha[:8]}</code>", html)
        self.assertIn(f'href="https://github.com/gomnium/gomlin/commit/{sha}"', html)

    def test_each_topic_links_to_its_own_source(self):
        for source in Path("docs").rglob("*.md"):
            if source == Path("docs/index.md"):
                continue
            with self.subTest(source=source):
                relative = source.relative_to("docs")
                path = relative.parent if source.stem == "index" else relative.with_suffix("")
                page = Page(Path("site") / path / "index.html")
                edits = [a["href"] for a in page.links if a.get("rel") == "edit"]
                self.assertEqual(edits, [f"https://github.com/gomnium/gomlin/edit/main/{source}"])
