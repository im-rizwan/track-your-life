"""Sends the same requests to the old Node.js server and to the Go server, and compares the answers
field by field: status, words, error codes, field names and headers. Only ids, times and tokens may
differ, and the few changes listed in ALLOWED.

    python compare_answers.py OLD_URL OLD_DATABASE GO_URL GO_DATABASE

Both servers must run in test mode, each on its own empty test database. The Go server must run
without OLD_SERVER_URL, so that nothing is passed on.
"""

import json
import re
import sys
import uuid

import psycopg2
import requests

old_url, old_db, go_url, go_db = sys.argv[1:5]
SERVERS = [("old", old_url, psycopg2.connect(old_db)), ("go", go_url, psycopg2.connect(go_db))]
for _, _, conn in SERVERS:
    conn.autocommit = True

SHAPES = {
    "id": r"^(c[a-z0-9]{20,}|[0-9a-f-]{36})$",
    "accessToken": r"^eyJ[\w-]+\.[\w-]+\.[\w-]+$",
    "refreshToken": r"^eyJ[\w-]+\.[\w-]+\.[\w-]+$",
    "resetToken": r"^eyJ[\w-]+\.[\w-]+\.[\w-]+$",
    "timestamp": r"^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$",
}
for name in ("createdAt", "updatedAt", "lastUsedAt", "lastLoginAt"):
    SHAPES[name] = SHAPES["timestamp"]

# Headers whose value may differ, or that only one server sends, each with the reason.
ALLOWED = {
    "date": "time", "connection": "transport", "keep-alive": "transport", "content-length": "same body is checked",
    "transfer-encoding": "transport", "x-request-id": "random",
    "etag": "the old server lets browsers keep an answer about a person; the new one doesn't",
    "cache-control": "new: no-store",
    "ratelimit-reset": "time", "ratelimit-remaining": "windows start at different moments", "retry-after": "time",
    "access-control-allow-headers": "new: the vault's headers", "access-control-expose-headers": "new: ETag, Retry-After",
    "vary": "transport",
}

compared, differences = 0, []


def plain(value, key=None):
    if key in SHAPES and value is not None:
        ok = isinstance(value, str) and re.match(SHAPES[key], value)
        return f"<{key}>" if ok else f"<bad {key}: {value!r}>"
    if key == "uptime":
        return "<uptime>"
    if isinstance(value, dict):
        return {k: plain(v, k) for k, v in value.items()}
    if isinstance(value, list):
        return [plain(v) for v in value]
    return value


def view(resp):
    try:
        body = plain(resp.json())
    except ValueError:
        body = resp.text
    headers = {k.lower(): v for k, v in resp.headers.items() if k.lower() not in ALLOWED}
    return {"status": resp.status_code, "body": body, "headers": headers}


def both(label, method, path, each=None, **kwargs):
    """Send one request to each server. `each(i)` gives what differs between them, such as tokens."""
    global compared
    answers = []
    for i, (_, url, _) in enumerate(SERVERS):
        args = dict(kwargs)
        if each:
            for k, v in each(i).items():
                args[k] = {**args.get(k, {}), **v} if isinstance(v, dict) else v
        answers.append(requests.request(method, url + path, timeout=30, **args))
    a, b = view(answers[0]), view(answers[1])
    if any(isinstance(v, list) for v in (kwargs.get("json") or {}).values()):
        # A list where text belongs: the old server also complains about the list's length. One reason is enough.
        for side in (a, b):
            side["body"]["error"].pop("message"), side["body"]["error"].update(details=side["body"]["error"]["details"][:1])
    if a["status"] == b["status"] == 404:  # the limit's headers on an address that doesn't exist
        for side in (a, b):
            side["headers"] = {k: v for k, v in side["headers"].items() if not k.startswith("ratelimit")}
    compared += 1
    if a != b:
        for part in ("status", "body", "headers"):
            if a[part] != b[part]:
                differences.append(f"{label}: {method} {path}\n   {part} old: {json.dumps(a[part], ensure_ascii=False)[:700]}\n   {part}  go: {json.dumps(b[part], ensure_ascii=False)[:700]}")
    return answers


def code(i, email, purpose):
    cur = SERVERS[i][2].cursor()
    cur.execute('''SELECT o.token FROM "OtpToken" o JOIN "User" u ON u.id = o."userId"
                   WHERE u.email = %s AND o.purpose = %s AND NOT o."isUsed" ORDER BY o."createdAt" DESC LIMIT 1''', (email, purpose))
    row = cur.fetchone()
    return row[0] if row else None


