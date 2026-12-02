import json
import unittest
from unittest.mock import Mock

from paperless_tags import InvalidDecision, Paperless


class TestPaperlessTags(unittest.TestCase):
    def setUp(self):
        self.api = Paperless("https://paperless.invalid", "fixture")
        self.api.request = Mock()

    def test_cursor_finds_next_pdf_across_pages_and_deleted_ids(self):
        ids = [n for n in range(1, 232) if n % 5]

        def request(path, query):
            if path == "documents/":
                self.assertEqual(query["mime_type"], "application/pdf")
                self.assertEqual(query["ordering"], "id")
                start = (query["page"] - 1) * 100
                return {"count": len(ids), "results": [{"id": n} for n in ids[start:start + 100]]}
            if path == "documents/201/":
                return {"id": 201, "title": "Invoice", "content": "OCR", "tags": [1]}
            self.assertEqual(path, "tags/")
            return {"results": [{"id": 2, "name": "Invoice"}], "next": None}

        self.api.request.side_effect = request
        item = self.api.next_pdf(199)
        self.assertEqual((item["id"], item["cursor"], item["input"]["content"]), ("201", "201", "OCR"))
        self.assertEqual(self.api.next_pdf(231), {})

    def test_additive_apply_binds_document_and_rejects_unapproved_fields(self):
        self.api.tags = lambda: {2: "Invoice", 7: "Paid"}
        self.api.apply({"id": "42", "output": '{"add_tags":[7,2,7]}'})
        self.api.request.assert_called_once_with("documents/bulk_edit/", payload={
            "documents": [42], "method": "modify_tags", "parameters": {"add_tags": [2, 7], "remove_tags": []},
        })
        self.api.request.reset_mock()
        for answer in ({"documents": [99], "add_tags": [2]}, {"add_tags": [999]}, {"add_tags": [True]}):
            with self.assertRaises(InvalidDecision):
                self.api.apply({"id": "42", "output": json.dumps(answer)})
        self.api.apply({"id": "42", "output": '{"add_tags":[]}'})
        self.api.request.assert_not_called()


if __name__ == "__main__":
    unittest.main()
