# The Muhasabah server

This server keeps two things: who somebody is, and their entries as locked boxes. It can't open a box. Phones and browsers lock everything before they send it, and only they have the key.

It is written in Go, as one program in separate parts. You don't need to know Go well to look after it. Start with "When something is wrong" if something is wrong.

## What it does

| Part | Folder | Job |
| --- | --- | --- |
| **Accounts** | `internal/accounts` | Email, password, signed-in devices, emailed codes, deleting an account |
| **Vault** | `internal/vault` | Locked boxes, their older copies, wrapped keys, transfer codes, new devices that show a QR code, waiting removals |
| **Catalogue** | `internal/catalogue` | What is the same for everyone: surahs, countries, starter lists, the oldest app that still works |
| **Mail** | `internal/mail` | Emails with codes, which leave one after another, and notices that wait in a list until they are sent |
| **Platform** | `internal/platform` | Settings, logs, limits, the database connection. No rules of the product |
| | `internal/app` | Puts the parts together. Most tests are here, because they talk to the whole server |
| | `internal/backup` | Locked copies of the database, and bringing one back |
| | `migrations` | The tables, in the order they are made |
| | `openapi.yaml` | Every request with its answers. A test compares it with the server |

A part never imports another part, and signs in to the database with a user of its own that can open only its own tables. Tests check both.

## The rules that must not be broken

1. **No key, no recovery code and nothing readable from an entry may ever reach this server.** Not in a request, a table, a log, an email or a copy. `internal/app/private_test.go` looks for them everywhere. If you add a column, a log line or a field, that test and its lists come first.
2. **Nothing private in an address.** The hosting company logs addresses. Ids go in the body, the cursor and Now's tag in headers.
3. **Nothing in the database may show how often or when somebody saves.** It would show who prays when, and who doesn't. So there is no time and no date beside a box, no count of saves, and one request is one revision. `TestNothingShowsHowOftenSomebodySaves` compares a quiet day with a busy one in every table. What the server has to count for a day, it counts in memory.
4. **Whether an address has an account is said in one way only:** `internal/accounts/taken.go`, and so often a day. An account here says something about a person's religion. Every other request gives the same answer for every address, after the same work. `internal/app/stranger_test.go` tries it.
5. **New devices that show a QR code are only in memory** (`internal/vault/arrivals.go`). While one copy of the server runs, that is enough. Before there are two side by side, they need a table.
6. **A key that somebody made without the account's key has no say over the account.** Whoever starts again gets a new vault at once, beside the one that waits to be erased (`internal/vault/beside.go`). Somebody who only knows the password can do that too. So its key counts for that vault alone. `TestAKeyBesideHasNoSay` tries everything else with it.
7. **Never keep the server awake on purpose** while it is on a free plan: no "is it up?" service that calls every few minutes.

## Run it on your computer

You need Go (the version in `go.mod`) and a Postgres, version 16 or 17, with its programs `pg_dump` and `pg_restore`.

```bash
docker run -d --name muhasabah-test -p 5433:5432 -e POSTGRES_USER=test_user -e POSTGRES_PASSWORD=test_password postgres:17
docker exec muhasabah-test createdb -U test_user play_test
```

```bash
export MODE=test DISABLE_EMAIL=true PORT=8080
export DATABASE_URL=postgresql://test_user:test_password@localhost:5433/play_test
export JWT_SECRET=only-for-playing-aaaaaaaaaaaaaaaaaaaa JWT_REFRESH_SECRET=only-for-playing-bbbbbbbbbbbbbbbbbbbb
go run ./cmd/migrate
go run ./cmd/server
```

`MODE=test` keeps emailed codes readable in `accounts.code`, so you can read them there. It refuses any database whose name doesn't end in `_test`.

## Test it

```bash
go test ./...
```

Each test gets an empty database of its own. If your Postgres is somewhere else, set `TEST_POSTGRES`. `TEST_CRASH_DATABASE` can hold a command that stops your Postgres without warning and starts it again: then `go test -run TestLimitsOutliveASleep ./internal/app`, alone, uses it. `tests/first_server_tests.sh` also runs the first server's own tests for signing in against this one. `tests/app/with_the_app.mjs` lets the app's own sync code live a hundred made-up days on it. `tests/load` puts load on it. GitHub runs all but the last two at every change (`.github/workflows/server.yml`).