def sql(text, args=()):
    for _, _, conn in SERVERS:
        conn.cursor().execute(text, args)


AUTH = "/api/v1/auth"
GOOD = "Test@12345"


def address():
    return f"cmp_{uuid.uuid4().hex[:10]}@example.com"


def person(verified=True):
    email = address()
    both("register", "POST", f"{AUTH}/register", json={"email": email, "password": GOOD})
    p = {"email": email, "password": GOOD}
    if verified:
        answers = both("verify", "POST", f"{AUTH}/verify-email", json={"email": email},
                       each=lambda i: {"json": {"otp": code(i, email, "EMAIL_VERIFICATION")}})
        p["tokens"] = [a.json()["data"]["tokens"] for a in answers]
    return p


def bearer(p):
    return lambda i: {"headers": {"Authorization": f"Bearer {p['tokens'][i]['accessToken']}"}}


# ── 1. What each field accepts ───────────────────────────────────────────────

ODD = [None, 1, 1.5, True, [], {}, ["a"], "", " ", "a", "x" * 300, "é" * 80, "\u0000", "a\u0000b", "🌙" * 5]
EMAILS = ODD + [
    "a@b.co", "A@B.CO ", "\t a@b.co\n", "a..b@c.com", ".a@b.com", "a.@b.com", "a@b", "a@b.c", "a@-b.com", "a@b-.com",
    "a b@c.com", "a@b..com", "a'b@c.com", "a+b@c.com", "a_b@c.com", "ä@b.com", "a@bä.com", "İ@b.com", "K@b.com",
    "\ufeffa@b.co", "a@b.co\u00a0", "a@b.co\u0085", '"a"@b.com', "a@1.2.3.4", "a@b.c1", "x" * 250 + "@b.co", "x" * 248 + "@b.co", "a@b.com;", "<a@b.com>",
]
PASSWORDS = ODD + ["Abcdef1!", "abcdef1!", "ABCDEF1!", "Abcdefg!", "Abcdefg1", "Ab1!", "Aa1!" + "x" * 68, "Aa1!" + "x" * 69,
                   "Aa1!" + "é" * 34, "Aa1!" + "é" * 35, "Aa1🌙🌙🌙", "Aa1 5678", "Ａa1!5678"]
CODES = ODD + ["123456", "12345", "1234567", "12345a", " 123456", "１２３４５６", "123456\n"]
TOKENS = ODD + ["not-a-token", "a.b.c", "x" * 3000]


def fields(path, good, tries, **kwargs):
    for name, values in tries.items():
        both(f"{name} missing", "POST", path, json={k: v for k, v in good.items() if k != name}, **kwargs)
        for v in values:
            both(f"{name}={v!r:.40}", "POST", path, json={**good, name: v}, **kwargs)


me = person()
wrong_email = {"email": "nobody@example.com"}
fields(f"{AUTH}/login", {**wrong_email, "password": "x"}, {"email": EMAILS})
for v in ODD:
    both(f"password={v!r:.40}", "POST", f"{AUTH}/login", json={"email": address() if v else "q@example.com", "password": v})
for path in ("register",):
    for v in EMAILS:
        if not (isinstance(v, str) and re.match(r"^[\s\ufeff]*[\w+'.K-]+@[\w.-]+\.\w{2,}\s*$", v)):  # only those that are refused
            both(f"email={v!r:.40}", "POST", f"{AUTH}/{path}", json={"email": v, "password": GOOD})
    for v in PASSWORDS:
        both(f"password={v!r:.40}", "POST", f"{AUTH}/{path}", json={"email": address(), "password": v})
for path in ("verify-email", "verify-reset-otp"):
    fields(f"{AUTH}/{path}", {**wrong_email, "otp": "123456"}, {"email": EMAILS, "otp": CODES})
for path in ("resend-verification", "forgot-password", "resend-reset-otp"):
    fields(f"{AUTH}/{path}", wrong_email, {"email": EMAILS})
fields(f"{AUTH}/reset-password", {**wrong_email, "otp": "123456", "newPassword": GOOD}, {"email": EMAILS, "otp": CODES, "newPassword": PASSWORDS})
fields(f"{AUTH}/reset-password", {"resetToken": "a.b.c", "newPassword": GOOD}, {"resetToken": TOKENS})
both("nothing to reset with", "POST", f"{AUTH}/reset-password", json={"newPassword": GOOD})
both("nothing to reset with, bad password", "POST", f"{AUTH}/reset-password", json={"newPassword": "x"})
for path in ("refresh", "logout"):
    fields(f"{AUTH}/{path}", {"refreshToken": "a.b.c"}, {"refreshToken": TOKENS})
