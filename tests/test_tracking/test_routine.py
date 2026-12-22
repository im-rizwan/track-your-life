"""Routines: what someone chose to do regularly, how each day counts, and goals.

A day is kept when it reaches the size the item had on that day, whether it was
ticked in the routine or logged as itself. Changing the size, pausing or taking
an item out never changes the days before.
"""

import uuid
from concurrent.futures import ThreadPoolExecutor
from datetime import date, timedelta

import pytest

from utils.factories import (
    charity_log_payload,
    daily_prayer_payload,
    dhikr_log_payload,
    fasting_log_payload,
    fitness_log_payload,
    islamic_study_log_payload,
    other_prayer_payload,
    quran_log_payload,
)

pytestmark = pytest.mark.tracking

R = "/api/v1/routine"
T = "/api/v1/tracking"
FIVE = ["FAJR", "ZUHR", "ASR", "MAGHRIB", "ISHA"]


def ago(n):
    return (date.today() - timedelta(days=n)).isoformat()


def weekday(day):
    """0 is Sunday, as the API has it."""
    return (date.fromisoformat(day).weekday() + 1) % 7


def item_body(**over):
    return {"kind": "QURAN", "name": "Quran", "unit": "PAGES", "target": 1, "startDate": ago(10), **over}


def ok(r, code=200):
    assert r.status_code == code, r.text
    return r.json()["data"] if r.content else None


def add(api, h, **over):
    return ok(api.post(f"{R}/items", json=item_body(**over), headers=h), 201)


def tick(api, h, item, day, amount=0, steps=()):
    return ok(
        api.put(f"{R}/items/{item['id']}/days/{day}", json={"amount": amount, "steps": list(steps)}, headers=h)
    )


def insights(api, h, start=None, end=None, **q):
    params = {"startDate": start or ago(10), "endDate": end or ago(0), **q}
    return ok(api.get(f"{T}/summary/insights", params=params, headers=h))


def kept_days(api, h, item, **q):
    rows = [i for i in insights(api, h, **q)["routine"]["items"] if i["id"] == item["id"]]
    return rows[0]["keptDays"] if rows else []


def goal(api, h, **over):
    return ok(api.post(f"{R}/goals", json=over, headers=h), 201)


def goals(api, h):
    return {g["id"]: g for g in ok(api.get(f"{R}/goals", headers=h))}


# ── Items ─────────────────────────────────────────────────────────────────────


def test_a_new_account_has_no_routine(api_client, auth_headers):
    assert ok(api_client.get(f"{R}/items", headers=auth_headers)) == []
    assert ok(api_client.get(f"{R}/goals", headers=auth_headers)) == []


def test_needs_sign_in(api_client):
    assert api_client.get(f"{R}/items").status_code == 401
    assert api_client.post(f"{R}/goals", json={}).status_code == 401


def test_add_shows_in_order_with_its_plan(api_client, auth_headers):
    a = add(api_client, auth_headers)
    b = add(api_client, auth_headers, kind="CUSTOM", name="  Call   Mum ", unit="TIMES", days=[5, 5, 1], part="EVENING")
    assert (a["sortOrder"], b["sortOrder"]) == (0, 1)
    assert b["name"] == "Call Mum" and b["part"] == "EVENING"
    assert b["spans"] == [
        {"startDate": ago(10), "endDate": None, "unit": "TIMES", "target": 1, "days": [1, 5], "prayers": [], "steps": []}
    ]
    assert [i["id"] for i in ok(api_client.get(f"{R}/items", headers=auth_headers))] == [a["id"], b["id"]]


def test_prayers_are_counted_by_how_many_were_chosen(api_client, auth_headers):
    p = add(api_client, auth_headers, kind="PRAYERS", name="Prayers", unit="PRAYERS", target=99, prayers=["ISHA", "FAJR"])
    assert p["spans"][0]["target"] == 2 and p["spans"][0]["prayers"] == ["FAJR", "ISHA"]


def test_only_one_prayers_item(api_client, auth_headers):
    body = item_body(kind="PRAYERS", name="Prayers", unit="PRAYERS", prayers=FIVE)
    with ThreadPoolExecutor(4) as pool:
        codes = sorted(
            r.status_code
            for r in pool.map(lambda _: api_client.post(f"{R}/items", json=body, headers=auth_headers), range(4))
        )
    assert codes == [201, 409, 409, 409]


@pytest.mark.parametrize(
    "over,code",
    [
        ({"unit": "COUNT"}, 422),  # not a unit for Quran
        ({"target": 0}, 422),
        ({"target": 1.5}, 422),
        ({"days": []}, 422),
        ({"days": [7]}, 422),
        ({"name": "   "}, 422),
        ({"startDate": (date.today() + timedelta(days=5)).isoformat()}, 422),
        ({"kind": "PRAYERS", "unit": "PRAYERS"}, 400),  # no prayer chosen
        ({"kind": "DHIKR", "unit": "STEPS"}, 400),  # no steps
        ({"kind": "FASTING", "unit": "TIMES", "refId": "c" + uuid.uuid4().hex[:24]}, 400),  # unknown type
    ],
)
def test_refuses_what_makes_no_sense(api_client, auth_headers, over, code):
    r = api_client.post(f"{R}/items", json=item_body(**over), headers=auth_headers)
    assert r.status_code == code, r.text


def test_a_type_of_someone_elses_is_refused(api_client, auth_headers, second_auth_headers):
    theirs = ok(
        api_client.post("/api/v1/customization/dhikr-types", json={"name": "Private dhikr"}, headers=second_auth_headers), 201
    )
    body = item_body(kind="DHIKR", unit="COUNT", target=10, refId=theirs["id"])
    r = api_client.post(f"{R}/items", json=body, headers=auth_headers)
    assert r.status_code == 400 and r.json()["error"]["code"] == "ROUTINE_REF_NOT_FOUND"
    step = {"id": "a", "name": "x", "count": 3, "refId": theirs["id"]}
    body = item_body(kind="DHIKR", unit="STEPS", steps=[step])
    assert api_client.post(f"{R}/items", json=body, headers=auth_headers).status_code == 400


