"""The built-in sync that production runs on every start (src/scripts/sync-builtins.ts).

Production still serves the first release's built-in items. The sync must
rename them in place (same ids, so logs follow the new names), add the
missing ones, set the retired ones inactive, delete nothing, never touch
items people added, create no users, and change nothing on a second run.

The upgrade is checked on a separate schema of the test database that holds
the built-ins exactly as production has them; hiding a retired item from the
list endpoints is checked through the running app.
"""

import os
import re
import subprocess
import time
import uuid
from datetime import datetime, timedelta

import psycopg2
import pytest

from test_customization.test_builtin_lists import DESIGN_LISTS
from utils.factories import fitness_log_payload

pytestmark = pytest.mark.customization

PROJECT_ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
BUILT_INS_SOURCE = os.path.join(PROJECT_ROOT, "src", "core", "database", "built-ins.ts")

TABLES = {
    "prayer-locations": "PrayerLocation",
    "other-prayer-types": "OtherPrayerType",
    "dhikr-types": "DhikrType",
    "fasting-types": "FastingType",
    "charity-types": "CharityType",
    "islamic-study-subjects": "IslamicStudySubject",
    "study-modes": "StudyMode",
    "fitness-activities": "FitnessActivity",
    "nutrition-foods": "NutritionFood",
    "fitrah-practices": "FitrahPractice",
}
LOOKUP_TABLES = ["PrayerStatus", "QuranActivityType", "TaskPriority", "TaskStatus", "FitnessIntensity"]
LOG_TABLES = ["DailyPrayerLog", "OtherPrayerLog", "DhikrLog", "CharityLog", "FitnessLog",
              "FitrahPracticeLog", "FitrahPracticeOnLog"]

# The built-ins production serves today, as the first release's seed made them
# (checked against production's rows on 20 Dec).
PRODUCTION_BUILT_INS = {
    "PrayerLocation": ["Masjid", "Home (Jamaah)", "Home (Individual)", "Work"],
    "OtherPrayerType": ["Tahajjud", "Duha", "Witr", "Eid"],
    "DhikrType": ["SubhanAllah", "Alhamdulillah", "Allahu Akbar", "Istighfar"],
    "FastingType": ["Ramadan", "Ayyam Al Bidh", "Arafah", "Ashura"],
    "CharityType": ["Zakah", "Sadaqah", "Sadaqah Jariyah"],
    "IslamicStudySubject": ["Aqeedah", "Fiqh", "Hadith Studies", "Seerah", "Islamic History"],
    "StudyMode": ["Reading Book", "Online Course", "Lecture Video", "One on One with Teacher", "Podcast"],
    "FitnessActivity": ["Running", "Swimming", "Horse Riding"],
    "NutritionFood": ["Dates", "Olive Oil", "Honey"],
    "FitrahPractice": ["Miswak", "Trimming Nails", "Ghusl"],
}
NO_RAKAH_COUNT = {"Eid"}

# Old name -> new name for every first-release item that has an equivalent.
RENAMED = {
    "Home (Individual)": "Home",
    "SubhanAllah": "Subhanallah",
    "Allahu Akbar": "Allahu akbar",
    "Ayyam Al Bidh": "White days",
    "Zakah": "Zakat",
    "Sadaqah Jariyah": "Sadaqah jariyah",
    "Hadith Studies": "Hadith",
    "Reading Book": "Book",
    "Lecture Video": "Online lecture",
    "One on One with Teacher": "With a teacher",
    "Olive Oil": "Olive oil",
    "Trimming Nails": "Clipping nails",
}
RETIRED = {"Home (Jamaah)", "Eid", "Fiqh", "Islamic History", "Online Course", "Horse Riding", "Ghusl"}

PRODUCTION_LOOKUPS = {
    "PrayerStatus": [("PRAYED_ON_TIME", "Prayed on Time"), ("PRAYED_LATE", "Prayed Late"),
                     ("QADA", "Qada"), ("MISSED", "Missed")],
    # LISTENING left out on purpose: a missing lookup is added.
    "QuranActivityType": [("RECITATION", "Recitation"), ("MEMORIZATION", "Memorization"),
                          ("REVISION", "Revision"), ("TAFSIR", "Tafsir"), ("TRANSLATION", "Translation")],
    "TaskPriority": [("HIGH", "High"), ("MEDIUM", "Medium"), ("LOW", "Low")],
    "TaskStatus": [("NOT_STARTED", "Not Started"), ("IN_PROGRESS", "In Progress"), ("COMPLETED", "Completed")],
    "FitnessIntensity": [("LOW", "Low"), ("MEDIUM", "Medium"), ("HIGH", "High")],
}