fields(f"{AUTH}/delete-account/confirm", {"otp": "000000"}, {"otp": CODES}, each=bearer(me))
fields("/api/v1/users/email/confirm", {"otp": "000000"}, {"otp": CODES}, each=bearer(me))
fields(f"{AUTH}/delete-account/initiate", {"password": "wrong", "confirmation": "DELETE"}, {"password": ODD, "confirmation": ODD}, each=bearer(me))
fields("/api/v1/users/email/request", {"newEmail": address(), "password": "wrong"}, {"newEmail": EMAILS, "password": ODD}, each=bearer(me))
for v in ODD:
    both(f"current={v!r:.40}", "PUT", f"{AUTH}/password", json={"currentPassword": v, "newPassword": "NewP@ss123"}, each=bearer(me))
for v in PASSWORDS:
    both(f"new={v!r:.40}", "PUT", f"{AUTH}/password", json={"currentPassword": "wrong", "newPassword": v}, each=bearer(me))

# ── 2. Bodies that aren't what they should be ────────────────────────────────

J = {"Content-Type": "application/json"}
for path, each in ((f"{AUTH}/login", None), (f"{AUTH}/register", None), (f"{AUTH}/delete-account/confirm", bearer(me)), (f"{AUTH}/logout-all", None)):
    for raw in ("", " ", "null", "1", '"text"', "true", "[]", "[1]", "{}", "{", '{"a":1,}', "{'a':1}", '{"a":1} x', '{"a":1}{"b":2}', "nope", '\ufeff{}',
                '{"EMAIL":"a@b.co","Password":"x"}', '{"email":"a@b.co","email":"zz","password":"x"}', '{"__proto__":{"email":"a@b.co"}}', '{"email":"\\ud800@b.co","password":"x"}'):
        both(f"raw {raw!r}", "POST", path, data=raw.encode(), headers=J, each=each)
    both("no content type", "POST", path, data=b'{"email":"a@b.co"}', headers={"Content-Type": ""}, each=each)
    both("text", "POST", path, data=b'{"email":"a@b.co"}', headers={"Content-Type": "text/plain"}, each=each)
    both("charset", "POST", path, data=b'{"email":"a@b.co"}', headers={"Content-Type": "application/json; charset=utf-8"}, each=each)
    both("no body", "POST", path, each=each)
    both("too large", "POST", path, data=b'{"a":"' + b"x" * 1_100_000 + b'"}', headers=J, each=each)

# ── 3. Whole stories ─────────────────────────────────────────────────────────

LOGIN = f"{AUTH}/login"

# Signing in, in every state
p = person()
both("right", "POST", LOGIN, json={"email": p["email"], "password": GOOD})
both("capitals", "POST", LOGIN, json={"email": p["email"].upper() + " ", "password": GOOD})
both("session", "GET", f"{AUTH}/session", each=bearer(p))
sql('UPDATE "User" SET "displayName"=%s, age=30, "birthDate"=%s, city=%s, country=%s, latitude=51.5074, longitude=-0.1278, timezone=%s, "timeAhead"=true, "isOnboarded"=true WHERE email=%s',
    ("Ā'ishah <b>&", "1996-02-29", "London", "United Kingdom", "Europe/London", p["email"]))
both("full profile", "GET", f"{AUTH}/session", each=bearer(p))
sql('UPDATE "User" SET latitude=0, longitude=-179.99999999 WHERE email=%s', (p["email"],))
both("odd numbers", "GET", f"{AUTH}/session", each=bearer(p))
sql('UPDATE "User" SET "isActive"=false WHERE email=%s', (p["email"],))
both("deactivated, right", "POST", LOGIN, json={"email": p["email"], "password": GOOD})
both("deactivated, wrong", "POST", LOGIN, json={"email": p["email"], "password": "x"})
both("deactivated, session", "GET", f"{AUTH}/session", each=bearer(p))
both("deactivated, refresh", "POST", f"{AUTH}/refresh", each=lambda i: {"json": {"refreshToken": p["tokens"][i]["refreshToken"]}})
both("deactivated, forgot", "POST", f"{AUTH}/forgot-password", json={"email": p["email"]})
both("deactivated, code", "POST", f"{AUTH}/verify-reset-otp", json={"email": p["email"]}, each=lambda i: {"json": {"otp": code(i, p["email"], "PASSWORD_RESET")}})
both("deactivated, reset", "POST", f"{AUTH}/reset-password", json={"email": p["email"], "newPassword": GOOD}, each=lambda i: {"json": {"otp": code(i, p["email"], "PASSWORD_RESET")}})