def test_retry_with_the_same_key_adds_once(api_client, auth_headers):
    h = {**auth_headers, "Idempotency-Key": str(uuid.uuid4())}
    first = ok(api_client.post(f"{R}/items", json=item_body(), headers=h), 201)
    again = ok(api_client.post(f"{R}/items", json=item_body(), headers=h), 201)
    assert first["id"] == again["id"]
    assert len(ok(api_client.get(f"{R}/items", headers=auth_headers))) == 1


def test_nobody_else_can_touch_an_item_or_goal(api_client, auth_headers, second_auth_headers):
    item = add(api_client, auth_headers)
    g = goal(api_client, auth_headers, kind="KEEP", title="Mine", itemId=item["id"], target=2, startDate=ago(3))
    i, them = f"{R}/items/{item['id']}", second_auth_headers
    plan = {"from": ago(0), "unit": "PAGES", "target": 2}
    calls = [
        api_client.put(i, json={"name": "x"}, headers=them),
        api_client.put(f"{i}/plan", json=plan, headers=them),
        *[api_client.post(f"{i}/{w}", json={"from": ago(0)}, headers=them) for w in ("pause", "resume", "archive", "unarchive")],
        api_client.delete(i, headers=them),
        api_client.put(f"{i}/days/{ago(0)}", json={"amount": 1}, headers=them),
        api_client.delete(f"{i}/days/{ago(0)}", headers=them),
        api_client.post(f"{R}/goals", json={"kind": "KEEP", "title": "t", "itemId": item["id"], "target": 1, "startDate": ago(0)}, headers=them),
        api_client.put(f"{R}/goals/{g['id']}", json={"title": "x"}, headers=them),
        api_client.put(f"{R}/goals/{g['id']}/end", json={"endedOn": ago(0)}, headers=them),
        api_client.put(f"{R}/goals/{g['id']}/steps/a", json={"doneOn": ago(0)}, headers=them),
        api_client.delete(f"{R}/goals/{g['id']}", headers=them),
    ]
    assert [c.status_code for c in calls] == [404] * len(calls)
    ok(api_client.put(f"{R}/order", json={"ids": [item["id"]]}, headers=them))
    assert ok(api_client.get(f"{R}/items", headers=auth_headers)) == [item]


def test_order(api_client, auth_headers):
    a, b, c = (add(api_client, auth_headers, name=n) for n in "abc")
    got = ok(api_client.put(f"{R}/order", json={"ids": [c["id"], a["id"], "c" + "0" * 24]}, headers=auth_headers))
    assert [i["name"] for i in got] == ["c", "a", "b"]


def test_delete_only_before_it_is_used(api_client, auth_headers):
    a, b = add(api_client, auth_headers), add(api_client, auth_headers)
    ok(api_client.delete(f"{R}/items/{a['id']}", headers=auth_headers), 204)
    tick(api_client, auth_headers, b, ago(1), 1)
    r = api_client.delete(f"{R}/items/{b['id']}", headers=auth_headers)
    assert r.status_code == 409 and r.json()["error"]["code"] == "ITEM_IN_USE"


# ── Its size over time ────────────────────────────────────────────────────────


def test_growing_leaves_the_past_as_it_was(api_client, auth_headers):
    item = add(api_client, auth_headers)
    for d in (4, 3, 1, 0):
        tick(api_client, auth_headers, item, ago(d), 1)
    plan = {"from": ago(1), "unit": "PAGES", "target": 2}
    got = ok(api_client.put(f"{R}/items/{item['id']}/plan", json=plan, headers=auth_headers))
    assert [(s["startDate"], s["endDate"], s["target"]) for s in got["spans"]] == [(ago(10), ago(2), 1), (ago(1), None, 2)]
    # One page was enough then and isn't now
    assert kept_days(api_client, auth_headers, item) == [ago(4), ago(3)]
    # Sent again (a retry after a lost answer), nothing changes
    again = ok(api_client.put(f"{R}/items/{item['id']}/plan", json=plan, headers=auth_headers))
    assert again["spans"] == got["spans"]


def test_changing_it_on_the_day_it_began_replaces_the_plan(api_client, auth_headers):
    item = add(api_client, auth_headers, startDate=ago(0))
    got = ok(
        api_client.put(f"{R}/items/{item['id']}/plan", json={"from": ago(0), "unit": "MINUTES", "target": 5}, headers=auth_headers)
    )
    assert [(s["startDate"], s["unit"]) for s in got["spans"]] == [(ago(0), "MINUTES")]


def test_a_plan_keeps_to_units_that_fit(api_client, auth_headers):
    item = add(api_client, auth_headers)
    r = api_client.put(f"{R}/items/{item['id']}/plan", json={"from": ago(0), "unit": "COUNT", "target": 5}, headers=auth_headers)
    assert r.status_code == 400 and r.json()["error"]["code"] == "ROUTINE_UNIT_MISMATCH"


