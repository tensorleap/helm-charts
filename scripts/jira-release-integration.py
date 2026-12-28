from jira import JIRA
from jira.resources import Issue
import json
import os
import re
import sys
import urllib.error
import urllib.request
from pathlib import Path
from datetime import datetime
from collections import defaultdict
from typing import Dict, List, Optional

# =============================================================================
# Configuration
# =============================================================================

# Projects to include in release notes
PROJECTS = ["EN", "NGNB"]

FIX_VERSION_JIRA_FIELD= "fixVersion"

NEXT_RELEASE = "Next release"

# Tickets resolved before the 1.6.129 release never get a fix version from this script
TRACKED_SINCE = "2026-12-21"

DONE_JQL = f'project in ({", ".join(PROJECTS)}) AND status = Done'
UNTAGGED_JQL = f'{DONE_JQL} AND resolved >= "{TRACKED_SINCE}" AND {FIX_VERSION_JIRA_FIELD} IS EMPTY'
OPEN_PULL_REQUEST_JQL = f'{UNTAGGED_JQL} AND development[pullrequests].open > 0'
NEXT_RELEASE_JQL = f'{DONE_JQL} AND {FIX_VERSION_JIRA_FIELD} = "{NEXT_RELEASE}"'

TICKETS_FILE = "RELEASE_TICKETS.txt"
TICKETS_FILE_HEADER = """# The Jira tickets whose code is in the images this branch pins.
# Update Images rewrites this file on master, in the commit that moves the pins.
# Release Production lists these tickets in the release notes and gives them the release number.
# On a version branch, add a line with a ticket key to list a ticket by hand.
"""

TICKET_KEY = re.compile(rf'\b(?:{"|".join(PROJECTS)})-\d+\b')
REVERT_SUBJECT = re.compile(r'^(\[[^\]]*\]\s*)?revert\b', re.IGNORECASE)

GITHUB_API = "https://api.github.com/repos/tensorleap"
CHART_REPOS = ["engine", "node-server", "web-ui"]
CLI_REPO = "leap-cli"

UPGRADE_ACTION_FIELD_NAME = "Upgrade action"

# Output file path
OUTPUT_FILE = "RELEASE_NOTES.md"
LATEST_OUTPUT_FILE = "RELEASE_NOTES_LATEST.md"

AGENT_GUIDE_FILE = "release-notes-agent-guide.md"
AGENT_GUIDE_START = "<!-- agent-guide:start -->"
AGENT_GUIDE_END = "<!-- agent-guide:end -->"

RELEASE_SEPARATOR = "\n\n---\n\n"



# =============================================================================
# Helper Functions
# =============================================================================

def load_env_file():
    """Load .env file from project root."""
    script_dir = Path(__file__).parent
    project_root = script_dir.parent
    env_path = project_root / '.env'
    
    if not env_path.exists():
        return
    
    try:
        with open(env_path, 'r', encoding='utf-8') as f:
            for line in f:
                line = line.strip()
                if not line or line.startswith('#'):
                    continue
                if '=' in line:
                    key, value = line.split('=', 1)
                    key = key.strip()
                    value = value.strip()
                    if value.startswith('"') and value.endswith('"'):
                        value = value[1:-1]
                    elif value.startswith("'") and value.endswith("'"):
                        value = value[1:-1]
                    os.environ[key] = value
    except Exception:
        pass


def get_chart_version() -> str:
    """Read chart version from Chart.yaml."""
    script_dir = Path(__file__).parent
    chart_path = script_dir.parent / "charts" / "tensorleap" / "Chart.yaml"
    
    try:
        with open(chart_path, 'r') as f:
            for line in f:
                match = re.match(r'^version:\s*(.+)$', line.strip())
                if match:
                    return match.group(1).strip()
    except Exception:
        pass
    return "unknown"


def categorize_issue_type(issue_type: str) -> str:
    """Map Jira issue types to release note categories."""
    type_lower = issue_type.lower()
    
    if 'bug' in type_lower:
        return '🐛 Bug Fixes'
    if any(t in type_lower for t in ['story', 'task', 'improvement', 'feature', 'enhancement']):
        return '✨ New Features & Improvements'
    return '📝 Other'


def find_upgrade_action_field_ids(jira_fields: List[dict]) -> List[str]:
    wanted = UPGRADE_ACTION_FIELD_NAME.lower()
    return [field["id"] for field in jira_fields if field.get("name", "").strip().lower() == wanted]


def rich_text_to_plain(node: dict) -> str:
    if node.get("type") == "text":
        return node.get("text", "")
    if node.get("type") == "hardBreak":
        return "\n"
    text = "".join(rich_text_to_plain(child) for child in node.get("content", []))
    return text + "\n" if node.get("type") in ("paragraph", "heading") else text