# Not verified
u = person(verified=False)
both("twice", "POST", f"{AUTH}/register", json={"email": u["email"], "password": GOOD})
both("unverified, right", "POST", LOGIN, json={"email": u["email"], "password": GOOD})
both("unverified, wrong", "POST", LOGIN, json={"email": u["email"], "password": "x"})
both("resend", "POST", f"{AUTH}/resend-verification", json={"email": u["email"]})
both("wrong code", "POST", f"{AUTH}/verify-email", json={"email": u["email"], "otp": "000000"})
kept = [code(i, u["email"], "EMAIL_VERIFICATION") for i in (0, 1)]
both("right code", "POST", f"{AUTH}/verify-email", json={"email": u["email"]}, each=lambda i: {"json": {"otp": kept[i]}})
both("same code again", "POST", f"{AUTH}/verify-email", json={"email": u["email"]}, each=lambda i: {"json": {"otp": kept[i]}})
both("resend when verified", "POST", f"{AUTH}/resend-verification", json={"email": u["email"]})

# Five wrong passwords, for an account and for an unknown email
for email in (person()["email"], address()):
    for n in range(7):
        both(f"wrong {n + 1}", "POST", LOGIN, json={"email": email, "password": "x"})
    both("then the right one", "POST", LOGIN, json={"email": email, "password": GOOD})

# A new password in two steps
p = person()
both("forgot", "POST", f"{AUTH}/forgot-password", json={"email": p["email"]})
first_codes = [code(i, p["email"], "PASSWORD_RESET") for i in (0, 1)]
both("again", "POST", f"{AUTH}/resend-reset-otp", json={"email": p["email"]})
both("the earlier code", "POST", f"{AUTH}/verify-reset-otp", json={"email": p["email"]}, each=lambda i: {"json": {"otp": first_codes[i]}})
answers = both("the code", "POST", f"{AUTH}/verify-reset-otp", json={"email": p["email"]}, each=lambda i: {"json": {"otp": code(i, p["email"], "PASSWORD_RESET")}})
reset = [a.json()["data"]["resetToken"] for a in answers]
both("reset token as access token", "GET", f"{AUTH}/session", each=lambda i: {"headers": {"Authorization": "Bearer " + reset[i]}})
answers = both("reset", "POST", f"{AUTH}/reset-password", json={"newPassword": "NewP@ss123"}, each=lambda i: {"json": {"resetToken": reset[i]}})
both("reset twice", "POST", f"{AUTH}/reset-password", json={"newPassword": "NewP@ss124"}, each=lambda i: {"json": {"resetToken": reset[i]}})
both("old session", "GET", f"{AUTH}/session", each=bearer(p))
both("old refresh", "POST", f"{AUTH}/refresh", each=lambda i: {"json": {"refreshToken": p["tokens"][i]["refreshToken"]}})
p["tokens"] = [a.json()["data"]["tokens"] for a in answers]

# Changing it, devices, signing out
both("wrong now", "PUT", f"{AUTH}/password", json={"currentPassword": "x", "newPassword": "Other@123"}, each=bearer(p))
both("the same", "PUT", f"{AUTH}/password", json={"currentPassword": "NewP@ss123", "newPassword": "NewP@ss123"}, each=bearer(p))
answers = both("change", "PUT", f"{AUTH}/password", json={"currentPassword": "NewP@ss123", "newPassword": "Other@123"}, each=bearer(p))
both("after change", "GET", f"{AUTH}/session", each=bearer(p))
p["tokens"] = [a.json()["data"]["tokens"] for a in answers]
AGENTS = ["Muhasabah/1.0 (iPhone; iOS 18)", "Muhasabah/2  ( Pixel  8 ;  Android 15 )", "Muhasabah/1.0 (a;b;c)", "okhttp/4", "x" * 400, "Opera/9 Linux", "Safari/1 Version/2 Mac OS X",
          "Mozilla/5.0 (X11; CrOS) Chrome/1 Safari/1", "SamsungBrowser/2 Android", "Mozilla/5.0 (iPad) CriOS/9 Safari/9", "Edg/1", "Firefox/3 Windows", "Version/3 only", "Muhasabah/1.0 (iPhone; iOS 18"]
for agent in AGENTS:
    both(f"agent {agent[:30]}", "POST", LOGIN, json={"email": p["email"], "password": "Other@123"}, headers={"User-Agent": agent, "X-Forwarded-For": "1.2.3.4, 203.0.113.9"})
