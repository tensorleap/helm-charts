from jira import JIRA
from jira.resources import Issue
import os
import re
from pathlib import Path
from datetime import datetime
from collections import defaultdict
from typing import Dict, List, Optional

# =============================================================================
# Configuration
# =============================================================================

# Projects to include in release notes
PROJECTS = ["EN", "NGNB"]

PROJECT_INCLUDED_SINCE = {"NGNB": "2026-12-21"}

FIX_VERSION_JIRA_FIELD= "fixVersion"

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


def build_jql() -> str:
    project_clauses = []
    for project in PROJECTS:
        since = PROJECT_INCLUDED_SINCE.get(project)
        if since:
            project_clauses.append(f'(project = {project} AND statusCategoryChangedDate >= "{since}")')
        else:
            project_clauses.append(f'project = {project}')
    return f'({" OR ".join(project_clauses)}) AND status = Done AND {FIX_VERSION_JIRA_FIELD} IS EMPTY ORDER BY issuetype ASC'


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


def create_fix_version(jira: JIRA, project_key: str, version_name: str) -> bool:
    """Create a FixVersion in Jira project. Returns True if created or already exists."""
    print(f"\n📌 Creating Jira FixVersion '{version_name}' in project {project_key}...")
    
    try:
        jira.create_version(name=version_name, project=project_key)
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

def main():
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
    
    # Get chart version
    version = get_chart_version()
    print(f"📦 Chart version: {version}\n")
    
    # Create FixVersion in Jira (before fetching issues)
    create_fix_version_enabled = os.getenv('CREATE_FIX_VERSION', 'false').lower() == 'true'
    if create_fix_version_enabled:
        for project in PROJECTS:
            create_fix_version(jira, project, version)
        print()
    
    upgrade_action_field_ids = find_upgrade_action_field_ids(jira.fields())

    # Build JQL query
    jql_query = build_jql()
    print(f"🔍 JQL: {jql_query}\n")
    
    # Fetch issues (enhanced_search_issues handles pagination automatically)
    all_issues = list(jira.enhanced_search_issues(
        jql_query,
        fields=['summary', 'issuetype', 'project', *upgrade_action_field_ids]
    ))
    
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
    script_dir = Path(__file__).parent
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