def new_id() -> str:
    """A cuid-shaped id, as the API's validation expects."""
    return "c" + uuid.uuid4().hex


def dhikr_arabic_from_source() -> dict:
    """The built-in dhikr Arabic, read from the module the sync uses (never typed here)."""
    with open(BUILT_INS_SOURCE, encoding="utf-8") as f:
        source = f.read()
    pairs = re.findall(r"\{ name: '([^']+)', arabicText: '([^']+)' \}", source)
    assert len(pairs) == 5, pairs
    return dict(pairs)


COMPILED_SCRIPT = os.path.join("dist", "scripts", "sync-builtins.js")


def sync_command(compiled: bool = False) -> list:
    """The sync from source (tsx), or the compiled script the Docker CMD runs."""
    return ["node", COMPILED_SCRIPT] if compiled else ["npx", "tsx", "src/scripts/sync-builtins.ts"]


def sync_env(database_url: str, test_env: dict) -> dict:
    env = {k: v for k, v in os.environ.items() if k != "SKIP_BUILTINS_SYNC"}
    env.update({**test_env, "DATABASE_URL": database_url})
    return env


def run_sync(database_url: str, test_env: dict, compiled: bool = False) -> subprocess.CompletedProcess:
    return subprocess.run(
        sync_command(compiled), env=sync_env(database_url, test_env),
        cwd=PROJECT_ROOT, capture_output=True, text=True, timeout=120,
    )


def fetch(conn, sql, params=()):
    with conn.cursor() as cur:
        cur.execute(sql, params)
        return cur.fetchall()


def snapshot(conn) -> dict:
    """Every column of every row the sync could touch, plus users and logs."""
    tables = list(TABLES.values()) + LOOKUP_TABLES + LOG_TABLES + ["User"]
    return {
        table: fetch(conn, f'SELECT row_to_json(t)::text FROM "{table}" t ORDER BY id')
        for table in tables
    }


# ── Production-shaped database ────────────────────────────────────────────


