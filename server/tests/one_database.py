"""Both servers on one database: whatever one makes, the other accepts.

    python one_database.py OLD_URL GO_URL DATABASE
"""

import sys
import uuid

import psycopg2
import requests

old, go, database = sys.argv[1:4]
conn = psycopg2.connect(database)
conn.autocommit = True
checks = 0


def call(url, method, path, status, token=None, **body):
    global checks
    headers = {"Authorization": f"Bearer {token}"} if token else {}
    resp = requests.request(method, f"{url}/api/v1/auth/{path}", json=body or None, headers=headers, timeout=30)
    assert resp.status_code == status, f"{url} {path}: {resp.status_code} {resp.text}"
    checks += 1
    return resp.json().get("data")


def code(email, purpose):
    cur = conn.cursor()
    cur.execute('''SELECT o.token FROM "OtpToken" o JOIN "User" u ON u.id = o."userId"
                   WHERE u.email = %s AND o.purpose = %s AND NOT o."isUsed" ORDER BY o."createdAt" DESC LIMIT 1''', (email, purpose))
    return cur.fetchone()[0]


for a, b in ((old, go), (go, old)):
    email, password = f"one_{uuid.uuid4().hex[:8]}@example.com", "Pässword 🌙 1" + "x" * 50
    call(a, "POST", "register", 201, email=email, password=password)
    call(b, "POST", "verify-email", 200, email=email, otp=code(email, "EMAIL_VERIFICATION"))
    here = call(a, "POST", "login", 200, email=email, password=password)["tokens"]
    there = call(b, "POST", "login", 200, email=email, password=password)["tokens"]
    call(b, "GET", "session", 200, token=here["accessToken"])
    call(a, "GET", "session", 200, token=there["accessToken"])
    swapped = call(b, "POST", "refresh", 200, refreshToken=here["refreshToken"])
    call(a, "POST", "refresh", 401, refreshToken=here["refreshToken"])
    call(a, "GET", "session", 200, token=swapped["accessToken"])
    assert len(call(b, "GET", "sessions", 200, token=there["accessToken"])) == 3
    for i in range(5):  # wrong passwords count together
        call((a, b)[i % 2], "POST", "login", 401, email=email, password="wrong")
    call(b, "POST", "login", 401, email=email, password=password)
    reset = call(b, "POST", "verify-reset-otp", 200, email=email, otp=code(email, "PASSWORD_RESET"))["resetToken"]
    new = call(a, "POST", "reset-password", 200, resetToken=reset, newPassword="NewP@ss123")["tokens"]
    call(b, "POST", "reset-password", 422, resetToken=reset, newPassword="NewP@ss124")
    call(b, "GET", "session", 401, token=there["accessToken"])
    call(b, "POST", "login", 200, email=email, password="NewP@ss123")
    call(b, "POST", "logout-all", 200, token=new["accessToken"])
    call(a, "GET", "session", 401, token=new["accessToken"])
print(checks, "checks passed on one database")
