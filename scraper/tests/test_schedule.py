from datetime import datetime, timedelta, timezone

from shopping_scraper.schedule import what_is_due

UTC = timezone.utc


def at(h, m=0, day=3):
    return datetime(2026, 12, day, h, m, tzinfo=UTC)  # Lisbon is UTC+0 in December


def test_first_start_indexes_and_waits_for_hour():
    assert what_is_due(at(3), None, None, hour=6) == ["index"]
    assert what_is_due(at(7), None, None, hour=6) == ["index", "prices"]


def test_prices_once_per_day():
    assert what_is_due(at(9), at(1), at(6, 30), hour=6) == []
    assert what_is_due(at(9, day=4), at(1), at(6, 30), hour=6) == ["prices"]


def test_catch_up_after_sleep():
    # laptop slept through the morning run; it runs when it wakes at 22:00
    assert what_is_due(at(22), at(1), at(7, day=2), hour=6) == ["prices"]


def test_weekly_index():
    assert what_is_due(at(9), at(9) - timedelta(days=7), at(8), hour=6) == ["index"]