def test_pause_and_resume(api_client, auth_headers):
    item = add(api_client, auth_headers, target=3)
    i = f"{R}/items/{item['id']}"
    got = ok(api_client.post(f"{i}/pause", json={"from": ago(5)}, headers=auth_headers))
    assert [(s["startDate"], s["endDate"]) for s in got["spans"]] == [(ago(10), ago(6))]
    assert ok(api_client.post(f"{i}/pause", json={"from": ago(5)}, headers=auth_headers))["spans"] == got["spans"]
    assert insights(api_client, auth_headers)["routine"]["planned"] == 5  # the paused days ask for nothing
    got = ok(api_client.post(f"{i}/resume", json={"from": ago(1)}, headers=auth_headers))
    assert [(s["startDate"], s["endDate"], s["target"]) for s in got["spans"]] == [(ago(10), ago(6), 3), (ago(1), None, 3)]
    assert ok(api_client.post(f"{i}/resume", json={"from": ago(1)}, headers=auth_headers))["spans"] == got["spans"]
    assert insights(api_client, auth_headers)["routine"]["planned"] == 7


def test_paused_on_its_first_day_it_remembers_its_size(api_client, auth_headers):
    item = add(api_client, auth_headers, target=4, startDate=ago(0))
    i = f"{R}/items/{item['id']}"
    ok(api_client.post(f"{i}/pause", json={"from": ago(0)}, headers=auth_headers))
    assert insights(api_client, auth_headers)["routine"]["planned"] == 0
    got = ok(api_client.post(f"{i}/resume", json={"from": ago(0)}, headers=auth_headers))
    assert [(s["startDate"], s["endDate"], s["target"]) for s in got["spans"]] == [(ago(0), None, 4)]


def test_taken_out_and_brought_back(api_client, auth_headers):
    item = add(api_client, auth_headers, kind="PRAYERS", name="Prayers", unit="PRAYERS", prayers=FIVE)
    i = f"{R}/items/{item['id']}"
    got = ok(api_client.post(f"{i}/archive", json={"from": ago(2)}, headers=auth_headers))
    assert got["archivedAt"] and got["spans"][-1]["endDate"] == ago(3)
    other = add(api_client, auth_headers, kind="PRAYERS", name="Again", unit="PRAYERS", prayers=FIVE)
    assert api_client.post(f"{i}/unarchive", json={"from": ago(0)}, headers=auth_headers).status_code == 409
    ok(api_client.delete(f"{R}/items/{other['id']}", headers=auth_headers), 204)
    got = ok(api_client.post(f"{i}/unarchive", json={"from": ago(0)}, headers=auth_headers))
    assert got["archivedAt"] is None and got["spans"][-1] == {**item["spans"][0], "startDate": ago(0)}


# ── Days ──────────────────────────────────────────────────────────────────────


def test_a_tick_is_set_as_a_whole(api_client, auth_headers):
    item = add(api_client, auth_headers, unit="MINUTES", target=10)
    tick(api_client, auth_headers, item, ago(1), 5)
    got = tick(api_client, auth_headers, item, ago(1), 5)
    assert got == {"itemId": item["id"], "date": ago(1), "amount": 5, "unit": "MINUTES", "steps": []}
    day = ok(api_client.get(f"{T}/summary", params={"date": ago(1)}, headers=auth_headers))
    assert day["routine"] == [got]
    row = insights(api_client, auth_headers)["routine"]["items"][0]
    assert (row["keptDays"], row["partDays"], row["amount"]) == ([], [ago(1)], 5)
    tick(api_client, auth_headers, item, ago(1), 12)
    assert kept_days(api_client, auth_headers, item) == [ago(1)]


def test_a_tick_made_without_the_day_never_takes_away(api_client, auth_headers):
    h = auth_headers
    count = add(api_client, h, kind="DHIKR", name="Istighfar", unit="COUNT", target=100)
    url = f"{R}/items/{count['id']}/days/{ago(1)}"
    tick(api_client, h, count, ago(1), 90)
    raised = lambda n: ok(api_client.put(url, json={"amount": n, "raise": True}, headers=h))["amount"]
    assert [raised(10), raised(0), raised(95), raised(95)] == [90, 90, 95, 95]
    assert tick(api_client, h, count, ago(1), 10)["amount"] == 10  # said outright, it is set
    # nothing there yet: it is simply saved
    assert ok(api_client.put(f"{R}/items/{count['id']}/days/{ago(2)}", json={"amount": 7, "raise": True}, headers=h))["amount"] == 7
    steps = [{"id": s, "name": s, "count": 1} for s in "abc"]
    adhkar = add(api_client, h, kind="DHIKR", name="Mine", unit="STEPS", target=3, steps=steps)
    tick(api_client, h, adhkar, ago(1), steps=["a", "b"])
    got = ok(api_client.put(f"{R}/items/{adhkar['id']}/days/{ago(1)}", json={"steps": ["c", "a"], "raise": True}, headers=h))
    assert sorted(got["steps"]) == ["a", "b", "c"]


def test_an_old_goal_can_be_put_back(api_client, auth_headers):
    body = {"kind": "STEPS", "title": "Juz Amma", "startDate": ago(800), "steps": [{"id": "a", "title": "An-Naba", "doneOn": ago(700)}, {"id": "b", "title": "An-Nas"}]}
    g = goal(api_client, auth_headers, **body)
    assert (g["startDate"], g["value"]) == (ago(800), 1)
    got = ok(api_client.put(f"{R}/goals/{g['id']}/end", json={"endedOn": ago(500)}, headers=auth_headers))
    assert got["endedOn"] == ago(500)
    ahead = {**body, "startDate": ago(-5)}
    assert api_client.post(f"{R}/goals", json=ahead, headers=auth_headers).status_code == 422


def test_clearing_a_day(api_client, auth_headers):
    item = add(api_client, auth_headers)
    tick(api_client, auth_headers, item, ago(1), 1)
    url = f"{R}/items/{item['id']}/days/{ago(1)}"
    for _ in range(2):  # a second time, or a retry, is fine
        ok(api_client.delete(url, headers=auth_headers), 204)
    assert ok(api_client.get(f"{T}/summary", params={"date": ago(1)}, headers=auth_headers))["routine"] == []
    tick(api_client, auth_headers, item, ago(1), 1)
    assert tick(api_client, auth_headers, item, ago(1), 0)["amount"] == 0
    assert kept_days(api_client, auth_headers, item) == []


