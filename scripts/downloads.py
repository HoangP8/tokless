#!/usr/bin/env python3
"""Publish release download stats for the README badge.

The weekly value is the number of downloads in the last seven days. GitHub
only exposes cumulative download counts per release asset, so exact rolling
windows need snapshots. If every asset was created inside the window, the
current total is already exact; otherwise the nearest timestamped snapshot is
used as the baseline.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.request
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any

WINDOW_DAYS = 45
HISTORY_TOLERANCE = timedelta(hours=2)
API_VERSION = "2022-11-28"


def parse_time(value: Any) -> datetime | None:
    if not isinstance(value, str) or not value:
        return None
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        return None
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)


def format_time(value: datetime) -> str:
    value = value.astimezone(timezone.utc)
    return value.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def github_get(url: str, token: str | None) -> Any:
    headers = {
        "Accept": "application/vnd.github+json",
        "X-GitHub-Api-Version": API_VERSION,
        "User-Agent": "tokless-downloads",
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"
    request = urllib.request.Request(url, headers=headers)
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.load(response)


def fetch_releases(owner: str, repo: str, token: str | None) -> list[dict[str, Any]]:
    releases: list[dict[str, Any]] = []
    page = 1
    while True:
        url = (
            f"https://api.github.com/repos/{owner}/{repo}/releases"
            f"?per_page=100&page={page}"
        )
        batch = github_get(url, token)
        if not isinstance(batch, list):
            raise RuntimeError("GitHub releases API returned a non-list response")
        releases.extend(batch)
        if len(batch) < 100:
            return releases
        page += 1


def collect_assets(releases: list[dict[str, Any]]) -> list[dict[str, Any]]:
    assets: list[dict[str, Any]] = []
    for release in releases:
        release_created = parse_time(release.get("created_at"))
        for asset in release.get("assets") or []:
            count = asset.get("download_count")
            if not isinstance(count, int) or count < 0:
                count = 0
            created = parse_time(asset.get("created_at")) or release_created
            assets.append(
                {
                    "name": asset.get("name") or "",
                    "download_count": count,
                    "created_at": created,
                }
            )
    return assets


def _series_baseline(
    series: dict[str, int], cutoff_date: str
) -> tuple[int, bool] | None:
    entries = sorted(
        (date, value)
        for date, value in series.items()
        if isinstance(value, int)
    )
    if not entries:
        return None
    for date, value in entries:
        if date == cutoff_date:
            # Date-only legacy snapshots have no reliable time of day.
            return value, True
    for date, value in entries:
        if date > cutoff_date:
            return value, True
    for date, value in reversed(entries):
        if date < cutoff_date:
            return value, True
    return None


def compute_window(
    total: int,
    assets: list[dict[str, Any]],
    history: list[dict[str, Any]],
    series: dict[str, int],
    now: datetime,
    days: int,
) -> tuple[int, bool]:
    cutoff = now - timedelta(days=days)

    old_downloads = any(
        asset["download_count"] > 0
        and (
            asset["created_at"] is None
            or asset["created_at"] <= cutoff
        )
        for asset in assets
    )
    if not old_downloads:
        return total, False

    candidates: list[tuple[datetime, int]] = []
    for entry in history:
        at = parse_time(entry.get("at"))
        value = entry.get("total")
        if at is not None and isinstance(value, int):
            candidates.append((at, value))

    if candidates:
        at, baseline = min(
            candidates,
            key=lambda item: (
                abs((item[0] - cutoff).total_seconds()),
                0 if item[0] >= cutoff else 1,
            ),
        )
        delta = abs((at - cutoff).total_seconds())
        return max(0, total - baseline), delta > HISTORY_TOLERANCE.total_seconds()

    fallback = _series_baseline(series, cutoff.date().isoformat())
    if fallback is not None:
        baseline, partial = fallback
        return max(0, total - baseline), partial
    return 0, True


def normalize_series(raw: Any) -> dict[str, int]:
    series: dict[str, int] = {}
    if isinstance(raw, dict):
        for date, value in raw.items():
            if isinstance(date, str) and isinstance(value, int) and value >= 0:
                series[date] = value
    return series


def normalize_history(raw: Any) -> list[dict[str, Any]]:
    history: list[dict[str, Any]] = []
    if isinstance(raw, list):
        for entry in raw:
            if not isinstance(entry, dict):
                continue
            at = parse_time(entry.get("at"))
            total = entry.get("total")
            if at is not None and isinstance(total, int) and total >= 0:
                history.append({"at": format_time(at), "total": total})
    history.sort(key=lambda entry: entry["at"])
    return history


def update_payload(
    old_payload: dict[str, Any],
    releases: list[dict[str, Any]],
    owner: str,
    repo: str,
    now: datetime,
) -> dict[str, Any]:
    assets = collect_assets(releases)
    total = sum(asset["download_count"] for asset in assets)
    generated_at = format_time(now)

    old_snapshots = old_payload.get("snapshots")
    if not isinstance(old_snapshots, dict):
        old_snapshots = {}

    series = normalize_series(old_snapshots.get("series"))
    history = normalize_history(old_snapshots.get("history"))

    if not history:
        old_generated = parse_time(old_payload.get("generatedAt"))
        old_stats = old_payload.get("stats")
        old_total = old_stats.get("total") if isinstance(old_stats, dict) else None
        if old_generated is not None and isinstance(old_total, int):
            history.append({"at": format_time(old_generated), "total": old_total})

    history = [entry for entry in history if entry["at"] != generated_at]
    history.append({"at": generated_at, "total": total})
    history.sort(key=lambda entry: entry["at"])
    keep_from = now - timedelta(days=WINDOW_DAYS)
    history = [
        entry
        for entry in history
        if (parse_time(entry["at"]) or keep_from) >= keep_from
    ]

    today = now.date()
    today_date = today.isoformat()
    series[today_date] = total
    keep_date = (today - timedelta(days=WINDOW_DAYS - 1)).isoformat()
    series = {
        date: value
        for date, value in series.items()
        if keep_date <= date <= today_date
    }
    series = dict(sorted(series.items()))

    day_value, day_partial = compute_window(
        total, assets, history, series, now, 1
    )
    week_value, week_partial = compute_window(
        total, assets, history, series, now, 7
    )
    month_value, month_partial = compute_window(
        total, assets, history, series, now, 30
    )

    dates = sorted(series)
    snapshots = {
        "windowDays": WINDOW_DAYS,
        "count": len(series),
        "firstDate": dates[0] if dates else None,
        "lastDate": dates[-1] if dates else None,
        "series": series,
        "history": history,
    }

    return {
        "schemaVersion": "1",
        "owner": owner,
        "repo": repo,
        "visibility": old_payload.get("visibility", "public"),
        "generatedAt": generated_at,
        "stats": {
            "total": total,
            "day": day_value,
            "week": week_value,
            "month": month_value,
        },
        "partial": {
            "day": day_partial,
            "week": week_partial,
            "month": month_partial,
        },
        "snapshots": snapshots,
        "profile": {
            "defaultMode": "hourly",
            "hourlyEnabled": True,
        },
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--owner", default=os.environ.get("GITHUB_REPOSITORY_OWNER", ""))
    parser.add_argument("--repo", default="")
    parser.add_argument("--output", required=True)
    args = parser.parse_args(argv)

    repo_full = os.environ.get("GITHUB_REPOSITORY", "")
    owner = args.owner or (repo_full.split("/", 1)[0] if "/" in repo_full else "")
    repo = args.repo or (repo_full.split("/", 1)[1] if "/" in repo_full else "")
    if not owner or not repo:
        parser.error("--owner and --repo (or GITHUB_REPOSITORY) are required")

    token = os.environ.get("GITHUB_TOKEN") or os.environ.get("GH_TOKEN")
    releases = fetch_releases(owner, repo, token)

    output = Path(args.output)
    old_payload: dict[str, Any] = {}
    if output.exists():
        try:
            loaded = json.loads(output.read_text())
            if isinstance(loaded, dict):
                old_payload = loaded
        except json.JSONDecodeError:
            old_payload = {}

    payload = update_payload(
        old_payload,
        releases,
        owner,
        repo,
        datetime.now(timezone.utc),
    )
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(payload, indent=2) + "\n")
    print(
        "Updated downloads stats: "
        f"total={payload['stats']['total']} "
        f"day={payload['stats']['day']} "
        f"week={payload['stats']['week']} "
        f"month={payload['stats']['month']}"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
