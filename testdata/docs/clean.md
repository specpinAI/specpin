# Passwordless login

*Owner: Aashish. Reviewed with the security team on 2 Dec.*

## Why

Customers forget passwords. A third of support tickets last quarter were password resets, so we want people to sign in with a one-time code sent by SMS.

## Outcomes

- A customer can sign in with only their phone number and a **6-digit code**.
- Codes stop working **5 minutes** after they are sent.
- A code can be used once.
- After **3 wrong codes**, the account is locked for 15 minutes.

## Limits

- We send at most one code every 30 seconds to the same phone number.
- Codes are never written to logs or analytics.

## Not in this release

- Email codes. We will look at them next quarter.