## Settings

| Name | What it is |
| --- | --- |
| `MODE` | `live`, `rehearsal` (made-up people only) or `test` |
| `DATABASE_URL_ACCOUNTS`, `…_VAULT`, `…_CATALOGUE`, `…_MAIL`, `…_PLATFORM` | One address for each part, with its own user: `accounts_app`, `vault_app`, `catalogue_app`, `mail_app`, `platform_app`. At Neon use the direct address, without `-pooler` |
| `JWT_SECRET`, `JWT_REFRESH_SECRET` | Two different long random texts. Changing one signs everyone out |
| `CORS_ORIGIN` | The web app's address |
| `WEB_SIGN_UP` | `off` when only the phone app may make accounts. `on` if left out, for the website from before that. Turn it off once the new website is live |
| `TERMS_VERSIONS` | The day on the Terms and the Privacy Policy that a new person has to agree to, such as `2027-01-15`. Several with commas, while phones with the version before are still about. Left out, nobody is asked. Set it only when both pages are public and the apps that ask are out: older apps can't make an account from then on |
| `EMAILJS_SERVICE_ID`, `EMAILJS_TEMPLATE_ID`, `EMAILJS_PUBLIC_KEY`, `EMAILJS_PRIVATE_KEY` | The email service. How an email looks is in its one template there. `internal/mail/template.html` is a copy of it: after a change here, paste it there |
| `SAY_TAKEN_PER_DAY` | How often a day, to everybody together, an app is told at once that an address has an account. 50 if left out, and four times as many questions are answered at all, so that nobody can check a long list. Raise it with the email plan. 0 is never: then only the address itself is told, by email (`internal/accounts/taken.go`) |
| `EMAILS_PER_MONTH` | What the email service's plan allows. 200 if left out, 0 for no limit. The server stops sign-ups and codes before it is used up, and keeps the last fifth for warnings and for people who are signed in (`internal/mail/budget.go`) |
| `TRUSTED_PROXIES` | How many addresses the hosting company adds. See "Go live" |
| `EMAIL_EVERY_MS` | The time between two emails, because EmailJS takes one a second. 1250 if left out, in test mode 10. An email leaves up to 3 seconds after the request, later if others wait (`internal/mail/line.go`) |
| `VAULT_MAX_MB` | Space for one account. 20 fits the free database |
| `VAULT_NEW_MB` | The same in an account's first week, and for a vault beside the account's own. 5 if left out, so that made-up accounts can't fill the database in an evening |
| `DATABASE_MAX_MB` | Size of the database plan. At 70% the log says so. At 90% nobody new can set up a vault |
| `PASSWORD_CHECKS` | How many passwords are checked at once. 2 is right for the smallest server |

Secrets are only in the hosting company's settings. This repository is public.

## Go live

1. **Tables first.** They are never changed while the server starts. Set `DATABASE_URL` to the owner's address and `PASSWORD_ACCOUNTS`, `PASSWORD_VAULT`, `PASSWORD_CATALOGUE`, `PASSWORD_MAIL`, `PASSWORD_PLATFORM` and `PASSWORD_COPIES` to six new random passwords, then `go run ./cmd/migrate`. Running it again changes nothing.
2. **Then the server.** At Render: a web service from the `Dockerfile` in this folder, health check `/health`, automatic releases off.
3. **Count the proxies.** Open `/api/v2/app` once in a browser. The line for it in the log says `"proxies": n`. Set `TRUSTED_PROXIES` to that number. If it is too low, strangers share one limit. If it is too high, anyone can make up an address.
4. **A change to the tables** is a new file with the next number. Add first, use it in the next release, remove in the one after. The version before must still work, because going back means starting that one again.

## Copies and bringing one back

`go run ./cmd/backup key` makes two keys once. The public one makes copies. The secret one opens them and belongs in a password manager, never on the server.

```bash
DATABASE_URL=… WORK_DATABASE_URL=… BACKUP_KEY=age1… go run ./cmd/backup copy muhasabah.age
```

**Never keep a copy longer than four weeks.** Several copies side by side show on which of those days somebody opened the app. One alone doesn't. Seven nightly ones are enough.

