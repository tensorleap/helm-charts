import importlib.util
import re
import tempfile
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


class FakeIssue:
    def __init__(self, key, fix_versions=(), resolved="2026-12-25", status="Done", open_pull_requests=0):
        self.key = key
        self.status = status
        self.resolved = resolved
        self.open_pull_requests = open_pull_requests
        self.fields = SimpleNamespace(
            summary=f"summary of {key}",
            issuetype=SimpleNamespace(name="Bug"),
            fixVersions=[SimpleNamespace(name=name) for name in fix_versions],
        )
        self.raw = {"fields": {}}

    @property
    def fix_versions(self):
        return [version.name for version in self.fields.fixVersions]

    def update(self, fields):
        self.fields.fixVersions = [SimpleNamespace(name=version["name"]) for version in fields["fixVersions"]]


class FakeJira:
    def __init__(self, issues):
        self.issues = issues
        self.versions = set()

    def create_version(self, name, project, **_):
        self.versions.add((project, name))

    def project_versions(self, project):
        return [SimpleNamespace(name=name) for version_project, name in self.versions if version_project == project]

    def enhanced_search_issues(self, jql, fields=None):
        return [issue for issue in self.issues if all(self.matches(issue, clause) for clause in jql.split(" AND "))]

    def matches(self, issue, clause):
        project = issue.key.split("-")[0]
        if match := re.fullmatch(r'project in \((.*)\)', clause):
            return project in match.group(1).split(", ")
        if match := re.fullmatch(r'project = (\w+)', clause):
            return project == match.group(1)
        if match := re.fullmatch(r'key in \((.*)\)', clause):
            return issue.key in match.group(1).split(", ")
        if match := re.fullmatch(r'resolved >= "(.*)"', clause):
            return issue.resolved >= match.group(1)
        if match := re.fullmatch(r'fixVersion = "(.*)"', clause):
            if not any(name == match.group(1) for _, name in self.versions):
                raise ValueError(f"Jira rejects a fix version that does not exist: {match.group(1)}")
            return match.group(1) in issue.fix_versions
        return {
            'status = Done': issue.status == "Done",
            'fixVersion IS EMPTY': not issue.fix_versions,
            'development[pullrequests].open > 0': issue.open_pull_requests > 0,
        }[clause]


class NextReleaseTest(unittest.TestCase):
    def test_lists_and_tags_the_done_tickets_without_an_open_pull_request(self):
        jira = FakeJira([
            FakeIssue("EN-10"),
            FakeIssue("NGNB-3"),
            FakeIssue("EN-9", fix_versions=["Next release"]),
            FakeIssue("EN-11", open_pull_requests=1),
            FakeIssue("EN-12", status="In Progress"),
            FakeIssue("NGNB-1", resolved="2025-03-01"),
            FakeIssue("EN-8", fix_versions=["1.6.129"]),
            FakeIssue("BF-7"),
        ])
        with tempfile.TemporaryDirectory() as folder:
            tickets_path = Path(folder) / "RELEASE_TICKETS.txt"
            notes.tag_next_release(jira, tickets_path)
            listed = notes.parse_tickets_file(tickets_path.read_text())

        self.assertEqual(listed, ["EN-9", "EN-10", "NGNB-3"])
        self.assertEqual(
            {issue.key: issue.fix_versions for issue in jira.issues},
            {
                "EN-10": ["Next release"], "NGNB-3": ["Next release"], "EN-9": ["Next release"],
                "EN-11": [], "EN-12": [], "NGNB-1": [], "EN-8": ["1.6.129"], "BF-7": [],
            },
        )


