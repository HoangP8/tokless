#!/usr/bin/env python3
"""Tests for scripts/downloads.py."""

from __future__ import annotations

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))

import downloads  # noqa: E402


NOW = datetime(2026, 12, 21, 7, 0, tzinfo=timezone.utc)


def asset(created: datetime, count: int) -> dict:
    return {
        "name": "asset",
        "download_count": count,
        "created_at": created,
    }


class DownloadStatsTests(unittest.TestCase):
    def test_new_assets_use_total_for_all_windows(self) -> None:
        assets = [asset(NOW - timedelta(hours=15), 187)]
        for days, expected in ((1, 187), (7, 187), (30, 187)):
            value, partial = downloads.compute_window(
                187, assets, [], {}, NOW, days
            )
            self.assertEqual(value, expected)
            self.assertFalse(partial)

    def test_rolling_week_uses_seven_day_baseline(self) -> None:
        now = NOW + timedelta(days=7)
        assets = [asset(NOW - timedelta(hours=15), 500)]
        history = [
            {"at": "2026-12-21T07:00:00.000Z", "total": 187},
            {"at": "2026-12-28T07:00:00.000Z", "total": 500},
        ]
        value, partial = downloads.compute_window(
            500, assets, history, {}, now, 7
        )
        self.assertEqual(value, 313)
        self.assertFalse(partial)

    def test_missing_baseline_marks_partial(self) -> None:
        assets = [asset(NOW - timedelta(days=30), 500)]
        history = [{"at": "2026-12-21T07:00:00.000Z", "total": 500}]
        value, partial = downloads.compute_window(
            500, assets, history, {}, NOW, 7
        )
        self.assertEqual(value, 0)
        self.assertTrue(partial)

    def test_series_fallback_is_partial(self) -> None:
        assets = [asset(NOW - timedelta(days=30), 500)]
        series = {"2026-12-14": 100, "2026-12-21": 500}
        value, partial = downloads.compute_window(
            500, assets, [], series, NOW, 7
        )
        self.assertEqual(value, 400)
        self.assertTrue(partial)

    def test_update_payload_preserves_series_and_history(self) -> None:
        old = {
            "visibility": "public",
            "generatedAt": "2026-12-21T06:49:49.416Z",
            "stats": {"total": 187},
            "snapshots": {
                "series": {"2026-12-20": 64, "2026-12-21": 187},
            },
        }
        releases = [
            {
                "created_at": "2026-12-20T15:32:04Z",
                "assets": [
                    {
                        "name": "a",
                        "download_count": 200,
                        "created_at": "2026-12-20T15:34:38Z",
                    }
                ],
            }
        ]
        payload = downloads.update_payload(
            old, releases, "HoangP8", "tokless", NOW
        )
        self.assertEqual(payload["stats"]["total"], 200)
        self.assertEqual(payload["stats"]["week"], 200)
        self.assertFalse(payload["partial"]["week"])
        self.assertEqual(payload["snapshots"]["series"]["2026-12-20"], 64)
        self.assertEqual(payload["snapshots"]["series"]["2026-12-21"], 200)
        self.assertGreaterEqual(len(payload["snapshots"]["history"]), 2)
        self.assertEqual(payload["profile"]["defaultMode"], "hourly")


if __name__ == "__main__":
    unittest.main()