@pytest.fixture(scope="module")
def production_like(test_env, db_connection):
    """A schema migrated like production and holding production's built-ins,
    one person's logs on them, and items that person added."""
    schema = "builtin_sync_" + uuid.uuid4().hex[:8]
    base_url = test_env["DATABASE_URL"].split("?")[0]
    url = f"{base_url}?schema={schema}"
    env = {**os.environ, **test_env, "DATABASE_URL": url}
    subprocess.run(["npx", "prisma", "migrate", "deploy"], env=env, cwd=PROJECT_ROOT,
                   check=True, capture_output=True)

    conn = psycopg2.connect(base_url, options=f"-c search_path={schema}")
    conn.autocommit = True
    t0 = datetime(2026, 1, 15, 12, 0, 0)
    ids = {}

    for table, rows in PRODUCTION_LOOKUPS.items():
        for order, (name, label) in enumerate(rows, start=1):
            fetch_none(conn, f'INSERT INTO "{table}" (id, name, label, "sortOrder", "isActive", '
                             '"createdAt", "updatedAt") VALUES (%s,%s,%s,%s,true,%s,%s)',
                       (new_id(), name, label, order, t0, t0))

    for table, names in PRODUCTION_BUILT_INS.items():
        for i, name in enumerate(names):
            row_id = new_id()
            ids[(table, name)] = row_id
            created = t0 + timedelta(seconds=i)
            if table == "OtherPrayerType":
                fetch_none(conn, f'INSERT INTO "{table}" (id, "userId", name, "isDefault", '
                                 '"requiresRakahCount", "isActive", "createdAt", "updatedAt") '
                                 'VALUES (%s,NULL,%s,true,%s,true,%s,%s)',
                           (row_id, name, name not in NO_RAKAH_COUNT, created, created))
            else:
                fetch_none(conn, f'INSERT INTO "{table}" (id, "userId", name, "isDefault", '
                                 '"isActive", "createdAt", "updatedAt") '
                                 'VALUES (%s,NULL,%s,true,true,%s,%s)',
                           (row_id, name, created, created))

    owner = new_id()
    fetch_none(conn, 'INSERT INTO "User" (id, email, password, "isEmailVerified", "updatedAt") '
                     "VALUES (%s,%s,%s,true,%s)", (owner, "owner@example.test", "x", t0))
    ids["owner"] = owner

    # Items the person added, some named like an old or a new built-in.
    for table, name in [("CharityType", "Zakah"), ("OtherPrayerType", "Sunnah"),
                        ("PrayerLocation", "Home (Jamaah)")]:
        row_id = new_id()
        ids[("own", table, name)] = row_id
        fetch_none(conn, f'INSERT INTO "{table}" (id, "userId", name, "isDefault", "isActive", '
                         '"createdAt", "updatedAt") VALUES (%s,%s,%s,false,true,%s,%s)',
                   (row_id, owner, name, t0, t0))

    status_id = fetch(conn, 'SELECT id FROM "PrayerStatus" WHERE name = %s', ("PRAYED_ON_TIME",))[0][0]
    logs = {}

    def log(table, cols, values):
        log_id = new_id()
        names = ", ".join(f'"{c}"' for c in ["id", "userId", *cols, "date", "createdAt", "updatedAt"])
        marks = ", ".join(["%s"] * (len(cols) + 5))
        fetch_none(conn, f'INSERT INTO "{table}" ({names}) VALUES ({marks})',
                   (log_id, owner, *values, t0, t0, t0))
        return log_id

    logs["home"] = log("DailyPrayerLog", ["prayerName", "prayerStatusId", "prayerLocationId"],
                       ["FAJR", status_id, ids[("PrayerLocation", "Home (Individual)")]])
    logs["jamaah"] = log("DailyPrayerLog", ["prayerName", "prayerStatusId", "prayerLocationId"],
                         ["ZUHR", status_id, ids[("PrayerLocation", "Home (Jamaah)")]])
    logs["eid"] = log("OtherPrayerLog", ["otherPrayerTypeId"], [ids[("OtherPrayerType", "Eid")]])
    logs["subhanallah"] = log("DhikrLog", ["dhikrTypeId", "count"], [ids[("DhikrType", "SubhanAllah")], 33])
    logs["zakah"] = log("CharityLog", ["charityTypeId"], [ids[("CharityType", "Zakah")]])
    logs["own_zakah"] = log("CharityLog", ["charityTypeId"], [ids[("own", "CharityType", "Zakah")]])
    logs["horse"] = log("FitnessLog", ["fitnessActivityId", "quantity"], [ids[("FitnessActivity", "Horse Riding")], 30])
    fitrah_log = log("FitrahPracticeLog", [], [])
    fetch_none(conn, 'INSERT INTO "FitrahPracticeOnLog" (id, "logId", "practiceId") VALUES (%s,%s,%s)',
               (new_id(), fitrah_log, ids[("FitrahPractice", "Trimming Nails")]))

    before = snapshot(conn)
    first = run_sync(url, test_env)
    after_first = snapshot(conn)
    second = run_sync(url, test_env)
    after_second = snapshot(conn)

    yield {
        "conn": conn, "ids": ids, "logs": logs, "url": url,
        "before": before, "first": first, "after_first": after_first,
        "second": second, "after_second": after_second,
    }

    conn.close()
    fetch_none(db_connection, f'DROP SCHEMA IF EXISTS "{schema}" CASCADE')


def fetch_none(conn, sql, params=()):
    with conn.cursor() as cur:
        cur.execute(sql, params)


# ── Upgrade from production's built-ins ───────────────────────────────────


def test_sync_succeeds(production_like):
    first = production_like["first"]
    assert first.returncode == 0, first.stdout + first.stderr
    assert "renamed Home (Individual) to Home" in first.stdout