def test_ticks_sent_together_leave_one_entry(api_client, auth_headers, db_connection):
    item = add(api_client, auth_headers)
    url = f"{R}/items/{item['id']}/days/{ago(0)}"
    with ThreadPoolExecutor(6) as pool:
        codes = {r.status_code for r in pool.map(lambda _: api_client.put(url, json={"amount": 1}, headers=auth_headers), range(6))}
    assert codes == {200}
    with db_connection.cursor() as cur:
        cur.execute('SELECT count(*) FROM "RoutineEntry" WHERE "itemId" = %s', (item["id"],))
        assert cur.fetchone()[0] == 1


def test_prayers_are_logged_as_prayers(api_client, auth_headers):
    item = add(api_client, auth_headers, kind="PRAYERS", name="Prayers", unit="PRAYERS", prayers=FIVE)
    r = api_client.put(f"{R}/items/{item['id']}/days/{ago(0)}", json={"amount": 5}, headers=auth_headers)
    assert r.status_code == 400 and r.json()["error"]["code"] == "ROUTINE_PRAYERS_ARE_LOGGED"


@pytest.mark.parametrize("day", ["2026-02-30", "x", "1999-01-01", (date.today() + timedelta(days=3)).isoformat()])
def test_days_that_cannot_be_ticked(api_client, auth_headers, day):
    item = add(api_client, auth_headers)
    assert api_client.put(f"{R}/items/{item['id']}/days/{day}", json={"amount": 1}, headers=auth_headers).status_code == 422


# ── What was logged elsewhere counts ──────────────────────────────────────────


def test_prayers_count_the_chosen_ones_that_were_prayed(api_client, auth_headers, ref_prayer_statuses):
    status = {s["name"]: s["id"] for s in ref_prayer_statuses}
    item = add(api_client, auth_headers, kind="PRAYERS", name="Prayers", unit="PRAYERS", prayers=["FAJR", "ISHA"])

    def log(name, what, day):
        ok(api_client.post(f"{T}/prayers/daily", json=daily_prayer_payload(status[what], name, date=day), headers=auth_headers), 201)

    log("FAJR", "PRAYED_ON_TIME", ago(2)), log("ISHA", "QADA", ago(2))
    log("FAJR", "PRAYED_LATE", ago(1)), log("ISHA", "MISSED", ago(1)), log("ASR", "PRAYED_ON_TIME", ago(1))
    row = next(i for i in insights(api_client, auth_headers)["routine"]["items"] if i["id"] == item["id"])
    assert (row["keptDays"], row["partDays"], row["amount"]) == ([ago(2)], [ago(1)], 3)


def test_quran_verses_add_up_and_pages_do_not(api_client, auth_headers, quran_activity_type_id):
    verses = add(api_client, auth_headers, unit="VERSES", target=10)
    pages = add(api_client, auth_headers, unit="PAGES", target=1)
    any_ = add(api_client, auth_headers, unit="TIMES", target=1)
    body = quran_log_payload(quran_activity_type_id, date=ago(1), surahNumber=2, versesCount=7)
    body.pop("juzzNumber", None)
    ok(api_client.post(f"{T}/quran", json=body, headers=auth_headers), 201)
    assert kept_days(api_client, auth_headers, verses) == []
    tick(api_client, auth_headers, verses, ago(1), 3)  # the rest, on top of the seven logged
    assert kept_days(api_client, auth_headers, verses) == [ago(1)]
    assert kept_days(api_client, auth_headers, pages) == []
    assert kept_days(api_client, auth_headers, any_) == [ago(1)]
    data = insights(api_client, auth_headers)
    assert (data["quran"]["verses"], data["quran"]["days"]) == (10, 1)
    assert [d["quranVerses"] for d in data["days"] if d["date"] == ago(1)] == [10]


def two_dhikr(api_client, headers):
    items = ok(api_client.get("/api/v1/customization/dhikr-types", headers=headers))
    return items[0], items[1]


def test_dhikr_of_its_own_type(api_client, auth_headers):
    a, b = two_dhikr(api_client, auth_headers)
    item = add(api_client, auth_headers, kind="DHIKR", name=a["name"], unit="COUNT", target=100, refId=a["id"])
    any_ = add(api_client, auth_headers, kind="DHIKR", name="Any dhikr", unit="COUNT", target=100)
    for t, n in ((a, 60), (b, 40)):
        ok(api_client.post(f"{T}/dhikr", json=dhikr_log_payload(t["id"], date=ago(1), count=n), headers=auth_headers), 201)
    assert kept_days(api_client, auth_headers, item) == []
    assert kept_days(api_client, auth_headers, any_) == [ago(1)]
    tick(api_client, auth_headers, item, ago(1), 40)
    data = insights(api_client, auth_headers)
    assert data["dhikr"]["count"] == 140
    assert {t["name"]: t["count"] for t in data["dhikr"]["byType"]} == {a["name"]: 100, b["name"]: 40}


def test_a_list_of_dhikr(api_client, auth_headers):
    a, b = two_dhikr(api_client, auth_headers)
    steps = [
        {"id": "one", "name": a["name"], "count": 33, "refId": a["id"]},
        {"id": "two", "name": b["name"], "count": 33, "refId": b["id"]},
        {"id": "three", "name": "My own dua", "count": 1, "refId": None},
    ]
    item = add(api_client, auth_headers, kind="DHIKR", name="After salah", unit="STEPS", target=1, steps=steps)
    assert item["spans"][0]["target"] == 3 and item["spans"][0]["steps"] == steps
    # The first was logged on the counter; the circle ticks all three
    ok(api_client.post(f"{T}/dhikr", json=dhikr_log_payload(a["id"], date=ago(1), count=33), headers=auth_headers), 201)
    tick(api_client, auth_headers, item, ago(1), steps=["two"])
    row = insights(api_client, auth_headers)["routine"]["items"][0]
    assert (row["keptDays"], row["partDays"], row["amount"]) == ([], [ago(1)], 2)
    tick(api_client, auth_headers, item, ago(1), steps=["one", "two", "three", "two", "gone"])
    data = insights(api_client, auth_headers)
    assert data["routine"]["items"][0]["keptDays"] == [ago(1)]
    assert data["dhikr"]["count"] == 33 + 33 + 1  # the one already logged isn't counted twice


