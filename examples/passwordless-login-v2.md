# Passwordless login

*Owner: Aashish. Updated after the support review on 11 Dec.*

## Why

Customers forget passwords. A third of support tickets last quarter were password resets, so we want people to sign in with a one-time code sent by SMS.

## Outcomes

- A customer can sign in with only their phone number and a **6-digit code**.
- Codes stop working **5 minutes** after they are sent.
- A code can be used once.
- After **5 wrong codes**, the account is locked for 15 minutes.
- A locked customer gets an SMS telling them when they can try again.

## Limits

- We send at most one code every 30 seconds to the same phone number.

## Not in this release

- Email codes. We will look at them next quarter.