def collect_upgrade_actions(issues: List[Issue], field_ids: List[str]) -> Optional[Dict[str, str]]:
    if not field_ids:
        return None
    actions = {}
    for issue in issues:
        for field_id in field_ids:
            value = issue.raw["fields"].get(field_id)
            text = rich_text_to_plain(value) if isinstance(value, dict) else (value or "")
            if text.strip():
                actions[issue.key] = text.strip()
                break
    return actions


def create_fix_version(jira: JIRA, project_key: str, version_name: str, **version_fields) -> bool:
    """Create a FixVersion in Jira project. Returns True if created or already exists."""
    print(f"\n📌 Creating Jira FixVersion '{version_name}' in project {project_key}...")
    
    try:
        jira.create_version(name=version_name, project=project_key, **version_fields)
        print(f"  ✅ FixVersion '{version_name}' created successfully")
        return True
    except Exception as e:
        error_msg = str(e).lower()
        # Version already exists is not an error
        if 'already exists' in error_msg or 'duplicate' in error_msg:
            print(f"  ✅ FixVersion '{version_name}' already exists")
            return True
        print(f"  ❌ Failed to create FixVersion: {e}")
        return False


def search(jira: JIRA, jql: str, fields: List[str]) -> List[Issue]:
    print(f"🔍 JQL: {jql}")
    return list(jira.enhanced_search_issues(jql, fields=fields))


def ticket_sort_key(key: str):
    project, number = key.split("-")
    return project, int(number)


def format_tickets_file(issues: List[Issue]) -> str:
    lines = [f"{issue.key}  {issue.fields.summary}" for issue in sorted(issues, key=lambda i: ticket_sort_key(i.key))]
    return TICKETS_FILE_HEADER + "".join(f"{line}\n" for line in lines)


def parse_tickets_file(text: str) -> List[str]:
    keys = []
    for line in text.splitlines():
        match = TICKET_KEY.match(line.strip())
        if match:
            keys.append(match.group(0))
    return keys


def tag_next_release(jira: JIRA, tickets_path: Path) -> List[Issue]:
    for project in PROJECTS:
        create_fix_version(jira, project, NEXT_RELEASE)
    fields = ['summary', 'issuetype', 'project']
    untagged = search(jira, UNTAGGED_JQL, fields)
    open_pull_request = {issue.key for issue in search(jira, OPEN_PULL_REQUEST_JQL, fields)}
    tagged = search(jira, NEXT_RELEASE_JQL, fields)

    new = [issue for issue in untagged if issue.key not in open_pull_request]
    for key in sorted(open_pull_request, key=ticket_sort_key):
        print(f"  ⏸️  {key}: Done with an open pull request, left for a later run")

    tickets_path.write_text(format_tickets_file(tagged + new), encoding='utf-8')
    print(f"\n✅ {len(tagged) + len(new)} tickets written to {tickets_path.name} ({len(new)} new)")

    for issue in new:
        issue.update(fields={'fixVersions': [{'name': NEXT_RELEASE}]})
        print(f"  ✅ {issue.key} -> {NEXT_RELEASE}")
    return tagged + new


def github_get(path: str, token: str) -> Optional[dict]:
    request = urllib.request.Request(f"{GITHUB_API}/{path}", headers={
        "Authorization": f"Bearer {token}",
        "Accept": "application/vnd.github+json",
    })
    try:
        with urllib.request.urlopen(request) as response:
            return json.load(response)
    except urllib.error.HTTPError as error:
        if error.code == 404:
            return None
        raise


def commit_subjects(repo: str, base: str, head: str, token: str) -> List[str]:
    subjects = []
    page = 1
    while True:
        comparison = github_get(f"{repo}/compare/{base}...{head}?per_page=100&page={page}", token)
        if comparison is None:
            print(f"  ⏭️  {repo}: {base} or {head} not found, not compared")
            return []
        subjects += [commit["commit"]["message"].splitlines()[0] for commit in comparison["commits"]]
        if not comparison["commits"] or len(subjects) >= comparison["total_commits"]:
            return subjects
        page += 1


def ticket_keys_in_subjects(subjects: List[str]) -> set:
    keys = set()
    for subject in subjects:
        if not REVERT_SUBJECT.match(subject):
            keys.update(TICKET_KEY.findall(subject))
    return keys


def released_refs(charts_dir: Path, version: str) -> Dict[str, str]:
    refs = {CLI_REPO: version}
    for repo in CHART_REPOS:
        values = (charts_dir / repo / "values.yaml").read_text(encoding='utf-8')
        image_tag = re.search(r'^image_tag:\s*(\S+)', values, re.MULTILINE).group(1)
        refs[repo] = image_tag.rsplit("-", 1)[1]
    return refs