class SelectReleaseIssuesTest(unittest.TestCase):
    def select(self, jira, listed, backported=(), merged_later=()):
        for project in notes.PROJECTS:
            jira.create_version("Next release", project)
        issues = notes.select_release_issues(jira, "1.6.131", listed, set(backported), set(merged_later), ["summary"])
        return [issue.key for issue in issues]

    def test_takes_the_listed_and_hand_set_tickets_and_leaves_the_ones_tagged_after_the_cut(self):
        jira = FakeJira([
            FakeIssue("EN-1", fix_versions=["Next release"]),
            FakeIssue("NGNB-2"),
            FakeIssue("EN-3", fix_versions=["Next release"]),
            FakeIssue("EN-4", fix_versions=["1.6.129"]),
            FakeIssue("EN-5", fix_versions=["Next release"], status="In Progress"),
            FakeIssue("NGNB-6", fix_versions=["1.6.131"]),
        ])
        jira.create_version("1.6.131", "NGNB")

        selected = self.select(jira, listed=["EN-1", "NGNB-2", "EN-4", "EN-5"])

        self.assertEqual(selected, ["EN-1", "NGNB-2", "NGNB-6"])

    def test_adds_backported_tickets_and_holds_tickets_that_master_changed_after_the_release(self):
        jira = FakeJira([
            FakeIssue("EN-1", fix_versions=["Next release"]),
            FakeIssue("EN-2", fix_versions=["Next release"]),
            FakeIssue("EN-3", fix_versions=["Next release"]),
            FakeIssue("NGNB-4"),
        ])
        backported = notes.ticket_keys_in_subjects([
            "[Backport 1.6.131] Collection view keeps its images (EN-3) (#3684)",
            "[Backport 1.6.131] Faster scatter (NGNB-4) (#2770)",
            '[1.6.131] Revert "Report banner (EN-9) (#3681)"',
            'Revert "Track report opens (EN-8) (#3679)"',
            "Fix the pool (BF-1474) (#2761)",
        ])
        merged_later = notes.ticket_keys_in_subjects([
            "Report: a reload is not a new open (EN-2) (#3680)",
            "Collection view keeps its images (EN-3) (#3683)",
        ])

        selected = self.select(jira, listed=["EN-1", "EN-2"], backported=backported, merged_later=merged_later)

        self.assertEqual(backported, {"EN-3", "NGNB-4"})
        self.assertEqual(selected, ["EN-1", "EN-3", "NGNB-4"])

class GitRefsTest(unittest.TestCase):
    def test_compares_each_repo_at_the_commit_its_image_tag_names(self):
        with tempfile.TemporaryDirectory() as folder:
            for repo, tag in (("engine", "1.6.131-e6fe3f8a"), ("node-server", "master-d9747e73"), ("web-ui", "1.6.131-2a8d4de9")):
                (Path(folder) / repo).mkdir()
                (Path(folder) / repo / "values.yaml").write_text(f"replicas: 1\nimage_tag: {tag}\ndependencies_image_tag: master-5ebdfa8e\n")
            refs = notes.released_refs(Path(folder), "1.6.131")

        asked = []
        def subjects_between(repo, base, head, token):
            asked.append((repo, base, head))
            return ["Upgrade prints the actions (EN-2700) (#340)"] if (repo, head) == ("leap-cli", "master") else []

        backported, merged_later = notes.ticket_keys_in_git(refs, "token", subjects_between)

        self.assertEqual(refs, {"leap-cli": "1.6.131", "engine": "e6fe3f8a", "node-server": "d9747e73", "web-ui": "2a8d4de9"})
        self.assertIn(("engine", "master", "e6fe3f8a"), asked)
        self.assertIn(("engine", "e6fe3f8a", "master"), asked)
        self.assertEqual((backported, merged_later), (set(), {"EN-2700"}))


class TicketsFileTest(unittest.TestCase):
    def test_reads_keys_from_a_file_a_person_edited(self):
        text = notes.TICKETS_FILE_HEADER + "EN-12  a summary that names EN-99\n\n  NGNB-3\n# EN-5 dropped\nBF-1 not a notes project\n"

        self.assertEqual(notes.parse_tickets_file(text), ["EN-12", "NGNB-3"])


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