def test_the_other_areas(
    api_client, auth_headers, other_prayer_type_id, fasting_type_id, charity_type_id, islamic_study_subject_id, study_mode_id, fitness_activity_id
):
    h, day = auth_headers, ago(1)
    witr = add(api_client, h, kind="OTHER_PRAYER", name="Witr", unit="RAKAHS", target=4, refId=other_prayer_type_id)
    fast = add(api_client, h, kind="FASTING", name="Fast", unit="TIMES", refId=fasting_type_id)
    give = add(api_client, h, kind="CHARITY", name="Give", unit="TIMES")
    study = add(api_client, h, kind="STUDY", name="Study", unit="MINUTES", target=30, refId=islamic_study_subject_id)
    move = add(api_client, h, kind="MOVEMENT", name="Walk", unit="MINUTES", target=20, refId=fitness_activity_id)
    for path, body in (
        ("prayers/other", other_prayer_payload(other_prayer_type_id, date=day, rakahs=3)),
        ("fasting", fasting_log_payload(fasting_type_id, date=day)),
        ("charity", charity_log_payload(charity_type_id, date=day)),
        ("islamic-study", islamic_study_log_payload(islamic_study_subject_id, study_mode_id, date=day, durationMins=20)),
        ("fitness", fitness_log_payload(fitness_activity_id, date=day, quantity=5, quantityUnit="km")),
    ):
        ok(api_client.post(f"{T}/{path}", json=body, headers=h), 201)
    kept = [i["name"] for i in insights(api_client, h)["routine"]["items"] if i["keptDays"]]
    assert kept == ["Fast", "Give"]  # 3 of 4 rakahs, 20 of 30 minutes, and 5 km isn't minutes
    tick(api_client, h, witr, day, 1), tick(api_client, h, study, day, 10), tick(api_client, h, move, day, 20)
    data = insights(api_client, h)
    assert all(i["keptDays"] == [day] for i in data["routine"]["items"])
    assert (data["study"]["minutes"], data["health"]["movement"]["minutes"]) == (30, 20)
    assert (data["fasting"]["count"], data["charity"]["count"]) == (1, 1)
    # A fast only ticked counts as a fast too
    tick(api_client, h, fast, ago(2), 1), tick(api_client, h, give, ago(2), 1)
    data = insights(api_client, h)
    assert (data["fasting"]["count"], data["charity"]["count"]) == (2, 2)


# ── Rhythm ────────────────────────────────────────────────────────────────────


def test_planned_follows_the_days_chosen(api_client, auth_headers):
    day = ago(3)
    item = add(api_client, auth_headers, startDate=ago(9), days=[weekday(day)])
    other = ago(4)
    tick(api_client, auth_headers, item, day, 1), tick(api_client, auth_headers, item, other, 1)
    row = insights(api_client, auth_headers, start=ago(9), end=ago(0))["routine"]["items"][0]
    # A day off that was done anyway is kept, but it was never owed
    assert (row["planned"], row["kept"], row["keptDays"]) == (1, 1, [other, day])


def test_a_day_under_way_is_not_a_gap(api_client, auth_headers):
    item = add(api_client, auth_headers, startDate=ago(2))
    tick(api_client, auth_headers, item, ago(1), 1)
    q = {"start": ago(2), "end": ago(0), "today": ago(0)}
    r = insights(api_client, auth_headers, **q)["routine"]
    assert (r["planned"], r["kept"]) == (2, 1)
    tick(api_client, auth_headers, item, ago(0), 1)
    r = insights(api_client, auth_headers, **q)["routine"]
    assert (r["planned"], r["kept"]) == (3, 2)
    days = {d["date"]: (d["routineKept"], d["routinePlanned"]) for d in insights(api_client, auth_headers, **q)["days"]}
    assert days == {ago(2): (0, 1), ago(1): (1, 1), ago(0): (1, 1)}


def test_a_tick_colours_its_area(api_client, auth_headers):
    q = add(api_client, auth_headers)
    c = add(api_client, auth_headers, kind="CUSTOM", name="Read", unit="TIMES")
    tick(api_client, auth_headers, q, ago(1), 1), tick(api_client, auth_headers, c, ago(1), 1)
    data = insights(api_client, auth_headers, start=ago(1), end=ago(1))
    assert data["days"][0]["areas"] == ["quran", "tasks"]
    assert data["tasks"]["done"] == 0  # a habit isn't an errand
    days = ok(api_client.get(f"{T}/summary/days", params={"startDate": ago(1), "endDate": ago(1)}, headers=auth_headers))
    assert days["days"] == [{"date": ago(1), "total": 2, "counts": {"routine": 2}}]


def test_a_full_year_in_one_call(api_client, auth_headers):
    items = [add(api_client, auth_headers, name=f"Item {n}", startDate=ago(364)) for n in range(8)]
    for d in range(0, 364, 30):
        tick(api_client, auth_headers, items[0], ago(d), 1)
    r = insights(api_client, auth_headers, start=ago(364), end=ago(0))["routine"]
    assert (r["planned"], r["kept"], len(r["items"])) == (365 * 8, 13, 8)


