# Every error code of the server

Made from the source by `internal/app/errors_test.go`, which fails when this list is out of date.

An error is `{ "success": false, "error": { "code", "message", "details"? } }`. The messages are only examples: an app goes by the code.

| Status | Code | Message |
| --- | --- | --- |
| 400 | `INVALID_BODY` | The request body could not be read |
| 400 | `INVALID_JSON` | Request body contains malformed JSON |
| 401 | `ACCOUNT_DEACTIVATED` | Account is deactivated |
| 401 | `EMAIL_NOT_VERIFIED` | Please verify your email first |
| 401 | `INVALID_CREDENTIALS` | Invalid email or password |
| 401 | `OPERATIONAL_ERROR` | no code of its own, only the message |
| 401 | `PASSWORD_RESET_REQUIRED` | Too many incorrect passwords. Ask for a code by email to choose a new password, or try again in 15 minutes. |
| 401 | `SESSION_REVOKED` | Session has been revoked |
| 403 | `CONFIRM_PASSWORD` | Please type your password for this |
| 403 | `INVALID_PASSWORD` | Invalid password |
| 403 | `KEY_REPLACED` | Your key was replaced on another device. Use a transfer code or your recovery code |
| 403 | `SIGN_UP_ON_PHONE` | Please make your account in the Muhasabah phone app first |
| 403 | `TERMS_NOT_AGREED` | Please update Muhasabah. Making an account needs your yes to its Terms and Privacy Policy |
| 403 | `WRITE_TOKEN_REQUIRED` | This needs a device that holds your key |
| 403 | `WRITE_TOKEN_WRONG` | This device's key doesn't belong to this account |
| 404 | `ARRIVAL_NOT_FOUND` | This QR code was used, or it has run out |
| 404 | `NEXT_NOT_FOUND` | This change isn't getting ready any more: another one was begun, or it took more than a week |
| 404 | `OPERATIONAL_ERROR` | no code of its own, only the message |
| 404 | `RECORD_NOT_FOUND` | There is no such record |
| 404 | `SESSION_NOT_FOUND` | Session not found |
| 404 | `SIGN_UP_NOT_FOUND` | This sign-up has run out. Please sign up again |
| 404 | `TRANSFER_NOT_FOUND` | This code is wrong or has run out |
| 404 | `VAULT_NOT_FOUND` | There is no vault yet |
| 409 | `ARRIVAL_EXISTS` | This QR code is already waiting |
| 409 | `BESIDE_FULL` | This account was started again too often in the last days. There is room once one of its vaults is erased |
| 409 | `CURSOR_AHEAD` | The server was restored from a backup. Read everything from the beginning |
| 409 | `EMAIL_TAKEN` | You already have an account with this email address. Please sign in |
| 409 | `KEY_CHANGED` | The vault has another key now |
| 409 | `NEXT_CHANGED` | Something else is ready than this device believes. Make it ready again |
| 409 | `NOT_BESIDE` | This is the account's own vault |
| 409 | `RECORDS_CHANGED` | Another device saved something meanwhile. Read it first |
| 409 | `RECORDS_MISSING` | Fewer records are ready than there are now |
| 409 | `REMOVAL_HELD` | A device that holds your key stopped this a short while ago. Use that device, or write to support |
| 409 | `TRANSFER_EXISTS` | This code is already waiting |
| 409 | `VAULT_CHANGED` | The vault changed meanwhile. Read it again |
| 409 | `VAULT_EXISTS` | This account already has a vault |
| 409 | `VAULT_FULL` | That is more than one account may hold |
| 409 | `VAULT_REMOVED` | This vault was removed and can't be set up again |
| 410 | `APP_TOO_OLD` | says what is wrong |
| 413 | `PAYLOAD_TOO_LARGE` | At most 1 MB of records can be saved at once |
| 415 | `NOT_JSON` | This has to be sent as JSON |
| 422 | `INVALID_RESET_TOKEN` | Invalid or expired reset token |
| 422 | `OPERATIONAL_ERROR` | no code of its own, only the message |
| 422 | `PASSWORD_UNCHANGED` | New password must be different from the current password |
| 422 | `VALIDATION_ERROR` | says what is wrong |
| 429 | `RATE_LIMITED` | Too much was saved today. Please try again tomorrow |
| 500 | `INTERNAL_SERVER_ERROR` | An unexpected error occurred. Please try again later. |
| 503 | `APP_TOO_OLD` | says what is wrong |
| 503 | `EMAIL_LIMIT` | We can't send any more emails today. Please try again tomorrow. |
| 503 | `SERVER_FULL` | There is no room for new people right now. Please try again later |
| 503 | `TRY_AGAIN` | Something changed meanwhile. Please try again |