def test_sync_reports_items_people_added_with_a_built_in_name(production_like):
    """Read only: the person's own "Sunnah" now sits next to the new built-in
    Sunnah. The sync counts it in its log and leaves it as it is (their own
    "Zakah" and "Home (Jamaah)" match no current built-in name)."""
    for run in ("first", "second"):
        out = production_like[run].stdout
        assert "items people added with a built-in's name: other prayer types 1" in out, out
    own = production_like["ids"][("own", "OtherPrayerType", "Sunnah")]
    rows = fetch(production_like["conn"], 'SELECT name, "isActive" FROM "OtherPrayerType" WHERE id = %s',
                 (own,))
    assert rows == [("Sunnah", True)]


@pytest.mark.parametrize("table", list(PRODUCTION_BUILT_INS))
def test_old_built_ins_kept_with_same_ids(production_like, table):
    """Nothing is deleted: every old row is still there under its id, renamed
    where the new list has the same item, inactive where it has none."""
    conn, ids = production_like["conn"], production_like["ids"]
    for old in PRODUCTION_BUILT_INS[table]:
        rows = fetch(conn, f'SELECT name, "isActive", "userId" FROM "{table}" WHERE id = %s',
                     (ids[(table, old)],))
        assert len(rows) == 1, f"{table} {old} was deleted"
        name, active, user_id = rows[0]
        assert user_id is None
        if old in RETIRED:
            assert (name, active) == (old, False), (table, old)
        else:
            assert (name, active) == (RENAMED.get(old, old), True), (table, old)


@pytest.mark.parametrize("slug,expected", DESIGN_LISTS.items())
def test_active_built_ins_match_design(production_like, slug, expected):
    rows = fetch(production_like["conn"],
                 f'SELECT name FROM "{TABLES[slug]}" WHERE "userId" IS NULL AND "isActive"')
    assert sorted(r[0] for r in rows) == sorted(expected)


def test_missing_items_added(production_like):
    conn = production_like["conn"]
    rows = fetch(conn, 'SELECT name, "requiresRakahCount", "isDefault" FROM "OtherPrayerType" '
                       'WHERE "userId" IS NULL AND name IN (%s, %s)', ("Sunnah", "Istikhara"))
    assert sorted(rows) == [("Istikhara", True, True), ("Sunnah", True, True)]
    assert fetch(conn, 'SELECT count(*) FROM "QuranActivityType" WHERE name = %s', ("LISTENING",))[0][0] == 1


def test_built_in_dhikr_get_arabic_from_source(production_like):
    expected = dhikr_arabic_from_source()
    rows = fetch(production_like["conn"],
                 'SELECT name, "arabicText" FROM "DhikrType" WHERE "userId" IS NULL AND "isActive"')
    assert dict(rows) == expected


def test_logs_keep_their_items_and_show_new_names(production_like):
    conn, logs, ids = production_like["conn"], production_like["logs"], production_like["ids"]
    checks = [
        ("DailyPrayerLog", "prayerLocationId", "PrayerLocation", "home", ("PrayerLocation", "Home (Individual)"), "Home"),
        ("DailyPrayerLog", "prayerLocationId", "PrayerLocation", "jamaah", ("PrayerLocation", "Home (Jamaah)"), "Home (Jamaah)"),
        ("OtherPrayerLog", "otherPrayerTypeId", "OtherPrayerType", "eid", ("OtherPrayerType", "Eid"), "Eid"),
        ("DhikrLog", "dhikrTypeId", "DhikrType", "subhanallah", ("DhikrType", "SubhanAllah"), "Subhanallah"),
        ("CharityLog", "charityTypeId", "CharityType", "zakah", ("CharityType", "Zakah"), "Zakat"),
        ("CharityLog", "charityTypeId", "CharityType", "own_zakah", ("own", "CharityType", "Zakah"), "Zakah"),
        ("FitnessLog", "fitnessActivityId", "FitnessActivity", "horse", ("FitnessActivity", "Horse Riding"), "Horse Riding"),
    ]
    for log_table, fk, item_table, log_key, item_key, shown in checks:
        rows = fetch(conn, f'SELECT l."{fk}", i.name FROM "{log_table}" l '
                           f'JOIN "{item_table}" i ON i.id = l."{fk}" WHERE l.id = %s',
                     (logs[log_key],))
        assert rows == [(ids[item_key], shown)], log_key
    rows = fetch(conn, 'SELECT p.name FROM "FitrahPracticeOnLog" o JOIN "FitrahPractice" p '
                       'ON p.id = o."practiceId"')
    assert rows == [("Clipping nails",)]


