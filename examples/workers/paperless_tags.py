#!/usr/bin/env python3
"""Gomlin connector for tagging Paperless PDFs using their extracted text."""
import argparse
import json
import sys
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class InvalidDecision(ValueError):
    pass


class Paperless:
    def __init__(self, base, token):
        url = urlsplit(base)
        if url.scheme != "https" or not url.hostname or url.username or url.password or url.query or url.fragment:
            raise ValueError("use an HTTPS Paperless instance URL")
        self.base = base.rstrip("/") + "/api/"
        self.token = token
        self.http = build_opener(NoRedirect())

    def request(self, path, query=None, payload=None):
        url = self.base + path
        if query:
            url += "?" + urlencode(query)
        data = None if payload is None else json.dumps(payload).encode()
        req = Request(url, data=data, headers={
            "Authorization": "Token " + self.token,
            "Content-Type": "application/json",
            "Accept": "application/json",
        })
        with self.http.open(req, timeout=15) as res:
            raw = res.read(4 * 1024 * 1024 + 1)
        if len(raw) > 4 * 1024 * 1024:
            raise ValueError("Paperless response exceeds 4 MiB")
        return json.loads(raw)

    def tags(self):
        tags = {}
        for page in range(1, 101):
            data = self.request("tags/", {"ordering": "id", "page_size": 100, "page": page, "fields": "id,name"})
            tags.update({t["id"]: t["name"] for t in data["results"]})
            if not data["next"]:
                return tags
        raise ValueError("Paperless tag catalog exceeds 100 pages")

    def next_pdf(self, after):
        # Paperless supports exact/in filters for document IDs. Locate the
        # first PDF after our saved ID in the sorted, paginated list.
        def page(number):
            return self.request("documents/", {"mime_type": "application/pdf", "ordering": "id",
                                "page_size": 100, "page": number, "fields": "id"})

        first = page(1)
        page_size = len(first["results"])
        if not page_size:
            return {}
        low, high = 1, (first["count"] + page_size - 1) // page_size
        candidate = None
        while low <= high:
            mid = (low + high) // 2
            rows = first if mid == 1 else page(mid)
            found = next((d["id"] for d in rows["results"] if d["id"] > after), None)
            if found is None:
                low = mid + 1
            else:
                candidate = found
                high = mid - 1
        if candidate is None:
            return {}
        doc = self.request(f"documents/{candidate}/", {"fields": "id,title,content,tags"})
        if doc["id"] != candidate:
            raise ValueError("Paperless returned a different document")
        content = doc.get("content", "")
        if not content.strip():
            raise ValueError(f"PDF {candidate} has no extracted text; check its OCR and rerun")
        if len(content.encode()) > 192 * 1024:
            raise ValueError(f"PDF {candidate} exceeds the 192 KiB OCR limit")
        return {"id": str(candidate), "cursor": str(candidate), "input": {
            "title": doc["title"], "content": content, "current_tag_ids": doc["tags"],
            "available_tags": self.tags(),
        }}

    def apply(self, item):
        document = int(item["id"])
        try:
            answer = json.loads(item["output"])
        except ValueError as exc:
            raise InvalidDecision("worker returned invalid JSON") from exc
        if not isinstance(answer, dict) or set(answer) != {"add_tags"}:
            raise InvalidDecision("worker must return a JSON object containing add_tags")
        tags = answer["add_tags"]
        if not isinstance(tags, list) or any(type(tag) is not int or tag < 1 for tag in tags):
            raise InvalidDecision("add_tags must contain existing integer tag IDs")
        if not tags:
            return
        if not set(tags) <= self.tags().keys():
            raise InvalidDecision("worker selected a tag outside the Paperless catalog")
        # Replaying this request after a crash preserves all existing tags.
        self.request("documents/bulk_edit/", payload={"documents": [document], "method": "modify_tags",
                     "parameters": {"add_tags": sorted(set(tags)), "remove_tags": []}})


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--url", required=True)
    parser.add_argument("--token-file", required=True, type=Path)
    parser.add_argument("action", choices=["next", "apply"])
    args = parser.parse_args()
    token = args.token_file.read_text().strip()
    if not token or len(token.splitlines()) != 1:
        raise ValueError("invalid Paperless token file")
    api = Paperless(args.url, token)
    item = json.load(sys.stdin)
    if args.action == "next":
        print(json.dumps(api.next_pdf(int(item["cursor"] or "0"))))
    else:
        api.apply(item)


if __name__ == "__main__":
    try:
        main()
    except InvalidDecision as exc:
        print(json.dumps({"error": str(exc), "rejected": True}))
        sys.exit(1)
    except HTTPError as exc:
        print(json.dumps({"error": f"Paperless returned HTTP {exc.code}"}))
        sys.exit(1)
    except (ValueError, OSError, KeyError, URLError) as exc:
        print(json.dumps({"error": str(exc)}))
        sys.exit(1)