def test_first_day(api_client, auth_headers):
    url = f"{T}/summary/first-day"
    assert ok(api_client.get(url, headers=auth_headers)) == {"date": None}
    item = add(api_client, auth_headers)
    tick(api_client, auth_headers, item, ago(3), 1), tick(api_client, auth_headers, item, ago(200), 1)
    assert ok(api_client.get(url, headers=auth_headers)) == {"date": ago(200)}


# ── Goals ─────────────────────────────────────────────────────────────────────


def test_keep_goal_and_its_milestones(api_client, auth_headers):
    h = auth_headers
    item = add(api_client, h, startDate=ago(20))
    g = goal(api_client, h, kind="KEEP", title="Quran for a while", itemId=item["id"], target=8, startDate=ago(9), endDate=ago(-20))
    assert [m["at"] for m in g["milestones"]] == [2, 4, 6, 8]
    tick(api_client, h, item, ago(12), 1)  # before the goal began
    for d in range(9, 4, -1):
        tick(api_client, h, item, ago(d), 1)
    got = goals(api_client, h)[g["id"]]
    assert got["value"] == 5 and got["reachedOn"] is None
    assert [m["reachedOn"] for m in got["milestones"]] == [ago(8), ago(6), None, None]
    for d in (4, 3, 2):
        tick(api_client, h, item, ago(d), 1)
    assert goals(api_client, h)[g["id"]]["reachedOn"] == ago(2)
    # An undo is taken back everywhere
    ok(api_client.delete(f"{R}/items/{item['id']}/days/{ago(9)}", headers=h), 204)
    got = goals(api_client, h)[g["id"]]
    assert got["reachedOn"] is None and got["milestones"][0]["reachedOn"] == ago(7)


def test_reach_goal_adds_up_in_its_own_unit(api_client, auth_headers):
    h = auth_headers
    item = add(api_client, h, target=2)
    g = goal(api_client, h, kind="REACH", title="Ten pages", itemId=item["id"], target=10, startDate=ago(9))
    assert g["unit"] == "PAGES"
    tick(api_client, h, item, ago(5), 4), tick(api_client, h, item, ago(4), 5)
    ok(api_client.put(f"{R}/items/{item['id']}/plan", json={"from": ago(1), "unit": "MINUTES", "target": 5}, headers=h))
    tick(api_client, h, item, ago(1), 30)  # minutes aren't pages
    got = goals(api_client, h)[g["id"]]
    assert (got["value"], got["reachedOn"]) == (9, None)
    tick(api_client, h, item, ago(3), 1)
    assert goals(api_client, h)[g["id"]]["reachedOn"] == ago(3)


def test_reach_needs_something_counted(api_client, auth_headers):
    item = add(api_client, auth_headers, kind="CUSTOM", name="Read", unit="TIMES")
    body = {"kind": "REACH", "title": "x", "itemId": item["id"], "target": 5, "startDate": ago(0)}
    r = api_client.post(f"{R}/goals", json=body, headers=auth_headers)
    assert r.status_code == 400 and r.json()["error"]["code"] == "GOAL_NEEDS_AMOUNT"


def test_own_milestones(api_client, auth_headers):
    h = auth_headers
    steps = [{"id": s, "title": f"Part {s}"} for s in "abc"]
    g = goal(api_client, h, kind="STEPS", title="Learn Al-Mulk", steps=steps, startDate=ago(5))
    assert (g["target"], g["value"], g["itemId"]) == (3, 0, None)
    url = f"{R}/goals/{g['id']}/steps"
    with ThreadPoolExecutor(3) as pool:  # ticked together, none is lost
        codes = {r.status_code for r in pool.map(lambda s: api_client.put(f"{url}/{s}", json={"doneOn": ago(1)}, headers=h), "abc")}
    assert codes == {200}
    got = goals(api_client, h)[g["id"]]
    assert (got["value"], got["reachedOn"]) == (3, ago(1))
    got = ok(api_client.put(f"{url}/b", json={"doneOn": None}, headers=h))
    assert (got["value"], got["reachedOn"]) == (2, None)
    assert [m["title"] for m in got["milestones"]] == ["Part a", "Part b", "Part c"]
    assert api_client.put(f"{url}/zzz", json={"doneOn": None}, headers=h).status_code == 404


@pytest.mark.parametrize(
    "over",
    [
        {"kind": "KEEP"},  # no item
        {"kind": "STEPS", "steps": []},
        {"kind": "STEPS", "steps": [{"id": "a", "title": "x"}, {"id": "a", "title": "y"}]},
        {"kind": "STEPS", "steps": [{"id": "a", "title": "x"}], "endDate": ago(9)},
        {"kind": "STEPS", "steps": [{"id": "a", "title": "x"}], "endDate": ago(-400)},
    ],
)
def test_goals_that_make_no_sense(api_client, auth_headers, over):
    body = {"title": "x", "startDate": ago(5), **over}
    assert api_client.post(f"{R}/goals", json=body, headers=auth_headers).status_code == 422


def test_more_days_than_there_are(api_client, auth_headers):
    item = add(api_client, auth_headers)
    body = {"kind": "KEEP", "title": "x", "itemId": item["id"], "target": 8, "startDate": ago(0), "endDate": ago(-6)}
    assert api_client.post(f"{R}/goals", json=body, headers=auth_headers).status_code == 422
    g = goal(api_client, auth_headers, **{**body, "target": 7})
    r = api_client.put(f"{R}/goals/{g['id']}", json={"endDate": ago(-3)}, headers=auth_headers)
    assert r.status_code == 400 and r.json()["error"]["code"] == "GOAL_TOO_FEW_DAYS"
    assert ok(api_client.put(f"{R}/goals/{g['id']}", json={"endDate": None, "target": 40}, headers=auth_headers))["target"] == 40