both("devices", "GET", f"{AUTH}/sessions", each=bearer(p))
both("unknown device", "DELETE", f"{AUTH}/sessions/nope", each=bearer(p))
both("NUL device", "DELETE", f"{AUTH}/sessions/a%00b", each=bearer(p))
answers = both("refresh", "POST", f"{AUTH}/refresh", each=lambda i: {"json": {"refreshToken": p["tokens"][i]["refreshToken"]}})
both("refresh with the old one", "POST", f"{AUTH}/refresh", each=lambda i: {"json": {"refreshToken": p["tokens"][i]["refreshToken"]}})
both("access as refresh", "POST", f"{AUTH}/refresh", each=lambda i: {"json": {"refreshToken": p["tokens"][i]["accessToken"]}})
both("refresh as access", "GET", f"{AUTH}/session", each=lambda i: {"headers": {"Authorization": "Bearer " + p["tokens"][i]["refreshToken"]}})
p["tokens"] = [a.json()["data"] for a in answers]
both("sign out", "POST", f"{AUTH}/logout", each=lambda i: {"json": {"refreshToken": p["tokens"][i]["refreshToken"]}})
both("signed out", "GET", f"{AUTH}/session", each=bearer(p))
answers = both("in again", "POST", LOGIN, json={"email": p["email"], "password": "Other@123"})
p["tokens"] = [a.json()["data"]["tokens"] for a in answers]
both("sign out everywhere", "POST", f"{AUTH}/logout-all", each=bearer(p))
both("signed out everywhere", "GET", f"{AUTH}/sessions", each=bearer(p))

# A new email
p, other, new = person(), person(), address()
ASK, CONFIRM = "/api/v1/users/email/request", "/api/v1/users/email/confirm"
both("taken", "POST", ASK, json={"newEmail": other["email"], "password": GOOD}, each=bearer(p))
both("own", "POST", ASK, json={"newEmail": p["email"], "password": GOOD}, each=bearer(p))
both("ask", "POST", ASK, json={"newEmail": new, "password": GOOD}, each=bearer(p))
kept = [code(i, p["email"], "EMAIL_CHANGE") for i in (0, 1)]
both("confirm", "POST", CONFIRM, each=lambda i: {**bearer(p)(i), "json": {"otp": kept[i]}})
both("confirm again", "POST", CONFIRM, each=lambda i: {**bearer(p)(i), "json": {"otp": kept[i]}})
both("still signed in", "GET", f"{AUTH}/session", each=bearer(p))
both("ask for one", "POST", ASK, json={"newEmail": address(), "password": GOOD}, each=bearer(other))

# Deleting
both("ask to delete", "POST", f"{AUTH}/delete-account/initiate", json={"password": GOOD}, each=bearer(p))
kept = [code(i, new, "ACCOUNT_DELETION") for i in (0, 1)]
both("someone else's code", "POST", f"{AUTH}/delete-account/confirm", each=lambda i: {**bearer(other)(i), "json": {"otp": kept[i]}})
both("delete", "POST", f"{AUTH}/delete-account/confirm", each=lambda i: {**bearer(p)(i), "json": {"otp": kept[i]}})
both("gone", "GET", f"{AUTH}/session", each=bearer(p))
both("gone, refresh", "POST", f"{AUTH}/refresh", each=lambda i: {"json": {"refreshToken": p["tokens"][i]["refreshToken"]}})

# Tokens that are wrong in different ways, and addresses that don't exist
for value in ("", "Bearer", "Bearer ", "bearer x", "Bearer x", "Basic x", "Bearer a.b.c",
              "Bearer eyJhbGciOiJub25lIn0.eyJ1c2VySWQiOiJ4In0."):
    both(f"token {value!r}", "GET", f"{AUTH}/session", headers={"Authorization": value})
for method, path in (("GET", "/health"), ("GET", "/api/v1/health"), ("GET", "/api/v1/health/db"), ("GET", "/"), ("GET", "/api"), ("GET", "/api/v1"), ("GET", "/api/v1/nope"),
                     ("POST", "/api/v1/nope"), ("GET", f"{AUTH}/login"), ("DELETE", "/health"), ("GET", "/nope"), ("GET", "/api/v1/auth/sessions/x"), ("OPTIONS", LOGIN), ("OPTIONS", "/nope")):
    both("address", method, path, headers={"Origin": "https://example.com"})

print(f"{compared} requests compared, {len(differences)} differences")
for d in differences:
    print("-", d)
sys.exit(1 if differences else 0)