def ticket_keys_in_git(refs: Dict[str, str], token: str, subjects_between=commit_subjects):
    backported, merged_later = set(), set()
    for repo, ref in refs.items():
        backported |= ticket_keys_in_subjects(subjects_between(repo, "master", ref, token))
        merged_later |= ticket_keys_in_subjects(subjects_between(repo, ref, "master", token))
    return backported, merged_later


def select_release_issues(jira: JIRA, version: str, listed: List[str], backported: set, merged_later: set, fields: List[str]) -> List[Issue]:
    held = (set(listed) & merged_later) - backported
    for key in sorted(held, key=ticket_sort_key):
        print(f"  ⏸️  {key}: a later commit on master names it and is not in this release, left for the next one")
    wanted = (set(listed) - held) | backported

    issues = {}
    if wanted:
        keys = ", ".join(sorted(wanted, key=ticket_sort_key))
        for issue in search(jira, f'key in ({keys}) AND status = Done', fields + ['fixVersions']):
            versions = {fix_version.name for fix_version in issue.fields.fixVersions}
            if versions <= {NEXT_RELEASE, version}:
                issues[issue.key] = issue
            else:
                print(f"  ⏭️  {issue.key}: already released in {', '.join(sorted(versions - {NEXT_RELEASE}))}")
    for project in PROJECTS:
        if any(existing.name == version for existing in jira.project_versions(project)):
            for issue in search(jira, f'project = {project} AND status = Done AND {FIX_VERSION_JIRA_FIELD} = "{version}"', fields):
                issues[issue.key] = issue
    return sorted(issues.values(), key=lambda issue: (issue.fields.issuetype.name, ticket_sort_key(issue.key)))


def generate_release_notes(issues: List[Issue], version: str, jira_domain: str, upgrade_actions: Optional[Dict[str, str]] = None) -> str:
    """Generate markdown release notes."""
    # Group issues by category
    categories = defaultdict(list)
    
    for issue in issues:
        issue_type = issue.fields.issuetype.name
        category = categorize_issue_type(issue_type)
        categories[category].append(issue)
    
    # Build markdown
    lines = []
    lines.append(f"# Release Notes - v{version}")
    lines.append(f"")
    lines.append(f"**Release Date:** {datetime.now().strftime('%Y-%m-%d')}")
    lines.append(f"**Total Changes:** {len(issues)}")
    lines.append(f"")
    lines.append("---")
    lines.append("")

    lines.append("## ⚠️ Action required on upgrade")
    lines.append("")
    if upgrade_actions is None:
        lines.append(f'Not assessed: the tickets in this release had no "{UPGRADE_ACTION_FIELD_NAME}" field.')
        lines.append("")
    elif not upgrade_actions:
        lines.append("No ticket in this release was marked as requiring action.")
        lines.append("")
    for issue in issues:
        action = (upgrade_actions or {}).get(issue.key)
        if not action:
            continue
        lines.append(f"### [{issue.key}]({jira_domain}/browse/{issue.key}): {issue.fields.summary}")
        lines.append("")
        for line in action.splitlines():
            line = line.strip()
            if line:
                lines.append(line if line.startswith(("- ", "* ")) else f"- {line}")
        lines.append("")
    
    # Define category order
    category_order = [
        '✨ New Features & Improvements',
        '🐛 Bug Fixes',
        '📝 Other'
    ]
    
    # Output each category
    for category in category_order:
        if category in categories:
            lines.append(f"## {category}")
            lines.append("")
            for issue in categories[category]:
                ticket_url = f"{jira_domain}/browse/{issue.key}"
                lines.append(f"- [{issue.key}]({ticket_url}): {issue.fields.summary}")
            lines.append("")
    
    return "\n".join(lines)


def assemble_release_notes_file(release_notes: str, existing_content: str, agent_guide: str) -> str:
    if AGENT_GUIDE_END in existing_content:
        existing_content = existing_content.split(AGENT_GUIDE_END, 1)[1]
    existing_content = existing_content.strip()
    guide_block = f"{AGENT_GUIDE_START}\n{agent_guide.strip()}\n\n---\n{AGENT_GUIDE_END}\n\n"
    if existing_content:
        return guide_block + release_notes.strip() + RELEASE_SEPARATOR + existing_content + "\n"
    return guide_block + release_notes.strip() + "\n"


# =============================================================================
# Main
# =============================================================================

