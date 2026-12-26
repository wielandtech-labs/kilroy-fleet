#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Create the GitHub labels, milestones and issues from issues/*.md.

Needs Python 3.9+ and the GitHub CLI, signed in with `gh auth login`.

    python3 scripts/create_issues.py --repo OWNER/NAME --dry-run
    python3 scripts/create_issues.py --repo OWNER/NAME

Progress is saved in .issues-created.json, so a run that stops part-way can be
started again without making duplicates.
"""
import argparse
import json
import re
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
COLORS = {"agent-ready": "0E8A16", "needs-human": "D93F0B", "security": "B60205",
          "compliance": "5319E7"}
REF = re.compile(r"\{\{#(\d\d)\}\}")


def gh(*args, stdin=None):
    result = subprocess.run(["gh", *args], input=stdin, text=True, capture_output=True)
    if result.returncode:
        sys.exit(f"gh {' '.join(args[:3])} failed:\n{result.stderr.strip()}")
    return result.stdout.strip()


def post(path, data, method="POST"):
    return json.loads(gh("api", "--method", method, path, "--input", "-", stdin=json.dumps(data)))


def load():
    issues = []
    for path in sorted((ROOT / "issues").glob("[0-9][0-9]-*.md")):
        _, head, body = path.read_text(encoding="utf-8").split("---\n", 2)
        meta = dict(line.split(": ", 1) for line in head.strip().splitlines())
        issues.append({
            "key": path.name[:2],
            "title": meta["title"].strip('"'),
            "milestone": meta["milestone"].strip('"'),
            "labels": meta["labels"].split(", "),
            "body": body.strip() + "\n",
        })
    return issues


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--repo", required=True, help="OWNER/NAME")
    parser.add_argument("--dry-run", action="store_true", help="print the plan and change nothing")
    args = parser.parse_args()

    issues = load()
    if args.dry_run:
        for issue in issues:
            print(f"{issue['key']}  {issue['milestone'][:2]}  {issue['title']}  [{', '.join(issue['labels'])}]")
        print(f"\n{len(issues)} issues would be created in {args.repo}.")
        return

    state_path = ROOT / ".issues-created.json"
    state = json.loads(state_path.read_text()) if state_path.exists() else {"repo": args.repo, "issues": {}}
    if state["repo"] != args.repo:
        sys.exit(f"{state_path.name} belongs to {state['repo']}. Move it away to use {args.repo}.")
    done = state["issues"]
    base = f"repos/{args.repo}"

    existing = set(gh("api", "--paginate", f"{base}/labels?per_page=100", "--jq", ".[].name").splitlines())
    for label in sorted({name for issue in issues for name in issue["labels"]} - existing):
        post(f"{base}/labels", {"name": label, "color": COLORS.get(label, "C5DEF5")})

    def milestones():
        listed = gh("api", "--paginate", f"{base}/milestones?state=all&per_page=100",
                    "--jq", ".[] | [.number, .title] | @tsv")
        return {title: int(number) for number, title in (line.split("\t") for line in listed.splitlines())}

    numbers = milestones()
    for title in dict.fromkeys(issue["milestone"] for issue in issues):
        if title not in numbers:
            numbers[title] = post(f"{base}/milestones", {"title": title})["number"]

    def resolve(body):
        return REF.sub(lambda m: f"#{done[m[1]]}" if m[1] in done else f"(file {m[1]})", body)

    for issue in issues:
        if issue["key"] in done:
            continue
        created = post(f"{base}/issues", {
            "title": issue["title"], "body": resolve(issue["body"]),
            "milestone": numbers[issue["milestone"]], "labels": issue["labels"]})
        done[issue["key"]] = created["number"]
        state_path.write_text(json.dumps(state, indent=2))
        print(f"{issue['key']} -> #{created['number']}")
        time.sleep(1)  # stay under GitHub's limit on rapid creation

    # Some issues mention later ones, whose numbers are known only now.
    for issue in issues:
        if any(key > issue["key"] for key in REF.findall(issue["body"])):
            post(f"{base}/issues/{done[issue['key']]}", {"body": resolve(issue["body"])}, "PATCH")
    print(f"Done: {len(done)} issues in {args.repo}.")


if __name__ == "__main__":
    main()