def test_letting_go_and_taking_up_again(api_client, auth_headers):
    h = auth_headers
    item = add(api_client, h)
    g = goal(api_client, h, kind="KEEP", title="x", itemId=item["id"], target=5, startDate=ago(6))
    for d in (5, 1):
        tick(api_client, h, item, ago(d), 1)
    got = ok(api_client.put(f"{R}/goals/{g['id']}/end", json={"endedOn": ago(3)}, headers=h))
    assert (got["endedOn"], got["value"]) == (ago(3), 1)
    got = ok(api_client.put(f"{R}/goals/{g['id']}/end", json={"endedOn": None}, headers=h))
    assert (got["endedOn"], got["value"]) == (None, 2)


def test_account_deletion_takes_the_routine_with_it(api_client, auth_headers, registered_user, db_connection):
    item = add(api_client, auth_headers)
    tick(api_client, auth_headers, item, ago(0), 1)
    goal(api_client, auth_headers, kind="KEEP", title="x", itemId=item["id"], target=5, startDate=ago(0))
    uid = registered_user["user"]["id"]
    with db_connection.cursor() as cur:
        cur.execute('DELETE FROM "User" WHERE id = %s', (uid,))
        for table in ("RoutineItem", "RoutineEntry", "Goal"):
            cur.execute(f'SELECT count(*) FROM "{table}" WHERE "userId" = %s', (uid,))
            assert cur.fetchone()[0] == 0


# ── What a separate review found ──────────────────────────────────────────────


def change(api, h, item, what, day, code=200, **body):
    call = api.put if what == "plan" else api.post
    return ok(call(f"{R}/items/{item['id']}/{what}", json={"from": day, **body}, headers=h), code)


@pytest.mark.parametrize("what", ["pause", "archive"])
def test_stopping_on_a_day_already_done_keeps_that_day(api_client, auth_headers, what):
    item = add(api_client, auth_headers)
    g = goal(api_client, auth_headers, kind="KEEP", title="Three days", itemId=item["id"], target=3, startDate=ago(2))
    for d in (2, 1, 0):
        tick(api_client, auth_headers, item, ago(d), 1)
    got = change(api_client, auth_headers, item, what, ago(0))
    assert got["spans"][-1]["endDate"] == ago(0)
    assert goals(api_client, auth_headers)[g["id"]]["reachedOn"] == ago(0)
    assert kept_days(api_client, auth_headers, item) == [ago(2), ago(1), ago(0)]
    # Again (a retry), nothing changes
    assert change(api_client, auth_headers, item, what, ago(0))["spans"] == got["spans"]
    # Taken up again the same day, it goes on without a gap or an overlap
    back = change(api_client, auth_headers, item, "resume" if what == "pause" else "unarchive", ago(0))
    assert [(s["startDate"], s["endDate"]) for s in back["spans"]] == [(ago(10), ago(1)), (ago(0), None)]


def test_stopping_on_a_day_kept_by_a_log_keeps_that_day(api_client, auth_headers, ref_prayer_statuses):
    item = add(api_client, auth_headers, kind="PRAYERS", name="Fajr", unit="PRAYERS", prayers=["FAJR"])
    ok(api_client.post(f"{T}/prayers/daily", json=daily_prayer_payload(ref_prayer_statuses[0]["id"], date=ago(0)), headers=auth_headers), 201)
    change(api_client, auth_headers, item, "archive", ago(0))
    assert kept_days(api_client, auth_headers, item) == [ago(0)]


def test_a_bigger_plan_can_wait_until_tomorrow(api_client, auth_headers):
    item = add(api_client, auth_headers)
    tick(api_client, auth_headers, item, ago(0), 1)
    # Two days ahead of UTC is still tomorrow for someone far enough east
    for ahead in (-1, -2):
        change(api_client, auth_headers, item, "plan", ago(ahead), unit="PAGES", target=5)
    late = {"from": ago(-3), "unit": "PAGES", "target": 5}
    assert api_client.put(f"{R}/items/{item['id']}/plan", json=late, headers=auth_headers).status_code == 422
    assert kept_days(api_client, auth_headers, item) == [ago(0)]


@pytest.mark.parametrize("what", ["plan", "resume"])
def test_a_late_change_does_not_restart_what_was_taken_out(api_client, auth_headers, what):
    item = add(api_client, auth_headers)
    out = change(api_client, auth_headers, item, "archive", ago(5))
    body = {"unit": "PAGES", "target": 2} if what == "plan" else {}
    call = api_client.put if what == "plan" else api_client.post
    r = call(f"{R}/items/{item['id']}/{what}", json={"from": ago(4), **body}, headers=auth_headers)
    assert r.status_code == 409 and r.json()["error"]["code"] == "ROUTINE_ITEM_ARCHIVED"
    assert ok(api_client.get(f"{R}/items", headers=auth_headers))[0]["spans"] == out["spans"]


def test_amounts_keep_the_unit_they_were_ticked_in(api_client, auth_headers):
    item = add(api_client, auth_headers)
    assert tick(api_client, auth_headers, item, ago(3), 4)["unit"] == "PAGES"
    tick(api_client, auth_headers, item, ago(1), 5)
    change(api_client, auth_headers, item, "plan", ago(1), unit="VERSES", target=5)
    got = insights(api_client, auth_headers)
    # Five pages are not five verses, and four pages are not in a total of verses
    assert got["quran"]["verses"] == 0
    row = got["routine"]["items"][0]
    assert (row["unit"], row["amount"], row["keptDays"]) == ("VERSES", 0, [ago(3)])
    tick(api_client, auth_headers, item, ago(1), 7)
    got = insights(api_client, auth_headers)
    assert (got["quran"]["verses"], got["routine"]["items"][0]["amount"]) == (7, 7)