def connect() -> JIRA:
    load_env_file()

    # Get credentials
    JIRA_DOMAIN = os.getenv('JIRA_DOMAIN', 'https://tensorleap.atlassian.net')
    JIRA_EMAIL = os.getenv('JIRA_EMAIL', 'omri.yonatani@tensorleap.ai')
    JIRA_API_TOKEN = os.getenv('JIRA_API_TOKEN', '')

    if not JIRA_API_TOKEN:
        print("ERROR: JIRA_API_TOKEN not set.")
        print("Please set it in .env file or as environment variable.")
        exit(1)

    # Connect to Jira
    print(f"Connecting to Jira: {JIRA_DOMAIN}")
    jira = JIRA(
        server=JIRA_DOMAIN,
        basic_auth=(JIRA_EMAIL, JIRA_API_TOKEN)
    )
    print(f"✅ Connected as: {jira.current_user()}\n")
    return jira


def main():
    jira = connect()
    JIRA_DOMAIN = os.getenv('JIRA_DOMAIN', 'https://tensorleap.atlassian.net')
    script_dir = Path(__file__).parent
    tickets_path = script_dir.parent / TICKETS_FILE

    if sys.argv[1:] == ["next-release"]:
        tag_next_release(jira, tickets_path)
        return

    # Get chart version
    version = get_chart_version()
    print(f"📦 Chart version: {version}\n")

    if not tickets_path.exists():
        print(f"ERROR: {TICKETS_FILE} not found. It lists the tickets whose code this branch ships;")
        print("Update Images writes it on master. Add it to this branch to get release notes.")
        exit(1)
    listed = parse_tickets_file(tickets_path.read_text(encoding='utf-8'))
    print(f"📋 {len(listed)} tickets listed in {TICKETS_FILE}")

    backported, merged_later = set(), set()
    github_token = os.getenv('GITHUB_TOKEN', '')
    if github_token:
        refs = released_refs(script_dir.parent / "charts" / "tensorleap" / "charts", version)
        backported, merged_later = ticket_keys_in_git(refs, github_token)
        print(f"🔀 Tickets named by commits only this release has: {sorted(backported) or 'none'}")
    else:
        print("⏭️  GITHUB_TOKEN not set: backported and later commits are not checked")

    # Create FixVersion in Jira (before fetching issues)
    create_fix_version_enabled = os.getenv('CREATE_FIX_VERSION', 'false').lower() == 'true'
    if create_fix_version_enabled:
        for project in PROJECTS:
            create_fix_version(jira, project, version, released=True, releaseDate=datetime.now().strftime('%Y-%m-%d'))
        print()

    upgrade_action_field_ids = find_upgrade_action_field_ids(jira.fields())

    all_issues = select_release_issues(
        jira, version, listed, backported, merged_later,
        ['summary', 'issuetype', 'project', *upgrade_action_field_ids],
    )

    print(f"\n📊 Total issues found: {len(all_issues)}\n")

    if not all_issues:
        print("No issues found matching the criteria.")
        return

    # Generate release notes
    upgrade_actions = collect_upgrade_actions(all_issues, upgrade_action_field_ids)
    release_notes = generate_release_notes(all_issues, version, JIRA_DOMAIN, upgrade_actions)

    # Print to console
    print("=" * 60)
    print(release_notes)
    print("=" * 60)

    # Save to file (prepend to existing content so newest is at top)
    output_path = script_dir.parent / OUTPUT_FILE

    existing_content = ""
    if output_path.exists():
        with open(output_path, 'r', encoding='utf-8') as f:
            existing_content = f.read()

    agent_guide = (script_dir / AGENT_GUIDE_FILE).read_text(encoding='utf-8')
    new_content = assemble_release_notes_file(release_notes, existing_content, agent_guide)

    with open(output_path, 'w', encoding='utf-8') as f:
        f.write(new_content)

    (script_dir.parent / LATEST_OUTPUT_FILE).write_text(release_notes, encoding='utf-8')

    print(f"\n✅ Release notes saved to: {output_path}")

    # Update fixVersion on all issues
    update_fix_version = os.getenv('UPDATE_FIX_VERSION', 'false').lower() == 'true'

    if update_fix_version:
        print(f"\n🔄 Updating fixVersion to '{version}' on {len(all_issues)} issues...")

        success_count = 0
        fail_count = 0

        for issue in all_issues:
            try:
                issue.update(fields={'fixVersions': [{'name': version}]})
                print(f"  ✅ {issue.key}")
                success_count += 1
            except Exception as e:
                print(f"  ❌ {issue.key}: {e}")
                fail_count += 1

        print(f"\n📊 fixVersion update complete: {success_count} succeeded, {fail_count} failed")
    else:
        print(f"\n⏭️  Skipping fixVersion update (set UPDATE_FIX_VERSION=true to enable)")


if __name__ == "__main__":
    main()