def test_items_people_added_untouched(production_like):
    before, after = production_like["before"], production_like["after_first"]
    for table in ["CharityType", "OtherPrayerType", "PrayerLocation"]:
        own_before = [r for r in before[table] if '"userId":null' not in r[0]]
        own_after = [r for r in after[table] if '"userId":null' not in r[0]]
        assert own_before and own_before == own_after, table


def test_existing_lookups_and_logs_untouched_and_no_users_created(production_like):
    before, after = production_like["before"], production_like["after_first"]
    assert after["User"] == before["User"]
    for table in LOG_TABLES:
        assert after[table] == before[table], table
    for table in LOOKUP_TABLES:
        assert set(before[table]) <= set(after[table]), table
    assert len(after["QuranActivityType"]) == len(before["QuranActivityType"]) + 1


def test_second_run_changes_nothing(production_like):
    second = production_like["second"]
    assert second.returncode == 0, second.stdout + second.stderr
    assert "no changes" in second.stdout
    assert production_like["after_second"] == production_like["after_first"]


def test_failure_exits_non_zero_without_changes(production_like, test_env):
    """An unreachable database fails fast with exit code 1, so the start
    command's fallback starts the server anyway."""
    bad = "postgresql://nobody:wrong@localhost:5433/does_not_exist"
    result = run_sync(bad, {**test_env, "BUILTINS_SYNC_TIMEOUT_MS": "20000"})
    assert result.returncode == 1
    assert "nothing was changed" in result.stderr


def test_skip_switch(production_like, test_env):
    result = run_sync(production_like["url"], {**test_env, "SKIP_BUILTINS_SYNC": "true"})
    assert result.returncode == 0
    assert "skipped" in result.stdout


# ── Through the running app ────────────────────────────────────────────────


def test_retired_built_in_hidden_from_list_but_log_keeps_and_edits_it(api_client, auth_headers, db_connection, test_env):
    """A first-release built-in still active (as in production) disappears from
    the picker after the sync, while a log that uses it keeps it."""
    old_id = new_id()
    fetch_none(db_connection, 'INSERT INTO "FitnessActivity" (id, "userId", name, "isDefault", "isActive", '
                              '"updatedAt") VALUES (%s, NULL, %s, true, true, now())', (old_id, "Horse Riding"))
    try:
        listed = api_client.get("/api/v1/customization/fitness-activities", headers=auth_headers).json()["data"]
        assert old_id in [item["id"] for item in listed]
        created = api_client.post("/api/v1/tracking/fitness", headers=auth_headers,
                                  json=fitness_log_payload(old_id))
        assert created.status_code == 201, created.text
        log_id = created.json()["data"]["id"]

        result = run_sync(test_env["DATABASE_URL"], test_env)
        assert result.returncode == 0, result.stdout + result.stderr
        assert "set inactive Horse Riding" in result.stdout

        listed = api_client.get("/api/v1/customization/fitness-activities", headers=auth_headers).json()["data"]
        assert old_id not in [item["id"] for item in listed]
        log = api_client.get(f"/api/v1/tracking/fitness/{log_id}", headers=auth_headers)
        assert log.status_code == 200, log.text
        assert log.json()["data"]["fitnessActivityId"] == old_id
        assert log.json()["data"]["fitnessActivity"]["name"] == "Horse Riding"

        # The app resends the log's own item on every edit: that still saves.
        edit = api_client.put(f"/api/v1/tracking/fitness/{log_id}", headers=auth_headers,
                              json={"fitnessActivityId": old_id, "quantity": 45})
        assert edit.status_code == 200, edit.text
        assert edit.json()["data"]["fitnessActivityId"] == old_id
        assert edit.json()["data"]["quantity"] == 45
        # A new log can't use the retired item.
        again = api_client.post("/api/v1/tracking/fitness", headers=auth_headers,
                                json=fitness_log_payload(old_id))
        assert again.status_code == 400, again.text
    finally:
        # Leave the shared database as the other tests expect it.
        fetch_none(db_connection, 'DELETE FROM "FitnessLog" WHERE "fitnessActivityId" = %s', (old_id,))
        fetch_none(db_connection, 'DELETE FROM "FitnessActivity" WHERE id = %s', (old_id,))


# ── Edge cases, on an empty migrated schema, with the compiled script ─────


