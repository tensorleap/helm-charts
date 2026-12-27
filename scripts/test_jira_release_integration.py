import importlib.util
import unittest
from pathlib import Path
from types import SimpleNamespace

spec = importlib.util.spec_from_file_location(
    "jira_release_integration", Path(__file__).parent / "jira-release-integration.py"
)
notes = importlib.util.module_from_spec(spec)
spec.loader.exec_module(notes)

JIRA_DOMAIN = "https://jira.example"


def make_issue(key, summary, issue_type, **custom_fields):
    return SimpleNamespace(
        key=key,
        fields=SimpleNamespace(summary=summary, issuetype=SimpleNamespace(name=issue_type)),
        raw={"fields": custom_fields},
    )


class BuildJqlTest(unittest.TestCase):
    def test_engine_project_is_limited_to_tickets_done_since_its_start_date(self):
        jql = notes.build_jql()

        self.assertIn('(project = NGNB AND statusCategoryChangedDate >= "2026-12-21")', jql)
        self.assertIn("project = EN OR", jql)
        self.assertIn("status = Done AND fixVersion IS EMPTY", jql)


class UpgradeActionsTest(unittest.TestCase):
    def test_reads_the_field_of_either_project_as_plain_or_rich_text(self):
        field_ids = notes.find_upgrade_action_field_ids([
            {"id": "customfield_1", "name": "Upgrade action"},
            {"id": "customfield_2", "name": "upgrade Action "},
            {"id": "customfield_3", "name": "Customer Name"},
        ])
        rich_text = {"type": "doc", "content": [
            {"type": "paragraph", "content": [{"type": "text", "text": "Who: admins"}]},
            {"type": "paragraph", "content": [{"type": "text", "text": "Do: reinstall"}]},
        ]}
        issues = [
            make_issue("EN-1", "a", "Bug", customfield_1="Who: users\nDo: convert"),
            make_issue("NGNB-2", "b", "Bug", customfield_1=None, customfield_2=rich_text),
            make_issue("EN-3", "c", "Bug", customfield_1="  "),
        ]

        actions = notes.collect_upgrade_actions(issues, field_ids)

        self.assertEqual(field_ids, ["customfield_1", "customfield_2"])
        self.assertEqual(actions, {
            "EN-1": "Who: users\nDo: convert",
            "NGNB-2": "Who: admins\nDo: reinstall",
        })


class GenerateReleaseNotesTest(unittest.TestCase):
    def setUp(self):
        self.issues = [
            make_issue("EN-1", "H5 model import removed", "Improvement"),
            make_issue("NGNB-2", "Splitting produces wrong splits", "Bug"),
        ]

    def test_action_required_comes_first_with_one_bullet_per_line(self):
        text = notes.generate_release_notes(
            self.issues, "1.2.3", JIRA_DOMAIN, {"EN-1": "Who: H5 users\n\nDo: convert to ONNX"}
        )

        self.assertIn(
            "## ⚠️ Action required on upgrade\n"
            "\n"
            "### [EN-1](https://jira.example/browse/EN-1): H5 model import removed\n"
            "\n"
            "- Who: H5 users\n"
            "- Do: convert to ONNX\n"
            "\n"
            "## ✨ New Features & Improvements\n",
            text,
        )
        self.assertIn("- [NGNB-2](https://jira.example/browse/NGNB-2): Splitting produces wrong splits", text)

    def test_says_whether_no_action_was_marked_or_actions_were_never_recorded(self):
        none_marked = notes.generate_release_notes(self.issues, "1.2.3", JIRA_DOMAIN, {})
        not_recorded = notes.generate_release_notes(self.issues, "1.2.3", JIRA_DOMAIN, None)

        self.assertIn("No ticket in this release was marked as requiring action.", none_marked)
        self.assertNotIn("Not assessed", none_marked)
        self.assertIn("Not assessed", not_recorded)


class AssembleReleaseNotesFileTest(unittest.TestCase):
    def test_keeps_one_guide_on_top_and_older_releases_below(self):
        first = notes.assemble_release_notes_file("# Release Notes - v1.0.0\n", "", "old guide")
        second = notes.assemble_release_notes_file("# Release Notes - v1.0.1\n", first, "new guide")

        self.assertTrue(second.startswith(f"{notes.AGENT_GUIDE_START}\nnew guide\n"))
        self.assertEqual(second.count(notes.AGENT_GUIDE_START), 1)
        self.assertNotIn("old guide", second)
        self.assertLess(second.index("v1.0.1"), second.index("v1.0.0"))


if __name__ == "__main__":
    unittest.main()