`DATABASE_URL` is the address with the user `copies_app`, who can read everything and change nothing. `WORK_DATABASE_URL` is an empty database on the computer where the command runs. There five tables are put in order before the copy is written. As they lie in the file, the last row is the one that was saved last, and a copy would show that.

A private repository, `muhasabah-backups`, does all this every night. Each copy takes its whole size out of Neon's free 5 GB a month. At two a day, the most it makes, that allows a database of about 80 MB.

**After a new key** the server notes that a copy is wanted (`copy_wanted_at` in `platform.meta`). Until there is one, a restore would bring back boxes under the key before. The private repository looks for that note every three hours, and makes one more copy that day.

**To bring a copy back:**

1. **Take the newest copy,** unless you know why not. Look at its date: a wrong one brought back first is what loses entries.
2. Stop the server. Make a new, empty database.
3. Run:

```bash
TO_DATABASE_URL=… PRESENT_DATABASE_URL=… BACKUP_SECRET_KEY=AGE-SECRET-KEY-… go run ./cmd/backup restore muhasabah.age
```

4. **Read what it says before you go on:** when the copy was made, and how many accounts, vaults and boxes there are now and were before. If something is wrong, delete the new database and begin again. As long as no server has started on it, nothing has happened.
5. Run `migrate` for the six passwords, point the settings at the new database and start the server. Everyone signs in again, and phones send whatever the copy was missing by themselves.

`PRESENT_DATABASE_URL` is the database as it is now. From there the command reads what a restore must not undo, such as deleted accounts, new passwords, new keys and stopped removals. If that database is lost, set it to the word `lost`. Those things since the copy are then undone, and you should tell people.

**What counts afterwards.** The last thing that somebody did on purpose, in the copy or in the present database:

| | What a restore gives |
| --- | --- |
| People | Whoever deleted their account is gone. Whoever signed up since comes over |
| Password | The newest |
| Address | The newest. If two people want the same, one goes back to the address in the copy. Somebody new who has no other address isn't taken over. **It names them** |
| Vault and keys | The newest keys. What was erased stays erased |
| A vault beside the account's | The same: what was erased or joined stays gone, and one from since the copy comes over with its keys. If it has taken the account's place since, it does so here |
| Entries | Those of the copy. The phones send the rest |
| What waits 14 days | Goes on, and the 14 days begin again. Not if a device stopped it, or if the person has another vault now. If they couldn't know that, **it names them** |
| Emails | Those that the present database still had to send |
| App versions, notices in the app | As in the copy. Set them again if you changed them since |

The whole of it, with every detail and in the order in which it happens, stands at the top of `internal/backup/rules.go`. Its tests play thousands of made-up lives with copies in every order.

**A line that begins with `CHECK`** is about people whom the command can't help alone. It gives their addresses, so that you can write to them. **Do that the same day:** nobody else tells them.

**If a wrong copy was already brought back and people have used it,** bring the right one back the same way, with the database they use now as `PRESENT_DATABASE_URL`. The same table holds. But if somebody made a new key or a new vault on the wrong copy, `restore` stops and names them: their devices take in nothing that is locked with an earlier key, so entries that only the right copy has would be lost or never be shown. It says what to do.

"The newest counts" also holds for a thief. Whoever knows somebody's old password can use it on the wrong copy, and change it, and that change stays. It opens no entry. The owner sets a new password by email.

**The server doesn't start** on a copy that `backup` hasn't made ready.

**If Neon took the database back in time itself,** run `go run ./cmd/backup play-back` with the same two addresses, `PRESENT_DATABASE_URL` being the branch that Neon kept, and `BACK_TO=2026-12-23T10:30:00Z` being the moment you chose there. Never start the server before that, and run it only once: afterwards people use the database, and a second time would undo what they did. It refuses when it sees that.

**What a restore can't bring back:** entries that were neither in the copy nor on any phone that is still there. And if the present database is lost, everything since the copy: deleted accounts are back, earlier passwords work again, and whoever signed up is gone.

**If the app made a mistake with someone's new key:** what was there before is set aside for 7 days, at most two: the first of those days and the newest. When they ask for it:

```bash
DATABASE_URL=… go run ./cmd/backup aside their@address        # what is there, each with the number of its key
DATABASE_URL=… go run ./cmd/backup put-back their@address 3   # bring back the one with key 3
```