def test_ticked_and_logged_is_one_fast(api_client, auth_headers, fasting_type_id):
    any_fast = add(api_client, auth_headers, kind="FASTING", name="A fast", unit="TIMES")
    this_fast = add(api_client, auth_headers, kind="FASTING", name="Monday", unit="TIMES", refId=fasting_type_id)
    ok(api_client.post(f"{T}/fasting", json=fasting_log_payload(fasting_type_id, date=ago(1)), headers=auth_headers), 201)
    tick(api_client, auth_headers, any_fast, ago(1), 1)
    for item in (any_fast, this_fast):
        tick(api_client, auth_headers, item, ago(2), 1)
    got = insights(api_client, auth_headers)["fasting"]
    assert got["count"] == 2 and sum(t["count"] for t in got["byType"]) == 2


def test_ticked_and_logged_is_one_sitting(api_client, auth_headers, islamic_study_subject_id, study_mode_id):
    item = add(api_client, auth_headers, kind="STUDY", name="Seerah", unit="MINUTES", target=20)
    body = islamic_study_log_payload(islamic_study_subject_id, study_mode_id, durationMins=15, date=ago(1))
    ok(api_client.post(f"{T}/islamic-study", json=body, headers=auth_headers), 201)
    tick(api_client, auth_headers, item, ago(1), 5)
    got = insights(api_client, auth_headers)["study"]
    assert (got["minutes"], got["sessions"], got["days"]) == (20, 1, 1)


def test_two_brought_back_together_are_still_one_prayers_item(api_client, auth_headers):
    items = []
    for name in ("One", "Two", "Three", "Four"):
        items.append(add(api_client, auth_headers, kind="PRAYERS", name=name, unit="PRAYERS", prayers=FIVE))
        change(api_client, auth_headers, items[-1], "archive", ago(1))
    with ThreadPoolExecutor(4) as pool:
        codes = sorted(
            r.status_code
            for r in pool.map(
                lambda i: api_client.post(f"{R}/items/{i['id']}/unarchive", json={"from": ago(0)}, headers=auth_headers), items
            )
        )
    assert codes == [200, 409, 409, 409]


def test_a_deleted_dhikr_type_leaves_its_step_editable(api_client, auth_headers):
    mine = ok(api_client.post("/api/v1/customization/dhikr-types", json={"name": "Mine"}, headers=auth_headers), 201)
    step = {"id": "a", "name": "Mine", "count": 3, "refId": mine["id"]}
    item = add(api_client, auth_headers, kind="DHIKR", name="Morning", unit="STEPS", steps=[step])
    ok(api_client.delete(f"/api/v1/customization/dhikr-types/{mine['id']}", headers=auth_headers), 204)
    got = change(api_client, auth_headers, item, "plan", ago(0), unit="STEPS", target=1, steps=[step], days=[1])
    assert got["spans"][-1]["days"] == [1]


def test_ticking_what_is_being_deleted_never_fails_oddly(api_client, auth_headers):
    for _ in range(4):
        item = add(api_client, auth_headers)
        with ThreadPoolExecutor(2) as pool:
            put = pool.submit(
                lambda: api_client.put(f"{R}/items/{item['id']}/days/{ago(0)}", json={"amount": 1}, headers=auth_headers)
            )
            gone = pool.submit(lambda: api_client.delete(f"{R}/items/{item['id']}", headers=auth_headers))
            assert (put.result().status_code, gone.result().status_code) in [(404, 204), (200, 409), (200, 204)]


def test_an_amount_is_not_a_tick_on_a_list(api_client, auth_headers):
    step = {"id": "a", "name": "Subhanallah", "count": 33}
    item = add(api_client, auth_headers, kind="DHIKR", name="Morning", unit="STEPS", steps=[step])
    assert tick(api_client, auth_headers, item, ago(1), amount=5) == {
        "itemId": item["id"], "date": ago(1), "amount": 0, "unit": "STEPS", "steps": []
    }
    assert insights(api_client, auth_headers)["dhikr"]["days"] == 0


def test_changing_a_goal_follows_the_rules_of_making_one(api_client, auth_headers):
    item = add(api_client, auth_headers)
    kept = goal(api_client, auth_headers, kind="KEEP", title="Keep", itemId=item["id"], target=2, startDate=ago(3))
    far = (date.today() + timedelta(days=400)).isoformat()
    r = api_client.put(f"{R}/goals/{kept['id']}", json={"endDate": far}, headers=auth_headers)
    assert r.status_code == 400 and r.json()["error"]["code"] == "GOAL_TOO_LONG"

    own = goal(api_client, auth_headers, kind="STEPS", title="Learn", startDate=ago(3), steps=[{"id": "a", "title": "A", "doneOn": ago(1)}])
    steps = [{"id": "b", "title": "B"}, {"id": "a", "title": "A again"}]
    got = ok(api_client.put(f"{R}/goals/{own['id']}", json={"steps": steps}, headers=auth_headers))
    assert [(s["id"], s["doneOn"]) for s in got["steps"]] == [("b", None), ("a", ago(1))]
    late = [{"id": "a", "title": "A", "doneOn": far}]
    assert api_client.put(f"{R}/goals/{own['id']}", json={"steps": late}, headers=auth_headers).status_code == 422
    body = {"kind": "STEPS", "title": "x", "startDate": ago(0), "steps": late}
    assert api_client.post(f"{R}/goals", json=body, headers=auth_headers).status_code == 422


def test_a_task_ahead_is_not_a_first_day(api_client, auth_headers):
    ok(api_client.post(f"{T}/tasks", json={"title": "Pack", "date": ago(-5)}, headers=auth_headers), 201)
    assert ok(api_client.get(f"{T}/summary/first-day", headers=auth_headers)) == {"date": None}