@pytest.fixture(scope="module")
def compiled():
    """Build dist/ the way the Docker image does, so these tests run the same
    compiled script as the container's CMD."""
    subprocess.run(["npm", "run", "build"], cwd=PROJECT_ROOT, check=True, capture_output=True,
                   timeout=300)
    assert os.path.exists(os.path.join(PROJECT_ROOT, COMPILED_SCRIPT))


@pytest.fixture(scope="module")
def empty_schema(test_env, db_connection, compiled):
    schema = "builtin_edge_" + uuid.uuid4().hex[:8]
    base_url = test_env["DATABASE_URL"].split("?")[0]
    url = f"{base_url}?schema={schema}"
    env = {**os.environ, **test_env, "DATABASE_URL": url}
    subprocess.run(["npx", "prisma", "migrate", "deploy"], env=env, cwd=PROJECT_ROOT,
                   check=True, capture_output=True)
    conn = psycopg2.connect(base_url, options=f"-c search_path={schema}")
    conn.autocommit = True
    yield {"conn": conn, "url": url, "base_url": base_url, "schema": schema}
    conn.close()
    fetch_none(db_connection, f'DROP SCHEMA IF EXISTS "{schema}" CASCADE')


@pytest.fixture
def edge(empty_schema):
    """The empty schema, emptied again before each test."""
    tables = ", ".join(f'"{t}"' for t in [*TABLES.values(), *LOOKUP_TABLES, "User"])
    fetch_none(empty_schema["conn"], f"TRUNCATE {tables} CASCADE")
    return empty_schema


def built_in_names(conn, table, active=True):
    return sorted(r[0] for r in fetch(
        conn, f'SELECT name FROM "{table}" WHERE "userId" IS NULL AND "isActive" = %s', (active,)))


def test_compiled_script_syncs_an_empty_database_then_changes_nothing(edge, test_env):
    first = run_sync(edge["url"], test_env, compiled=True)
    assert first.returncode == 0, first.stdout + first.stderr
    assert re.search(r"done: \d+ rows created or updated", first.stdout), first.stdout
    for slug, expected in DESIGN_LISTS.items():
        assert built_in_names(edge["conn"], TABLES[slug]) == sorted(expected), slug
    before = snapshot(edge["conn"])
    second = run_sync(edge["url"], test_env, compiled=True)
    assert second.returncode == 0, second.stdout + second.stderr
    assert "already in step, no changes" in second.stdout
    assert snapshot(edge["conn"]) == before


def test_active_renamed_row_wins_over_an_inactive_exact_match(edge, test_env):
    """An inactive "Zakat" and an active "Zakah" that holds the logs: the
    active row is renamed and stays on, the inactive one is not revived."""
    conn = edge["conn"]
    t0 = datetime(2026, 1, 15, 12, 0, 0)
    inactive_exact, active_old = new_id(), new_id()
    fetch_none(conn, 'INSERT INTO "CharityType" (id, "userId", name, "isDefault", "isActive", '
                     '"createdAt", "updatedAt") VALUES (%s,NULL,%s,true,false,%s,%s)',
               (inactive_exact, "Zakat", t0, t0))
    fetch_none(conn, 'INSERT INTO "CharityType" (id, "userId", name, "isDefault", "isActive", '
                     '"createdAt", "updatedAt") VALUES (%s,NULL,%s,true,true,%s,%s)',
               (active_old, "Zakah", t0 + timedelta(seconds=1), t0 + timedelta(seconds=1)))
    owner = new_id()
    fetch_none(conn, 'INSERT INTO "User" (id, email, password, "isEmailVerified", "updatedAt") '
                     "VALUES (%s,%s,%s,true,%s)", (owner, "edge@example.test", "x", t0))
    log_id = new_id()
    fetch_none(conn, 'INSERT INTO "CharityLog" (id, "userId", "charityTypeId", date, "createdAt", '
                     '"updatedAt") VALUES (%s,%s,%s,%s,%s,%s)', (log_id, owner, active_old, t0, t0, t0))

    result = run_sync(edge["url"], test_env, compiled=True)
    assert result.returncode == 0, result.stdout + result.stderr
    rows = dict((r[0], (r[1], r[2])) for r in fetch(
        conn, 'SELECT id, name, "isActive" FROM "CharityType" WHERE id IN (%s, %s)',
        (inactive_exact, active_old)))
    assert rows[active_old] == ("Zakat", True)
    assert rows[inactive_exact] == ("Zakat", False)
    assert fetch(conn, 'SELECT "charityTypeId" FROM "CharityLog" WHERE id = %s', (log_id,)) == [(active_old,)]
    assert built_in_names(conn, "CharityType") == sorted(DESIGN_LISTS["charity-types"])

    again = run_sync(edge["url"], test_env, compiled=True)
    assert "already in step, no changes" in again.stdout, again.stdout + again.stderr