The one just before the present key comes back at once, beside what is there. Any other has to take the present one's place, with its old recovery code. Whoever asks might be someone who saw that old code. So this waits 14 days, an email tells the person, and any of their devices can stop it. The command says what they have to do next. Nobody can look into it first, because it is locked.

**Some copies are refused,** because the journal goes back only 8 days and deleted accounts could come back without a word. An ordinary copy of the last 7 days never is. Nothing is changed then, and the command says one of two things:

- **"Stay with the present one, or take a copy that was made after …"** The copy is too old, or from a time when a wrong copy was in use. The present database knows of every deletion, password and key that this copy knows of, so staying is right. Any copy from after that day will do.
- **"One of the two has to be chosen."** Each knows something that the other doesn't, for example because a copy that somebody kept for weeks was brought back by mistake. If the present database is the wrong one, begin again with an empty database and `PRESENT_DATABASE_URL=lost`. Then only the copy counts, and what people did from the day it names on is undone. Tell them: their addresses are in the present database, so read them there before you delete it. If the present database is the right one, stay with it.

**A refused copy can still hold entries that are nowhere else.** After a wrong copy, entries come back from the phones. Somebody whose phone is gone has theirs only in the right copy.

- **So look the same day, and at the latest within a week.** Until then the right copy is taken in the ordinary way, with the present database, and brings those entries back. What people wrote since comes from their phones, as after every restore. Nightly copies are deleted after 7 days, so download the right one at once.
- **After that only `PRESENT_DATABASE_URL=lost` brings them back,** and it undoes for everybody what they did since that copy: deleted accounts are back, old passwords work, and whoever signed up since is gone. Staying is nearly always better. Then write to the person that those entries can't be brought back, unless an old phone or browser still has them: opened and signed in, it sends them.

## When something is wrong

Logs are one line of JSON for each event. Every answer carries `X-Request-ID`, and the log has the same number under `request`.

| What you see | What it is | What to do |
| --- | --- | --- |
| `the settings are not right` | A setting is missing or wrong | The same line names each one |
| `this database is a copy that isn't ready` | `backup restore` stopped before its end | Read what it said, and run it to the end |
| `the server can't start` with `… hasn't run in this database` | The tables are from before this version | Run `migrate`, then start it again. At Render the version before goes on running meanwhile |
| `the server can't start` with `database error 28P01` | A wrong database password | Run `migrate` with the password that the settings have |
| `the database is filling up` | 70% of the plan is used | A larger plan, or a lower `VAULT_MAX_MB`. At 90% new people get 503 `SERVER_FULL`, so that everyone else can go on |
| `an email with a code could not be sent`, with `"tries":4` | The email service refuses. After about 20 seconds, 1 minute and 4 minutes it is tried again, and after the fourth time given up. The person sees no error: they wait, and ask for another code | One now and then is nothing. If all say so, look at the service's own page. Nobody can sign up until it works |
| `an email with a code was still waiting when the server stopped` | A new version or a restart in that moment. The code is lost, because codes are never stored | Nothing. The person asks for another code |
| Answers with 503 `EMAIL_LIMIT` | The server has sent as many sign-ups or codes as fit in a day, so that the plan lasts the month. After busy days it is fewer, and never none | It goes on the next day. If it happens often, a larger plan and a higher `EMAILS_PER_MONTH` |
| `a notice could not be sent` | The email service refused it, for example because the mailbox is closed. It is tried again, after a day once a day, and counts as sent only when it left | One now and then is nothing. If all say so, look at the service's own page |
| `a warning waits`, `removals wait because their notice can't be sent` | Same cause, or the warnings' part of the month is used up. Nothing is erased before its notice has gone out | The same. They go on by themselves |
| `job failed` | A daily clean-up didn't work | It is tried again within half an hour. The line says why |
| `crash` | A mistake in the code. The person got a 500, everyone else noticed nothing | `where` names the file and line |
| Many answers with 503 `TRY_AGAIN` | More people sign in than one small server can check, or more than 60 emails wait | It passes. If not, a larger server |
| A new version doesn't work | | Go back to the version before in Render. The tables still fit it |

To look at the database, use the owner's address and only read. You will find no entry there that you can open, and that is as it should be. To help someone who lost every key there is one way: "Start again" in their app.
