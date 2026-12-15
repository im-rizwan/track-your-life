"""The built-in items match the lists on the app's screens (API check row 15)."""

import pytest

pytestmark = pytest.mark.customization

DESIGN_LISTS = {
    "prayer-locations": ["Home", "Masjid", "Work"],
    "other-prayer-types": ["Sunnah", "Witr", "Duha", "Tahajjud", "Istikhara"],
    "dhikr-types": ["Subhanallah", "Alhamdulillah", "Allahu akbar", "Istighfar", "Salawat"],
    "fasting-types": [
        "Monday or Thursday",
        "White days",
        "Making up a Ramadan fast",
        "Ramadan",
        "Arafah",
        "Ashura",
        "Shawwal six",
    ],
    "charity-types": [
        "Sadaqah",
        "Zakat",
        "Sadaqah jariyah",
        "Helping someone",
        "Time given",
        "A kind word",
    ],
    "islamic-study-subjects": ["Tafsir", "Hadith", "Fiqh of prayer", "Seerah", "Aqeedah", "Arabic"],
    "study-modes": ["With a teacher", "Class", "Book", "Online lecture", "Podcast"],
    "fitness-activities": ["Walking", "Running", "Gym", "Swimming", "Cycling", "Football"],
    "nutrition-foods": ["Dates", "Honey", "Water", "Black seed", "Olive oil", "Milk"],
    "fitrah-practices": [
        "Miswak",
        "Clipping nails",
        "Trimming the moustache",
        "Removing underarm hair",
        "Removing pubic hair",
    ],
}


@pytest.mark.parametrize("slug,expected", DESIGN_LISTS.items())
def test_built_ins_match_design(api_client, auth_headers, slug, expected):
    resp = api_client.get(f"/api/v1/customization/{slug}", headers=auth_headers)
    assert resp.status_code == 200, resp.text
    built_ins = [item["name"] for item in resp.json()["data"] if item["isDefault"]]
    assert sorted(built_ins) == sorted(expected)


def test_built_in_other_prayers_ask_for_rakahs(api_client, auth_headers):
    resp = api_client.get("/api/v1/customization/other-prayer-types", headers=auth_headers)
    assert all(
        item["requiresRakahCount"] for item in resp.json()["data"] if item["isDefault"]
    )


def test_built_in_dhikr_have_arabic_text(api_client, auth_headers):
    """Built-in dhikr carry the Arabic shown on the counter (API check row 29)."""
    resp = api_client.get("/api/v1/customization/dhikr-types", headers=auth_headers)
    items = resp.json()["data"]
    by_name = {item["name"]: item for item in items if item["isDefault"]}
    assert by_name["Subhanallah"]["arabicText"] == "سُبْحَانَ اللَّهِ"
    assert all(item["arabicText"] for item in by_name.values())


def test_added_dhikr_has_no_arabic_text(api_client, auth_headers):
    resp = api_client.post(
        "/api/v1/customization/dhikr-types",
        json={"name": "La ilaha illallah"},
        headers=auth_headers,
    )
    assert resp.status_code == 201, resp.text
    assert resp.json()["data"]["arabicText"] is None