def test_two_starts_at_once_add_each_item_once(edge, test_env):
    env = sync_env(edge["url"], test_env)
    procs = [subprocess.Popen(sync_command(compiled=True), env=env, cwd=PROJECT_ROOT,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
             for _ in range(2)]
    outs = [p.communicate(timeout=120) for p in procs]
    for proc, (out, err) in zip(procs, outs):
        assert proc.returncode == 0, out + err
    # One start added the items; the other waited for it and found them there.
    assert sorted("no changes" in out for out, _ in outs) == [False, True], outs
    for slug, expected in DESIGN_LISTS.items():
        names = built_in_names(edge["conn"], TABLES[slug])
        assert names == sorted(expected), slug
        assert built_in_names(edge["conn"], TABLES[slug], active=False) == [], slug


def test_start_waits_on_the_sync_lock_then_gives_up_without_changes(edge, test_env):
    """Another start holding the sync's lock: this one waits only for the
    lock timeout, then exits 1 with nothing written."""
    holder = psycopg2.connect(edge["base_url"])
    holder.autocommit = True
    try:
        fetch(holder, "SELECT pg_advisory_lock(hashtext('muhasabah:sync-builtins'))::text")
        started = time.monotonic()
        result = run_sync(edge["url"], test_env, compiled=True)
        elapsed = time.monotonic() - started
        assert result.returncode == 1, result.stdout + result.stderr
        assert 4 < elapsed < 20, elapsed
        assert "the transaction did not commit, nothing was changed" in result.stderr, result.stderr
        assert "saved" not in result.stderr
        for table in TABLES.values():
            assert built_in_names(edge["conn"], table) == [], table
    finally:
        holder.close()
    after = run_sync(edge["url"], test_env, compiled=True)
    assert after.returncode == 0, after.stdout + after.stderr


def test_blocked_table_times_out_and_rolls_back(edge, test_env):
    """A table held by another session: the lock timeout ends the blocked
    query within seconds (not the script's 30 s deadline), and the changes
    made before it are rolled back."""
    conn = edge["conn"]
    assert run_sync(edge["url"], test_env, compiled=True).returncode == 0
    stray = new_id()
    fetch_none(conn, 'INSERT INTO "PrayerLocation" (id, "userId", name, "isDefault", "isActive", '
                     '"updatedAt") VALUES (%s, NULL, %s, true, true, now())', (stray, "Stray"))
    blocker = psycopg2.connect(edge["base_url"], options=f"-c search_path={edge['schema']}")
    try:
        fetch_none(blocker, 'LOCK TABLE "FitnessActivity" IN ACCESS EXCLUSIVE MODE')
        started = time.monotonic()
        result = run_sync(edge["url"], {**test_env, "BUILTINS_SYNC_TIMEOUT_MS": "60000"}, compiled=True)
        elapsed = time.monotonic() - started
    finally:
        blocker.rollback()
        blocker.close()
    assert result.returncode == 1, result.stdout + result.stderr
    assert elapsed < 20, elapsed
    assert "lock timeout" in result.stderr, result.stderr
    assert "the transaction did not commit, nothing was changed" in result.stderr
    # The stray built-in would have been set inactive first; that was rolled back.
    assert fetch(conn, 'SELECT "isActive" FROM "PrayerLocation" WHERE id = %s', (stray,)) == [(True,)]
    # Nothing of the sync is left running in Postgres.
    left = fetch(conn, "SELECT count(*) FROM pg_stat_activity WHERE state <> 'idle' "
                       "AND query ILIKE '%%FitnessActivity%%' AND pid <> pg_backend_pid()")
    assert left == [(0,)]
